package backend

import (
	"context"
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog"

	"github.com/joyrex2001/kubedock/internal/model/types"
)

// namedVolumesPVC is the only supported way to back docker volumes: a
// persistent volume claim per volume.
const namedVolumesPVC = "pvc"

// defaultNamedVolumeSize is the storage that is requested for the claim of
// a docker volume if no size is configured.
const defaultNamedVolumeSize = "1Gi"

// volumeClaimPrefix is the prefix of the claims that back docker volumes,
// to keep them apart from claims that something else in the namespace owns.
const volumeClaimPrefix = "kdvol-"

// CreateVolume will create the storage that backs given docker volume. It
// does nothing if docker volumes are not backed by persistent volume claims,
// and succeeds if the claim already exists.
func (in *instance) CreateVolume(name string) error {
	if in.namedVolumes != namedVolumesPVC {
		return nil
	}
	claim := in.volumeClaimName(name)
	if _, err := in.cli.CoreV1().PersistentVolumeClaims(in.namespace).Get(context.Background(), claim, metav1.GetOptions{}); err == nil {
		return nil
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("error getting volume %s: %w", name, err)
	}

	pvc := corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      claim,
			Namespace: in.namespace,
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: in.volumeSize},
			},
		},
	}
	if _, err := in.cli.CoreV1().PersistentVolumeClaims(in.namespace).Create(context.Background(), &pvc, metav1.CreateOptions{}); err != nil {
		// another container starting with the same volume can win the race
		if apierrors.IsAlreadyExists(err) {
			return nil
		}
		return fmt.Errorf("error creating volume %s: %w", name, err)
	}
	klog.V(3).Infof("created persistent volume claim %s for volume %s", claim, name)
	return nil
}

// DeleteVolume will delete the storage that backs given docker volume. A
// volume that does not exist is not an error, and nothing is deleted if
// docker volumes are not backed by persistent volume claims.
func (in *instance) DeleteVolume(name string) error {
	if in.namedVolumes != namedVolumesPVC {
		return nil
	}
	err := in.cli.CoreV1().PersistentVolumeClaims(in.namespace).Delete(context.Background(), in.volumeClaimName(name), metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("error deleting volume %s: %w", name, err)
	}
	return nil
}

// addNamedVolumes adds a volume and a volume mount to the pod per docker
// volume of the container, backed by the claim of the volume. Unlike the
// volumes that refer to a local path, nothing gets copied into these: the
// data lives in the claim, and outlives the container.
func (in *instance) addNamedVolumes(tainr *types.Container, pod *corev1.Pod) error {
	named := tainr.GetNamedVolumes()
	if len(named) == 0 {
		return nil
	}

	dsts := make([]string, 0, len(named))
	for dst := range named {
		dsts = append(dsts, dst)
	}
	sort.Strings(dsts)

	for _, dst := range dsts {
		name := named[dst]
		if name == "" {
			klog.Warningf("ignoring volume mount on %s: an anonymous volume has no name to back it", dst)
			continue
		}
		if in.namedVolumes != namedVolumesPVC {
			klog.Infof("mount '%s:%s' with type 'volume' is not backed by storage, ignoring (see --named-volumes)", name, dst)
			continue
		}
		if err := in.CreateVolume(name); err != nil {
			return err
		}
		claim := in.volumeClaimName(name)
		pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{
			Name: claim,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claim},
			},
		})
		pod.Spec.Containers[0].VolumeMounts = append(pod.Spec.Containers[0].VolumeMounts,
			corev1.VolumeMount{Name: claim, MountPath: dst})
	}

	return nil
}

// volumeClaimName returns the name of the claim that backs given docker
// volume.
func (in *instance) volumeClaimName(name string) string {
	// ponytail: kubernetes names are limited to 63 characters for a volume
	// and to lowercase alphanumerics and '-', so very long volume names, and
	// volume names that only differ in these characters, are not told apart.
	return in.toKubernetesName(volumeClaimPrefix + name)
}
