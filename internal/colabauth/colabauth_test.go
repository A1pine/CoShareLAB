package colabauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/colabauth"
	"github.com/cosharelab/cosharelab/internal/provider"
)

func fakeGoogle(t *testing.T) (tokenURL, userInfoURL string) {
	t.Helper()
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.Form.Get("code") != "code_ok" || r.Form.Get("code_verifier") == "" {
			http.Error(w, "bad exchange", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access", "refresh_token": "refresh", "scope": "openid email profile",
		})
	}))
	t.Cleanup(tokenServer.Close)

	userServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"sub": "google-sub-1", "email": "gpu@example.com", "name": "GPU Admin",
		})
	}))
	t.Cleanup(userServer.Close)
	return tokenServer.URL, userServer.URL
}

func TestOAuthAuthorizationCodeFlow(t *testing.T) {
	tokenURL, userInfoURL := fakeGoogle(t)
	simulator := provider.NewSimulator(provider.Config{})
	service := colabauth.New(colabauth.Config{
		ClientID: "client", ClientSecret: "secret", RedirectURL: "http://localhost/callback",
		AuthURL: "https://accounts.example/auth", TokenURL: tokenURL, UserInfoURL: userInfoURL,
		DevMode: false, Clock: time.Now,
	}, simulator)
	if !service.Configured() {
		t.Fatal("service should be configured")
	}

	authURL, err := service.Start("admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("code_challenge") == "" || query.Get("code_challenge_method") != "S256" {
		t.Fatalf("PKCE missing: %s", authURL)
	}
	state := query.Get("state")
	if state == "" {
		t.Fatal("state missing")
	}

	account, err := service.Complete(context.Background(), "code_ok", state)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if account.Email != "gpu@example.com" || account.Mode != "oauth" || account.Credits != 100 {
		t.Fatalf("account = %+v", account)
	}
	if len(service.Accounts()) != 1 {
		t.Fatalf("accounts = %+v", service.Accounts())
	}
	inventory, _ := simulator.Inventory(context.Background())
	if len(inventory.Accounts) != 1 || inventory.Accounts[0].ID != account.ID {
		t.Fatalf("inventory = %+v", inventory.Accounts)
	}

	probed, err := service.Probe(context.Background(), account.ID)
	if err != nil || probed.LastProbeAt == nil {
		t.Fatalf("probe = %+v %v", probed, err)
	}
	if err := service.Disconnect(account.ID); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if len(service.Accounts()) != 0 {
		t.Fatal("account survived disconnect")
	}
	inventory, _ = simulator.Inventory(context.Background())
	if len(inventory.Accounts) != 0 {
		t.Fatalf("provider account survived: %+v", inventory.Accounts)
	}
}

func TestOAuthRejectsUnknownState(t *testing.T) {
	tokenURL, userInfoURL := fakeGoogle(t)
	service := colabauth.New(colabauth.Config{
		ClientID: "client", AuthURL: "https://accounts.example/auth",
		TokenURL: tokenURL, UserInfoURL: userInfoURL,
	}, provider.NewSimulator(provider.Config{}))
	if _, err := service.Complete(context.Background(), "code_ok", "missing"); err != colabauth.ErrInvalidState {
		t.Fatalf("err = %v", err)
	}
}

func TestOAuthNotConfigured(t *testing.T) {
	service := colabauth.New(colabauth.Config{DevMode: true}, provider.NewSimulator(provider.Config{}))
	if _, err := service.Start("admin"); err != colabauth.ErrNotConfigured {
		t.Fatalf("err = %v", err)
	}
}

func TestDevConnection(t *testing.T) {
	simulator := provider.NewSimulator(provider.Config{})
	service := colabauth.New(colabauth.Config{DevMode: true}, simulator)
	account, err := service.DevConnect(context.Background(), "dev@example.com", "Dev Pool", "local")
	if err != nil {
		t.Fatalf("dev connect: %v", err)
	}
	if account.Mode != "simulated" || account.Status != "connected" {
		t.Fatalf("account = %+v", account)
	}
	if _, err := service.DevConnect(context.Background(), "bad", "", ""); err != colabauth.ErrInvalidInput {
		t.Fatalf("invalid email = %v", err)
	}

	disabled := colabauth.New(colabauth.Config{DevMode: false}, provider.NewSimulator(provider.Config{}))
	if _, err := disabled.DevConnect(context.Background(), "dev@example.com", "", ""); err != colabauth.ErrDevDisabled {
		t.Fatalf("disabled = %v", err)
	}
}

func TestManualAuthorizationState(t *testing.T) {
	tokenURL, userInfoURL := fakeGoogle(t)
	service := colabauth.New(colabauth.Config{
		ClientID: "client", AuthURL: "https://accounts.example/auth",
		TokenURL: tokenURL, UserInfoURL: userInfoURL,
	}, provider.NewSimulator(provider.Config{}))

	authURL, err := service.StartManual("admin")
	if err != nil {
		t.Fatalf("manual start: %v", err)
	}
	parsed, _ := url.Parse(authURL)
	state := parsed.Query().Get("state")
	if state == "" || !service.ManualState(state) {
		t.Fatalf("manual state missing: %q", state)
	}

	automatic, _ := service.Start("admin")
	automaticState := mustState(t, automatic)
	if service.ManualState(automaticState) {
		t.Fatal("automatic state must not be manual")
	}

	account, err := service.Complete(context.Background(), "code_ok", state)
	if err != nil || account.Mode != "oauth" {
		t.Fatalf("manual complete = %+v %v", account, err)
	}
	if service.ManualState(state) {
		t.Fatal("manual state must be consumed")
	}
}

func mustState(t *testing.T, raw string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	state := parsed.Query().Get("state")
	if state == "" {
		t.Fatal("state missing")
	}
	return state
}
