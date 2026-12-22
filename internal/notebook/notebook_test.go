package notebook_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/notebook"
	"github.com/cosharelab/cosharelab/internal/shared"
)

type fakeKernel struct {
	execs   []string
	uploads []string
	stopped []string
}

func (f *fakeKernel) StartSession(context.Context, string, string) error { return nil }
func (f *fakeKernel) StopSession(_ context.Context, name string) error {
	f.stopped = append(f.stopped, name)
	return nil
}
func (f *fakeKernel) ExecFile(_ context.Context, _ string, path string) (string, error) {
	f.execs = append(f.execs, path)
	return "ok from cell", nil
}
func (f *fakeKernel) UploadFile(_ context.Context, _ string, local, remote string) error {
	f.uploads = append(f.uploads, local+"->"+remote)
	return nil
}

func TestNotebookLifecycleBillsCredits(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	wallet := ledger.New()
	if _, err := wallet.Grant("proj_1", 10, "seed", now); err != nil {
		t.Fatal(err)
	}
	kernel := &fakeKernel{}
	manager := notebook.New(notebook.Config{
		Ledger: wallet, Catalog: domain.DefaultCatalog(), Kernel: kernel,
		Clock: func() time.Time { return now },
	})
	book, err := manager.Create("proj_1", "lin", "Notebook", []notebook.Cell{{Type: "code", Source: "print(1)"}})
	if err != nil {
		t.Fatal(err)
	}

	started, err := manager.Start(context.Background(), book.ID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.State != notebook.StateRunning || started.HoldCredits <= 0 {
		t.Fatalf("started = %+v", started)
	}
	before, _ := wallet.Wallet("proj_1")
	if before.Reserved != started.HoldCredits {
		t.Fatalf("wallet = %+v hold = %v", before, started.HoldCredits)
	}

	now = now.Add(2 * time.Minute)
	manager.Tick(context.Background())
	afterTick, _ := manager.Get(book.ID)
	if afterTick.SpentCredits <= 0 {
		t.Fatalf("tick did not bill: %+v", afterTick)
	}
	walletAfter, _ := wallet.Wallet("proj_1")
	if walletAfter.Spent != afterTick.SpentCredits {
		t.Fatalf("wallet spent = %v notebook = %v", walletAfter.Spent, afterTick.SpentCredits)
	}

	run, err := manager.RunCell(context.Background(), book.ID, 0)
	if err != nil {
		t.Fatalf("run cell: %v", err)
	}
	if len(run.Cells[0].Outputs) != 1 || run.Cells[0].Outputs[0] != "ok from cell" {
		t.Fatalf("outputs = %+v", run.Cells[0].Outputs)
	}
	if len(kernel.execs) != 1 {
		t.Fatalf("kernel execs = %+v", kernel.execs)
	}

	stopped, err := manager.Stop(context.Background(), book.ID)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stopped.State != notebook.StateStopped || stopped.HoldCredits != 0 {
		t.Fatalf("stopped = %+v", stopped)
	}
	if len(kernel.stopped) != 1 || kernel.stopped[0] != started.SessionName {
		t.Fatalf("kernel stops = %+v", kernel.stopped)
	}
	final, _ := wallet.Wallet("proj_1")
	if final.Reserved != 0 || final.Spent != stopped.SpentCredits {
		t.Fatalf("final wallet = %+v", final)
	}
	if err := wallet.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
}

func TestNotebookBudgetAndImportPermissions(t *testing.T) {
	now := time.Now()
	wallet := ledger.New()
	manager := notebook.New(notebook.Config{
		Ledger: wallet, Catalog: domain.DefaultCatalog(), Kernel: &fakeKernel{},
		Clock: func() time.Time { return now },
	})
	book, _ := manager.Create("proj_1", "lin", "", nil)
	if _, err := manager.Start(context.Background(), book.ID); !errors.Is(err, notebook.ErrBudget) {
		t.Fatalf("empty wallet start = %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte("shared"), 0o644); err != nil {
		t.Fatal(err)
	}
	sharedManager := shared.New()
	folder, _ := sharedManager.Add("admin", "Shared", dir, shared.ProviderLocal)
	if _, err := sharedManager.SetPermission(folder.ID, "lin", shared.PermissionRead); err != nil {
		t.Fatal(err)
	}
	withImport := notebook.New(notebook.Config{
		Ledger: wallet, Catalog: domain.DefaultCatalog(), Kernel: &fakeKernel{},
		Shared: sharedManager, Clock: func() time.Time { return now },
	})
	book2, _ := withImport.Create("proj_1", "lin", "", nil)
	if _, err := wallet.Grant("proj_1", 10, "seed", now); err != nil {
		t.Fatal(err)
	}
	if _, err := withImport.Start(context.Background(), book2.ID); err != nil {
		t.Fatal(err)
	}
	imported, err := withImport.Import(context.Background(), book2.ID, folder.ID, "lin", "data.txt")
	if err != nil || len(imported.ImportedFiles) != 1 {
		t.Fatalf("import = %+v %v", imported, err)
	}
	if _, err := withImport.Import(context.Background(), book2.ID, folder.ID, "mei", "data.txt"); !errors.Is(err, notebook.ErrImport) {
		t.Fatalf("unauthorized import = %v", err)
	}
}

type stopFailKernel struct {
	fakeKernel
}

func (f *stopFailKernel) StopSession(context.Context, string) error {
	return errors.New("stop failed")
}

func TestDeleteReleasesManagerLockWhenKernelStopFails(t *testing.T) {
	now := time.Now()
	wallet := ledger.New()
	if _, err := wallet.Grant("proj_1", 10, "seed", now); err != nil {
		t.Fatal(err)
	}
	manager := notebook.New(notebook.Config{
		Ledger: wallet, Catalog: domain.DefaultCatalog(), Kernel: &stopFailKernel{},
		Clock: func() time.Time { return now },
	})
	book, err := manager.Create("proj_1", "lin", "Notebook", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(context.Background(), book.ID); err != nil {
		t.Fatal(err)
	}
	if err := manager.Delete(context.Background(), book.ID); !errors.Is(err, notebook.ErrKernel) {
		t.Fatalf("delete with failing kernel = %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := manager.Get(book.ID)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("get after failed delete = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("notebook manager lock leaked after a failed delete")
	}
}

func TestUpdateLocksRuntimeConfigWhileRunning(t *testing.T) {
	now := time.Now()
	wallet := ledger.New()
	if _, err := wallet.Grant("proj_1", 100, "seed", now); err != nil {
		t.Fatal(err)
	}
	manager := notebook.New(notebook.Config{
		Ledger: wallet, Catalog: domain.DefaultCatalog(), Kernel: &fakeKernel{},
		Clock: func() time.Time { return now },
	})
	book, err := manager.Create("proj_1", "lin", "Notebook", nil)
	if err != nil {
		t.Fatal(err)
	}
	book, err = manager.Update(book.ID, book.Name, book.Cells, "A100", 30, 5)
	if err != nil {
		t.Fatalf("pre-start GPU update: %v", err)
	}
	if _, err := manager.Start(context.Background(), book.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Update(book.ID, "ShouldNotApply", book.Cells, "T4", 30, 5); !errors.Is(err, notebook.ErrRunning) {
		t.Fatalf("GPU change while running = %v, want ErrRunning", err)
	}
	renamed, err := manager.Update(book.ID, "Renamed", book.Cells, "A100", 30, 5)
	if err != nil || renamed.Name != "Renamed" {
		t.Fatalf("renaming a running notebook = %+v, %v", renamed, err)
	}
	if _, err := manager.Update(book.ID, "AlsoShouldNotApply", book.Cells, "A100", 30, 6); !errors.Is(err, notebook.ErrRunning) {
		t.Fatalf("credit-limit change while running = %v, want ErrRunning", err)
	}
	current, err := manager.Get(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Name != "Renamed" || current.GPU != "A100" || current.MaxCredits != 5 {
		t.Fatalf("rejected update mutated the notebook: %+v", current)
	}
}
