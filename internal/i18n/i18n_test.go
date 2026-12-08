package i18n_test

import (
	"strings"
	"testing"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/i18n"
)

func TestParseAndText(t *testing.T) {
	cases := map[string]i18n.Locale{
		"en-US": i18n.EN, "en": i18n.EN, "zh-CN": i18n.ZH, "zh": i18n.ZH, "": i18n.ZH, "fr": i18n.ZH,
	}
	for raw, want := range cases {
		if got := i18n.Parse(raw); got != want {
			t.Fatalf("Parse(%q) = %s, want %s", raw, got, want)
		}
	}
	text := i18n.NewText("中文", "English")
	if text.For(i18n.ZH) != "中文" || text.For(i18n.EN) != "English" {
		t.Fatal("Text.For failed")
	}
	if (i18n.Text{EN: "only en"}).For(i18n.ZH) != "only en" {
		t.Fatal("Text must fall back to the available language")
	}
}

func TestPlaceholders(t *testing.T) {
	bundle := i18n.Default()
	zh := bundle.T(i18n.ZH, "error.runtime_limit.message",
		map[string]string{"tier": "standard", "minutes": "180"})
	en := bundle.T(i18n.EN, "error.runtime_limit.message",
		map[string]string{"tier": "standard", "minutes": "180"})
	if !strings.Contains(zh, "180") || !strings.Contains(en, "180") {
		t.Fatalf("placeholder substitution failed: %q %q", zh, en)
	}
	if en == zh {
		t.Fatal("English and Chinese copy must differ")
	}
	if got := bundle.T(i18n.EN, "missing.key", nil); got != "missing.key" {
		t.Fatalf("missing key = %q", got)
	}
}

func TestEveryStateAndReasonHasCopy(t *testing.T) {
	bundle := i18n.Default()
	states := []domain.State{
		domain.StateDraft, domain.StateValidating, domain.StateWaitingBudget,
		domain.StateQueued, domain.StateClaiming, domain.StateOffered, domain.StateStarting,
		domain.StateSmokeTest, domain.StateRunning, domain.StateCheckpointing,
		domain.StateFinalizing, domain.StateSucceeded, domain.StateRetrying,
		domain.StateRequeued, domain.StatePreempted, domain.StateExpired,
		domain.StateFailed, domain.StateCancelled,
	}
	for _, state := range states {
		key := state.MessageKey()
		if !bundle.Has(key) {
			t.Errorf("missing state copy: %s", key)
		}
		if !bundle.Has("next." + string(state)) {
			t.Errorf("missing next action: next.%s", state)
		}
	}

	reasons := []string{
		domain.ReasonSubmitted, domain.ReasonValidated, domain.ReasonValidationFailed,
		domain.ReasonBudgetHeld, domain.ReasonBudgetInsufficient, domain.ReasonQueued,
		domain.ReasonClaimStarted, domain.ReasonClaimSucceeded, domain.ReasonInventoryEmpty,
		domain.ReasonAccountConflict, domain.ReasonIneligible, domain.ReasonQuotaExhausted,
		domain.ReasonBalanceExhausted, domain.ReasonProviderTimeout, domain.ReasonLeaseExpired,
		domain.ReasonSessionReady, domain.ReasonStarted, domain.ReasonSmokeStarted,
		domain.ReasonSmokePassed, domain.ReasonSmokeFailed, domain.ReasonCheckpointDone,
		domain.ReasonFinalizing,
		domain.ReasonCheckpointed, domain.ReasonFinalized, domain.ReasonPreempted,
		domain.ReasonReclaimed, domain.ReasonRuntimeExceeded, domain.ReasonBudgetWarning,
		domain.ReasonBudgetHardStop, domain.ReasonRetryRequested, domain.ReasonCancelled,
		domain.ReasonGPUPolicyExpanded, domain.ReasonFallbackEnabled,
		domain.ReasonMigrationEnabled, domain.ReasonMaxWaitExceeded, domain.ReasonOrphanReaped,
	}
	for _, code := range reasons {
		if !bundle.Has("reason." + code + ".message") {
			t.Errorf("missing reason copy: %s", code)
		}
	}
	for _, code := range []string{
		domain.ReasonInventoryEmpty, domain.ReasonAccountConflict, domain.ReasonIneligible,
		domain.ReasonLeaseExpired, domain.ReasonReclaimed, domain.ReasonBudgetHardStop,
		domain.ReasonMaxWaitExceeded, domain.ReasonBalanceExhausted,
	} {
		if !bundle.Has("reason." + code + ".action") {
			t.Errorf("missing reason action: %s", code)
		}
	}
}

func TestCatalogContentIsBilingual(t *testing.T) {
	bundle := i18n.Default()
	catalog := domain.DefaultCatalog()
	for _, template := range catalog.Templates() {
		key := "template." + template.ID
		for _, suffix := range []string{".name", ".summary", ".category", ".checkpoint", ".output"} {
			if !bundle.Has(key + suffix) {
				t.Errorf("missing template copy: %s%s", key, suffix)
			}
		}
		for i := range template.InputFormats {
			if !bundle.Has(key + ".input." + itoa(i)) {
				t.Errorf("missing input format copy: %s.input.%d", key, i)
			}
		}
	}
	for _, spec := range catalog.GPUs() {
		if !bundle.Has("gpu." + string(spec.Model) + ".positioning") {
			t.Errorf("missing GPU positioning for %s", spec.Model)
		}
		for i := range spec.Scenarios {
			if !bundle.Has("gpu." + string(spec.Model) + ".scenario." + itoa(i)) {
				t.Errorf("missing GPU scenario %s[%d]", spec.Model, i)
			}
		}
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var digits [4]byte
	pos := len(digits)
	for v > 0 {
		pos--
		digits[pos] = byte('0' + v%10)
		v /= 10
	}
	return string(digits[pos:])
}
