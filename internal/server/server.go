// Package server exposes the HTTP API, embedded admin UI, and optional preview handler.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/store"
	"github.com/udone-dev/cms/internal/ui"
)

const maxMediaBytes = 10 << 20 // 10 MiB

type contentStore interface {
	ListEntries(ctx context.Context, collectionName string) ([]store.EntrySummary, error)
	GetEntry(ctx context.Context, collectionName, slug string) (*store.Entry, error)
	SaveEntry(ctx context.Context, collectionName, slug string, locales map[string]map[string]any, create bool) (*store.SaveResult, error)
	SaveMedia(ctx context.Context, filename string, data []byte) (string, error)
}

var _ contentStore = (*store.LocalGitStore)(nil)

// Config configures the HTTP server handler.
type Config struct {
	SiteID  string
	Schema  *schema.Schema
	Store   contentStore
	DistDir string
	Logger  *slog.Logger
}

type handler struct {
	siteID  string
	schema  *schema.Schema
	store   contentStore
	preview bool
	logger  *slog.Logger
}

// New builds the HTTP handler serving the CMS API, embedded admin UI, and optional /preview/.
func New(cfg Config) (http.Handler, error) {
	if cfg.Schema == nil {
		return nil, fmt.Errorf("server: schema must not be nil")
	}
	if cfg.Store == nil {
		return nil, fmt.Errorf("server: store must not be nil")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	siteID := cfg.SiteID
	if siteID == "" {
		siteID = "default"
	}

	uiFS, err := ui.FS()
	if err != nil {
		return nil, fmt.Errorf("server: load embedded ui: %w", err)
	}

	h := &handler{
		siteID:  siteID,
		schema:  cfg.Schema,
		store:   cfg.Store,
		preview: cfg.DistDir != "",
		logger:  logger,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", h.handleHealth)
	mux.HandleFunc("GET /api/schema", h.handleSchema)
	mux.HandleFunc("GET /api/collections/{collection}/entries", h.handleListEntries)
	mux.HandleFunc("POST /api/collections/{collection}/entries", h.handleCreateEntry)
	mux.HandleFunc("GET /api/collections/{collection}/entries/{slug}", h.handleGetEntry)
	mux.HandleFunc("PUT /api/collections/{collection}/entries/{slug}", h.handleUpdateEntry)
	mux.HandleFunc("POST /api/media", h.handleUploadMedia)

	if cfg.DistDir != "" {
		previewFS := http.FileServerFS(os.DirFS(cfg.DistDir))
		mux.Handle("/preview/", http.StripPrefix("/preview/", previewFS))
		mux.HandleFunc("GET /preview", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/preview/", http.StatusMovedPermanently)
		})
	}

	mux.Handle("/", http.FileServerFS(uiFS))
	return mux, nil
}

func (h *handler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	h.writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"siteId":  h.siteID,
		"preview": h.preview,
	})
}

func (h *handler) handleSchema(w http.ResponseWriter, _ *http.Request) {
	h.writeJSON(w, http.StatusOK, h.schema)
}

func (h *handler) handleListEntries(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	entries, err := h.store.ListEntries(r.Context(), col)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, entries)
}

func (h *handler) handleGetEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	entry, err := h.store.GetEntry(r.Context(), col, slug)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, entry)
}

type savePayload struct {
	Slug    string                    `json:"slug"`
	Locales map[string]map[string]any `json:"locales"`
}

func (h *handler) handleCreateEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	var payload savePayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMediaBytes)).Decode(&payload); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}
	res, err := h.store.SaveEntry(r.Context(), col, strings.TrimSpace(payload.Slug), payload.Locales, true)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, res)
}

func (h *handler) handleUpdateEntry(w http.ResponseWriter, r *http.Request) {
	col := r.PathValue("collection")
	slug := r.PathValue("slug")
	var payload savePayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMediaBytes)).Decode(&payload); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}
	res, err := h.store.SaveEntry(r.Context(), col, slug, payload.Locales, false)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, res)
}

func (h *handler) handleUploadMedia(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMediaBytes)
	if err := r.ParseMultipartForm(maxMediaBytes); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart upload"})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file field"})
		return
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			h.logger.Warn("close uploaded file failed", "err", closeErr)
		}
	}()

	data, err := io.ReadAll(file)
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read upload failed"})
		return
	}
	publicURL, err := h.store.SaveMedia(r.Context(), header.Filename, data)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, map[string]string{"url": publicURL})
}

func (h *handler) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrNotAllowed):
		h.writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrInvalidSlug):
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		h.logger.Error("request failed", "err", err)
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

func (h *handler) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		h.logger.Warn("write json response failed", "err", err)
	}
}
