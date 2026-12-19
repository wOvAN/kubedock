package docker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/joyrex2001/kubedock/internal/backend"
	"github.com/joyrex2001/kubedock/internal/model"
	"github.com/joyrex2001/kubedock/internal/model/types"
	"github.com/joyrex2001/kubedock/internal/server/routes/common"
)

// volumeBackend keeps track of the volumes whose storage was created and
// deleted; the volumes themselves are in the database.
type volumeBackend struct {
	backend.Backend
	created []string
	deleted []string
}

func (b *volumeBackend) CreateVolume(name string) error {
	b.created = append(b.created, name)
	return nil
}

func (b *volumeBackend) DeleteVolume(name string) error {
	b.deleted = append(b.deleted, name)
	return nil
}

func newVolumesRouter(t *testing.T) (*gin.Engine, *volumeBackend) {
	db, err := model.New()
	if err != nil {
		t.Fatalf("unexpected error creating database: %s", err)
	}
	be := &volumeBackend{}
	cr := &common.ContextRouter{DB: db, Backend: be}
	wrap := func(fn func(*common.ContextRouter, *gin.Context)) gin.HandlerFunc {
		return func(c *gin.Context) { fn(cr, c) }
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/volumes", wrap(VolumesList))
	router.GET("/volumes/:name", wrap(VolumesInfo))
	router.DELETE("/volumes/:name", wrap(VolumesDelete))
	router.POST("/volumes/create", wrap(VolumesCreate))
	router.POST("/volumes/prune", wrap(VolumesPrune))
	return router, be
}

func doVolumesRequest(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	router.ServeHTTP(w, req)
	return w
}

func listVolumeNames(t *testing.T, router *gin.Engine, filters string) []string {
	path := "/volumes"
	if filters != "" {
		path += "?filters=" + url.QueryEscape(filters)
	}
	w := doVolumesRequest(router, http.MethodGet, path, "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 listing volumes, but got %d", w.Code)
	}
	res := struct {
		Volumes  []struct{ Name string }
		Warnings []string
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("unexpected error decoding volume list: %s", err)
	}
	if res.Volumes == nil || res.Warnings == nil {
		t.Errorf("expected non-null Volumes and Warnings, but got %s", w.Body.String())
	}
	names := []string{}
	for _, v := range res.Volumes {
		names = append(names, v.Name)
	}
	return names
}

func TestVolumesLifecycle(t *testing.T) {
	router, be := newVolumesRouter(t)

	if names := listVolumeNames(t, router, ""); len(names) != 0 {
		t.Errorf("expected no volumes, but got %v", names)
	}

	if w := doVolumesRequest(router, http.MethodGet, "/volumes/data", ""); w.Code != http.StatusNotFound {
		t.Errorf("expected 404 inspecting missing volume, but got %d", w.Code)
	}

	for i := 0; i < 2; i++ {
		w := doVolumesRequest(router, http.MethodPost, "/volumes/create",
			`{"Name":"data","Labels":{"com.docker.compose.project":"proj"}}`)
		if w.Code != http.StatusCreated {
			t.Errorf("expected 201 creating volume (attempt %d), but got %d", i, w.Code)
		}
	}
	doVolumesRequest(router, http.MethodPost, "/volumes/create", `{"Name":"other"}`)

	w := doVolumesRequest(router, http.MethodGet, "/volumes/data", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 inspecting volume, but got %d", w.Code)
	}
	vol := struct {
		Name   string
		Driver string
		Labels map[string]string
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), &vol); err != nil {
		t.Fatalf("unexpected error decoding volume: %s", err)
	}
	if vol.Name != "data" || vol.Driver != "local" || vol.Labels["com.docker.compose.project"] != "proj" {
		t.Errorf("unexpected volume details: %s", w.Body.String())
	}

	if names := listVolumeNames(t, router, ""); len(names) != 2 {
		t.Errorf("expected 2 volumes, but got %v", names)
	}
	if names := listVolumeNames(t, router, `{"label":{"com.docker.compose.project=proj":true}}`); len(names) != 1 || names[0] != "data" {
		t.Errorf("expected only volume data for label filter, but got %v", names)
	}

	if w := doVolumesRequest(router, http.MethodDelete, "/volumes/data", ""); w.Code != http.StatusNoContent {
		t.Errorf("expected 204 deleting volume, but got %d", w.Code)
	}
	if w := doVolumesRequest(router, http.MethodDelete, "/volumes/data", ""); w.Code != http.StatusNotFound {
		t.Errorf("expected 404 deleting missing volume, but got %d", w.Code)
	}

	w = doVolumesRequest(router, http.MethodPost, "/volumes/prune", "")
	if w.Code != http.StatusOK {
		t.Errorf("expected 200 pruning volumes, but got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"other"`) {
		t.Errorf("expected volume other to be pruned, but got %s", w.Body.String())
	}
	if names := listVolumeNames(t, router, ""); len(names) != 0 {
		t.Errorf("expected no volumes after prune, but got %v", names)
	}

	if len(be.created) != 2 || be.created[0] != "data" || be.created[1] != "other" {
		t.Errorf("expected the storage of data and other to be created, got %v", be.created)
	}
	if len(be.deleted) != 2 || be.deleted[0] != "data" || be.deleted[1] != "other" {
		t.Errorf("expected the storage of data and other to be deleted, got %v", be.deleted)
	}
}

func TestVolumeInUse(t *testing.T) {
	router, be := newVolumesRouter(t)

	if w := doVolumesRequest(router, http.MethodPost, "/volumes/create", `{"Name":"cache"}`); w.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating volume, but got %d", w.Code)
	}
	tainr := &types.Container{Name: "user", Binds: []string{"cache:/home/user/.cache"}}
	db, err := model.New()
	if err != nil {
		t.Fatalf("unexpected error creating database: %s", err)
	}
	if err := db.SaveContainer(tainr); err != nil {
		t.Fatalf("unexpected error saving container: %s", err)
	}

	// a volume that a container mounts keeps its storage
	if w := doVolumesRequest(router, http.MethodDelete, "/volumes/cache", ""); w.Code != http.StatusConflict {
		t.Errorf("expected 409 deleting a mounted volume, but got %d", w.Code)
	}
	if w := doVolumesRequest(router, http.MethodPost, "/volumes/prune", ""); !strings.Contains(w.Body.String(), `"VolumesDeleted":[]`) {
		t.Errorf("expected prune to keep the mounted volume, but got %s", w.Body.String())
	}
	if len(be.deleted) != 0 {
		t.Errorf("expected no storage to be deleted, got %v", be.deleted)
	}

	// without the container it can be removed
	if err := db.DeleteContainer(tainr); err != nil {
		t.Fatalf("unexpected error deleting container: %s", err)
	}
	if w := doVolumesRequest(router, http.MethodDelete, "/volumes/cache", ""); w.Code != http.StatusNoContent {
		t.Errorf("expected 204 deleting a volume that is not mounted, but got %d", w.Code)
	}
	if len(be.deleted) != 1 || be.deleted[0] != "cache" {
		t.Errorf("expected the storage of cache to be deleted, got %v", be.deleted)
	}
	if names := listVolumeNames(t, router, ""); len(names) != 0 {
		t.Errorf("expected no volumes left, but got %v", names)
	}
}
