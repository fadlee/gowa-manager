package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/fadlee/gowa-manager/internal/buildinfo"
)

func TestVersionEndpointCombinesFrontendVersionAndBootID(t *testing.T) {
	assets := fstest.MapFS{
		"version.json": &fstest.MapFile{Data: []byte(`{"hash":"1700000000000"}`)},
	}

	rec := httptest.NewRecorder()
	New(Dependencies{StaticFS: assets, BootID: "boot-1"}).ServeHTTP(
		rec,
		httptest.NewRequest(http.MethodGet, "/api/version", nil),
	)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	var body appVersionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	wantHash := "1700000000000:" + buildinfo.Version + ":boot-1"
	if body.Hash != wantHash {
		t.Fatalf("hash = %q, want %q", body.Hash, wantHash)
	}
	if body.FrontendHash != "1700000000000" {
		t.Fatalf("frontendHash = %q, want 1700000000000", body.FrontendHash)
	}
	if body.Version != buildinfo.Version {
		t.Fatalf("version = %q, want %q", body.Version, buildinfo.Version)
	}
	if body.BootID != "boot-1" {
		t.Fatalf("bootId = %q, want boot-1", body.BootID)
	}
}

func TestVersionEndpointDetectsBackendRestartWithoutFrontendChange(t *testing.T) {
	assets := fstest.MapFS{
		"version.json": &fstest.MapFile{Data: []byte(`{"hash":"same-fe-hash"}`)},
	}

	fetch := func(bootID string) appVersionResponse {
		rec := httptest.NewRecorder()
		New(Dependencies{StaticFS: assets, BootID: bootID}).ServeHTTP(
			rec,
			httptest.NewRequest(http.MethodGet, "/api/version", nil),
		)
		var body appVersionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return body
	}

	first := fetch("boot-a")
	second := fetch("boot-b")
	if first.Hash == second.Hash {
		t.Fatalf("expected hash to change across backend restarts, both were %q", first.Hash)
	}
}

func TestVersionEndpointWorksWithoutFrontendVersionFile(t *testing.T) {
	rec := httptest.NewRecorder()
	New(Dependencies{BootID: "boot-dev"}).ServeHTTP(
		rec,
		httptest.NewRequest(http.MethodGet, "/api/version", nil),
	)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body appVersionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.FrontendHash != "" {
		t.Fatalf("frontendHash = %q, want empty", body.FrontendHash)
	}
	if body.Hash == "" {
		t.Fatal("expected non-empty hash even without frontend version.json")
	}
}

func TestVersionEndpointMethodNotAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	New(Dependencies{BootID: "boot-1"}).ServeHTTP(
		rec,
		httptest.NewRequest(http.MethodPost, "/api/version", nil),
	)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
