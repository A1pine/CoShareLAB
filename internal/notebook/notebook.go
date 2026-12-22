// Package notebook provides project-scoped Jupyter notebooks with a real
// Colab CLI kernel. A running notebook holds project credits, cell execution is
// billed by the minute, and stopping releases the unused hold.
package notebook

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/ledger"
	"github.com/cosharelab/cosharelab/internal/shared"
)

// States of a notebook kernel.
const (
	StateClosed   = "closed"
	StateStarting = "starting"
	StateRunning  = "running"
	StateError    = "error"
	StateStopped  = "stopped"
)

// Sentinel errors.
var (
	ErrNotFound   = errors.New("notebook: not found")
	ErrNotRunning = errors.New("notebook: kernel is not running")
	ErrRunning    = errors.New("notebook: kernel is already running")
	ErrBudget     = errors.New("notebook: insufficient credits")
	ErrKernel     = errors.New("notebook: kernel operation failed")
	ErrImport     = errors.New("notebook: import failed")
)

// Cell is one notebook cell.
type Cell struct {
	Type    string   `json:"type"`
	Source  string   `json:"source"`
	Outputs []string `json:"outputs,omitempty"`
}

// Notebook is one uploaded or created notebook.
type Notebook struct {
	ID                string     `json:"id"`
	ProjectID         string     `json:"projectId"`
	OwnerID           string     `json:"ownerId"`
	Name              string     `json:"name"`
	Cells             []Cell     `json:"cells"`
	GPU               string     `json:"gpu"`
	MaxRuntimeMinutes int        `json:"maxRuntimeMinutes"`
	MaxCredits        float64    `json:"maxCredits"`
	State             string     `json:"state"`
	SessionName       string     `json:"sessionName,omitempty"`
	StartedAt         *time.Time `json:"startedAt,omitempty"`
	LastBilledAt      *time.Time `json:"lastBilledAt,omitempty"`
	SpentCredits      float64    `json:"spentCredits"`
	HoldCredits       float64    `json:"holdCredits"`
	ImportedFiles     []string   `json:"importedFiles,omitempty"`
	LastError         string     `json:"lastError,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
}

// Clone deep-copies a notebook.
func (n *Notebook) Clone() *Notebook {
	clone := *n
	clone.Cells = make([]Cell, len(n.Cells))
	for i, cell := range n.Cells {
		clone.Cells[i] = cell
		clone.Cells[i].Outputs = append([]string(nil), cell.Outputs...)
	}
	clone.ImportedFiles = append([]string(nil), n.ImportedFiles...)
	if n.StartedAt != nil {
		at := *n.StartedAt
		clone.StartedAt = &at
	}
	if n.LastBilledAt != nil {
		at := *n.LastBilledAt
		clone.LastBilledAt = &at
	}
	return &clone
}

// Kernel is the remote execution port. The official CLI adapter implements it.
type Kernel interface {
	StartSession(ctx context.Context, gpu, name string) error
	StopSession(ctx context.Context, name string) error
	ExecFile(ctx context.Context, name, path string) (string, error)
	UploadFile(ctx context.Context, name, localPath, remotePath string) error
}

// Config wires the manager.
type Config struct {
	Ledger  *ledger.Service
	Catalog *domain.Catalog
	Kernel  Kernel
	Shared  *shared.Manager
	Clock   func() time.Time
}

// Manager owns notebooks and their kernel lifecycle.
type Manager struct {
	mu        sync.RWMutex
	notebooks map[string]*notebookEntry
	ledger    *ledger.Service
	catalog   *domain.Catalog
	kernel    Kernel
	shared    *shared.Manager
	now       func() time.Time
}

// notebookEntry carries one notebook's own lock. Kernel calls can block for
// minutes, so they must never hold a manager-wide lock that would stall every
// other notebook and the billing sweep.
type notebookEntry struct {
	mu   sync.Mutex
	book *Notebook
}

// New builds the notebook manager.
func New(cfg Config) *Manager {
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.Catalog == nil {
		cfg.Catalog = domain.DefaultCatalog()
	}
	return &Manager{
		notebooks: make(map[string]*notebookEntry), ledger: cfg.Ledger, catalog: cfg.Catalog,
		kernel: cfg.Kernel, shared: cfg.Shared, now: cfg.Clock,
	}
}

func (m *Manager) lockExisting(id string) (*notebookEntry, bool) {
	m.mu.RLock()
	entry, ok := m.notebooks[id]
	m.mu.RUnlock()
	if !ok {
		return nil, false
	}
	entry.mu.Lock()
	m.mu.RLock()
	current, ok := m.notebooks[id]
	m.mu.RUnlock()
	if !ok || current != entry {
		entry.mu.Unlock()
		return nil, false
	}
	return entry, true
}

// Create registers a notebook. The API has already checked project access.
func (m *Manager) Create(projectID, ownerID, name string, cells []Cell) (*Notebook, error) {
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(ownerID) == "" {
		return nil, fmt.Errorf("notebook: project and owner are required")
	}
	if len(cells) == 0 {
		cells = []Cell{{Type: "code", Source: "print('Hello from CoShareLAB')"}}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Untitled notebook"
	}
	id := "nb_" + randomHex(8)
	now := m.now()
	notebook := &Notebook{
		ID: id, ProjectID: projectID, OwnerID: ownerID, Name: name,
		Cells: trimCells(cells), GPU: "T4", MaxRuntimeMinutes: 30, MaxCredits: 5,
		State: StateClosed, CreatedAt: now, UpdatedAt: now,
	}
	m.mu.Lock()
	m.notebooks[id] = &notebookEntry{book: notebook}
	m.mu.Unlock()
	return notebook.Clone(), nil
}

// List returns project notebooks, newest first.
func (m *Manager) List(projectID string) []*Notebook {
	out := make([]*Notebook, 0)
	if projectID == "" {
		return out
	}
	m.mu.RLock()
	entries := make([]*notebookEntry, 0, len(m.notebooks))
	for _, entry := range m.notebooks {
		entries = append(entries, entry)
	}
	m.mu.RUnlock()
	for _, entry := range entries {
		entry.mu.Lock()
		m.mu.RLock()
		current, ok := m.notebooks[entry.book.ID]
		m.mu.RUnlock()
		if ok && current == entry && entry.book.ProjectID == projectID {
			out = append(out, entry.book.Clone())
		}
		entry.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

// Get returns one notebook.
func (m *Manager) Get(id string) (*Notebook, error) {
	entry, ok := m.lockExisting(id)
	if !ok {
		return nil, ErrNotFound
	}
	defer entry.mu.Unlock()
	return entry.book.Clone(), nil
}

// Update saves name/cells/limits while preserving runtime state.
func (m *Manager) Update(id, name string, cells []Cell, gpu string, maxRuntime int, maxCredits float64) (*Notebook, error) {
	entry, ok := m.lockExisting(id)
	if !ok {
		return nil, ErrNotFound
	}
	defer entry.mu.Unlock()
	notebook := entry.book
	newName := notebook.Name
	if strings.TrimSpace(name) != "" {
		newName = strings.TrimSpace(name)
	}
	newGPU := notebook.GPU
	if gpu != "" {
		normalized := strings.ToUpper(strings.TrimSpace(gpu))
		if _, ok := m.catalog.GPU(domain.GPUModel(normalized)); !ok {
			return nil, fmt.Errorf("notebook: unsupported GPU")
		}
		newGPU = normalized
	}
	newRuntime := notebook.MaxRuntimeMinutes
	if maxRuntime > 0 && maxRuntime <= 480 {
		newRuntime = maxRuntime
	}
	newCredits := notebook.MaxCredits
	if maxCredits > 0 {
		newCredits = maxCredits
	}
	// Rate and budget decide billing. Changing them under a live kernel would
	// let an expensive real session be re-priced as a cheaper GPU.
	if notebook.State == StateRunning || notebook.State == StateStarting {
		if newGPU != notebook.GPU || newRuntime != notebook.MaxRuntimeMinutes ||
			newCredits != notebook.MaxCredits {
			return nil, fmt.Errorf("%w: GPU, runtime and credit limits are locked while the kernel is active", ErrRunning)
		}
	}
	notebook.Name = newName
	if cells != nil {
		notebook.Cells = trimCells(cells)
	}
	notebook.GPU = newGPU
	notebook.MaxRuntimeMinutes = newRuntime
	notebook.MaxCredits = newCredits
	notebook.UpdatedAt = m.now()
	return notebook.Clone(), nil
}

// Delete stops a running kernel and removes the notebook.
func (m *Manager) Delete(ctx context.Context, id string) error {
	entry, ok := m.lockExisting(id)
	if !ok {
		return ErrNotFound
	}
	defer entry.mu.Unlock()
	notebook := entry.book
	if notebook.SessionName != "" {
		if err := m.kernel.StopSession(ctx, notebook.SessionName); err != nil {
			notebook.LastError = err.Error()
			notebook.UpdatedAt = m.now()
			return fmt.Errorf("%w: %v", ErrKernel, err)
		}
		m.release(notebook, "notebook deleted")
		notebook.SessionName = ""
	}
	m.mu.Lock()
	if current, ok := m.notebooks[id]; ok && current == entry {
		delete(m.notebooks, id)
	}
	m.mu.Unlock()
	return nil
}

// Start reserves credits and creates a persistent real Colab session.
func (m *Manager) Start(ctx context.Context, id string) (*Notebook, error) {
	entry, ok := m.lockExisting(id)
	if !ok {
		return nil, ErrNotFound
	}
	defer entry.mu.Unlock()
	notebook := entry.book
	if notebook.State == StateRunning {
		return nil, ErrRunning
	}
	if notebook.SessionName != "" && notebook.State != StateRunning {
		_ = m.kernel.StopSession(ctx, notebook.SessionName)
		notebook.SessionName = ""
	}
	spec, ok := m.catalog.GPU(domain.GPUModel(notebook.GPU))
	if !ok {
		return nil, fmt.Errorf("notebook: unsupported GPU")
	}
	hold := round3(float64(notebook.MaxRuntimeMinutes)*spec.RatePerMinute + 1)
	if hold > notebook.MaxCredits {
		hold = notebook.MaxCredits
	}
	if hold <= 0 {
		return nil, ErrBudget
	}
	if _, err := m.ledger.Hold(notebook.ProjectID, notebook.ID, hold, "notebook kernel", m.now()); err != nil {
		return nil, ErrBudget
	}
	notebook.State = StateStarting
	notebook.HoldCredits = hold
	notebook.SpentCredits = 0
	notebook.LastError = ""
	notebook.SessionName = "nb-" + strings.TrimPrefix(notebook.ID, "nb_")[:8]
	if err := m.kernel.StartSession(ctx, notebook.GPU, notebook.SessionName); err != nil {
		_, _ = m.ledger.Release(notebook.ProjectID, notebook.ID, hold, "notebook start failed", m.now())
		// A failed start may still have created a partially provisioned remote
		// session; try to stop it so it cannot outlive the control-plane record.
		_ = m.kernel.StopSession(ctx, notebook.SessionName)
		notebook.HoldCredits = 0
		notebook.SessionName = ""
		notebook.State = StateError
		notebook.LastError = err.Error()
		return nil, fmt.Errorf("%w: %v", ErrKernel, err)
	}
	now := m.now()
	notebook.State = StateRunning
	notebook.StartedAt = &now
	notebook.LastBilledAt = &now
	notebook.UpdatedAt = now
	return notebook.Clone(), nil
}

// Stop bills the final usage, stops the remote session and releases the hold.
func (m *Manager) Stop(ctx context.Context, id string) (*Notebook, error) {
	entry, ok := m.lockExisting(id)
	if !ok {
		return nil, ErrNotFound
	}
	defer entry.mu.Unlock()
	notebook := entry.book
	if notebook.State != StateRunning {
		return notebook.Clone(), nil
	}
	m.billLocked(notebook)
	if notebook.SessionName != "" {
		if err := m.kernel.StopSession(ctx, notebook.SessionName); err != nil {
			notebook.LastError = err.Error()
			notebook.UpdatedAt = m.now()
			return notebook.Clone(), fmt.Errorf("%w: %v", ErrKernel, err)
		}
	}
	m.release(notebook, "notebook stopped")
	notebook.State = StateStopped
	notebook.SessionName = ""
	notebook.UpdatedAt = m.now()
	return notebook.Clone(), nil
}

// RunCell executes one code cell in the running kernel and stores its output.
func (m *Manager) RunCell(ctx context.Context, id string, index int) (*Notebook, error) {
	entry, ok := m.lockExisting(id)
	if !ok {
		return nil, ErrNotFound
	}
	defer entry.mu.Unlock()
	notebook := entry.book
	if notebook.State != StateRunning || notebook.SessionName == "" {
		return nil, ErrNotRunning
	}
	if index < 0 || index >= len(notebook.Cells) {
		return nil, fmt.Errorf("notebook: cell index out of range")
	}
	cell := &notebook.Cells[index]
	if cell.Type == "markdown" {
		return notebook.Clone(), nil
	}
	m.billLocked(notebook)
	runCtx, cancel, ok := m.cellContext(ctx, notebook)
	if !ok {
		notebook.LastError = "credit budget exhausted"
		notebook.UpdatedAt = m.now()
		return notebook.Clone(), ErrBudget
	}
	defer cancel()
	output, err := m.execCell(runCtx, notebook, cell.Source)
	cell.Outputs = []string{output}
	notebook.UpdatedAt = m.now()
	if err != nil {
		notebook.LastError = err.Error()
		return notebook.Clone(), fmt.Errorf("%w: %v", ErrKernel, err)
	}
	notebook.LastError = ""
	return notebook.Clone(), nil
}

// RunAll executes every code cell sequentially, billing between cells.
func (m *Manager) RunAll(ctx context.Context, id string) (*Notebook, error) {
	entry, ok := m.lockExisting(id)
	if !ok {
		return nil, ErrNotFound
	}
	defer entry.mu.Unlock()
	notebook := entry.book
	if notebook.State != StateRunning || notebook.SessionName == "" {
		return nil, ErrNotRunning
	}
	for i := range notebook.Cells {
		if notebook.Cells[i].Type == "markdown" {
			continue
		}
		m.billLocked(notebook)
		runCtx, cancel, ok := m.cellContext(ctx, notebook)
		if !ok {
			notebook.LastError = "credit budget exhausted"
			break
		}
		output, err := m.execCell(runCtx, notebook, notebook.Cells[i].Source)
		cancel()
		notebook.Cells[i].Outputs = []string{output}
		notebook.UpdatedAt = m.now()
		if err != nil {
			notebook.LastError = err.Error()
			break
		}
	}
	return notebook.Clone(), nil
}

// Import copies an ACL-controlled shared file into the running session.
func (m *Manager) Import(ctx context.Context, id, folderID, userID, fileName string) (*Notebook, error) {
	entry, ok := m.lockExisting(id)
	if !ok {
		return nil, ErrNotFound
	}
	defer entry.mu.Unlock()
	notebook := entry.book
	if notebook.State != StateRunning || notebook.SessionName == "" {
		return nil, ErrNotRunning
	}
	if m.shared == nil {
		return nil, ErrImport
	}
	data, err := m.shared.ReadFile(folderID, userID, fileName)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrImport, err)
	}
	temp, err := os.CreateTemp("", "coshare-import-*")
	if err != nil {
		return nil, err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return nil, err
	}
	temp.Close()
	remote := "/content/" + filepath.Base(fileName)
	if err := m.kernel.UploadFile(ctx, notebook.SessionName, tempName, remote); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrImport, err)
	}
	found := false
	for _, existing := range notebook.ImportedFiles {
		if existing == remote {
			found = true
		}
	}
	if !found {
		notebook.ImportedFiles = append(notebook.ImportedFiles, remote)
	}
	notebook.UpdatedAt = m.now()
	return notebook.Clone(), nil
}

// StopAll terminates every running notebook (used on shutdown).
func (m *Manager) StopAll(ctx context.Context) {
	m.mu.RLock()
	ids := make([]string, 0, len(m.notebooks))
	for id := range m.notebooks {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		_, _ = m.Stop(ctx, id)
	}
}

// Tick bills running notebooks and enforces runtime/budget limits.
func (m *Manager) Tick(ctx context.Context) {
	m.mu.RLock()
	entries := make(map[string]*notebookEntry, len(m.notebooks))
	for id, entry := range m.notebooks {
		entries[id] = entry
	}
	m.mu.RUnlock()

	var group sync.WaitGroup
	for id, entry := range entries {
		// A notebook busy with a kernel call is skipped for this sweep rather
		// than queued: its next successful sweep bills the full elapsed time
		// from LastBilledAt. This keeps other notebooks' billing on schedule.
		if !entry.mu.TryLock() {
			continue
		}
		m.mu.RLock()
		current, ok := m.notebooks[id]
		m.mu.RUnlock()
		if !ok || current != entry {
			entry.mu.Unlock()
			continue
		}
		group.Add(1)
		go func(entry *notebookEntry) {
			defer group.Done()
			defer entry.mu.Unlock()
			m.tickLocked(ctx, entry.book)
		}(entry)
	}
	group.Wait()
}

func (m *Manager) tickLocked(ctx context.Context, notebook *Notebook) {
	if notebook.State != StateRunning {
		return
	}
	m.billLocked(notebook)
	if notebook.HoldCredits <= 0 || notebook.SpentCredits >= notebook.MaxCredits ||
		(notebook.StartedAt != nil && m.now().Sub(*notebook.StartedAt).Minutes() >= float64(notebook.MaxRuntimeMinutes)) {
		if notebook.SessionName != "" {
			if err := m.kernel.StopSession(ctx, notebook.SessionName); err != nil {
				notebook.LastError = err.Error()
				notebook.UpdatedAt = m.now()
				return
			}
		}
		m.release(notebook, "notebook limit reached")
		notebook.State = StateStopped
		notebook.SessionName = ""
		notebook.UpdatedAt = m.now()
	}
}

// cellContext bounds one cell execution by the remaining credit hold, the
// MaxCredits cap and the remaining wall-clock runtime. The CLI bridge stops the
// local command when the deadline fires; the next billing tick also tries to
// stop the remote kernel if the hold is exhausted.
func (m *Manager) cellContext(ctx context.Context, notebook *Notebook) (context.Context, context.CancelFunc, bool) {
	if notebook.HoldCredits <= 0 {
		return nil, nil, false
	}
	spec, ok := m.catalog.GPU(domain.GPUModel(notebook.GPU))
	if !ok || spec.RatePerMinute <= 0 {
		return nil, nil, false
	}
	credits := notebook.HoldCredits
	if remaining := notebook.MaxCredits - notebook.SpentCredits; remaining < credits {
		credits = remaining
	}
	if credits <= 0 {
		return nil, nil, false
	}
	minutes := credits / spec.RatePerMinute
	if notebook.StartedAt != nil {
		runtime := float64(notebook.MaxRuntimeMinutes) - m.now().Sub(*notebook.StartedAt).Minutes()
		if runtime < minutes {
			minutes = runtime
		}
	}
	if minutes <= 0 {
		return nil, nil, false
	}
	duration := time.Duration(minutes * float64(time.Minute))
	if duration <= 0 {
		return nil, nil, false
	}
	runCtx, cancel := context.WithTimeout(ctx, duration)
	return runCtx, cancel, true
}

func (m *Manager) billLocked(notebook *Notebook) {
	if notebook.LastBilledAt == nil || notebook.HoldCredits <= 0 {
		return
	}
	now := m.now()
	minutes := now.Sub(*notebook.LastBilledAt).Minutes()
	if minutes <= 0 {
		return
	}
	spec, ok := m.catalog.GPU(domain.GPUModel(notebook.GPU))
	if !ok {
		return
	}
	charge := spec.RatePerMinute * minutes
	if charge > notebook.HoldCredits {
		charge = notebook.HoldCredits
	}
	if remaining := notebook.MaxCredits - notebook.SpentCredits; charge > remaining {
		charge = remaining
	}
	charge = round3(charge)
	if charge > 0 {
		if _, err := m.ledger.Capture(notebook.ProjectID, notebook.ID, charge, "notebook runtime", now); err == nil {
			notebook.SpentCredits = round3(notebook.SpentCredits + charge)
			notebook.HoldCredits = round3(notebook.HoldCredits - charge)
		}
	}
	notebook.LastBilledAt = &now
}

func (m *Manager) release(notebook *Notebook, reason string) {
	if notebook.HoldCredits <= 0 {
		notebook.HoldCredits = 0
		return
	}
	if _, err := m.ledger.Release(notebook.ProjectID, notebook.ID, notebook.HoldCredits, reason, m.now()); err == nil {
		notebook.HoldCredits = 0
	}
}

func (m *Manager) execCell(ctx context.Context, notebook *Notebook, source string) (string, error) {
	file, err := os.CreateTemp("", "coshare-cell-*.py")
	if err != nil {
		return "", err
	}
	name := file.Name()
	defer os.Remove(name)
	if _, err := file.WriteString(source + "\n"); err != nil {
		file.Close()
		return "", err
	}
	file.Close()
	return m.kernel.ExecFile(ctx, notebook.SessionName, name)
}

func trimCells(cells []Cell) []Cell {
	out := make([]Cell, 0, len(cells))
	for _, cell := range cells {
		if cell.Type != "markdown" && cell.Type != "code" {
			cell.Type = "code"
		}
		cell.Source = strings.TrimRight(cell.Source, "\n")
		out = append(out, cell)
	}
	return out
}

func randomHex(size int) string {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(raw)
}

func round3(value float64) float64 {
	return float64(int64(value*1000+0.5)) / 1000
}
