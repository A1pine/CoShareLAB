package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/api"
	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/auth"
	"github.com/cosharelab/cosharelab/internal/colabauth"
	"github.com/cosharelab/cosharelab/internal/colabcli"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/gdrive"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/notebook"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/proxy"
	"github.com/cosharelab/cosharelab/internal/scheduler"
	"github.com/cosharelab/cosharelab/internal/shared"
	"github.com/cosharelab/cosharelab/internal/store"
)

type testEnv struct {
	server    *httptest.Server
	tokens    map[string]string
	passwords map[string]string
}

var env *testEnv
var defaultToken string

var testSpecs = []auth.Spec{
	{Username: "admin", DisplayName: "Administrator", Role: auth.RoleAdmin},
	{Username: "lin", DisplayName: "Lin", Role: auth.RoleMember},
	{Username: "mei", DisplayName: "Mei", Role: auth.RoleMember},
	{Username: "ren", DisplayName: "Ren", Role: auth.RoleMember},
}

func newServer(t *testing.T) *httptest.Server {
	return newServerWithOrigin(t, "")
}

func newServerWithOrigin(t *testing.T, origin string) *httptest.Server {
	t.Helper()
	clock := time.Now
	repo := store.NewMemory()
	wallet := ledger.New()
	catalog := domain.DefaultCatalog()
	adapter, err := provider.New("simulated", provider.Config{
		Accounts: []provider.AccountConfig{{
			ID: "acc_1", Credits: 100,
			Eligible: []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100},
		}},
		Stock: map[domain.GPUModel]int{domain.GPUL4: 2, domain.GPUT4: 2},
		Clock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := scheduler.New(scheduler.Config{Provider: adapter, Clock: clock})
	svc := app.New(app.Config{Repo: repo, Ledger: wallet, Catalog: catalog,
		Engine: engine, Provider: adapter, Clock: clock, Step: 30 * time.Second})
	for _, spec := range testSpecs {
		projectID := "proj_" + spec.Username
		name := spec.DisplayName + " Workspace"
		if err := svc.EnsureWorkspace(projectID, name, spec.Username, spec.DisplayName); err != nil {
			t.Fatal(err)
		}
	}
	accounts, credentials, err := auth.LoadOrCreate("", testSpecs)
	if err != nil {
		t.Fatal(err)
	}
	passwords := make(map[string]string)
	for _, credential := range credentials {
		passwords[credential.Username] = credential.Password
	}
	colab := colabauth.New(colabauth.Config{
		DevMode: true, ConsoleURL: "http://console.test/admin",
	}, adapter)
	sharedFolders := shared.New()
	books := notebook.New(notebook.Config{
		Ledger: wallet, Catalog: catalog, Kernel: &fakeBookKernel{},
		Shared: sharedFolders, Clock: clock,
	})
	proxyPool := proxy.New(proxy.Config{Checker: staticChecker{}})
	gdriveMount := gdrive.New(gdrive.Config{Rclone: "/missing/rclone", Remote: "gdrive", MountPath: filepath.Join(t.TempDir(), "mnt")})
	cli := colabcli.New(colabcli.Config{Binary: "/missing/colab", Gcloud: "/missing/gcloud", Timeout: time.Second})
	server := httptest.NewServer(api.New(api.Config{
		Service: svc, Auth: accounts, Colab: colab, CLI: cli, Proxy: proxyPool,
		Notebooks: books, Shared: sharedFolders, GDrive: gdriveMount, AllowedOrigin: origin,
	}).Handler())
	t.Cleanup(server.Close)

	tokens := make(map[string]string)
	for _, spec := range testSpecs {
		tokens[spec.Username] = loginToken(t, server.URL, spec.Username, passwords[spec.Username])
	}
	env = &testEnv{server: server, tokens: tokens, passwords: passwords}
	defaultToken = tokens["lin"]
	return server
}

func loginToken(t *testing.T, baseURL, username, password string) string {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, baseURL+"/v1/auth/login",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)))
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer response.Body.Close()
	var payload struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("login decode: %v", err)
	}
	if payload.Token == "" {
		t.Fatalf("login failed for %s (%d)", username, response.StatusCode)
	}
	return payload.Token
}

func doJSON(t *testing.T, method, url, token string, payload any, target any) (int, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	if target != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, target); err != nil {
			t.Fatalf("decode %s: %v (%s)", url, err, raw)
		}
	}
	return response.StatusCode, raw
}

func getJSON(t *testing.T, url string, target any) int {
	code, _ := doJSON(t, http.MethodGet, url, defaultToken, nil, target)
	return code
}

func getJSONAs(t *testing.T, url, token string, target any) int {
	code, _ := doJSON(t, http.MethodGet, url, token, nil, target)
	return code
}

func postJSON(t *testing.T, url string, payload any) (int, []byte) {
	return doJSON(t, http.MethodPost, url, defaultToken, payload, nil)
}

func postJSONAs(t *testing.T, url, token string, payload any) (int, []byte) {
	return doJSON(t, http.MethodPost, url, token, payload, nil)
}

func submitBody() map[string]any {
	return map[string]any{
		"projectId":   "proj_lin",
		"templateId":  "video_super_resolution",
		"displayName": "API job",
		"resource": map[string]any{
			"gpuPreference": []string{"L4"}, "minVramGb": 24, "allowFallback": true,
		},
		"execution": map[string]any{"maxRuntimeMinutes": 60, "smokeTestSeconds": 2,
			"checkpointIntervalMinutes": 5},
		"budget":     map[string]any{"maxCredits": 10, "warningThreshold": 0.8, "autoStopAtLimit": true},
		"scheduling": map[string]any{"qos": "standard"},
	}
}

func TestHealthAndCatalogEndpoints(t *testing.T) {
	server := newServer(t)
	var health app.Health
	if code := getJSON(t, server.URL+"/v1/health", &health); code != 200 {
		t.Fatalf("health code = %d", code)
	}
	if health.Status != "ok" || health.Provider != "simulated" {
		t.Fatalf("health = %+v", health)
	}

	var templates struct {
		Templates []domain.Template `json:"templates"`
	}
	if code := getJSON(t, server.URL+"/v1/templates", &templates); code != 200 {
		t.Fatalf("templates code = %d", code)
	}
	if len(templates.Templates) < 8 {
		t.Fatalf("templates = %d", len(templates.Templates))
	}

	var gpus struct {
		GPUs []app.GPUView `json:"gpus"`
	}
	if code := getJSON(t, server.URL+"/v1/gpus", &gpus); code != 200 {
		t.Fatalf("gpus code = %d", code)
	}
	if len(gpus.GPUs) != 5 || gpus.GPUs[1].Stock != 2 {
		t.Fatalf("gpus = %+v", gpus.GPUs)
	}
}

