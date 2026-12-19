package dind

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestProxy pins what the proxy sends to the kubedock it belongs to: the
// path of the docker socket request, its query, and its headers.
func TestProxy(t *testing.T) {
	var got *http.Request
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.WriteHeader(http.StatusAccepted)
	}))
	defer remote.Close()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Any("/*proxyPath", New("", remote.URL).proxy)
	proxy := httptest.NewServer(router)
	defer proxy.Close()

	req, err := http.NewRequest(http.MethodGet, proxy.URL+"/v1.41/containers/json?all=true", nil)
	if err != nil {
		t.Fatalf("unexpected error creating request: %s", err)
	}
	req.Header.Set("X-Test-Header", "kept")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("unexpected error doing the request: %s", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusAccepted {
		t.Errorf("expected the status of the kubedock endpoint to be returned, got %d", res.StatusCode)
	}
	if got == nil {
		t.Fatal("the kubedock endpoint did not receive a request")
	}
	if got.URL.Path != "/v1.41/containers/json" {
		t.Errorf("expected the path of the request to be sent, got %s", got.URL.Path)
	}
	if got.URL.RawQuery != "all=true" {
		t.Errorf("expected the query of the request to be sent, got %s", got.URL.RawQuery)
	}
	if got.Host != strings.TrimPrefix(remote.URL, "http://") {
		t.Errorf("expected the host of the kubedock url, got %s", got.Host)
	}
	if got.Header.Get("X-Test-Header") != "kept" {
		t.Errorf("expected the headers of the request to be sent, got %v", got.Header)
	}
	// the proxy adds its own forwarding header, after the rewrite
	if got.Header.Get("X-Forwarded-For") == "" {
		t.Errorf("expected a forwarding header, got %v", got.Header)
	}
}
