// Package api adapts the application service to HTTP. It authenticates bearer
// tokens, enforces project access, maps errors and encodes JSON. Business rules
// stay in the application layer.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/auth"
	"github.com/cosharelab/cosharelab/internal/colabauth"
	"github.com/cosharelab/cosharelab/internal/colabcli"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/gdrive"
	"github.com/cosharelab/cosharelab/internal/i18n"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/notebook"
	"github.com/cosharelab/cosharelab/internal/proxy"
	"github.com/cosharelab/cosharelab/internal/shared"
)

// Config wires the HTTP server.
type Config struct {
	Service       *app.Service
	Auth          *auth.Service
	Colab         *colabauth.Service
	CLI           *colabcli.Service
	SmokeScript   string
	Proxy         *proxy.Manager
	Notebooks     *notebook.Manager
	Shared        *shared.Manager
	GDrive        *gdrive.Manager
	StaticDir     string
	AllowedOrigin string
	Logger        *slog.Logger
}

// Server holds the router and dependencies.
type Server struct {
	svc    *app.Service
	auth   *auth.Service
	colab  *colabauth.Service
	cli    *colabcli.Service
	smoke  string
	proxy  *proxy.Manager
	books  *notebook.Manager
	shared *shared.Manager
	gdrive *gdrive.Manager
	mux    *http.ServeMux
	static string
	origin string
	logger *slog.Logger
}

type userContextKey struct{}

// New builds the HTTP server and registers all routes.
func New(cfg Config) *Server {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	// Same-origin only unless the operator explicitly enables another origin.
	// Bearer tokens are not cookies, but a wildcard CORS policy still makes the
	// API easy to probe from any website a signed-in user visits.
	origin := strings.TrimSpace(cfg.AllowedOrigin)
	s := &Server{svc: cfg.Service, auth: cfg.Auth, colab: cfg.Colab, cli: cfg.CLI,
		smoke: cfg.SmokeScript, proxy: cfg.Proxy, books: cfg.Notebooks, shared: cfg.Shared,
		gdrive: cfg.GDrive, mux: http.NewServeMux(), static: cfg.StaticDir, origin: origin,
		logger: logger}
	if s.smoke == "" {
		s.smoke = "scripts/mnist_t4_smoke.py"
	}
	s.routes()
	return s
}

// Handler returns the middleware-wrapped handler.
func (s *Server) Handler() http.Handler {
	return s.withSecurityHeaders(s.withCORS(s.withRecovery(s.withAuth(s.mux))))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/auth/config", s.handleAuthConfig)
	s.mux.HandleFunc("POST /v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /v1/auth/register", s.handleRegister)
	s.mux.HandleFunc("POST /v1/auth/logout", s.handleLogout)
	s.mux.HandleFunc("GET /v1/auth/me", s.handleMe)
	s.mux.HandleFunc("POST /v1/auth/change-credential", s.handleChangePassword)

	s.mux.HandleFunc("GET /v1/overview", s.handleOverview)
	s.mux.HandleFunc("GET /v1/projects", s.handleProjects)
	s.mux.HandleFunc("POST /v1/projects", s.handleCreateProject)
	s.mux.HandleFunc("PATCH /v1/projects/{id}", s.handleUpdateProject)
	s.mux.HandleFunc("DELETE /v1/projects/{id}", s.handleDeleteProject)
	s.mux.HandleFunc("POST /v1/projects/{id}/members", s.handleAddProjectMember)
	s.mux.HandleFunc("DELETE /v1/projects/{id}/members/{username}", s.handleRemoveProjectMember)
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
	s.mux.HandleFunc("GET /v1/notebooks", s.handleNotebooks)
	s.mux.HandleFunc("POST /v1/notebooks", s.handleCreateNotebook)
	s.mux.HandleFunc("GET /v1/notebooks/{id}", s.handleNotebook)
	s.mux.HandleFunc("PUT /v1/notebooks/{id}", s.handleUpdateNotebook)
	s.mux.HandleFunc("DELETE /v1/notebooks/{id}", s.handleDeleteNotebook)
	s.mux.HandleFunc("POST /v1/notebooks/{id}/start", s.handleStartNotebook)
	s.mux.HandleFunc("POST /v1/notebooks/{id}/stop", s.handleStopNotebook)
	s.mux.HandleFunc("POST /v1/notebooks/{id}/run-all", s.handleRunAllNotebook)
	s.mux.HandleFunc("POST /v1/notebooks/{id}/cells/{index}/run", s.handleRunNotebookCell)
	s.mux.HandleFunc("POST /v1/notebooks/{id}/import", s.handleImportNotebook)
	s.mux.HandleFunc("GET /v1/shared/folders", s.handleSharedFolders)
	s.mux.HandleFunc("GET /v1/shared/folders/{id}/files", s.handleSharedFiles)
	s.mux.HandleFunc("GET /v1/events/stream", s.handleEventStream)

	s.mux.HandleFunc("GET /v1/admin/inventory", s.handleAdminInventory)
	s.mux.HandleFunc("GET /v1/admin/users", s.handleAdminUsers)
	s.mux.HandleFunc("POST /v1/admin/users", s.handleAdminCreateUser)
	s.mux.HandleFunc("PATCH /v1/admin/users/{username}", s.handleAdminUpdateUser)
	s.mux.HandleFunc("POST /v1/admin/users/{username}/reset-password", s.handleAdminResetPassword)
	s.mux.HandleFunc("DELETE /v1/admin/users/{username}", s.handleAdminDeleteUser)
	s.mux.HandleFunc("GET /v1/admin/invites", s.handleAdminInvites)
	s.mux.HandleFunc("POST /v1/admin/invites", s.handleAdminCreateInvite)
	s.mux.HandleFunc("POST /v1/admin/invites/{id}/revoke", s.handleAdminRevokeInvite)
	s.mux.HandleFunc("GET /v1/admin/credits", s.handleAdminCredits)
	s.mux.HandleFunc("POST /v1/admin/users/{username}/credits", s.handleAdminAdjustCredits)
	s.mux.HandleFunc("GET /v1/admin/colab", s.handleAdminColab)
	s.mux.HandleFunc("POST /v1/admin/colab/connect", s.handleAdminColabConnect)
	s.mux.HandleFunc("GET /v1/admin/colab/callback", s.handleAdminColabCallback)
	s.mux.HandleFunc("POST /v1/admin/colab/dev-connect", s.handleAdminColabDevConnect)
	s.mux.HandleFunc("POST /v1/admin/colab/manual/start", s.handleAdminColabManualStart)
	s.mux.HandleFunc("POST /v1/admin/colab/manual/complete", s.handleAdminColabManualComplete)
	s.mux.HandleFunc("GET /v1/admin/colab/cli", s.handleAdminColabCLI)
	s.mux.HandleFunc("POST /v1/admin/colab/cli/connect", s.handleAdminColabCLIConnect)
	s.mux.HandleFunc("POST /v1/admin/colab/smoke", s.handleAdminColabSmoke)
	s.mux.HandleFunc("POST /v1/admin/colab/accounts/{id}/probe", s.handleAdminColabProbe)
	s.mux.HandleFunc("DELETE /v1/admin/colab/accounts/{id}", s.handleAdminColabDisconnect)
	s.mux.HandleFunc("PUT /v1/admin/colab/accounts/{id}/proxy", s.handleAdminColabAssignProxy)
	s.mux.HandleFunc("GET /v1/admin/gdrive", s.handleAdminGDrive)
	s.mux.HandleFunc("PUT /v1/admin/gdrive/config", s.handleAdminGDriveConfig)
	s.mux.HandleFunc("POST /v1/admin/gdrive/test", s.handleAdminGDriveTest)
	s.mux.HandleFunc("POST /v1/admin/gdrive/mount", s.handleAdminGDriveMount)
	s.mux.HandleFunc("POST /v1/admin/gdrive/unmount", s.handleAdminGDriveUnmount)
	s.mux.HandleFunc("GET /v1/admin/shared/root", s.handleAdminSharedRoot)
	s.mux.HandleFunc("PUT /v1/admin/shared/root", s.handleAdminSetSharedRoot)
	s.mux.HandleFunc("GET /v1/admin/shared/root/directories", s.handleAdminRootDirectories)
	s.mux.HandleFunc("POST /v1/admin/shared/allocations", s.handleAdminAllocateShared)
	s.mux.HandleFunc("GET /v1/admin/shared/folders", s.handleAdminSharedFolders)
	s.mux.HandleFunc("POST /v1/admin/shared/folders", s.handleAdminCreateSharedFolder)
	s.mux.HandleFunc("DELETE /v1/admin/shared/folders/{id}", s.handleAdminDeleteSharedFolder)
	s.mux.HandleFunc("PUT /v1/admin/shared/folders/{id}/acl", s.handleAdminSharedACL)
	s.mux.HandleFunc("GET /v1/admin/proxies", s.handleAdminProxies)
	s.mux.HandleFunc("POST /v1/admin/proxies", s.handleAdminAddProxy)
	s.mux.HandleFunc("POST /v1/admin/proxies/{id}/test", s.handleAdminTestProxy)
	s.mux.HandleFunc("DELETE /v1/admin/proxies/{id}", s.handleAdminDeleteProxy)

	if s.static != "" {
		if info, err := os.Stat(s.static); err == nil && info.IsDir() {
			s.mux.Handle("/", spaHandler(s.static))
		}
	}
}

