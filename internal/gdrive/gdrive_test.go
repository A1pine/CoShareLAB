package gdrive_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/gdrive"
)

func fakeRclone(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake rclone is a POSIX shell script")
	}
	path := filepath.Join(t.TempDir(), "rclone")
	script := `#!/bin/sh
case "$1" in
  version) echo "rclone v1.68.1"; exit 0 ;;
  listremotes) echo "gdrive:"; echo "backup:"; exit 0 ;;
  lsd) echo "          -1 2026-01-01 00:00:00        -1 CoShareLAB"; exit 0 ;;
esac
exit 2
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStatusAndTestRemote(t *testing.T) {
	manager := gdrive.New(gdrive.Config{
		Rclone: fakeRclone(t), Remote: "gdrive", MountPath: filepath.Join(t.TempDir(), "mnt"),
		Timeout: 2 * time.Second,
	})
	status := manager.Status(context.Background())
	if !status.RcloneInstalled || status.Version == "" {
		t.Fatalf("status = %+v", status)
	}
	if !status.RemoteConfigured || len(status.Remotes) != 2 {
		t.Fatalf("remotes = %+v", status.Remotes)
	}
	if status.Mounted {
		t.Fatal("test mountpoint should not be mounted")
	}
	tested, err := manager.TestRemote(context.Background())
	if err != nil || tested.LastError != "" {
		t.Fatalf("test remote = %+v %v", tested, err)
	}
}

func TestConfigureValidationAndMissingRclone(t *testing.T) {
	manager := gdrive.New(gdrive.Config{Rclone: "/missing/rclone"})
	status := manager.Status(context.Background())
	if status.RcloneInstalled || !strings.Contains(status.InstallHint, "rclone") {
		t.Fatalf("status = %+v", status)
	}
	if _, err := gdrive.New(gdrive.Config{}).Configure("", ""); err == nil {
		t.Fatal("empty config accepted")
	}
	if _, err := gdrive.New(gdrive.Config{}).Configure("bad name", "/tmp/x"); err == nil {
		t.Fatal("invalid remote accepted")
	}
	configured, err := gdrive.New(gdrive.Config{}).Configure("gdrive", "~/Drive/CoShareLAB")
	if err != nil || !strings.Contains(configured.MountPath, filepath.Join("Drive", "CoShareLAB")) {
		t.Fatalf("configure = %+v %v", configured, err)
	}
}

func TestMountWithoutRemoteFails(t *testing.T) {
	manager := gdrive.New(gdrive.Config{Rclone: fakeRclone(t), Remote: "missing"})
	if _, err := manager.Mount(context.Background()); err == nil {
		t.Fatal("mount with unknown remote must fail")
	}
}
