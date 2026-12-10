package shared_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cosharelab/cosharelab/internal/shared"
)

func TestFolderACLAndFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	manager := shared.New()
	folder, err := manager.Add("admin", "Drive", dir, shared.ProviderGDrive)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(manager.ListForUser("lin")) != 0 {
		t.Fatal("unshared folder leaked")
	}

	if _, err := manager.SetPermission(folder.ID, "lin", shared.PermissionRead); err != nil {
		t.Fatal(err)
	}
	if got := manager.ListForUser("lin"); len(got) != 1 || got[0].ID != folder.ID {
		t.Fatalf("shared folders = %+v", got)
	}
	files, err := manager.ListFiles(folder.ID, "lin")
	if err != nil || len(files) != 1 || files[0].Name != "data.txt" {
		t.Fatalf("files = %+v err=%v", files, err)
	}
	data, err := manager.ReadFile(folder.ID, "lin", "data.txt")
	if err != nil || string(data) != "hello" {
		t.Fatalf("read = %q err=%v", data, err)
	}
	if _, err := manager.ReadFile(folder.ID, "mei", "data.txt"); !errors.Is(err, shared.ErrForbidden) {
		t.Fatalf("unshared read = %v", err)
	}
}

func TestTraversalAndSymlinkAreRejected(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "leak.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	manager := shared.New()
	folder, _ := manager.Add("admin", "", dir, shared.ProviderLocal)
	for _, name := range []string{"../secret.txt", "/etc/passwd", "nested/../ok.txt", "leak.txt"} {
		if _, err := manager.ReadFile(folder.ID, "admin", name); err == nil {
			t.Fatalf("unsafe path %q was accepted", name)
		}
	}
}

func TestPermissionRevokeAndDelete(t *testing.T) {
	manager := shared.New()
	folder, _ := manager.Add("admin", "Local", t.TempDir(), shared.ProviderLocal)
	if _, err := manager.SetPermission(folder.ID, "lin", shared.PermissionWrite); err != nil {
		t.Fatal(err)
	}
	if !manager.CanAccess(folder.ID, "lin") {
		t.Fatal("write grant should grant access")
	}
	if _, err := manager.SetPermission(folder.ID, "lin", ""); err != nil {
		t.Fatal(err)
	}
	if manager.CanAccess(folder.ID, "lin") {
		t.Fatal("revoke failed")
	}
	if err := manager.Delete(folder.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Get(folder.ID); ok {
		t.Fatal("folder still exists")
	}
}

func TestRootAndUserAllocation(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "CoShareLAB")
	manager := shared.New()
	root, err := manager.SetRoot(rootPath, shared.ProviderGDrive)
	if err != nil || root.Path == "" {
		t.Fatalf("set root: %v %+v", err, root)
	}
	if _, err := os.Stat(rootPath); err != nil {
		t.Fatalf("root not created: %v", err)
	}

	folder, err := manager.Allocate("lin", "")
	if err != nil {
		t.Fatalf("allocate: %v", err)
	}
	if folder.ACL["lin"] != shared.PermissionWrite {
		t.Fatalf("acl = %+v", folder.ACL)
	}
	if want := filepath.Join(rootPath, "lin"); folder.Path != want {
		t.Fatalf("path = %q want %q", folder.Path, want)
	}
	if _, err := os.Stat(folder.Path); err != nil {
		t.Fatalf("user directory not created: %v", err)
	}
	again, err := manager.Allocate("lin", "")
	if err != nil || again.ID != folder.ID {
		t.Fatalf("duplicate allocation = %+v %v", again, err)
	}
	if dirs := manager.RootDirectories(); len(dirs) != 1 || dirs[0] != "lin" {
		t.Fatalf("root dirs = %+v", dirs)
	}
	if _, err := manager.Allocate("mei", "../escape"); err == nil {
		t.Fatal("unsafe allocation accepted")
	}
}

func TestAllocateRequiresRoot(t *testing.T) {
	if _, err := shared.New().Allocate("lin", ""); err == nil {
		t.Fatal("allocation without root must fail")
	}
}
