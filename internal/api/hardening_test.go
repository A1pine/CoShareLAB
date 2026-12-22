package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/api"
	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/notebook"
	"github.com/cosharelab/cosharelab/internal/shared"
)

func TestNoAccessibleProjectDoesNotLeakOtherProjects(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]
	code, raw := postJSONAs(t, server.URL+"/v1/admin/users", admin, map[string]any{
		"username": "lonely", "displayName": "Lonely", "role": "member",
	})
	if code != http.StatusCreated {
		t.Fatalf("create user = %d %s", code, raw)
	}
	var created struct {
		Password string `json:"password"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.Password == "" {
		t.Fatalf("created user = %s, %v", raw, err)
	}
	lonely := loginToken(t, server.URL, "lonely", created.Password)

	var projects struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
	}
	if code := getJSONAs(t, server.URL+"/v1/projects", lonely, &projects); code != 200 ||
		len(projects.Projects) != 1 || projects.Projects[0].ID != "proj_lonely" {
		t.Fatalf("new user projects = %d %+v", code, projects)
	}
	if code, raw := doJSON(t, http.MethodDelete, server.URL+"/v1/projects/proj_lonely", lonely, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete own workspace = %d %s", code, raw)
	}

	// Without any accessible project the per-project endpoints must refuse the
	// request instead of falling back to an arbitrary platform project.
	for _, path := range []string{
		"/v1/overview", "/v1/notebooks", "/v1/wallet", "/v1/ledger",
	} {
		if code := getJSONAs(t, server.URL+path, lonely, nil); code != http.StatusForbidden {
			t.Fatalf("%s without an accessible project = %d, want 403", path, code)
		}
	}
}

func TestEventStreamRejectsQueryStringToken(t *testing.T) {
	server := newServer(t)
	if code := getJSONAs(t, server.URL+"/v1/events/stream?token="+defaultToken, "", nil); code != http.StatusUnauthorized {
		t.Fatalf("query-string stream token = %d, want 401", code)
	}
}

func TestOverviewScopesPlatformDataForMembers(t *testing.T) {
	server := newServer(t)
	var member app.Overview
	if code := getJSONAs(t, server.URL+"/v1/overview?project_id=proj_lin", env.tokens["lin"], &member); code != 200 {
		t.Fatalf("member overview = %d", code)
	}
	if len(member.Wallets) != 0 || len(member.Inventory.Accounts) != 0 {
		t.Fatalf("member overview leaked platform data: wallets=%d accounts=%d",
			len(member.Wallets), len(member.Inventory.Accounts))
	}

	var admin app.Overview
	if code := getJSONAs(t, server.URL+"/v1/overview?project_id=proj_admin", env.tokens["admin"], &admin); code != 200 {
		t.Fatalf("admin overview = %d", code)
	}
	if len(admin.Wallets) == 0 {
		t.Fatalf("admin overview missing platform wallets: %d", len(admin.Wallets))
	}
}

func TestUrgentQOSNeedsProjectOwnerOrPlatformAdmin(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	mei := env.tokens["mei"]
	admin := env.tokens["admin"]

	code, raw := postJSONAs(t, server.URL+"/v1/projects", lin, map[string]any{
		"name": "Shared urgent project", "visibility": "public",
	})
	if code != http.StatusCreated {
		t.Fatalf("create public project = %d %s", code, raw)
	}
	var project struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &project); err != nil || project.ID == "" {
		t.Fatalf("project = %s, %v", raw, err)
	}

	body := submitBody()
	body["projectId"] = project.ID
	body["scheduling"] = map[string]any{"qos": "urgent"}
	for _, endpoint := range []string{"/v1/quotes", "/v1/jobs"} {
		code, raw := postJSONAs(t, server.URL+endpoint, mei, body)
		if code != http.StatusBadRequest {
			t.Fatalf("member %s urgent = %d %s", endpoint, code, raw)
		}
		var failure api.ErrorBody
		if err := json.Unmarshal(raw, &failure); err != nil || failure.Error.Code != "qos_approval_required" {
			t.Fatalf("member %s error = %s, %v", endpoint, raw, err)
		}
	}
	if code, raw := postJSONAs(t, server.URL+"/v1/quotes", lin, body); code != http.StatusOK {
		t.Fatalf("owner quote urgent = %d %s", code, raw)
	}
	if code, raw := postJSONAs(t, server.URL+"/v1/jobs", lin, body); code != http.StatusCreated {
		t.Fatalf("owner submit urgent = %d %s", code, raw)
	}
	if code, raw := postJSONAs(t, server.URL+"/v1/jobs", admin, body); code != http.StatusCreated {
		t.Fatalf("platform admin submit urgent = %d %s", code, raw)
	}
}

func TestNotebookGPUPolicyAndRuntimeConfigLock(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	code, raw := postJSONAs(t, server.URL+"/v1/notebooks", lin, map[string]any{
		"projectId": "proj_lin", "name": "GPU policy test",
		"cells": []map[string]any{{"type": "code", "source": "print(1)"}},
	})
	if code != http.StatusCreated {
		t.Fatalf("create notebook = %d %s", code, raw)
	}
	var book notebook.Notebook
	if err := json.Unmarshal(raw, &book); err != nil {
		t.Fatal(err)
	}
	if code, raw := doJSON(t, http.MethodPut, server.URL+"/v1/notebooks/"+book.ID,
		lin, map[string]any{"gpu": "H100"}, nil); code != http.StatusBadRequest {
		t.Fatalf("update to disallowed GPU = %d %s", code, raw)
	}
	if code, raw := doJSON(t, http.MethodPut, server.URL+"/v1/notebooks/"+book.ID,
		lin, map[string]any{"gpu": "A100"}, &book); code != http.StatusOK || book.GPU != "A100" {
		t.Fatalf("update to allowed GPU = %d %s", code, raw)
	}
	if code, raw := postJSONAs(t, server.URL+"/v1/notebooks/"+book.ID+"/start", lin, map[string]any{}); code != http.StatusOK {
		t.Fatalf("start notebook = %d %s", code, raw)
	}
	code, raw = doJSON(t, http.MethodPut, server.URL+"/v1/notebooks/"+book.ID,
		lin, map[string]any{"gpu": "L4"}, nil)
	if code != http.StatusConflict {
		t.Fatalf("GPU change while running = %d %s", code, raw)
	}
	var failure api.ErrorBody
	if err := json.Unmarshal(raw, &failure); err != nil || failure.Error.Code != "notebook_running" {
		t.Fatalf("running update error = %s, %v", raw, err)
	}
	if code, raw := doJSON(t, http.MethodPut, server.URL+"/v1/notebooks/"+book.ID,
		lin, map[string]any{"name": "Renamed"}, &book); code != http.StatusOK || book.Name != "Renamed" {
		t.Fatalf("rename while running = %d %s", code, raw)
	}
}

func TestMemberSharedFolderViewHidesHostPath(t *testing.T) {
	server := newServer(t)
	admin := env.tokens["admin"]
	lin := env.tokens["lin"]
	dir := t.TempDir()
	code, raw := postJSONAs(t, server.URL+"/v1/admin/shared/folders", admin, map[string]any{
		"name": "Hidden host path", "path": dir, "provider": "local",
	})
	if code != http.StatusCreated {
		t.Fatalf("create shared folder = %d %s", code, raw)
	}
	var folder shared.Folder
	if err := json.Unmarshal(raw, &folder); err != nil {
		t.Fatal(err)
	}
	if code, _ := doJSON(t, http.MethodPut, server.URL+"/v1/admin/shared/folders/"+folder.ID+"/acl",
		admin, map[string]any{"username": "lin", "permission": "read"}, nil); code != http.StatusOK {
		t.Fatalf("grant ACL = %d", code)
	}
	code, raw = doJSON(t, http.MethodGet, server.URL+"/v1/shared/folders", lin, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list shared folders = %d %s", code, raw)
	}
	var listed struct {
		Folders []map[string]any `json:"folders"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Folders) != 1 {
		t.Fatalf("member folders = %+v", listed.Folders)
	}
	if _, ok := listed.Folders[0]["path"]; ok {
		t.Fatalf("member-facing folder leaked backend path: %s", raw)
	}
}

