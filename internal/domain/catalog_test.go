package domain_test

import (
	"math"
	"testing"

	"github.com/cosharelab/cosharelab/internal/domain"
)

func TestEstimateUsesSpeedAdjustedRuntime(t *testing.T) {
	catalog := domain.DefaultCatalog()
	template, ok := catalog.Template("video_super_resolution")
	if !ok {
		t.Fatal("template missing")
	}

	l4, err := catalog.Estimate(template, domain.GPUL4, domain.QOSStandard, 90, 24)
	if err != nil {
		t.Fatalf("estimate: %v", err)
	}
	if !approx(l4.RuntimeMinutes, 58*0.32) {
		t.Fatalf("runtime = %v, want %v", l4.RuntimeMinutes, 58*0.32)
	}
	if !l4.FitsVRAM {
		t.Fatal("L4 has 24 GB and must fit a 24 GB request")
	}
	// 18.56 min * 0.16 + 2.2 min deploy * 0.16 + 0.05 transfer.
	want := 18.56*0.16 + 2.2*0.16 + 0.05
	if math.Abs(l4.TotalCredits-want) > 0.01 {
		t.Fatalf("total = %v, want ~%v", l4.TotalCredits, want)
	}
	if l4.LowCredits >= l4.TotalCredits || l4.HighCredits <= l4.TotalCredits {
		t.Fatalf("range %v..%v must bracket %v", l4.LowCredits, l4.HighCredits, l4.TotalCredits)
	}
}

func TestEstimateRespectsVRAMAndMaxRuntime(t *testing.T) {
	catalog := domain.DefaultCatalog()
	template, _ := catalog.Template("video_generation")

	t4, err := catalog.Estimate(template, domain.GPUT4, domain.QOSStandard, 60, 40)
	if err != nil {
		t.Fatalf("estimate: %v", err)
	}
	if t4.FitsVRAM {
		t.Fatal("T4 must not satisfy a 40 GB requirement")
	}
	if len(t4.Assumptions) == 0 {
		t.Fatal("VRAM mismatch must be explained")
	}

	capped, _ := catalog.Estimate(template, domain.GPUA100, domain.QOSStandard, 1, 40)
	if !approx(capped.RuntimeMinutes, 1) {
		t.Fatalf("runtime = %v, want capped to 1", capped.RuntimeMinutes)
	}
	if len(capped.Assumptions) == 0 {
		t.Fatal("runtime cap must be explained")
	}
}

func TestQOSMultiplierChangesPriceButNotRuntime(t *testing.T) {
	catalog := domain.DefaultCatalog()
	template, _ := catalog.Template("whisper_batch")

	standard, _ := catalog.Estimate(template, domain.GPUT4, domain.QOSStandard, 60, 16)
	interactive, _ := catalog.Estimate(template, domain.GPUT4, domain.QOSInteractive, 60, 16)

	if !approx(standard.RuntimeMinutes, interactive.RuntimeMinutes) {
		t.Fatal("QOS must not change runtime")
	}
	if interactive.TotalCredits <= standard.TotalCredits {
		t.Fatalf("interactive %v must cost more than standard %v", interactive.TotalCredits, standard.TotalCredits)
	}
}

func TestRecommendPrefersCheapestReliableFittingGPU(t *testing.T) {
	catalog := domain.DefaultCatalog()
	template, _ := catalog.Template("video_super_resolution")

	var estimates []domain.CostEstimate
	for _, model := range []domain.GPUModel{domain.GPUT4, domain.GPUL4, domain.GPUA100, domain.GPUG4} {
		estimate, err := catalog.Estimate(template, model, domain.QOSStandard, 90, 24)
		if err != nil {
			t.Fatalf("estimate %s: %v", model, err)
		}
		estimates = append(estimates, estimate)
	}
	domain.MarkRecommendation(estimates)

	recommended := 0
	for _, estimate := range estimates {
		if estimate.Recommended {
			recommended++
			if estimate.GPU != domain.GPUL4 {
				t.Fatalf("recommended %s, want L4", estimate.GPU)
			}
		}
	}
	if recommended != 1 {
		t.Fatalf("recommendations = %d, want 1", recommended)
	}
}

func TestCatalogRejectsUnknownGPU(t *testing.T) {
	catalog := domain.DefaultCatalog()
	if _, err := catalog.Estimate(domain.Template{}, "V100", domain.QOSStandard, 10, 0); err == nil {
		t.Fatal("unknown GPU must fail")
	}
	if _, err := catalog.NormalizeGPUs([]domain.GPUModel{"v100"}); err == nil {
		t.Fatal("unknown GPU in preference must fail")
	}
	if _, err := catalog.NormalizeGPUs([]domain.GPUModel{domain.GPUL4, domain.GPUL4}); err == nil {
		t.Fatal("duplicate GPU must fail")
	}
}

func TestTemplateCatalogIsComplete(t *testing.T) {
	catalog := domain.DefaultCatalog()
	templates := catalog.Templates()
	if len(templates) < 8 {
		t.Fatalf("templates = %d, want the full V1 set", len(templates))
	}
	for _, template := range templates {
		if template.DefaultCommand == "" || template.SmokeCommand == "" {
			t.Fatalf("template %s is missing commands", template.ID)
		}
		if template.CheckpointMins <= 0 {
			t.Fatalf("template %s must be checkpointable", template.ID)
		}
		for _, model := range template.DefaultGPUs {
			if _, ok := catalog.GPU(model); !ok {
				t.Fatalf("template %s references unknown gpu %s", template.ID, model)
			}
		}
	}
}

func approx(got, want float64) bool {
	return math.Abs(got-want) < 1e-9
}
