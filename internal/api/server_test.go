package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testServer(ui fstest.MapFS) *Server {
	return &Server{Version: "test", UI: ui, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func get(t *testing.T, h http.Handler, path string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

func TestHealth(t *testing.T) {
	h := testServer(fstest.MapFS{}).Handler()
	res, body := get(t, h, "/api/health")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
}

func TestSPAFallbackAndNotBuilt(t *testing.T) {
	built := testServer(fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}).Handler()

	if _, body := get(t, built, "/plants/123"); body != "<html>app</html>" {
		t.Fatalf("client route should serve index.html, got %q", body)
	}
	res, _ := get(t, built, "/assets/app.js")
	if cc := res.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("asset Cache-Control = %q", cc)
	}

	notBuilt := testServer(fstest.MapFS{}).Handler()
	if _, body := get(t, notBuilt, "/"); body != uiNotBuilt {
		t.Fatalf("got %q", body)
	}
}

func TestCSRFRequiresHeader(t *testing.T) {
	h := testServer(fstest.MapFS{}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader("{}")))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}
