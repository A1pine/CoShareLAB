package main

import "testing"

func TestDefaultColabRedirect(t *testing.T) {
	for addr, want := range map[string]string{
		":8080":           "http://127.0.0.1:8080/v1/admin/colab/callback",
		"127.0.0.1:18080": "http://127.0.0.1:18080/v1/admin/colab/callback",
		"0.0.0.0:9000":    "http://127.0.0.1:9000/v1/admin/colab/callback",
		"localhost:7000":  "http://localhost:7000/v1/admin/colab/callback",
		"[::1]:7001":      "http://[::1]:7001/v1/admin/colab/callback",
		"[::]:7002":       "http://127.0.0.1:7002/v1/admin/colab/callback",
	} {
		if got := defaultColabRedirect(addr); got != want {
			t.Fatalf("defaultColabRedirect(%q) = %q, want %q", addr, got, want)
		}
	}
}