func TestCORSAndPreflight(t *testing.T) {
	server := newServer(t)
	request, _ := http.NewRequest(http.MethodOptions, server.URL+"/v1/jobs", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("preflight = %d", response.StatusCode)
	}
	if origin := response.Header.Get("Access-Control-Allow-Origin"); origin != "" {
		t.Fatalf("default CORS must be same-origin, got %q", origin)
	}
	if response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("security headers missing")
	}
}

func TestCORSAllowsConfiguredOrigin(t *testing.T) {
	origin := "https://console.example"
	server := newServerWithOrigin(t, origin)
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/health", nil)
	request.Header.Set("Origin", origin)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if got := response.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("allow origin = %q, want %q", got, origin)
	}
	if !strings.Contains(response.Header.Get("Vary"), "Origin") {
		t.Fatalf("Vary header = %q", response.Header.Get("Vary"))
	}
}

func TestQuoteAndSubmitFlow(t *testing.T) {
	server := newServer(t)
	quote := map[string]any{
		"projectId": "proj_lin", "templateId": "video_super_resolution",
		"resource":   map[string]any{"gpuPreference": []string{"L4", "A100"}, "minVramGb": 24, "allowFallback": true},
		"execution":  map[string]any{"maxRuntimeMinutes": 60},
		"budget":     map[string]any{"maxCredits": 10},
		"scheduling": map[string]any{"qos": "standard"},
	}
	code, raw := postJSON(t, server.URL+"/v1/quotes", quote)
	if code != 200 {
		t.Fatalf("quote = %d %s", code, raw)
	}
	var quoteResponse app.Quote
	if err := json.Unmarshal(raw, &quoteResponse); err != nil {
		t.Fatal(err)
	}
	if quoteResponse.Recommended == nil || quoteResponse.RequestedHold <= 0 {
		t.Fatalf("quote = %+v", quoteResponse)
	}

	code, raw = postJSON(t, server.URL+"/v1/jobs", submitBody())
	if code != http.StatusCreated {
		t.Fatalf("submit = %d %s", code, raw)
	}
	var job app.JobView
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}
	if job.State != domain.StateQueued || job.SubmittedBy != "lin" {
		t.Fatalf("job = %+v", job)
	}

	var list struct {
		Jobs []app.JobView `json:"jobs"`
	}
	if code := getJSON(t, server.URL+"/v1/jobs?project_id=proj_lin", &list); code != 200 || len(list.Jobs) != 1 {
		t.Fatalf("list = %d %+v", code, list)
	}

	var detail app.JobView
	if code := getJSON(t, server.URL+"/v1/jobs/"+job.ID, &detail); code != 200 {
		t.Fatalf("detail code = %d", code)
	}
	if detail.PendingReason == nil {
		t.Fatal("detail must explain pending state")
	}

	var queue struct {
		Queue []app.QueueItem `json:"queue"`
	}
	if code := getJSON(t, server.URL+"/v1/queue", &queue); code != 200 || len(queue.Queue) != 1 {
		t.Fatalf("queue = %d %+v", code, queue)
	}

	var overview app.Overview
	if code := getJSON(t, server.URL+"/v1/overview?project_id=proj_lin", &overview); code != 200 {
		t.Fatalf("overview code = %d", code)
	}
	if overview.Wallet.Reserved <= 0 || overview.Project.ID != "proj_lin" {
		t.Fatalf("overview = %+v", overview)
	}
}

func TestActionCancelAndErrors(t *testing.T) {
	server := newServer(t)
	_, raw := postJSON(t, server.URL+"/v1/jobs", submitBody())
	var job app.JobView
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}

	code, raw := postJSON(t, server.URL+"/v1/jobs/"+job.ID+"/actions/cancel", nil)
	if code != 200 {
		t.Fatalf("cancel = %d %s", code, raw)
	}
	var cancelled app.JobView
	_ = json.Unmarshal(raw, &cancelled)
	if cancelled.State != domain.StateCancelled {
		t.Fatalf("state = %s", cancelled.State)
	}

	if code, _ := postJSON(t, server.URL+"/v1/jobs/missing/actions/cancel", nil); code != 404 {
		t.Fatalf("missing job = %d", code)
	}
	if code, _ := postJSON(t, server.URL+"/v1/jobs/"+job.ID+"/actions/nope", nil); code != 400 {
		t.Fatalf("unknown action = %d", code)
	}

	var errorBody api.ErrorBody
	getJSON(t, server.URL+"/v1/jobs/missing", &errorBody)
	if errorBody.Error.Code != "not_found" {
		t.Fatalf("error body = %+v", errorBody)
	}
}

func TestValidationErrorShape(t *testing.T) {
	server := newServer(t)
	body := submitBody()
	body["budget"].(map[string]any)["maxCredits"] = 0
	code, raw := postJSON(t, server.URL+"/v1/jobs", body)
	if code != 400 {
		t.Fatalf("code = %d %s", code, raw)
	}
	var errorBody api.ErrorBody
	if err := json.Unmarshal(raw, &errorBody); err != nil {
		t.Fatal(err)
	}
	if errorBody.Error.Code != "budget_required" || errorBody.Error.Action == "" {
		t.Fatalf("error = %+v", errorBody)
	}
}

func TestWalletAndLedger(t *testing.T) {
	server := newServer(t)
	_, raw := postJSON(t, server.URL+"/v1/jobs", submitBody())
	var job app.JobView
	_ = json.Unmarshal(raw, &job)

	var wallet ledger.Wallet
	if code := getJSON(t, server.URL+"/v1/wallet?project_id=proj_lin", &wallet); code != 200 {
		t.Fatalf("wallet code = %d", code)
	}
	if wallet.Reserved != job.HoldCredits {
		t.Fatalf("wallet = %+v hold = %v", wallet, job.HoldCredits)
	}

	var ledgerView app.LedgerView
	if code := getJSON(t, server.URL+"/v1/ledger?project_id=proj_lin", &ledgerView); code != 200 {
		t.Fatalf("ledger code = %d", code)
	}
	if len(ledgerView.Entries) != 2 || !ledgerView.Reconciled {
		t.Fatalf("ledger = %+v", ledgerView)
	}
	if ledgerView.Entries[0].Kind != ledger.KindHold {
		t.Fatalf("newest entry = %s", ledgerView.Entries[0].Kind)
	}
}

