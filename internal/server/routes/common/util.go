package common

import (
	"time"

	"k8s.io/klog"

	"github.com/joyrex2001/kubedock/internal/backend"
	"github.com/joyrex2001/kubedock/internal/model/types"
)

// StartContainer will start given container and saves the appropriate state
// in the database.
func StartContainer(cr *ContextRouter, tainr *types.Container) error {
	tainr.SetExitCode(0)
	tainr.ResetDied()
	state, err := cr.Backend.StartContainer(tainr)
	if err != nil {
		return err
	}

	tainr.HostIP = "0.0.0.0"
	if cr.Config.PortForward {
		cr.Backend.CreatePortForwards(tainr)
	} else {
		if len(tainr.GetServicePorts()) > 0 {
			ip, err := cr.Backend.GetPodIP(tainr)
			if err != nil {
				return err
			}
			tainr.HostIP = ip
			if cr.Config.ReverseProxy {
				cr.Backend.CreateReverseProxies(tainr)
			}
		}
	}

	tainr.LockStatus()
	tainr.Stopped = false
	tainr.Killed = false
	tainr.Failed = (state == backend.DeployFailed)
	tainr.Completed = (state == backend.DeployCompleted)
	tainr.Running = (state == backend.DeployRunning)
	if tainr.Completed {
		tainr.Finished = time.Now()
	}
	tainr.UnlockStatus()

	return cr.DB.SaveContainer(tainr)
}

// UpdateContainerStatus will check if the started container is finished and will
// update the container database record accordingly.
func UpdateContainerStatus(cr *ContextRouter, tainr *types.Container) {
	if st := tainr.GetStatus(); st.Completed || !st.Running {
		return
	}
	if !cr.Limiter.Allow() {
		klog.V(2).Infof("rate-limited status request for container: %s", tainr.ID)
		return
	}
	// the status lock is not held while the pod is read: it is not reentrant,
	// and the backend stores the exit code of the pod itself
	status, err := cr.Backend.GetContainerStatus(tainr)
	if err != nil {
		klog.Warningf("container status error: %s", err)
	}
	completed := status == backend.DeployCompleted
	tainr.LockStatus()
	if err != nil {
		tainr.Failed = true
	}
	if completed {
		tainr.Finished = time.Now()
		tainr.Completed = true
		tainr.Running = false
	}
	tainr.UnlockStatus()
	if completed {
		PublishDie(cr, tainr)
	}
}
