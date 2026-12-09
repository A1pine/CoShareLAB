package proxy_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/proxy"
)

type stubChecker struct {
	probe   proxy.Probe
	err     error
	latency time.Duration
}

func (s stubChecker) Check(context.Context, string) (proxy.Probe, error) {
	if s.latency > 0 {
		time.Sleep(s.latency)
	}
	return s.probe, s.err
}

func TestAddValidatesAndMasksCredentials(t *testing.T) {
	manager := proxy.New(proxy.Config{Checker: stubChecker{}})
	item, err := manager.Add("Tokyo", "socks5://alice:hunter2@127.0.0.1:1080")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if item.Scheme != "socks5" || item.Host != "127.0.0.1" || item.Port != "1080" {
		t.Fatalf("proxy = %+v", item)
	}
	if strings.Contains(item.Endpoint, "secret") || !strings.Contains(item.Endpoint, "xxxxx") {
		t.Fatalf("endpoint not masked: %s", item.Endpoint)
	}
	for _, raw := range []string{
		"ftp://host:21", "socks5://host", "://bad", "http://:8080",
	} {
		if _, err := manager.Add("", raw); !errors.Is(err, proxy.ErrInvalidProxy) {
			t.Fatalf("Add(%q) = %v", raw, err)
		}
	}
}

func TestProbeUpdatesQualityAndSummary(t *testing.T) {
	manager := proxy.New(proxy.Config{
		Checker: stubChecker{probe: proxy.Probe{
			IP: "203.0.113.9", Country: "JP", City: "Tokyo", Org: "Example ISP",
		}},
		Clock: func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
	})
	item, err := manager.Add("Tokyo", "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	tested, err := manager.Test(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if tested.IP != "203.0.113.9" || tested.Country != "JP" || tested.Org != "Example ISP" {
		t.Fatalf("ip quality = %+v", tested)
	}
	if tested.Status != proxy.StatusHealthy || tested.QualityScore < 75 || tested.LastChecked == nil {
		t.Fatalf("status = %+v", tested)
	}
	if tested.SuccessRate != 100 {
		t.Fatalf("success rate = %v", tested.SuccessRate)
	}
	summary := manager.Summary()
	if summary.Total != 1 || summary.Healthy != 1 || summary.Average < 75 {
		t.Fatalf("summary = %+v", summary)
	}
}

func TestProbeFailureMarksDown(t *testing.T) {
	manager := proxy.New(proxy.Config{Checker: stubChecker{err: errors.New("dial timeout")}})
	item, _ := manager.Add("", "socks5://127.0.0.1:1080")
	tested, err := manager.Test(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if tested.Status != proxy.StatusDown || tested.QualityScore != 0 || tested.LastError == "" {
		t.Fatalf("failed probe = %+v", tested)
	}
	if _, err := manager.Test(context.Background(), "missing"); !errors.Is(err, proxy.ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
}

func TestDelete(t *testing.T) {
	manager := proxy.New(proxy.Config{Checker: stubChecker{}})
	item, _ := manager.Add("", "http://127.0.0.1:8080")
	if err := manager.Delete(item.ID); err != nil {
		t.Fatal(err)
	}
	if manager.Has(item.ID) || len(manager.List()) != 0 {
		t.Fatal("proxy not deleted")
	}
	if err := manager.Delete(item.ID); !errors.Is(err, proxy.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