func TestAdminInventoryEndpoint(t *testing.T) {
	server := newServer(t)
	var admin app.AdminView
	if code := getJSONAs(t, server.URL+"/v1/admin/inventory", env.tokens["admin"], &admin); code != 200 {
		t.Fatalf("admin code = %d", code)
	}
	if len(admin.Inventory.Accounts) != 1 || admin.Inventory.Stock[domain.GPUL4] != 2 {
		t.Fatalf("admin = %+v", admin)
	}
}

func TestInvalidJSON(t *testing.T) {
	server := newServer(t)
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/jobs",
		strings.NewReader("{not json"))
	request.Header.Set("Authorization", "Bearer "+defaultToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 400 {
		t.Fatalf("code = %d", response.StatusCode)
	}
}

func TestEventStreamDeliversKeepalive(t *testing.T) {
	server := newServer(t)
	context, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(context, http.MethodGet, server.URL+"/v1/events/stream", nil)
	request.Header.Set("Authorization", "Bearer "+defaultToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type = %s", response.Header.Get("Content-Type"))
	}
	buffer := make([]byte, 256)
	read, err := response.Body.Read(buffer)
	if err != nil && read == 0 {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(buffer[:read]), "keepalive") {
		t.Fatalf("stream chunk = %q", buffer[:read])
	}
}

func TestEnglishLocaleNegotiation(t *testing.T) {
	server := newServer(t)
	code, raw := postJSON(t, server.URL+"/v1/jobs?lang=en", submitBody())
	if code != http.StatusCreated {
		t.Fatalf("submit = %d %s", code, raw)
	}
	var job app.JobView
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}
	if job.StateMessage != "Queued" {
		t.Fatalf("state message = %q", job.StateMessage)
	}
	if job.PendingReason == nil || job.PendingReason.Message == "" {
		t.Fatalf("pending reason = %+v", job.PendingReason)
	}

	var templates struct {
		Templates []domain.Template `json:"templates"`
	}
	if code := getJSON(t, server.URL+"/v1/templates?lang=en", &templates); code != 200 {
		t.Fatalf("templates code = %d", code)
	}
	for _, template := range templates.Templates {
		if template.ID == "video_super_resolution" && template.Name != "Video super-resolution" {
			t.Fatalf("template name = %q", template.Name)
		}
	}

	body := submitBody()
	body["budget"].(map[string]any)["maxCredits"] = 0
	code, raw = postJSON(t, server.URL+"/v1/jobs?lang=en", body)
	if code != 400 {
		t.Fatalf("code = %d %s", code, raw)
	}
	var errorBody api.ErrorBody
	_ = json.Unmarshal(raw, &errorBody)
	if errorBody.Error.Code != "budget_required" || !strings.Contains(errorBody.Error.Message, "budget") {
		t.Fatalf("localized error = %+v", errorBody)
	}

	// Accept-Language is honored when no explicit lang query is present.
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/jobs/"+job.ID, nil)
	request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	request.Header.Set("Authorization", "Bearer "+defaultToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var detail app.JobView
	if err := json.NewDecoder(response.Body).Decode(&detail); err != nil {
		t.Fatal(err)
	}
	if detail.StateMessage != "Queued" {
		t.Fatalf("accept-language detail = %q", detail.StateMessage)
	}
}

func TestUnauthenticatedRequestsAreRejected(t *testing.T) {
	server := newServer(t)
	var health map[string]any
	if code := getJSONAs(t, server.URL+"/v1/health", "", &health); code != 200 {
		t.Fatalf("health must stay public, got %d", code)
	}
	var body api.ErrorBody
	if code := getJSONAs(t, server.URL+"/v1/jobs", "", &body); code != 401 {
		t.Fatalf("unauth jobs = %d", code)
	}
	if body.Error.Code != "unauthorized" {
		t.Fatalf("error = %+v", body)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/jobs", "", submitBody()); code != 401 {
		t.Fatalf("unauth submit = %d", code)
	}
}