// ---- authentication ------------------------------------------------------

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		public := r.URL.Path == "/v1/health" || r.URL.Path == "/v1/auth/login" ||
			r.URL.Path == "/v1/auth/register" || r.URL.Path == "/v1/auth/config" ||
			r.URL.Path == "/v1/admin/colab/callback"
		if !strings.HasPrefix(r.URL.Path, "/v1/") || public {
			next.ServeHTTP(w, r)
			return
		}
		// Tokens travel only in the Authorization header. Query-string tokens
		// end up in proxy logs, browser history and Referer headers.
		token := tokenFromRequest(r, false)
		if token == "" || s.auth == nil {
			unauthorized(w, r, s)
			return
		}
		user, ok := s.auth.Authenticate(token)
		if !ok {
			unauthorized(w, r, s)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userContextKey{}, user)))
	})
}

func unauthorized(w http.ResponseWriter, r *http.Request, s *Server) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, "unauthorized",
		s.svc.Translate(localeOf(r), "error.unauthorized.message", nil), "")
}

func currentUser(r *http.Request) (auth.User, bool) {
	user, ok := r.Context().Value(userContextKey{}).(auth.User)
	return user, ok
}

func tokenFromRequest(r *http.Request, allowQuery bool) string {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	if allowQuery {
		return r.URL.Query().Get("token")
	}
	return ""
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if s.auth == nil {
		writeError(w, http.StatusInternalServerError, "internal", "authentication is not configured", "")
		return
	}
	token, user, err := s.auth.Login(request.Username, request.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials",
			s.svc.Translate(localeOf(r), "error.invalid_credentials.message", nil),
			s.svc.Translate(localeOf(r), "error.invalid_credentials.action", nil))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": user})
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, _ *http.Request) {
	enabled := s.auth != nil && s.auth.RegistrationEnabled()
	writeJSON(w, http.StatusOK, map[string]any{
		"registrationEnabled": enabled,
		"inviteRequired":      true,
	})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeError(w, http.StatusInternalServerError, "internal", "authentication is not configured", "")
		return
	}
	var request struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Password    string `json:"password"`
		InviteCode  string `json:"inviteCode"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	token, user, err := s.auth.Register(auth.Spec{
		Username: request.Username, DisplayName: request.DisplayName,
	}, request.Password, request.InviteCode)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	displayName := strings.TrimSpace(user.DisplayName)
	if displayName == "" {
		displayName = user.Username
	}
	if err := s.svc.EnsureWorkspace("proj_"+user.Username, displayName+" Workspace",
		user.Username, displayName); err != nil {
		s.logger.Error("provision workspace", "user", user.Username, "error", err)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "user": user})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		s.auth.Logout(tokenFromRequest(r, false))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(r)
	if !ok || s.auth == nil {
		unauthorized(w, r, s)
		return
	}
	var request struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	token, err := s.auth.ChangePassword(user.Username, request.CurrentPassword, request.NewPassword)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(r)
	if !ok {
		unauthorized(w, r, s)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

// ---- project access ------------------------------------------------------

func (s *Server) canAccessProject(user auth.User, projectID string) bool {
	for _, project := range s.svc.Projects() {
		if project.ID != projectID {
			continue
		}
		if project.Visibility == domain.VisibilityPublic {
			return true
		}
		for _, member := range project.Members {
			if member.UserID == user.Username {
				return true
			}
		}
	}
	return false
}

func (s *Server) allowedProjects(user auth.User) map[string]bool {
	allowed := make(map[string]bool)
	for _, project := range s.svc.Projects() {
		if project.Visibility == domain.VisibilityPublic {
			allowed[project.ID] = true
			continue
		}
		for _, member := range project.Members {
			if member.UserID == user.Username {
				allowed[project.ID] = true
				break
			}
		}
	}
	return allowed
}

// resolveProjectID returns an explicit or first accessible project.
func (s *Server) resolveProjectID(r *http.Request, user auth.User) (string, bool) {
	if id := r.URL.Query().Get("project_id"); id != "" {
		return id, s.canAccessProject(user, id)
	}
	for _, project := range s.svc.Projects() {
		if s.canAccessProject(user, project.ID) {
			return project.ID, true
		}
	}
	// Never hand the application layer an empty project ID when the caller has
	// no accessible project: empty means "all projects" for some projections.
	return "", false
}

func (s *Server) projectByID(id string) (*domain.Project, bool) {
	for _, project := range s.svc.Projects() {
		if project.ID == id {
			return project, true
		}
	}
	return nil, false
}

func (s *Server) forbid(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusForbidden, "forbidden",
		s.svc.Translate(localeOf(r), "error.forbidden.message", nil), "")
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	user, ok := currentUser(r)
	if !ok {
		unauthorized(w, r, s)
		return auth.User{}, false
	}
	if user.Role != auth.RoleAdmin {
		s.forbid(w, r)
		return auth.User{}, false
	}
	return user, true
}

// ---- platform ------------------------------------------------------------

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Health())
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	projectID, ok := s.resolveProjectID(r, user)
	if !ok {
		s.forbid(w, r)
		return
	}
	overview, err := s.svc.Overview(projectID, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if user.Role != auth.RoleAdmin {
		// Platform-wide wallet and provider-account information is admin-only.
		overview.Wallets = nil
		overview.Inventory.Accounts = nil
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	allowed := s.allowedProjects(user)
	projects := make([]any, 0)
	for _, project := range s.svc.Projects() {
		if allowed[project.ID] {
			projects = append(projects, project)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	var request struct {
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Visibility  domain.Visibility `json:"visibility"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	project, err := s.svc.CreateUserProject(user.Username, request.Name, request.Description, request.Visibility)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, project)
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	var request struct {
		Name        *string            `json:"name"`
		Description *string            `json:"description"`
		Visibility  *domain.Visibility `json:"visibility"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	project, err := s.svc.UpdateUserProject(r.PathValue("id"), user.Username, app.ProjectPatch{
		Name: request.Name, Description: request.Description, Visibility: request.Visibility,
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	if err := s.svc.DeleteUserProject(r.PathValue("id"), user.Username); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddProjectMember(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	var request struct {
		Username string `json:"username"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if s.auth == nil {
		writeError(w, http.StatusInternalServerError, "internal", "authentication is not configured", "")
		return
	}
	target, ok := s.auth.UserByUsername(request.Username)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found",
			s.svc.Translate(localeOf(r), "error.not_found.message", nil), "")
		return
	}
	if target.Disabled {
		writeError(w, http.StatusBadRequest, "user_disabled",
			s.svc.Translate(localeOf(r), "error.user_disabled.message", nil), "")
		return
	}
	project, err := s.svc.AddProjectMember(r.PathValue("id"), user.Username,
		target.Username, target.DisplayName)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}

