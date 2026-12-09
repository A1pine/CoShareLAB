// Package ledger implements the append-only credit wallet. Every movement is
// recorded before the in-memory balance is considered authoritative, so a
// dispute can always be reconstructed from entries.
package ledger

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
)

// Kind enumerates the only legal credit movements.
type Kind string

const (
	KindGrant   Kind = "GRANT"   // platform or admin adds credits
	KindDebit   Kind = "DEBIT"   // admin withdraws unallocated credits
	KindHold    Kind = "HOLD"    // submission reserves budget
	KindRelease Kind = "RELEASE" // unused hold returns to available
	KindCapture Kind = "CAPTURE" // hold converts into spend
	KindRefund  Kind = "REFUND"  // spend returns to available (correction)
)

// Sentinel errors. Transport layers map these onto user actions.
var (
	ErrInsufficientCredits = errors.New("ledger: insufficient available credits")
	ErrReservedExceeded    = errors.New("ledger: amount exceeds reserved credits")
	ErrSpentExceeded       = errors.New("ledger: amount exceeds spent credits")
	ErrInvalidAmount       = errors.New("ledger: amount must be positive and finite")
	ErrUnknownWallet       = errors.New("ledger: unknown wallet")
)

// Wallet is the current balance of one project.
type Wallet struct {
	ProjectID string  `json:"projectId"`
	Granted   float64 `json:"granted"`
	Available float64 `json:"available"`
	Reserved  float64 `json:"reserved"`
	Spent     float64 `json:"spent"`
}

// Entry is one immutable movement. Balances are snapshotted after the fact so
// the table reads correctly without replay.
type Entry struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId"`
	JobID     string    `json:"jobId,omitempty"`
	Kind      Kind      `json:"kind"`
	Amount    float64   `json:"amount"`
	Available float64   `json:"available"`
	Reserved  float64   `json:"reserved"`
	Spent     float64   `json:"spent"`
	NoteKey   string    `json:"noteKey,omitempty"`
	Note      string    `json:"note,omitempty"`
	At        time.Time `json:"at"`
}

// Service owns all wallets. A single lock is sufficient because credit moves
// are tiny, ordered and must never interleave.
type Service struct {
	mu      sync.Mutex
	wallets map[string]*Wallet
	entries []Entry
}

// New returns an empty ledger.
func New() *Service {
	return &Service{wallets: make(map[string]*Wallet)}
}

// Grant creates or tops up a wallet.
func (s *Service) Grant(projectID string, amount float64, note string, at time.Time) (Entry, error) {
	if err := validateAmount(amount); err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet := s.walletLocked(projectID)
	wallet.Granted = round3(wallet.Granted + amount)
	wallet.Available = round3(wallet.Available + amount)
	return s.appendLocked(wallet, "", KindGrant, amount, note, at), nil
}

// Adjust adds or removes unallocated credits. Positive amounts are grants;
// negative amounts withdraw available credits without touching reserved/spend.
func (s *Service) Adjust(projectID string, delta float64, note string, at time.Time) (Entry, error) {
	if delta == 0 || math.IsNaN(delta) || math.IsInf(delta, 0) {
		return Entry{}, ErrInvalidAmount
	}
	if delta > 0 {
		return s.Grant(projectID, delta, note, at)
	}
	amount := round3(-delta)
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet, ok := s.wallets[projectID]
	if !ok {
		return Entry{}, ErrUnknownWallet
	}
	if wallet.Available+1e-9 < amount {
		return Entry{}, ErrInsufficientCredits
	}
	wallet.Available = round3(wallet.Available - amount)
	wallet.Granted = round3(wallet.Granted - amount)
	return s.appendLocked(wallet, "", KindDebit, amount, note, at), nil
}

// Hold moves available credits into reserved for a job. It fails rather than
// overdrawing, which is what puts a job into WAITING_BUDGET.
func (s *Service) Hold(projectID, jobID string, amount float64, note string, at time.Time) (Entry, error) {
	if err := validateAmount(amount); err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet, ok := s.wallets[projectID]
	if !ok {
		return Entry{}, ErrUnknownWallet
	}
	if wallet.Available+1e-9 < amount {
		return Entry{}, ErrInsufficientCredits
	}
	wallet.Available = round3(wallet.Available - amount)
	wallet.Reserved = round3(wallet.Reserved + amount)
	return s.appendLocked(wallet, jobID, KindHold, amount, note, at), nil
}

// Release returns an unused hold to available.
func (s *Service) Release(projectID, jobID string, amount float64, note string, at time.Time) (Entry, error) {
	if err := validateAmount(amount); err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet, ok := s.wallets[projectID]
	if !ok {
		return Entry{}, ErrUnknownWallet
	}
	if wallet.Reserved+1e-9 < amount {
		return Entry{}, ErrReservedExceeded
	}
	wallet.Reserved = round3(wallet.Reserved - amount)
	wallet.Available = round3(wallet.Available + amount)
	return s.appendLocked(wallet, jobID, KindRelease, amount, note, at), nil
}