func TestNonAdminCannotUseAdminEndpoints(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	if code := getJSONAs(t, server.URL+"/v1/admin/inventory", lin, nil); code != 403 {
		t.Fatalf("inventory = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/users", lin, nil); code != 403 {
		t.Fatalf("users = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/admin/users", lin, map[string]any{"username": "x"}); code != 403 {
		t.Fatalf("create user = %d", code)
	}
}

func TestProjectIsolation(t *testing.T) {
	server := newServer(t)
	_, raw := postJSON(t, server.URL+"/v1/jobs", submitBody())
	var job app.JobView
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}
	mei := env.tokens["mei"]

	var detail api.ErrorBody
	if code := getJSONAs(t, server.URL+"/v1/jobs/"+job.ID, mei, &detail); code != 403 {
		t.Fatalf("cross-project detail = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/jobs?project_id=proj_lin", mei, nil); code != 403 {
		t.Fatalf("cross-project list = %d", code)
	}
	var jobs struct {
		Jobs []app.JobView `json:"jobs"`
	}
	if code := getJSONAs(t, server.URL+"/v1/jobs", mei, &jobs); code != 200 || len(jobs.Jobs) != 0 {
		t.Fatalf("mei jobs = %d %+v", code, jobs)
	}
	if code := getJSONAs(t, server.URL+"/v1/jobs/"+job.ID, env.tokens["admin"], &detail); code != 403 {
		t.Fatalf("admin private detail = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/jobs?project_id=proj_lin", env.tokens["admin"], nil); code != 403 {
		t.Fatalf("admin private list = %d", code)
	}
	var adminProjects struct {
		Projects []domain.Project `json:"projects"`
	}
	if code := getJSONAs(t, server.URL+"/v1/projects", env.tokens["admin"], &adminProjects); code != 200 {
		t.Fatalf("admin projects = %d", code)
	}
	for _, project := range adminProjects.Projects {
		if project.ID == "proj_lin" {
			t.Fatal("private project leaked to admin project list")
		}
	}
}

func TestAdminUserLifecycle(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]

	var directory struct {
		Users []auth.User `json:"users"`
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/users", admin, &directory); code != 200 || len(directory.Users) != 4 {
		t.Fatalf("users = %d %+v", code, directory)
	}

	code, raw := postJSONAs(t, server.URL+"/v1/admin/users", admin, map[string]any{
		"username": "newbie", "displayName": "Newbie", "role": "member",
	})
	if code != 201 {
		t.Fatalf("create = %d %s", code, raw)
	}
	var created struct {
		User     auth.User `json:"user"`
		Password string    `json:"password"`
	}
	_ = json.Unmarshal(raw, &created)
	if created.Password == "" || created.User.Username != "newbie" {
		t.Fatalf("created = %+v", created)
	}
	token := loginToken(t, server.URL, "newbie", created.Password)
	var newbieProjects struct {
		Projects []domain.Project `json:"projects"`
	}
	if code := getJSONAs(t, server.URL+"/v1/projects", token, &newbieProjects); code != 200 || len(newbieProjects.Projects) != 1 {
		t.Fatalf("new user workspace = %d %+v", code, newbieProjects)
	}
	if newbieProjects.Projects[0].OwnerID != "newbie" {
		t.Fatalf("workspace owner = %s", newbieProjects.Projects[0].OwnerID)
	}

	// Disable: login and existing tokens must both fail.
	if code, _ := doJSON(t, http.MethodPatch, server.URL+"/v1/admin/users/newbie", admin,
		map[string]any{"disabled": true}, nil); code != 200 {
		t.Fatalf("disable = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/jobs", token, nil); code != 401 {
		t.Fatalf("disabled token = %d", code)
	}
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/auth/login",
		strings.NewReader(`{"username":"newbie","password":"`+created.Password+`"}`))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatalf("disabled login = %d", response.StatusCode)
	}

	if code, _ := doJSON(t, http.MethodPatch, server.URL+"/v1/admin/users/newbie", admin,
		map[string]any{"disabled": false}, nil); code != 200 {
		t.Fatalf("enable = %d", code)
	}
	token = loginToken(t, server.URL, "newbie", created.Password)

	// Reset password invalidates the old one.
	code, raw = doJSON(t, http.MethodPost, server.URL+"/v1/admin/users/newbie/reset-password", admin, nil, nil)
	if code != 200 {
		t.Fatalf("reset = %d %s", code, raw)
	}
	var reset struct {
		Password string `json:"password"`
	}
	_ = json.Unmarshal(raw, &reset)
	if reset.Password == "" || reset.Password == created.Password {
		t.Fatalf("reset password = %+v", reset)
	}
	_ = token
	loginToken(t, server.URL, "newbie", reset.Password)

	// Self-deletion is blocked.
	if code, _ := doJSON(t, http.MethodDelete, server.URL+"/v1/admin/users/admin", admin, nil, nil); code != 409 {
		t.Fatalf("self delete = %d", code)
	}
	if code, _ := doJSON(t, http.MethodDelete, server.URL+"/v1/admin/users/newbie", admin, nil, nil); code != 204 {
		t.Fatalf("delete = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/users", admin, &directory); code != 200 || len(directory.Users) != 4 {
		t.Fatalf("users after delete = %+v", directory)
	}
}

func TestLoginEndpointRejectsBadPassword(t *testing.T) {
	server := newServer(t)
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/auth/login",
		strings.NewReader(`{"username":"lin","password":"wrong"}`))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatalf("bad login = %d", response.StatusCode)
	}
}

