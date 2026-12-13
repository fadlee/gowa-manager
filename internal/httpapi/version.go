package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fadlee/gowa-manager/internal/buildinfo"
)

var processBootID = newBootID()

func newBootID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

type appVersionResponse struct {
	Hash         string `json:"hash"`
	Version      string `json:"version"`
	FrontendHash string `json:"frontendHash,omitempty"`
	BootID       string `json:"bootId"`
}

func readFrontendHash(assets fs.FS) string {
	if assets == nil {
		return ""
	}
	data, err := fs.ReadFile(assets, "version.json")
	if err != nil {
		return ""
	}
	var payload struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Hash)
}

func appVersionHandler(assets fs.FS, bootID string) http.HandlerFunc {
	frontendHash := readFrontendHash(assets)
	if bootID == "" {
		bootID = processBootID
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "Method not allowed"})
			return
		}
		version := buildinfo.Version
		resp := appVersionResponse{
			Hash:         frontendHash + ":" + version + ":" + bootID,
			Version:      version,
			FrontendHash: frontendHash,
			BootID:       bootID,
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}
