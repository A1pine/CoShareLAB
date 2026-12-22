package colabcli_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/colabcli"
)

func fakeTools(t *testing.T, authenticated bool) (colab, gcloud string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI binaries are POSIX shell scripts")
	}
	dir := t.TempDir()
	colab = filepath.Join(dir, "colab")
	script := `#!/bin/sh
case "$1" in
  version) echo "colab 0.5.0"; exit 0 ;;
  --auth)
    if [ "$4" = "usage" ] || [ "$3" = "usage" ]; then
      if [ -f "` + dir + `/unauth" ]; then echo "login required"; exit 1; fi
      echo "Compute units: 120.5"
      echo "Active sessions: 1"
      exit 0
    fi
    ;;
esac
echo "colab: unsupported invocation: $@" >&2
exit 2
`
	if authenticated {
		script = strings.Replace(script, "if [ -f \"`+dir+`/unauth\" ]; then echo \"login required\"; exit 1; fi", "", 1)
	} else {
		_ = os.WriteFile(filepath.Join(dir, "unauth"), []byte("1"), 0o600)
	}
	if err := os.WriteFile(colab, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	gcloud = filepath.Join(dir, "gcloud")
	gcloudScript := "#!/bin/sh\necho 'gpu@example.com'\n"
	if err := os.WriteFile(gcloud, []byte(gcloudScript), 0o755); err != nil {
		t.Fatal(err)
	}
	return colab, gcloud
}

func TestStatusNotInstalled(t *testing.T) {
	service := colabcli.New(colabcli.Config{Binary: "/missing/colab", Timeout: time.Second})
	status := service.Status(context.Background())
	if status.Installed || status.Authenticated || status.Error == "" {
		t.Fatalf("status = %+v", status)
	}
	if !strings.Contains(status.InstallCommand, "google-colab-cli") {
		t.Fatalf("install command = %q", status.InstallCommand)
	}
}

func TestStatusAuthenticatedADC(t *testing.T) {
	colab, gcloud := fakeTools(t, true)
	service := colabcli.New(colabcli.Config{Binary: colab, Gcloud: gcloud, AuthMode: "adc"})
	status := service.Status(context.Background())
	if !status.Installed || !status.Authenticated || status.Email != "gpu@example.com" {
		t.Fatalf("status = %+v", status)
	}
	if !strings.Contains(status.Usage, "Compute units") || status.Version == "" {
		t.Fatalf("usage = %q version = %q", status.Usage, status.Version)
	}
	if !strings.Contains(status.LoginCommand, "auth application-default login") ||
		!strings.Contains(status.LoginCommand, "colaboratory") {
		t.Fatalf("login command = %q", status.LoginCommand)
	}
}

func TestStatusUnauthenticated(t *testing.T) {
	colab, gcloud := fakeTools(t, false)
	service := colabcli.New(colabcli.Config{Binary: colab, Gcloud: gcloud, AuthMode: "adc"})
	status := service.Status(context.Background())
	if !status.Installed || status.Authenticated || !strings.Contains(status.Error, "login required") {
		t.Fatalf("status = %+v", status)
	}
}

func TestOAuthCommandIncludesConfig(t *testing.T) {
	service := colabcli.New(colabcli.Config{
		Binary: "/missing/colab", Gcloud: "/missing/gcloud",
		AuthMode: "oauth2", OAuthConfig: "/tmp/client.json",
	})
	status := service.Status(context.Background())
	if !strings.Contains(status.LoginCommand, "--client-oauth-config /tmp/client.json") {
		t.Fatalf("login = %q", status.LoginCommand)
	}
}

func TestRunSmokeUsesCLIAndParsesResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI binaries are POSIX shell scripts")
	}
	dir := t.TempDir()
	colab := filepath.Join(dir, "colab")
	script := `#!/bin/sh
case "$1" in
  version) echo "colab 0.5.0"; exit 0 ;;
  --auth)
    if [ "$3" = "usage" ]; then echo "Current balance: 10 compute units"; exit 0; fi
    if [ "$3" = "run" ]; then
      echo "Provisioning T4..."
      echo 'COSHARE_RESULT {"gpu":"Tesla T4","test_accuracy":0.91,"train_loss":0.31,"seconds":4.2}'
      exit 0
    fi
    ;;
esac
exit 2
`
	if err := os.WriteFile(colab, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	smoke := filepath.Join(dir, "mnist.py")
	if err := os.WriteFile(smoke, []byte("print('ok')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	service := colabcli.New(colabcli.Config{
		Binary: colab, Gcloud: "/missing/gcloud", AuthMode: "oauth2", Timeout: time.Second,
	})
	result := service.RunSmoke(context.Background(), "T4", smoke)
	if !result.Success || result.GPU != "T4" {
		t.Fatalf("result = %+v", result)
	}
	if result.Result["test_accuracy"] != 0.91 || !strings.Contains(result.Output, "Tesla T4") {
		t.Fatalf("result = %+v", result)
	}
	if result.UsageBefore == "" || result.UsageAfter == "" {
		t.Fatalf("usage = %+v", result)
	}
	if bad := service.RunSmoke(context.Background(), "V100", smoke); bad.Success || bad.Error == "" {
		t.Fatalf("unsupported gpu = %+v", bad)
	}
}