func TestInviteRegistrationFlow(t *testing.T) {
	server := newServer(t)
	var config struct {
		RegistrationEnabled bool `json:"registrationEnabled"`
		InviteRequired      bool `json:"inviteRequired"`
	}
	if code := getJSONAs(t, server.URL+"/v1/auth/config", "", &config); code != 200 {
		t.Fatalf("config = %d", code)
	}
	if !config.RegistrationEnabled || !config.InviteRequired {
		t.Fatalf("config = %+v", config)
	}

	if code, _ := postJSONAs(t, server.URL+"/v1/admin/invites", env.tokens["lin"],
		map[string]any{"maxUses": 1}); code != 403 {
		t.Fatalf("member create invite = %d", code)
	}

	code, raw := postJSONAs(t, server.URL+"/v1/admin/invites", env.tokens["admin"],
		map[string]any{"maxUses": 1, "expiresInHours": 24, "note": "qa"})
	if code != 201 {
		t.Fatalf("create invite = %d %s", code, raw)
	}
	var created struct {
		Invite auth.Invite `json:"invite"`
		Code   string      `json:"code"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	if created.Code == "" || created.Invite.CodeHint == "" || created.Invite.Uses != 0 {
		t.Fatalf("invite = %+v code=%q", created.Invite, created.Code)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/auth/register", "",
		map[string]any{
			"username": "newbie2", "displayName": "Newbie Two",
			"password": "correct-horse", "inviteCode": created.Code,
		})
	if code != 201 {
		t.Fatalf("register = %d %s", code, raw)
	}
	var registered struct {
		Token string    `json:"token"`
		User  auth.User `json:"user"`
	}
	_ = json.Unmarshal(raw, &registered)
	if registered.Token == "" || registered.User.Username != "newbie2" {
		t.Fatalf("registered = %+v", registered)
	}
	var projects struct {
		Projects []domain.Project `json:"projects"`
	}
	if code := getJSONAs(t, server.URL+"/v1/projects", registered.Token, &projects); code != 200 || len(projects.Projects) != 1 {
		t.Fatalf("registered workspace = %d %+v", code, projects)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/auth/register", "",
		map[string]any{
			"username": "newbie3", "password": "correct-horse", "inviteCode": created.Code,
		})
	if code != 403 {
		t.Fatalf("exhausted = %d %s", code, raw)
	}
	var errorBody api.ErrorBody
	_ = json.Unmarshal(raw, &errorBody)
	if errorBody.Error.Code != "invite_exhausted" {
		t.Fatalf("error = %+v", errorBody)
	}

	var listed struct {
		Invites []auth.Invite `json:"invites"`
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/invites", env.tokens["admin"], &listed); code != 200 ||
		len(listed.Invites) != 1 || listed.Invites[0].Uses != 1 {
		t.Fatalf("listed = %d %+v", code, listed)
	}

	_, raw = postJSONAs(t, server.URL+"/v1/admin/invites", env.tokens["admin"],
		map[string]any{"maxUses": 5})
	var second struct {
		Invite auth.Invite `json:"invite"`
	}
	_ = json.Unmarshal(raw, &second)
	if code, _ := doJSON(t, http.MethodPost,
		server.URL+"/v1/admin/invites/"+second.Invite.ID+"/revoke", env.tokens["admin"], nil, nil); code != 204 {
		t.Fatalf("revoke = %d", code)
	}
}

func TestRegistrationRejectsWeakPassword(t *testing.T) {
	server := newServer(t)
	code, raw := postJSONAs(t, server.URL+"/v1/auth/register", "",
		map[string]any{"username": "weakuser", "password": "short", "inviteCode": "nope"})
	if code != 400 {
		t.Fatalf("weak = %d %s", code, raw)
	}
	var body api.ErrorBody
	_ = json.Unmarshal(raw, &body)
	if body.Error.Code != "weak_password" {
		t.Fatalf("error = %+v", body)
	}
}

func TestProjectVisibilityAndOwnerOnlyManagement(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	mei := env.tokens["mei"]

	code, raw := postJSONAs(t, server.URL+"/v1/projects", lin,
		map[string]any{"name": "Public reel", "description": "shared", "visibility": "public"})
	if code != 201 {
		t.Fatalf("create public = %d %s", code, raw)
	}
	var public domain.Project
	_ = json.Unmarshal(raw, &public)
	if public.OwnerID != "lin" || public.Visibility != domain.VisibilityPublic {
		t.Fatalf("public = %+v", public)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/projects", lin,
		map[string]any{"name": "Private notes", "visibility": "private"})
	if code != 201 {
		t.Fatalf("create private = %d %s", code, raw)
	}
	var private domain.Project
	_ = json.Unmarshal(raw, &private)

	var meiProjects struct {
		Projects []domain.Project `json:"projects"`
	}
	if code := getJSONAs(t, server.URL+"/v1/projects", mei, &meiProjects); code != 200 {
		t.Fatalf("mei projects = %d", code)
	}
	seen := map[string]bool{}
	for _, project := range meiProjects.Projects {
		seen[project.ID] = true
	}
	if !seen[public.ID] {
		t.Fatal("public project is not visible to another user")
	}
	if seen[private.ID] {
		t.Fatal("private project leaked to a non-member")
	}

	if code := getJSONAs(t, server.URL+"/v1/overview?project_id="+public.ID, mei, nil); code != 200 {
		t.Fatalf("public overview = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/overview?project_id="+public.ID, env.tokens["admin"], nil); code != 200 {
		t.Fatalf("admin public overview = %d", code)
	}
	var adminProjects struct {
		Projects []domain.Project `json:"projects"`
	}
	if code := getJSONAs(t, server.URL+"/v1/projects", env.tokens["admin"], &adminProjects); code != 200 {
		t.Fatalf("admin projects = %d", code)
	}
	foundPublic := false
	for _, project := range adminProjects.Projects {
		if project.ID == public.ID {
			foundPublic = true
		}
		if project.ID == private.ID {
			t.Fatal("private project leaked to admin list")
		}
	}
	if !foundPublic {
		t.Fatal("admin cannot see a public project")
	}
	if code := getJSONAs(t, server.URL+"/v1/overview?project_id="+private.ID, mei, nil); code != 403 {
		t.Fatalf("private overview = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/jobs?project_id="+public.ID, mei, nil); code != 200 {
		t.Fatalf("public jobs = %d", code)
	}

	name := "Renamed by Mei"
	if code, _ := doJSON(t, http.MethodPatch, server.URL+"/v1/projects/"+public.ID, mei,
		map[string]any{"name": name}, nil); code != 403 {
		t.Fatalf("non-owner patch = %d", code)
	}
	if code, _ := doJSON(t, http.MethodPatch, server.URL+"/v1/projects/"+public.ID, env.tokens["admin"],
		map[string]any{"name": name}, nil); code != 403 {
		t.Fatalf("admin patch of another owner's project = %d", code)
	}
	code, raw = doJSON(t, http.MethodPatch, server.URL+"/v1/projects/"+public.ID, lin,
		map[string]any{"name": "Renamed by Lin", "visibility": "private"}, nil)
	if code != 200 {
		t.Fatalf("owner patch = %d %s", code, raw)
	}
	var renamed domain.Project
	_ = json.Unmarshal(raw, &renamed)
	if renamed.Name != "Renamed by Lin" || renamed.Visibility != domain.VisibilityPrivate {
		t.Fatalf("renamed = %+v", renamed)
	}

	if code, _ := doJSON(t, http.MethodDelete, server.URL+"/v1/projects/"+private.ID, mei, nil, nil); code != 403 {
		t.Fatalf("non-owner delete = %d", code)
	}
	if code, _ := doJSON(t, http.MethodDelete, server.URL+"/v1/projects/"+private.ID, lin, nil, nil); code != 204 {
		t.Fatalf("owner delete = %d", code)
	}
}

func TestPrivateProjectCollaborators(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	mei := env.tokens["mei"]

	code, raw := postJSONAs(t, server.URL+"/v1/projects", lin,
		map[string]any{"name": "Private collab", "visibility": "private"})
	if code != 201 {
		t.Fatalf("create = %d %s", code, raw)
	}
	var project domain.Project
	_ = json.Unmarshal(raw, &project)

	if code := getJSONAs(t, server.URL+"/v1/overview?project_id="+project.ID, mei, nil); code != 403 {
		t.Fatalf("pre-member access = %d", code)
	}
	code, raw = postJSONAs(t, server.URL+"/v1/projects/"+project.ID+"/members", lin,
		map[string]any{"username": "mei"})
	if code != 200 {
		t.Fatalf("add member = %d %s", code, raw)
	}
	var withMember domain.Project
	_ = json.Unmarshal(raw, &withMember)
	if len(withMember.Members) != 2 {
		t.Fatalf("members = %+v", withMember.Members)
	}
	if code := getJSONAs(t, server.URL+"/v1/overview?project_id="+project.ID, mei, nil); code != 200 {
		t.Fatalf("member access = %d", code)
	}
	var meiProjects struct {
		Projects []domain.Project `json:"projects"`
	}
	getJSONAs(t, server.URL+"/v1/projects", mei, &meiProjects)
	shared := false
	for _, item := range meiProjects.Projects {
		if item.ID == project.ID {
			shared = true
		}
	}
	if !shared {
		t.Fatal("collaborator project missing from member's list")
	}

	if code, _ := postJSONAs(t, server.URL+"/v1/projects/"+project.ID+"/members", mei,
		map[string]any{"username": "ren"}); code != 403 {
		t.Fatalf("non-owner add = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/projects/"+project.ID+"/members", lin,
		map[string]any{"username": "missing"}); code != 404 {
		t.Fatalf("unknown member = %d", code)
	}
	if code, _ := doJSON(t, http.MethodDelete,
		server.URL+"/v1/projects/"+project.ID+"/members/mei", lin, nil, nil); code != 200 {
		t.Fatalf("remove member = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/overview?project_id="+project.ID, mei, nil); code != 403 {
		t.Fatalf("removed member access = %d", code)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/projects", lin,
		map[string]any{"name": "Public no collab", "visibility": "public"})
	var public domain.Project
	_ = json.Unmarshal(raw, &public)
	if code, _ := postJSONAs(t, server.URL+"/v1/projects/"+public.ID+"/members", lin,
		map[string]any{"username": "mei"}); code != 400 {
		t.Fatalf("public collaborator = %d", code)
	}
}

func TestAdminCreditTotalsAndUserAdjustments(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]
	lin := env.tokens["lin"]

	if code := getJSONAs(t, server.URL+"/v1/admin/credits", lin, nil); code != 403 {
		t.Fatalf("member credits = %d", code)
	}
	var view struct {
		Totals ledger.Wallet `json:"totals"`
		Users  []struct {
			Username string        `json:"username"`
			Wallet   ledger.Wallet `json:"wallet"`
		} `json:"users"`
		Projects int `json:"projects"`
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/credits", admin, &view); code != 200 {
		t.Fatalf("admin credits = %d", code)
	}
	if len(view.Users) != 4 || view.Totals.Granted < 400 {
		t.Fatalf("credits = %+v", view)
	}
	var before float64
	for _, user := range view.Users {
		if user.Username == "lin" {
			before = user.Wallet.Available
		}
	}
	if before < 100 {
		t.Fatalf("lin credits = %v", before)
	}

	code, raw := doJSON(t, http.MethodPost, server.URL+"/v1/admin/users/lin/credits", admin,
		map[string]any{"delta": 50}, nil)
	if code != 200 {
		t.Fatalf("grant = %d %s", code, raw)
	}
	var adjusted struct {
		Wallet ledger.Wallet `json:"wallet"`
	}
	_ = json.Unmarshal(raw, &adjusted)
	if adjusted.Wallet.Available != before+50 {
		t.Fatalf("after grant = %+v", adjusted.Wallet)
	}

	code, raw = doJSON(t, http.MethodPost, server.URL+"/v1/admin/users/lin/credits", admin,
		map[string]any{"delta": -20}, nil)
	if code != 200 {
		t.Fatalf("withdraw = %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &adjusted)
	if adjusted.Wallet.Available != before+30 {
		t.Fatalf("after withdraw = %+v", adjusted.Wallet)
	}

	if code, _ := doJSON(t, http.MethodPost, server.URL+"/v1/admin/users/lin/credits", admin,
		map[string]any{"delta": -10000}, nil); code != 400 {
		t.Fatalf("overdraw = %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, server.URL+"/v1/admin/users/lin/credits", lin,
		map[string]any{"delta": 100}, nil); code != 403 {
		t.Fatalf("member adjust = %d", code)
	}
}

func TestAdminColabDevAuthentication(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]

	var status struct {
		Configured bool                `json:"configured"`
		DevMode    bool                `json:"devMode"`
		Provider   string              `json:"provider"`
		Accounts   []colabauth.Account `json:"accounts"`
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/colab", admin, &status); code != 200 {
		t.Fatalf("status = %d", code)
	}
	if status.Configured || !status.DevMode || status.Provider != "simulated" {
		t.Fatalf("status = %+v", status)
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/colab", env.tokens["lin"], nil); code != 403 {
		t.Fatalf("member colab = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/admin/colab/connect", admin, map[string]any{}); code != 400 {
		t.Fatalf("oauth connect without client = %d", code)
	}

	code, raw := postJSONAs(t, server.URL+"/v1/admin/colab/dev-connect", admin,
		map[string]any{"email": "gpu@example.com", "label": "Dev Colab", "region": "local"})
	if code != 201 {
		t.Fatalf("dev connect = %d %s", code, raw)
	}
	var account colabauth.Account
	_ = json.Unmarshal(raw, &account)
	if account.Email != "gpu@example.com" || account.Mode != "simulated" {
		t.Fatalf("account = %+v", account)
	}

	code, raw = doJSON(t, http.MethodPost,
		server.URL+"/v1/admin/colab/accounts/"+account.ID+"/probe", admin, nil, nil)
	if code != 200 {
		t.Fatalf("probe = %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &account)
	if account.LastProbeAt == nil {
		t.Fatal("probe did not record a timestamp")
	}

	if code := getJSONAs(t, server.URL+"/v1/admin/colab", admin, &status); code != 200 || len(status.Accounts) != 1 {
		t.Fatalf("accounts = %d %+v", code, status.Accounts)
	}
	if code, _ := doJSON(t, http.MethodDelete,
		server.URL+"/v1/admin/colab/accounts/"+account.ID, admin, nil, nil); code != 204 {
		t.Fatalf("disconnect = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/colab", admin, &status); code != 200 || len(status.Accounts) != 0 {
		t.Fatalf("accounts after disconnect = %+v", status.Accounts)
	}

	if code, _ := postJSONAs(t, server.URL+"/v1/admin/colab/dev-connect", admin,
		map[string]any{"email": "not-an-email"}); code != 400 {
		t.Fatalf("invalid email = %d", code)
	}
}

type staticChecker struct{}

func (staticChecker) Check(context.Context, string) (proxy.Probe, error) {
	return proxy.Probe{IP: "198.51.100.7", Country: "JP", City: "Tokyo", Org: "Example Network"}, nil
}

func TestAdminProxyPoolAndAccountAssignment(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]

	if code := getJSONAs(t, server.URL+"/v1/admin/proxies", env.tokens["lin"], nil); code != 403 {
		t.Fatalf("member proxies = %d", code)
	}
	code, raw := postJSONAs(t, server.URL+"/v1/admin/proxies", admin,
		map[string]any{"label": "Tokyo", "url": "socks5://alice:hunter2@127.0.0.1:1080"})
	if code != 201 {
		t.Fatalf("add proxy = %d %s", code, raw)
	}
	var item proxy.Proxy
	_ = json.Unmarshal(raw, &item)
	if item.Scheme != "socks5" || strings.Contains(item.Endpoint, "secret") {
		t.Fatalf("proxy = %+v", item)
	}

	code, raw = doJSON(t, http.MethodPost, server.URL+"/v1/admin/proxies/"+item.ID+"/test", admin, nil, nil)
	if code != 200 {
		t.Fatalf("test proxy = %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &item)
	if item.IP != "198.51.100.7" || item.Status != proxy.StatusHealthy {
		t.Fatalf("probed = %+v", item)
	}

	var status struct {
		Proxies []proxy.Proxy `json:"proxies"`
		Summary proxy.Summary `json:"summary"`
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/proxies", admin, &status); code != 200 ||
		len(status.Proxies) != 1 || status.Summary.Healthy != 1 {
		t.Fatalf("proxy list = %d %+v", code, status)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/admin/colab/dev-connect", admin,
		map[string]any{"email": "proxy@example.com", "label": "Proxied", "proxyId": item.ID})
	if code != 201 {
		t.Fatalf("dev connect = %d %s", code, raw)
	}
	var account colabauth.Account
	_ = json.Unmarshal(raw, &account)
	if account.ProxyID != item.ID {
		t.Fatalf("account proxy = %+v", account)
	}

	if code, _ := doJSON(t, http.MethodDelete, server.URL+"/v1/admin/proxies/"+item.ID, admin, nil, nil); code != 409 {
		t.Fatalf("delete in-use proxy = %d", code)
	}
	if code, _ := doJSON(t, http.MethodPut,
		server.URL+"/v1/admin/colab/accounts/"+account.ID+"/proxy", admin,
		map[string]any{"proxyId": ""}, nil); code != 200 {
		t.Fatalf("clear proxy = %d", code)
	}
	if code, _ := doJSON(t, http.MethodDelete, server.URL+"/v1/admin/proxies/"+item.ID, admin, nil, nil); code != 204 {
		t.Fatalf("delete proxy = %d", code)
	}
}

func TestChangePasswordEndpoint(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	oldPassword := env.passwords["lin"]

	var errorBody api.ErrorBody
	code, raw := postJSONAs(t, server.URL+"/v1/auth/change-credential", lin,
		map[string]any{"currentPassword": "wrong", "newPassword": "new-correct-horse"})
	if code != 400 {
		t.Fatalf("wrong current = %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &errorBody)
	if errorBody.Error.Code != "credential_mismatch" {
		t.Fatalf("error = %+v", errorBody)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/auth/change-credential", lin,
		map[string]any{"currentPassword": oldPassword, "newPassword": "new-correct-horse"})
	if code != 200 {
		t.Fatalf("change = %d %s", code, raw)
	}
	var changed struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(raw, &changed)
	if changed.Token == "" || changed.Token == lin {
		t.Fatalf("new token = %q", changed.Token)
	}
	if code := getJSONAs(t, server.URL+"/v1/auth/me", lin, nil); code != 401 {
		t.Fatalf("old token = %d", code)
	}
	if code := getJSONAs(t, server.URL+"/v1/auth/me", changed.Token, nil); code != 200 {
		t.Fatalf("new token = %d", code)
	}
	if token := loginToken(t, server.URL, "lin", "new-correct-horse"); token == "" {
		t.Fatal("new password cannot log in")
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/auth/change-credential", "",
		map[string]any{"currentPassword": "x", "newPassword": "new-correct-horse"}); code != 401 {
		t.Fatalf("unauthenticated = %d", code)
	}
}

func TestManualColabAuthorizationGuards(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]

	if code, _ := postJSONAs(t, server.URL+"/v1/admin/colab/manual/start", admin, map[string]any{}); code != 400 {
		t.Fatalf("manual start without oauth = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/admin/colab/manual/start", env.tokens["lin"], map[string]any{}); code != 403 {
		t.Fatalf("manual start as member = %d", code)
	}
	code, raw := postJSONAs(t, server.URL+"/v1/admin/colab/manual/complete", admin,
		map[string]any{"callbackUrl": "not-a-callback"})
	if code != 400 {
		t.Fatalf("invalid callback = %d %s", code, raw)
	}
	var body api.ErrorBody
	_ = json.Unmarshal(raw, &body)
	if body.Error.Code != "colab_callback_invalid" {
		t.Fatalf("error = %+v", body)
	}
}

func TestAdminColabCLIStatusAndGuards(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]

	var status colabcli.Status
	if code := getJSONAs(t, server.URL+"/v1/admin/colab/cli", admin, &status); code != 200 {
		t.Fatalf("cli status = %d", code)
	}
	if status.Installed || status.Authenticated || status.InstallCommand == "" {
		t.Fatalf("status = %+v", status)
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/colab/cli", env.tokens["lin"], nil); code != 403 {
		t.Fatalf("member cli = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/admin/colab/cli/connect", admin, map[string]any{}); code != 409 {
		t.Fatalf("connect without cli = %d", code)
	}
}

type fakeBookKernel struct {
	stopped []string
}

func (f *fakeBookKernel) StartSession(context.Context, string, string) error { return nil }
func (f *fakeBookKernel) StopSession(_ context.Context, name string) error {
	f.stopped = append(f.stopped, name)
	return nil
}
func (f *fakeBookKernel) ExecFile(context.Context, string, string) (string, error) {
	return "cell output ok", nil
}
func (f *fakeBookKernel) UploadFile(context.Context, string, string, string) error { return nil }

func TestNotebookAPIAndSharedImportPermissions(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	mei := env.tokens["mei"]
	admin := env.tokens["admin"]

	code, raw := postJSONAs(t, server.URL+"/v1/notebooks", lin, map[string]any{
		"projectId": "proj_lin",
		"name":      "MNIST notebook",
		"cells":     []map[string]any{{"type": "code", "source": "print(1)"}},
	})
	if code != 201 {
		t.Fatalf("create notebook = %d %s", code, raw)
	}
	var book notebook.Notebook
	_ = json.Unmarshal(raw, &book)

	if code := getJSONAs(t, server.URL+"/v1/notebooks/"+book.ID, mei, nil); code != 403 {
		t.Fatalf("cross-project notebook = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/notebooks/"+book.ID+"/start", lin, map[string]any{}); code != 200 {
		t.Fatalf("start notebook = %d", code)
	}
	code, raw = postJSONAs(t, server.URL+"/v1/notebooks/"+book.ID+"/cells/0/run", lin, map[string]any{})
	if code != 200 {
		t.Fatalf("run cell = %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &book)
	if len(book.Cells) != 1 || len(book.Cells[0].Outputs) != 1 || book.Cells[0].Outputs[0] != "cell output ok" {
		t.Fatalf("cell output = %+v", book.Cells)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "input.txt"), []byte("shared"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, raw = postJSONAs(t, server.URL+"/v1/admin/shared/folders", admin, map[string]any{
		"name": "Main Drive", "path": dir, "provider": "gdrive",
	})
	if code != 201 {
		t.Fatalf("create shared folder = %d %s", code, raw)
	}
	var folder shared.Folder
	_ = json.Unmarshal(raw, &folder)
	if code, _ := doJSON(t, http.MethodPut, server.URL+"/v1/admin/shared/folders/"+folder.ID+"/acl",
		admin, map[string]any{"username": "lin", "permission": "read"}, nil); code != 200 {
		t.Fatalf("grant acl = %d", code)
	}
	var folders struct {
		Folders []shared.Folder `json:"folders"`
	}
	if code := getJSONAs(t, server.URL+"/v1/shared/folders", lin, &folders); code != 200 || len(folders.Folders) != 1 {
		t.Fatalf("lin shared folders = %d %+v", code, folders)
	}
	if code := getJSONAs(t, server.URL+"/v1/shared/folders", mei, &folders); code != 200 || len(folders.Folders) != 0 {
		t.Fatalf("mei shared folders = %+v", folders)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/notebooks/"+book.ID+"/import", lin, map[string]any{
		"folderId": folder.ID, "fileName": "input.txt",
	})
	if code != 200 {
		t.Fatalf("import = %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &book)
	if len(book.ImportedFiles) != 1 {
		t.Fatalf("imported = %+v", book.ImportedFiles)
	}

	code, _ = postJSONAs(t, server.URL+"/v1/notebooks/"+book.ID+"/stop", lin, map[string]any{})
	if code != 200 {
		t.Fatalf("stop notebook = %d", code)
	}
}

func TestAdminSharedRootAndUserAllocation(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]
	lin := env.tokens["lin"]
	root := filepath.Join(t.TempDir(), "CoShareLAB")

	if code, _ := doJSON(t, http.MethodPut, server.URL+"/v1/admin/shared/root", lin,
		map[string]any{"path": root, "provider": "gdrive"}, nil); code != 403 {
		t.Fatalf("member set root = %d", code)
	}
	code, raw := doJSON(t, http.MethodPut, server.URL+"/v1/admin/shared/root", admin,
		map[string]any{"path": root, "provider": "gdrive"}, nil)
	if code != 200 {
		t.Fatalf("set root = %d %s", code, raw)
	}
	var rootState struct {
		Configured  bool        `json:"configured"`
		Root        shared.Root `json:"root"`
		Directories []string    `json:"directories"`
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/shared/root", admin, &rootState); code != 200 ||
		!rootState.Configured || rootState.Root.Provider != shared.ProviderGDrive {
		t.Fatalf("root state = %+v", rootState)
	}

	code, raw = postJSONAs(t, server.URL+"/v1/admin/shared/allocations", admin,
		map[string]any{"username": "lin", "directory": "lin"})
	if code != 201 {
		t.Fatalf("allocate = %d %s", code, raw)
	}
	var folder shared.Folder
	_ = json.Unmarshal(raw, &folder)
	if folder.ACL["lin"] != shared.PermissionWrite {
		t.Fatalf("acl = %+v", folder.ACL)
	}
	var folders struct {
		Folders []shared.Folder `json:"folders"`
	}
	if code := getJSONAs(t, server.URL+"/v1/shared/folders", lin, &folders); code != 200 ||
		len(folders.Folders) != 1 || folders.Folders[0].ID != folder.ID {
		t.Fatalf("lin folders = %d %+v", code, folders)
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/shared/root/directories", admin, &rootState); code != 200 ||
		len(rootState.Directories) != 1 || rootState.Directories[0] != "lin" {
		t.Fatalf("directories = %+v", rootState.Directories)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/admin/shared/allocations", admin,
		map[string]any{"username": "missing"}); code != 404 {
		t.Fatalf("missing user = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/admin/shared/allocations", admin,
		map[string]any{"username": "lin", "directory": "../escape"}); code != 400 {
		t.Fatalf("traversal allocation = %d", code)
	}
}

func TestAdminGDriveMountGuards(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]

	var status gdrive.Status
	if code := getJSONAs(t, server.URL+"/v1/admin/gdrive", admin, &status); code != 200 {
		t.Fatalf("gdrive status = %d", code)
	}
	if status.RcloneInstalled || !strings.Contains(status.InstallHint, "rclone") {
		t.Fatalf("status = %+v", status)
	}
	if code := getJSONAs(t, server.URL+"/v1/admin/gdrive", env.tokens["lin"], nil); code != 403 {
		t.Fatalf("member gdrive = %d", code)
	}
	if code, _ := postJSONAs(t, server.URL+"/v1/admin/gdrive/mount", admin, map[string]any{}); code != 409 {
		t.Fatalf("mount without rclone = %d", code)
	}
	if code, _ := doJSON(t, http.MethodPut, server.URL+"/v1/admin/gdrive/config", admin,
		map[string]any{"remote": "bad name", "mountPath": "/tmp/x"}, nil); code != 400 {
		t.Fatalf("invalid config = %d", code)
	}
}
