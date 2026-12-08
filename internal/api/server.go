// Package api adapts the application service to HTTP. It contains no business
// rules: it decodes, authorizes the actor header, maps errors and encodes JSON.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/i18n"
)

// Config wires the HTTP server.
type Config struct {
	Service       *app.Service
	StaticDir     string
	AllowedOrigin string
	Logger        *slog.Logger
}

// Server holds the router and dependencies.
type Server struct {
	svc    *app.Service
	mux    *http.ServeMux
	static string
	origin string
	logger *slog.Logger
}

// New builds the HTTP server and registers all routes.
func New(cfg Config) *Server {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	origin := cfg.AllowedOrigin
	if origin == "" {
		origin = "*"
	}
	s := &Server{svc: cfg.Service, mux: http.NewServeMux(), static: cfg.StaticDir,
		origin: origin, logger: logger}
	s.routes()
	return s
}

// Handler returns the middleware-wrapped handler.
func (s *Server) Handler() http.Handler {
	return s.withCORS(s.withRecovery(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/overview", s.handleOverview)
	s.mux.HandleFunc("GET /v1/projects", s.handleProjects)
	s.mux.HandleFunc("GET /v1/templates", s.handleTemplates)
	s.mux.HandleFunc("GET /v1/gpus", s.handleGPUs)
	s.mux.HandleFunc("GET /v1/queue", s.handleQueue)
	s.mux.HandleFunc("GET /v1/jobs", s.handleJobs)
	s.mux.HandleFunc("POST /v1/jobs", s.handleSubmit)
	s.mux.HandleFunc("GET /v1/jobs/{id}", s.handleJob)
	s.mux.HandleFunc("POST /v1/jobs/{id}/actions/{action}", s.handleAction)
	s.mux.HandleFunc("POST /v1/quotes", s.handleQuote)
	s.mux.HandleFunc("GET /v1/wallet", s.handleWallet)
	s.mux.HandleFunc("GET /v1/ledger", s.handleLedger)
	s.mux.HandleFunc("GET /v1/events", s.handleEvents)
	s.mux.HandleFunc("GET /v1/events/stream", s.handleEventStream)
	s.mux.HandleFunc("GET /v1/admin/inventory", s.handleAdmin)

	if s.static != "" {
		if info, err := os.Stat(s.static); err == nil && info.IsDir() {
			s.mux.Handle("/", spaHandler(s.static))
		}
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Health())
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	overview, err := s.svc.Overview(r.URL.Query().Get("project_id"), localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleProjects(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"projects": s.svc.Projects()})
}

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"templates": s.svc.Templates(localeOf(r))})
}

