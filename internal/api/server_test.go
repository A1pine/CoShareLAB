package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/api"
	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/provider"
	"github.com/cosharelab/cosharelab/internal/scheduler"
	"github.com/cosharelab/cosharelab/internal/store"
)

func newServer(t *testing.T) *httptest.Server {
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
	if err := svc.CreateProject(&domain.Project{ID: "proj_1", Name: "Studio", OwnerID: "u1"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Grant("proj_1", 100, "seed"); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.New(api.Config{Service: svc}).Handler())
	t.Cleanup(server.Close)
	return server
}

func getJSON(t *testing.T, url string, target any) int {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatalf("get %s: %v", url, err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if target != nil && len(body) > 0 {
		if err := json.Unmarshal(body, target); err != nil {
			t.Fatalf("decode %s: %v (%s)", url, err, body)
		}
	}
	return response.StatusCode
}

func postJSON(t *testing.T, url string, payload any) (int, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CoShare-User", "u_api")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("post %s: %v", url, err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	return response.StatusCode, raw
}

func submitBody() map[string]any {
	return map[string]any{
		"projectId":   "proj_1",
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
	if response.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("cors header missing")
	}
}

func TestQuoteAndSubmitFlow(t *testing.T) {
	server := newServer(t)
	quote := map[string]any{
		"projectId": "proj_1", "templateId": "video_super_resolution",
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
	if job.State != domain.StateQueued || job.SubmittedBy != "u_api" {
		t.Fatalf("job = %+v", job)
	}

	var list struct {
		Jobs []app.JobView `json:"jobs"`
	}
	if code := getJSON(t, server.URL+"/v1/jobs?project_id=proj_1", &list); code != 200 || len(list.Jobs) != 1 {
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
	if code := getJSON(t, server.URL+"/v1/overview?project_id=proj_1", &overview); code != 200 {
		t.Fatalf("overview code = %d", code)
	}
	if overview.Wallet.Reserved <= 0 || overview.Project.ID != "proj_1" {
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
	if code := getJSON(t, server.URL+"/v1/wallet?project_id=proj_1", &wallet); code != 200 {
		t.Fatalf("wallet code = %d", code)
	}
	if wallet.Reserved != job.HoldCredits {
		t.Fatalf("wallet = %+v hold = %v", wallet, job.HoldCredits)
	}

	var ledgerView app.LedgerView
	if code := getJSON(t, server.URL+"/v1/ledger?project_id=proj_1", &ledgerView); code != 200 {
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
	if code := getJSON(t, server.URL+"/v1/admin/inventory", &admin); code != 200 {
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