func (s *Server) handleRemoveProjectMember(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	project, err := s.svc.RemoveProjectMember(r.PathValue("id"), user.Username, r.PathValue("username"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"templates": s.svc.Templates(localeOf(r))})
}

func (s *Server) handleGPUs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"gpus": s.svc.GPUs(localeOf(r))})
}

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	allowed := s.allowedProjects(user)
	items := s.svc.Queue(localeOf(r))
	filtered := make([]any, 0, len(items))
	for _, item := range items {
		if allowed[item.ProjectID] {
			filtered = append(filtered, item)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"queue": filtered})
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	projectID := r.URL.Query().Get("project_id")
	if projectID != "" && !s.canAccessProject(user, projectID) {
		s.forbid(w, r)
		return
	}
	jobs := s.svc.Jobs(projectID, localeOf(r))
	if projectID == "" {
		allowed := s.allowedProjects(user)
		filtered := make([]any, 0, len(jobs))
		for _, job := range jobs {
			if allowed[job.ProjectID] {
				filtered = append(filtered, job)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"jobs": filtered})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	view, err := s.svc.Job(r.PathValue("id"), localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !s.canAccessProject(user, view.ProjectID) {
		s.forbid(w, r)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleQuote(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	var req app.QuoteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if !s.canAccessProject(user, req.ProjectID) {
		s.forbid(w, r)
		return
	}
	req.Actor = user.Username
	req.PlatformAdmin = user.Role == auth.RoleAdmin
	quote, err := s.svc.Quote(req, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, quote)
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	var req app.SubmitRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if !s.canAccessProject(user, req.ProjectID) {
		s.forbid(w, r)
		return
	}
	req.SubmittedBy = user.Username
	req.Actor = user.Username
	req.PlatformAdmin = user.Role == auth.RoleAdmin
	view, err := s.svc.Submit(req, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	view, err := s.svc.Job(r.PathValue("id"), localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !s.canAccessProject(user, view.ProjectID) {
		s.forbid(w, r)
		return
	}
	var payload app.ActionPayload
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &payload); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid_json",
				s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
			return
		}
	}
	updated, err := s.svc.Act(r.Context(), r.PathValue("id"), r.PathValue("action"),
		user.Username, payload, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleWallet(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	projectID, ok := s.resolveProjectID(r, user)
	if !ok {
		s.forbid(w, r)
		return
	}
	wallet, exists := s.svc.Wallet(projectID)
	if !exists {
		s.writeError(w, r, app.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, wallet)
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	projectID, ok := s.resolveProjectID(r, user)
	if !ok {
		s.forbid(w, r)
		return
	}
	limit := queryInt(r, "limit", 100)
	view, err := s.svc.Ledger(projectID, limit, localeOf(r))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	allowed := s.allowedProjects(user)
	limit := queryInt(r, "limit", 50)
	events := s.svc.Events(limit, localeOf(r))
	filtered := make([]any, 0, len(events))
	for _, event := range events {
		if event.ProjectID == "" {
			if user.Role == auth.RoleAdmin {
				filtered = append(filtered, event)
			}
			continue
		}
		if allowed[event.ProjectID] {
			filtered = append(filtered, event)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": filtered})
}

func (s *Server) handleAdminInventory(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.svc.Admin())
}

// ---- admin: user directory ----------------------------------------------

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{"users": []auth.User{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": s.auth.ListUsers()})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.auth == nil {
		return
	}
	var request struct {
		Username    string    `json:"username"`
		DisplayName string    `json:"displayName"`
		Role        auth.Role `json:"role"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if request.Role == "" {
		request.Role = auth.RoleMember
	}
	user, password, err := s.auth.CreateUser(auth.Spec{
		Username: request.Username, DisplayName: request.DisplayName, Role: request.Role,
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	displayName := strings.TrimSpace(user.DisplayName)
	if displayName == "" {
		displayName = user.Username
	}
	if err := s.svc.EnsureWorkspace("proj_"+user.Username, displayName+" Workspace",
		user.Username, displayName); err != nil {
		s.logger.Error("provision workspace", "user", user.Username, "error", err)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": user, "password": password})
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok || s.auth == nil {
		return
	}
	var request struct {
		Role     *auth.Role `json:"role"`
		Disabled *bool      `json:"disabled"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	target := r.PathValue("username")
	if target == admin.Username && request.Disabled != nil && *request.Disabled {
		writeError(w, http.StatusConflict, "cannot_disable_self",
			s.svc.Translate(localeOf(r), "error.cannot_disable_self.message", nil), "")
		return
	}
	user, err := s.auth.UpdateUser(target, request.Role, request.Disabled)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.auth == nil {
		return
	}
	password, err := s.auth.ResetPassword(r.PathValue("username"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"password": password})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok || s.auth == nil {
		return
	}
	target := r.PathValue("username")
	if target == admin.Username {
		writeError(w, http.StatusConflict, "cannot_delete_self",
			s.svc.Translate(localeOf(r), "error.cannot_delete_self.message", nil), "")
		return
	}
	if err := s.auth.DeleteUser(target); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- admin: invitations --------------------------------------------------

func (s *Server) handleAdminInvites(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.auth == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": s.auth.ListInvites()})
}

func (s *Server) handleAdminCreateInvite(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireAdmin(w, r)
	if !ok || s.auth == nil {
		return
	}
	var request struct {
		MaxUses        int    `json:"maxUses"`
		ExpiresInHours int    `json:"expiresInHours"`
		Note           string `json:"note"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if request.MaxUses <= 0 {
		request.MaxUses = 1
	}
	if request.MaxUses > 100 {
		request.MaxUses = 100
	}
	if request.ExpiresInHours <= 0 {
		request.ExpiresInHours = 168
	}
	if request.ExpiresInHours > 2160 {
		request.ExpiresInHours = 2160
	}
	expiresAt := time.Now().Add(time.Duration(request.ExpiresInHours) * time.Hour)
	invite, code, err := s.auth.CreateInvite(user.Username, request.MaxUses, &expiresAt, request.Note)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"invite": invite, "code": code})
}

func (s *Server) handleAdminRevokeInvite(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.auth == nil {
		return
	}
	if err := s.auth.RevokeInvite(r.PathValue("id")); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- admin: credits ------------------------------------------------------

func (s *Server) handleAdminCredits(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.auth == nil {
		return
	}
	type userCredits struct {
		Username    string        `json:"username"`
		DisplayName string        `json:"displayName"`
		Role        auth.Role     `json:"role"`
		ProjectID   string        `json:"projectId"`
		Wallet      ledger.Wallet `json:"wallet"`
	}
	totals := ledger.Wallet{ProjectID: "system"}
	wallets := s.svc.Wallets()
	for _, wallet := range wallets {
		totals.Granted += wallet.Granted
		totals.Available += wallet.Available
		totals.Reserved += wallet.Reserved
		totals.Spent += wallet.Spent
	}
	users := s.auth.ListUsers()
	rows := make([]userCredits, 0, len(users))
	for _, user := range users {
		projectID := "proj_" + user.Username
		name := strings.TrimSpace(user.DisplayName)
		if name == "" {
			name = user.Username
		}
		if err := s.svc.EnsureWorkspace(projectID, name+" Workspace", user.Username, name); err != nil {
			s.logger.Error("ensure wallet workspace", "user", user.Username, "error", err)
			continue
		}
		wallet, _ := s.svc.Wallet(projectID)
		rows = append(rows, userCredits{
			Username: user.Username, DisplayName: user.DisplayName, Role: user.Role,
			ProjectID: projectID, Wallet: wallet,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totals":    totals,
		"users":     rows,
		"projects":  len(wallets),
		"generated": time.Now(),
	})
}

func (s *Server) handleAdminAdjustCredits(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.auth == nil {
		return
	}
	var request struct {
		Delta float64 `json:"delta"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if request.Delta == 0 || request.Delta > 10000 || request.Delta < -10000 {
		writeError(w, http.StatusBadRequest, "credit_delta_invalid",
			s.svc.Translate(localeOf(r), "error.credit_delta_invalid.message", nil), "")
		return
	}
	target, ok := s.auth.UserByUsername(r.PathValue("username"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found",
			s.svc.Translate(localeOf(r), "error.not_found.message", nil), "")
		return
	}
	projectID := "proj_" + target.Username
	name := strings.TrimSpace(target.DisplayName)
	if name == "" {
		name = target.Username
	}
	if err := s.svc.EnsureWorkspace(projectID, name+" Workspace", target.Username, name); err != nil {
		s.writeError(w, r, err)
		return
	}
	noteKey := "ledger.adjust.add"
	if request.Delta < 0 {
		noteKey = "ledger.adjust.remove"
	}
	wallet, err := s.svc.AdjustCredits(projectID, request.Delta, noteKey)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": target, "projectId": projectID, "wallet": wallet,
	})
}

// ---- notebooks -----------------------------------------------------------

func (s *Server) notebookForUser(w http.ResponseWriter, r *http.Request, user auth.User) (*notebook.Notebook, bool) {
	if s.books == nil {
		writeError(w, http.StatusServiceUnavailable, "notebook_unavailable", "notebook service unavailable", "")
		return nil, false
	}
	book, err := s.books.Get(r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return nil, false
	}
	if !s.canAccessProject(user, book.ProjectID) {
		s.forbid(w, r)
		return nil, false
	}
	return book, true
}

func (s *Server) handleNotebooks(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	if s.books == nil {
		writeJSON(w, http.StatusOK, map[string]any{"notebooks": []any{}})
		return
	}
	projectID, ok := s.resolveProjectID(r, user)
	if !ok {
		s.forbid(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notebooks": s.books.List(projectID)})
}

func (s *Server) handleCreateNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	if s.books == nil {
		writeError(w, http.StatusServiceUnavailable, "notebook_unavailable", "notebook service unavailable", "")
		return
	}
	var request struct {
		ProjectID string          `json:"projectId"`
		Name      string          `json:"name"`
		Cells     []notebook.Cell `json:"cells"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if !s.canAccessProject(user, request.ProjectID) {
		s.forbid(w, r)
		return
	}
	book, err := s.books.Create(request.ProjectID, user.Username, request.Name, request.Cells)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, book)
}

func (s *Server) handleNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, book)
}

func (s *Server) handleUpdateNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	var request struct {
		Name              string          `json:"name"`
		Cells             []notebook.Cell `json:"cells"`
		GPU               string          `json:"gpu"`
		MaxRuntimeMinutes int             `json:"maxRuntimeMinutes"`
		MaxCredits        float64         `json:"maxCredits"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if request.GPU != "" {
		project, ok := s.projectByID(book.ProjectID)
		if !ok {
			s.forbid(w, r)
			return
		}
		gpu := domain.GPUModel(strings.ToUpper(strings.TrimSpace(request.GPU)))
		if !project.AllowsGPU(gpu) {
			locale := localeOf(r)
			writeErrorWithField(w, http.StatusBadRequest, "gpu_invalid",
				s.svc.Translate(locale, "error.gpu_invalid.message", nil),
				s.svc.Translate(locale, "error.gpu_invalid.action", nil), "gpu")
			return
		}
	}
	updated, err := s.books.Update(book.ID, request.Name, request.Cells, request.GPU,
		request.MaxRuntimeMinutes, request.MaxCredits)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	if err := s.books.Delete(r.Context(), book.ID); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStartNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	project, ok := s.projectByID(book.ProjectID)
	if !ok {
		s.forbid(w, r)
		return
	}
	if !project.AllowsGPU(domain.GPUModel(book.GPU)) {
		locale := localeOf(r)
		writeErrorWithField(w, http.StatusBadRequest, "gpu_invalid",
			s.svc.Translate(locale, "error.gpu_invalid.message", nil),
			s.svc.Translate(locale, "error.gpu_invalid.action", nil), "gpu")
		return
	}
	started, err := s.books.Start(r.Context(), book.ID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, started)
}

func (s *Server) handleStopNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	stopped, err := s.books.Stop(r.Context(), book.ID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, stopped)
}

func (s *Server) handleRunNotebookCell(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 {
		writeError(w, http.StatusBadRequest, "cell_index_invalid", "invalid cell index", "")
		return
	}
	updated, err := s.books.RunCell(r.Context(), book.ID, index)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRunAllNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	updated, err := s.books.RunAll(r.Context(), book.ID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleImportNotebook(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	book, ok := s.notebookForUser(w, r, user)
	if !ok {
		return
	}
	var request struct {
		FolderID string `json:"folderId"`
		FileName string `json:"fileName"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	updated, err := s.books.Import(r.Context(), book.ID, request.FolderID, user.Username, request.FileName)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// ---- shared folders ------------------------------------------------------

func (s *Server) handleSharedFolders(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	if s.shared == nil {
		writeJSON(w, http.StatusOK, map[string]any{"folders": []any{}})
		return
	}
	folders := s.shared.ListForUser(user.Username)
	views := make([]sharedFolderView, 0, len(folders))
	for _, folder := range folders {
		views = append(views, sharedFolderView{
			ID: folder.ID, Name: folder.Name, Provider: folder.Provider,
			OwnerID: folder.OwnerID, ACL: folder.ACL, CreatedAt: folder.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": views})
}

// sharedFolderView is the member-facing projection of a shared folder. The
// backend host path stays visible only through the admin endpoints.
type sharedFolderView struct {
	ID        string                       `json:"id"`
	Name      string                       `json:"name"`
	Provider  shared.Provider              `json:"provider"`
	OwnerID   string                       `json:"ownerId"`
	ACL       map[string]shared.Permission `json:"acl"`
	CreatedAt time.Time                    `json:"createdAt"`
}

func (s *Server) handleSharedFiles(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	if s.shared == nil {
		writeError(w, http.StatusServiceUnavailable, "shared_unavailable", "shared folders unavailable", "")
		return
	}
	files, err := s.shared.ListFiles(r.PathValue("id"), user.Username)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleAdminGDrive(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.gdrive == nil {
		writeJSON(w, http.StatusOK, map[string]any{"rcloneInstalled": false, "error": "not configured"})
		return
	}
	writeJSON(w, http.StatusOK, s.gdrive.Status(r.Context()))
}

func (s *Server) handleAdminGDriveConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.gdrive == nil {
		return
	}
	var request struct {
		Remote    string `json:"remote"`
		MountPath string `json:"mountPath"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	status, err := s.gdrive.Configure(request.Remote, request.MountPath)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminGDriveTest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.gdrive == nil {
		return
	}
	status, err := s.gdrive.TestRemote(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminGDriveMount(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.gdrive == nil {
		return
	}
	status, err := s.gdrive.Mount(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminGDriveUnmount(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.gdrive == nil {
		return
	}
	status, err := s.gdrive.Unmount(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminSharedRoot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.shared == nil {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false})
		return
	}
	root, configured := s.shared.Root()
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": configured, "root": root, "directories": s.shared.RootDirectories(),
	})
}

func (s *Server) handleAdminSetSharedRoot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.shared == nil {
		return
	}
	var request struct {
		Path     string          `json:"path"`
		Provider shared.Provider `json:"provider"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	root, err := s.shared.SetRoot(request.Path, request.Provider)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, root)
}

func (s *Server) handleAdminRootDirectories(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.shared == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"directories": s.shared.RootDirectories()})
}

func (s *Server) handleAdminAllocateShared(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.shared == nil {
		return
	}
	var request struct {
		Username  string `json:"username"`
		Directory string `json:"directory"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	if s.auth == nil {
		writeError(w, http.StatusInternalServerError, "internal", "authentication is not configured", "")
		return
	}
	user, ok := s.auth.UserByUsername(request.Username)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found",
			s.svc.Translate(localeOf(r), "error.not_found.message", nil), "")
		return
	}
	folder, err := s.shared.Allocate(user.Username, request.Directory)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, folder)
}

func (s *Server) handleAdminSharedFolders(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.shared == nil {
		writeJSON(w, http.StatusOK, map[string]any{"folders": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": s.shared.ListAll()})
}

func (s *Server) handleAdminCreateSharedFolder(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireAdmin(w, r)
	if !ok || s.shared == nil {
		return
	}
	var request struct {
		Name     string          `json:"name"`
		Path     string          `json:"path"`
		Provider shared.Provider `json:"provider"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	folder, err := s.shared.Add(user.Username, request.Name, request.Path, request.Provider)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, folder)
}

func (s *Server) handleAdminDeleteSharedFolder(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.shared == nil {
		return
	}
	if err := s.shared.Delete(r.PathValue("id")); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminSharedACL(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || s.shared == nil {
		return
	}
	var request struct {
		Username   string            `json:"username"`
		Permission shared.Permission `json:"permission"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	folder, err := s.shared.SetPermission(r.PathValue("id"), request.Username, request.Permission)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, folder)
}

// ---- admin: Colab authentication -----------------------------------------

func (s *Server) colabConfigured(w http.ResponseWriter, r *http.Request) bool {
	if s.colab == nil {
		writeError(w, http.StatusServiceUnavailable, "colab_unavailable",
			s.svc.Translate(localeOf(r), "error.colab_unavailable.message", nil), "")
		return false
	}
	return true
}

func (s *Server) handleAdminColab(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || !s.colabConfigured(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":  s.colab.Configured(),
		"devMode":     s.colab.DevMode(),
		"provider":    s.colab.Provider(),
		"redirectUrl": s.colab.RedirectURL(),
		"consoleUrl":  s.colab.ConsoleURL(),
		"scopes":      s.colab.Scopes(),
		"accounts":    s.colab.Accounts(),
	})
}

func (s *Server) handleAdminColabConnect(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireAdmin(w, r)
	if !ok || !s.colabConfigured(w, r) {
		return
	}
	authURL, err := s.colab.Start(user.Username)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authorizationUrl": authURL})
}

func (s *Server) handleAdminColabCallback(w http.ResponseWriter, r *http.Request) {
	if s.colab == nil {
		http.Redirect(w, r, "/?colab=error&reason=unavailable", http.StatusFound)
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && s.colab.ManualState(state) {
		s.renderManualCallback(w, r)
		return
	}
	if reason := r.URL.Query().Get("error"); reason != "" {
		s.redirectColab(w, r, "error", reason)
		return
	}
	account, err := s.colab.Complete(r.Context(), r.URL.Query().Get("code"), state)
	if err != nil {
		s.logger.Warn("colab oauth callback", "error", err)
		s.redirectColab(w, r, "error", "oauth_failed")
		return
	}
	s.logger.Info("colab account connected", "email", account.Email, "mode", account.Mode)
	s.redirectColab(w, r, "connected", "")
}

func (s *Server) redirectColab(w http.ResponseWriter, r *http.Request, status, reason string) {
	target := s.colab.ConsoleURL()
	if target == "" {
		target = "/admin"
	}
	parsed, err := url.Parse(target)
	if err != nil {
		http.Redirect(w, r, "/?colab="+status, http.StatusFound)
		return
	}
	query := parsed.Query()
	query.Set("colab", status)
	if reason != "" {
		query.Set("reason", reason)
	}
	parsed.RawQuery = query.Encode()
	http.Redirect(w, r, parsed.String(), http.StatusFound)
}

func (s *Server) handleAdminColabDevConnect(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || !s.colabConfigured(w, r) {
		return
	}
	var request struct {
		Email   string `json:"email"`
		Label   string `json:"label"`
		Region  string `json:"region"`
		ProxyID string `json:"proxyId"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	account, err := s.colab.DevConnect(r.Context(), request.Email, request.Label, request.Region)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if strings.TrimSpace(request.ProxyID) != "" {
		if s.proxy == nil || !s.proxy.Has(request.ProxyID) {
			writeError(w, http.StatusBadRequest, "proxy_not_found",
				s.svc.Translate(localeOf(r), "error.proxy_not_found.message", nil), "")
			return
		}
		account, err = s.colab.AssignProxy(account.ID, request.ProxyID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, account)
}

func (s *Server) handleAdminColabProbe(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || !s.colabConfigured(w, r) {
		return
	}
	account, err := s.colab.Probe(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

func (s *Server) handleAdminColabDisconnect(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || !s.colabConfigured(w, r) {
		return
	}
	if err := s.colab.Disconnect(r.PathValue("id")); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminColabAssignProxy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || !s.colabConfigured(w, r) {
		return
	}
	if s.proxy == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy_unavailable",
			s.svc.Translate(localeOf(r), "error.proxy_unavailable.message", nil), "")
		return
	}
	var request struct {
		ProxyID string `json:"proxyId"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	proxyID := strings.TrimSpace(request.ProxyID)
	if proxyID != "" && !s.proxy.Has(proxyID) {
		writeError(w, http.StatusNotFound, "proxy_not_found",
			s.svc.Translate(localeOf(r), "error.proxy_not_found.message", nil), "")
		return
	}
	account, err := s.colab.AssignProxy(r.PathValue("id"), proxyID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

// ---- admin: proxy pool ---------------------------------------------------

func (s *Server) handleAdminProxies(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.proxy == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"proxies": []proxy.Proxy{}, "summary": proxy.Summary{},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"proxies": s.proxy.List(), "summary": s.proxy.Summary(),
	})
}

func (s *Server) handleAdminAddProxy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.proxy == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy_unavailable",
			s.svc.Translate(localeOf(r), "error.proxy_unavailable.message", nil), "")
		return
	}
	var request struct {
		Label string `json:"label"`
		URL   string `json:"url"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	item, err := s.proxy.Add(request.Label, request.URL)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleAdminTestProxy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.proxy == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy_unavailable",
			s.svc.Translate(localeOf(r), "error.proxy_unavailable.message", nil), "")
		return
	}
	item, err := s.proxy.Test(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleAdminDeleteProxy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.proxy == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy_unavailable",
			s.svc.Translate(localeOf(r), "error.proxy_unavailable.message", nil), "")
		return
	}
	id := r.PathValue("id")
	if s.colab != nil {
		for _, account := range s.colab.Accounts() {
			if account.ProxyID == id {
				writeError(w, http.StatusConflict, "proxy_in_use",
					s.svc.Translate(localeOf(r), "error.proxy_in_use.message", nil), "")
				return
			}
		}
	}
	if err := s.proxy.Delete(id); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminColabSmoke(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.cli == nil {
		writeError(w, http.StatusServiceUnavailable, "colab_cli_missing",
			s.svc.Translate(localeOf(r), "error.colab_cli_missing.message", nil), "")
		return
	}
	status := s.cli.Status(r.Context())
	if !status.Installed {
		writeError(w, http.StatusConflict, "colab_cli_missing",
			s.svc.Translate(localeOf(r), "error.colab_cli_missing.message", nil), "")
		return
	}
	if !status.Authenticated {
		writeError(w, http.StatusConflict, "colab_cli_unauthenticated",
			s.svc.Translate(localeOf(r), "error.colab_cli_unauthenticated.message", nil), "")
		return
	}
	var request struct {
		GPU string `json:"gpu"`
	}
	if r.ContentLength != 0 {
		_ = decodeJSON(r, &request)
	}
	if request.GPU == "" {
		request.GPU = "T4"
	}
	s.logger.Info("real GPU smoke test starting", "gpu", request.GPU, "script", s.smoke)
	result := s.cli.RunSmoke(r.Context(), request.GPU, s.smoke)
	s.logger.Info("real GPU smoke test finished", "gpu", result.GPU,
		"success", result.Success, "seconds", result.DurationSeconds)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleAdminColabCLI(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.cli == nil {
		writeJSON(w, http.StatusOK, map[string]any{"installed": false, "authenticated": false, "error": "CLI bridge not configured"})
		return
	}
	writeJSON(w, http.StatusOK, s.cli.Status(r.Context()))
}

func (s *Server) handleAdminColabCLIConnect(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || !s.colabConfigured(w, r) {
		return
	}
	if s.cli == nil {
		writeError(w, http.StatusServiceUnavailable, "colab_cli_missing",
			s.svc.Translate(localeOf(r), "error.colab_cli_missing.message", nil), "")
		return
	}
	var request struct {
		Label   string `json:"label"`
		ProxyID string `json:"proxyId"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	status := s.cli.Status(r.Context())
	if !status.Installed {
		writeError(w, http.StatusConflict, "colab_cli_missing",
			s.svc.Translate(localeOf(r), "error.colab_cli_missing.message", nil), "")
		return
	}
	if !status.Authenticated {
		writeError(w, http.StatusConflict, "colab_cli_unauthenticated",
			s.svc.Translate(localeOf(r), "error.colab_cli_unauthenticated.message", nil), "")
		return
	}
	account, err := s.colab.ConnectCLI(status.Email, request.Label, "cli")
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if strings.TrimSpace(request.ProxyID) != "" && s.proxy != nil && s.proxy.Has(request.ProxyID) {
		account, _ = s.colab.AssignProxy(account.ID, request.ProxyID)
	}
	writeJSON(w, http.StatusCreated, account)
}

func (s *Server) handleAdminColabManualStart(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireAdmin(w, r)
	if !ok || !s.colabConfigured(w, r) {
		return
	}
	authURL, err := s.colab.StartManual(user.Username)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authorizationUrl": authURL,
		"callbackUrl":      s.colab.RedirectURL(),
		"command":          openCommand(authURL),
	})
}

func (s *Server) handleAdminColabManualComplete(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok || !s.colabConfigured(w, r) {
		return
	}
	var request struct {
		CallbackURL string `json:"callbackUrl"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json",
			s.svc.Translate(localeOf(r), "error.invalid_json.message", nil), "")
		return
	}
	parsed, err := url.Parse(strings.TrimSpace(request.CallbackURL))
	if err != nil || parsed.Query().Get("code") == "" || parsed.Query().Get("state") == "" {
		writeError(w, http.StatusBadRequest, "colab_callback_invalid",
			s.svc.Translate(localeOf(r), "error.colab_callback_invalid.message", nil), "")
		return
	}
	account, err := s.colab.Complete(r.Context(), parsed.Query().Get("code"), parsed.Query().Get("state"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

func (s *Server) renderManualCallback(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	callback := scheme + "://" + r.Host + r.URL.RequestURI()
	if r.URL.Query().Get("error") != "" {
		callback = ""
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page := strings.ReplaceAll(manualCallbackPage, "{{CALLBACK}}", html.EscapeString(callback))
	page = strings.ReplaceAll(page, "{{CONSOLE}}", html.EscapeString(s.colab.ConsoleURL()))
	_, _ = io.WriteString(w, page)
}

const manualCallbackPage = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>CoShareLAB · Colab 授权回调</title>
<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#f4f0e7;color:#17150f;font:14px/1.55 -apple-system,"PingFang SC",sans-serif}
.card{width:min(680px,92vw);background:#fffdf8;border:1px solid rgba(23,21,15,.15);border-radius:16px;padding:28px;box-shadow:0 30px 80px -40px rgba(23,21,15,.5)}
h1{font:500 30px/1.1 "Songti SC",Georgia,serif;margin:0 0 8px}
p{color:#4d473c;margin:0 0 12px}label{display:block;font-size:10px;letter-spacing:.12em;text-transform:uppercase;color:#7a7264;margin-top:18px}
textarea{width:100%;box-sizing:border-box;min-height:92px;margin-top:6px;padding:10px 12px;border:1px solid rgba(23,21,15,.25);border-radius:8px;background:#f4f0e7;font:11px/1.5 ui-monospace,monospace;color:#17150f}
.row{display:flex;gap:10px;margin-top:14px;flex-wrap:wrap}
button,a.btn{border:1px solid #17150f;background:#17150f;color:#f4f0e7;border-radius:8px;padding:9px 14px;font-size:12px;cursor:pointer;text-decoration:none}
button.ghost{background:transparent;color:#17150f}
.ok{color:#2e6b4f}
code{font-family:ui-monospace,monospace;font-size:11px}
</style></head><body><main class="card">
<h1>Colab 授权完成</h1>
<p>Google 已完成授权。复制下面的完整回调链接，粘贴回 CoShareLAB 管理台的「Colab 鉴权 → 手动鉴权」即可连接账号。</p>
<label>回调链接（callback URL）</label>
<textarea id="callback" readonly>{{CALLBACK}}</textarea>
<div class="row"><button id="copy">复制回调链接</button><a class="btn ghost" href="{{CONSOLE}}">返回管理台</a></div>
<p id="state" class="ok"></p>
<script>
const value=document.getElementById('callback').value;
document.getElementById('copy').addEventListener('click',async()=>{try{await navigator.clipboard.writeText(value);}catch(e){document.getElementById('callback').select();document.execCommand('copy');}document.getElementById('state').textContent='已复制，请粘贴回管理台。';});
</script>
</main></body></html>`

func openCommand(authURL string) string {
	switch runtime.GOOS {
	case "darwin":
		return `open "` + authURL + `"`
	case "windows":
		return `start "" "` + authURL + `"`
	default:
		return `xdg-open "` + authURL + `"`
	}
}

// ---- event stream --------------------------------------------------------

// handleEventStream streams control-plane events as Server-Sent Events. The
// service publishes into an in-process broker; this handler is the consumer, so
// scheduling and billing never wait on a browser connection.
func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "stream_unsupported", "streaming unsupported", "")
		return
	}
	token := tokenFromRequest(r, false)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	locale := localeOf(r)
	channel, cancel := s.svc.SubscribeEvents()
	defer cancel()

	seen := make(map[string]bool)
	authenticate := func() (auth.User, bool) {
		if s.auth == nil {
			return auth.User{}, false
		}
		return s.auth.Authenticate(token)
	}
	// Visibility is re-evaluated for every event. A long-lived stream must not
	// keep delivering project events after a member is removed, a role is
	// changed or the account/token is revoked.
	write := func(event app.EventView) bool {
		if seen[event.ID] {
			return true
		}
		user, ok := authenticate()
		if !ok {
			return false
		}
		if event.ProjectID != "" && !s.canAccessProject(user, event.ProjectID) {
			return true
		}
		if event.ProjectID == "" && user.Role != auth.RoleAdmin {
			return true
		}
		seen[event.ID] = true
		payload, err := json.Marshal(event)
		if err != nil {
			return true
		}
		fmt.Fprintf(w, "event: %s\nid: %s\ndata: %s\n\n", event.Type, event.ID, payload)
		return true
	}

	for _, event := range s.svc.Events(20, locale) {
		if !write(event) {
			return
		}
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
			if !write(s.svc.LocalizedEvent(event, locale)) {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, ok := authenticate(); !ok {
				return
			}
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
			if len(seen) > 500 {
				seen = make(map[string]bool)
			}
		}
	}
}

// ---- middleware and encoding --------------------------------------------

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", s.origin)
			if s.origin != "*" {
				w.Header().Add("Vary", "Origin")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PATCH,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic", "path", r.URL.Path, "error", recovered)
				writeError(w, http.StatusInternalServerError, "internal", s.svc.Translate(localeOf(r), "error.internal.message", nil), "")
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
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials",
			s.svc.Translate(locale, "error.invalid_credentials.message", nil), "")
	case errors.Is(err, auth.ErrConflict):
		writeError(w, http.StatusConflict, "username_taken",
			s.svc.Translate(locale, "error.username_taken.message", nil), "")
	case errors.Is(err, auth.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "not_found",
			s.svc.Translate(locale, "error.not_found.message", nil), "")
	case errors.Is(err, auth.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin",
			s.svc.Translate(locale, "error.last_admin.message", nil), "")
	case errors.Is(err, auth.ErrRegistrationClosed):
		writeError(w, http.StatusForbidden, "registration_closed",
			s.svc.Translate(locale, "error.registration_closed.message", nil), "")
	case errors.Is(err, auth.ErrInviteInvalid):
		writeError(w, http.StatusForbidden, "invite_invalid",
			s.svc.Translate(locale, "error.invite_invalid.message", nil), "")
	case errors.Is(err, auth.ErrInviteExpired):
		writeError(w, http.StatusForbidden, "invite_expired",
			s.svc.Translate(locale, "error.invite_expired.message", nil), "")
	case errors.Is(err, auth.ErrInviteExhausted):
		writeError(w, http.StatusForbidden, "invite_exhausted",
			s.svc.Translate(locale, "error.invite_exhausted.message", nil), "")
	case errors.Is(err, auth.ErrPasswordMismatch):
		writeError(w, http.StatusBadRequest, "credential_mismatch",
			s.svc.Translate(locale, "error.credential_mismatch.message", nil), "")
	case errors.Is(err, auth.ErrPasswordUnchanged):
		writeError(w, http.StatusBadRequest, "credential_unchanged",
			s.svc.Translate(locale, "error.credential_unchanged.message", nil), "")
	case errors.Is(err, auth.ErrWeakPassword):
		writeError(w, http.StatusBadRequest, "weak_password",
			s.svc.Translate(locale, "error.weak_password.message", nil), "")
	case errors.Is(err, auth.ErrInvalidUsername):
		writeError(w, http.StatusBadRequest, "invalid_username",
			s.svc.Translate(locale, "error.invalid_username.message", nil), "")
	case errors.Is(err, auth.ErrInviteNotFound):
		writeError(w, http.StatusNotFound, "not_found",
			s.svc.Translate(locale, "error.not_found.message", nil), "")
	case errors.Is(err, colabauth.ErrInvalidState):
		writeError(w, http.StatusBadRequest, "colab_callback_invalid",
			s.svc.Translate(locale, "error.colab_callback_invalid.message", nil), "")
	case errors.Is(err, colabauth.ErrNotConfigured):
		writeError(w, http.StatusBadRequest, "colab_not_configured",
			s.svc.Translate(locale, "error.colab_not_configured.message", nil), "")
	case errors.Is(err, colabauth.ErrDevDisabled):
		writeError(w, http.StatusForbidden, "colab_dev_disabled",
			s.svc.Translate(locale, "error.colab_dev_disabled.message", nil), "")
	case errors.Is(err, colabauth.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "colab_invalid_input",
			s.svc.Translate(locale, "error.colab_invalid_input.message", nil), "")
	case errors.Is(err, colabauth.ErrBusy):
		writeError(w, http.StatusConflict, "colab_busy",
			s.svc.Translate(locale, "error.colab_busy.message", nil), "")
	case errors.Is(err, colabauth.ErrNoProvider):
		writeError(w, http.StatusServiceUnavailable, "colab_unavailable",
			s.svc.Translate(locale, "error.colab_unavailable.message", nil), "")
	case errors.Is(err, colabauth.ErrOAuth), errors.Is(err, colabauth.ErrInvalidState):
		writeError(w, http.StatusBadGateway, "colab_oauth_failed",
			s.svc.Translate(locale, "error.colab_oauth_failed.message", nil), "")
	case errors.Is(err, proxy.ErrInvalidProxy):
		writeError(w, http.StatusBadRequest, "proxy_invalid",
			s.svc.Translate(locale, "error.proxy_invalid.message", nil), "")
	case errors.Is(err, proxy.ErrNotFound):
		writeError(w, http.StatusNotFound, "proxy_not_found",
			s.svc.Translate(locale, "error.proxy_not_found.message", nil), "")
	case errors.Is(err, app.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden",
			s.svc.Translate(locale, "error.project_forbidden.message", nil), "")
	case errors.Is(err, app.ErrProjectBusy):
		writeError(w, http.StatusConflict, "project_busy",
			s.svc.Translate(locale, "error.project_busy.message", nil), "")
	case errors.Is(err, app.ErrProjectNotPrivate):
		writeError(w, http.StatusBadRequest, "project_not_private",
			s.svc.Translate(locale, "error.project_not_private.message", nil), "")
	case errors.Is(err, notebook.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", s.svc.Translate(locale, "error.not_found.message", nil), "")
	case errors.Is(err, notebook.ErrRunning):
		writeError(w, http.StatusConflict, "notebook_running",
			s.svc.Translate(locale, "error.notebook_running.message", nil),
			s.svc.Translate(locale, "error.notebook_running.action", nil))
	case errors.Is(err, notebook.ErrNotRunning):
		writeError(w, http.StatusConflict, "notebook_not_running",
			s.svc.Translate(locale, "error.notebook_not_running.message", nil), "")
	case errors.Is(err, notebook.ErrBudget):
		writeError(w, http.StatusBadRequest, "credit_insufficient",
			s.svc.Translate(locale, "error.credit_insufficient.message", nil), "")
	case errors.Is(err, notebook.ErrKernel):
		writeError(w, http.StatusBadGateway, "notebook_kernel_failed",
			s.svc.Translate(locale, "error.notebook_kernel_failed.message", nil), "")
	case errors.Is(err, notebook.ErrImport):
		writeError(w, http.StatusForbidden, "notebook_import_failed",
			s.svc.Translate(locale, "error.notebook_import_failed.message", nil), "")
	case errors.Is(err, gdrive.ErrRcloneMissing):
		writeError(w, http.StatusConflict, "gdrive_rclone_missing",
			s.svc.Translate(locale, "error.gdrive_rclone_missing.message", nil), "")
	case errors.Is(err, gdrive.ErrRemoteMissing):
		writeError(w, http.StatusConflict, "gdrive_remote_missing",
			s.svc.Translate(locale, "error.gdrive_remote_missing.message", nil), "")
	case errors.Is(err, gdrive.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "gdrive_invalid",
			s.svc.Translate(locale, "error.gdrive_invalid.message", nil), "")
	case errors.Is(err, gdrive.ErrMountFailed):
		writeError(w, http.StatusBadGateway, "gdrive_mount_failed",
			s.svc.Translate(locale, "error.gdrive_mount_failed.message", nil), "")
	case errors.Is(err, shared.ErrForbidden):
		s.forbid(w, r)
	case errors.Is(err, shared.ErrFolderNotFound):
		writeError(w, http.StatusNotFound, "not_found", s.svc.Translate(locale, "error.not_found.message", nil), "")
	case errors.Is(err, shared.ErrUnsafePath), errors.Is(err, shared.ErrNotAFile), errors.Is(err, shared.ErrInvalidPath):
		writeError(w, http.StatusBadRequest, "shared_path_invalid",
			s.svc.Translate(locale, "error.shared_path_invalid.message", nil), "")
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
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; "+
				"base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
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