func TestEventStreamDropsEventsAfterMembershipRevoked(t *testing.T) {
	server := newServer(t)
	lin := env.tokens["lin"]
	mei := env.tokens["mei"]
	code, raw := postJSONAs(t, server.URL+"/v1/projects", lin, map[string]any{
		"name": "SSE private project", "visibility": "private",
	})
	if code != http.StatusCreated {
		t.Fatalf("create private project = %d %s", code, raw)
	}
	var project struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &project); err != nil {
		t.Fatal(err)
	}
	if code, raw := postJSONAs(t, server.URL+"/v1/projects/"+project.ID+"/members", lin,
		map[string]any{"username": "mei"}); code != http.StatusOK {
		t.Fatalf("add member = %d %s", code, raw)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+mei)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	defer response.Body.Close()

	chunks := make(chan string, 16)
	go func() {
		buffer := make([]byte, 2048)
		for {
			n, err := response.Body.Read(buffer)
			if n > 0 {
				chunks <- string(buffer[:n])
			}
			if err != nil {
				close(chunks)
				return
			}
		}
	}()
	readFor := func(needle string, timeout time.Duration) (string, bool) {
		var accumulated strings.Builder
		deadline := time.After(timeout)
		for {
			select {
			case chunk, ok := <-chunks:
				if !ok {
					return accumulated.String(), strings.Contains(accumulated.String(), needle)
				}
				accumulated.WriteString(chunk)
				if strings.Contains(accumulated.String(), needle) {
					return accumulated.String(), true
				}
			case <-deadline:
				return accumulated.String(), strings.Contains(accumulated.String(), needle)
			}
		}
	}
	if _, ok := readFor(": keepalive", 3*time.Second); !ok {
		t.Fatal("stream did not send its initial keepalive")
	}

	if code, raw := doJSON(t, http.MethodDelete,
		server.URL+"/v1/projects/"+project.ID+"/members/mei", lin, nil, nil); code != http.StatusOK {
		t.Fatalf("remove member = %d %s", code, raw)
	}
	body := submitBody()
	body["projectId"] = project.ID
	if code, raw := postJSONAs(t, server.URL+"/v1/jobs", lin, body); code != http.StatusCreated {
		t.Fatalf("submit after removal = %d %s", code, raw)
	}
	if data, leaked := readFor("job.created", 2*time.Second); leaked {
		t.Fatalf("removed member still received project events: %q", data)
	}
}