// Capture turns reserved credits into spend as the job runs.
func (s *Service) Capture(projectID, jobID string, amount float64, note string, at time.Time) (Entry, error) {
	if err := validateAmount(amount); err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet, ok := s.wallets[projectID]
	if !ok {
		return Entry{}, ErrUnknownWallet
	}
	if wallet.Reserved+1e-9 < amount {
		return Entry{}, ErrReservedExceeded
	}
	wallet.Reserved = round3(wallet.Reserved - amount)
	wallet.Spent = round3(wallet.Spent + amount)
	return s.appendLocked(wallet, jobID, KindCapture, amount, note, at), nil
}

// Refund returns spend to available, used for billing corrections.
func (s *Service) Refund(projectID, jobID string, amount float64, note string, at time.Time) (Entry, error) {
	if err := validateAmount(amount); err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet, ok := s.wallets[projectID]
	if !ok {
		return Entry{}, ErrUnknownWallet
	}
	if wallet.Spent+1e-9 < amount {
		return Entry{}, ErrSpentExceeded
	}
	wallet.Spent = round3(wallet.Spent - amount)
	wallet.Available = round3(wallet.Available + amount)
	return s.appendLocked(wallet, jobID, KindRefund, amount, note, at), nil
}

// Wallet returns a copy of the current balance.
func (s *Service) Wallet(projectID string) (Wallet, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet, ok := s.wallets[projectID]
	if !ok {
		return Wallet{}, false
	}
	return *wallet, true
}

// Wallets returns every wallet, sorted by project for stable output.
func (s *Service) Wallets() []Wallet {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Wallet, 0, len(s.wallets))
	for _, wallet := range s.wallets {
		out = append(out, *wallet)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectID < out[j].ProjectID })
	return out
}

// Entries returns the newest entries first, optionally filtered by project.
func (s *Service) Entries(projectID string, limit int) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.entries))
	for i := len(s.entries) - 1; i >= 0; i-- {
		entry := s.entries[i]
		if projectID != "" && entry.ProjectID != projectID {
			continue
		}
		out = append(out, entry)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// ReservedForJob computes the outstanding hold of one job from the ledger
// itself. It is used by reconciliation and by the cancel path.
func (s *Service) ReservedForJob(jobID string) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var reserved float64
	for _, entry := range s.entries {
		if entry.JobID != jobID {
			continue
		}
		switch entry.Kind {
		case KindHold:
			reserved += entry.Amount
		case KindRelease, KindCapture:
			reserved -= entry.Amount
		}
	}
	return round3(reserved)
}

// Reconcile verifies the wallet invariant and that entries replay to the same
// balances. It is cheap enough to run in tests and on every admin refresh.
func (s *Service) Reconcile() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for projectID, wallet := range s.wallets {
		if wallet.Available < -1e-9 || wallet.Reserved < -1e-9 || wallet.Spent < -1e-9 {
			return fmt.Errorf("ledger: negative balance for %s: %+v", projectID, wallet)
		}
		if math.Abs(wallet.Available+wallet.Reserved+wallet.Spent-wallet.Granted) > 1e-6 {
			return fmt.Errorf("ledger: invariant broken for %s: %+v", projectID, wallet)
		}
		replay := Wallet{ProjectID: projectID}
		for _, entry := range s.entries {
			if entry.ProjectID != projectID {
				continue
			}
			switch entry.Kind {
			case KindGrant:
				replay.Granted += entry.Amount
				replay.Available += entry.Amount
			case KindDebit:
				replay.Granted -= entry.Amount
				replay.Available -= entry.Amount
			case KindHold:
				replay.Available -= entry.Amount
				replay.Reserved += entry.Amount
			case KindRelease:
				replay.Reserved -= entry.Amount
				replay.Available += entry.Amount
			case KindCapture:
				replay.Reserved -= entry.Amount
				replay.Spent += entry.Amount
			case KindRefund:
				replay.Spent -= entry.Amount
				replay.Available += entry.Amount
			}
		}
		if !sameBalance(replay, *wallet) {
			return fmt.Errorf("ledger: replay mismatch for %s: replay=%+v wallet=%+v", projectID, replay, *wallet)
		}
	}
	return nil
}

func (s *Service) walletLocked(projectID string) *Wallet {
	wallet, ok := s.wallets[projectID]
	if !ok {
		wallet = &Wallet{ProjectID: projectID}
		s.wallets[projectID] = wallet
	}
	return wallet
}

func (s *Service) appendLocked(wallet *Wallet, jobID string, kind Kind, amount float64, note string, at time.Time) Entry {
	entry := Entry{
		ID:        domain.NewID("led"),
		ProjectID: wallet.ProjectID,
		JobID:     jobID,
		Kind:      kind,
		Amount:    round3(amount),
		Available: wallet.Available,
		Reserved:  wallet.Reserved,
		Spent:     wallet.Spent,
		NoteKey:   note,
		Note:      note,
		At:        at,
	}
	s.entries = append(s.entries, entry)
	return entry
}

func validateAmount(amount float64) error {
	if amount <= 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return ErrInvalidAmount
	}
	return nil
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func sameBalance(a, b Wallet) bool {
	const epsilon = 1e-6
	return math.Abs(a.Granted-b.Granted) < epsilon &&
		math.Abs(a.Available-b.Available) < epsilon &&
		math.Abs(a.Reserved-b.Reserved) < epsilon &&
		math.Abs(a.Spent-b.Spent) < epsilon
}