func (s *Server) handleGPUs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"gpus": s.svc.GPUs(localeOf(r))})
}

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"queue": s.svc.Queue(localeOf(r))})
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	jobs := s.svc.Jobs(r.URL.Query().Get("project_id"), localeOf(r))
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	view, err := s.svc.Job(r.PathValue("id"), localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleQuote(w http.ResponseWriter, r *http.Request) {
	var req app.QuoteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	quote, err := s.svc.Quote(req, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, quote)
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	var req app.SubmitRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if req.SubmittedBy == "" {
		req.SubmittedBy = actorFrom(r)
	}
	view, err := s.svc.Submit(req, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	var payload app.ActionPayload
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &payload); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid_json", s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
			return
		}
	}
	view, err := s.svc.Act(r.Context(), r.PathValue("id"), r.PathValue("action"), actorFrom(r), payload, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleWallet(w http.ResponseWriter, r *http.Request) {
	projectID := s.projectID(r)
	wallet, ok := s.svc.Wallet(projectID)
	if !ok {
		s.writeError(w, r, app.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, wallet)
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	projectID := s.projectID(r)
	limit := queryInt(r, "limit", 100)
	view, err := s.svc.Ledger(projectID, limit, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 50)
	writeJSON(w, http.StatusOK, map[string]any{"events": s.svc.Events(limit, localeOf(r))})
}

func (s *Server) handleAdmin(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Admin())
}

func (s *Server) projectID(r *http.Request) string {
	if id := r.URL.Query().Get("project_id"); id != "" {
		return id
	}
	projects := s.svc.Projects()
	if len(projects) > 0 {
		return projects[0].ID
	}
	return ""
}

// handleEventStream streams control-plane events as Server-Sent Events. The
// service publishes into an in-process broker; this handler is the consumer, so
// scheduling and billing never wait on a browser connection.
func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "stream_unsupported", "streaming unsupported", "")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	locale := localeOf(r)
	channel, cancel := s.svc.SubscribeEvents()
	defer cancel()

	seen := make(map[string]bool)
	write := func(event app.EventView) {
		if seen[event.ID] {
			return
		}
		seen[event.ID] = true
		payload, err := json.Marshal(event)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "event: %s\nid: %s\ndata: %s\n\n", event.Type, event.ID, payload)
	}

	// Replay the latest snapshot, then follow the live stream.
	for _, event := range s.svc.Events(20, locale) {
		write(event)
	}
	fmt.Fprint(w, ": keepalive\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event, open := <-channel:
			if !open {
				return
			}
			write(s.svc.LocalizedEvent(event, locale))
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
			if len(seen) > 500 {
				seen = make(map[string]bool)
			}
		}
	}
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", s.origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type,X-CoShare-User")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic", "path", r.URL.Path, "error", recovered)
				writeError(w, http.StatusInternalServerError, "internal", "服务器内部错误", "")
			}
		}()
		started := time.Now()
		next.ServeHTTP(w, r)
		s.logger.Debug("request", "method", r.Method, "path", r.URL.Path,
			"duration", time.Since(started).String())
	})
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	locale := localeOf(r)
	var validation *app.ValidationError
	switch {
	case errors.As(err, &validation):
		key := "error." + validation.Code
		message := s.svc.Translate(locale, key+".message", validation.Params)
		action := ""
		if s.svc.HasTranslation(key + ".action") {
			action = s.svc.Translate(locale, key+".action", validation.Params)
		}
		writeErrorWithField(w, http.StatusBadRequest, validation.Code, message, action, validation.Field)
	case errors.Is(err, app.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", s.svc.Translate(locale, "error.not_found.message", nil), "")
	default:
		writeError(w, http.StatusInternalServerError, "internal",
			s.svc.Translate(locale, "error.internal.message", nil), "")
	}
}

// ErrorBody is the stable error envelope used by the console.
type ErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Action  string `json:"action,omitempty"`
		Field   string `json:"field,omitempty"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, message, action string) {
	writeErrorWithField(w, status, code, message, action, "")
}

func writeErrorWithField(w http.ResponseWriter, status int, code, message, action, field string) {
	var body ErrorBody
	body.Error.Code = code
	body.Error.Message = message
	body.Error.Action = action
	body.Error.Field = field
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// The response is already committed; nothing else can be done.
		return
	}
}

func decodeJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return nil
}

func localeOf(r *http.Request) i18n.Locale {
	if raw := r.URL.Query().Get("lang"); raw != "" {
		return i18n.Parse(raw)
	}
	return i18n.Parse(r.Header.Get("Accept-Language"))
}

func actorFrom(r *http.Request) string {
	if actor := strings.TrimSpace(r.Header.Get("X-CoShare-User")); actor != "" {
		return actor
	}
	return "user_demo"
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	if value > 1000 {
		return 1000
	}
	return value
}

// spaHandler serves static files and falls back to index.html for client
// routes, so a deep link to /jobs/123 works in production.
func spaHandler(root string) http.Handler {
	fileServer := http.FileServer(http.Dir(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleaned := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if cleaned == "." {
			cleaned = "index.html"
		}
		if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, `..\`) {
			http.NotFound(w, r)
			return
		}
		if info, err := os.Stat(filepath.Join(root, cleaned)); err == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(root, "index.html"))
	})
}
