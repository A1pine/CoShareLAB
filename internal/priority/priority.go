// Package priority implements the V1 multifactor priority formula. Every score
// is returned with its components so the console can answer "why am I here".
package priority

import (
	"math"
	"time"
)

// Weights are the design-document coefficients. They sum to 1.00.
type Weights struct {
	Age             float64
	FairShare       float64
	QOS             float64
	DeadlineUrgency float64
	CapabilityFit   float64
	BackfillFit     float64
}

// DefaultWeights matches the V1 platform formula.
var DefaultWeights = Weights{
	Age:             0.28,
	FairShare:       0.24,
	QOS:             0.18,
	DeadlineUrgency: 0.12,
	CapabilityFit:   0.10,
	BackfillFit:     0.08,
}

// Input is everything the formula needs. Callers pass derived usage and fit
// values, so the engine stays pure and trivially testable.
type Input struct {
	Now            time.Time
	QueueEnteredAt time.Time
	Deadline       *time.Time
	QOSScore       float64 // 0..100, from the catalog profile
	// RecentUsageCredits and MedianUsageCredits feed fair-share. Usage is the
	// caller's exponentially decayed 7-day total.
	RecentUsageCredits float64
	MedianUsageCredits float64
	EstimatedMinutes   float64
	MaxRuntimeMinutes  float64
	CapabilityFit      float64 // 0..1, 1 means a perfect size/success fit
	BackfillFit        float64 // 0..1, 1 means it fills a gap exactly
}

// Breakdown is the explainable result. Total is 0..100.
type Breakdown struct {
	Age             float64 `json:"age"`
	FairShare       float64 `json:"fairShare"`
	QOS             float64 `json:"qos"`
	DeadlineUrgency float64 `json:"deadlineUrgency"`
	CapabilityFit   float64 `json:"capabilityFit"`
	BackfillFit     float64 `json:"backfillFit"`
	SizePenalty     float64 `json:"sizePenalty"`
	Total           float64 `json:"total"`
}

// Compute evaluates the formula. Inputs outside their domain are clamped, not
// rejected: a malformed estimate must never crash the scheduler.
func Compute(in Input) Breakdown {
	wait := in.Now.Sub(in.QueueEnteredAt)
	if wait < 0 {
		wait = 0
	}
	// Saturating growth: ~63 at 30 min, ~86 at 60 min, never past 100.
	age := 100 * (1 - math.Exp(-wait.Minutes()/30))

	fairShare := 100.0
	if in.MedianUsageCredits > 0 {
		ratio := math.Max(0, in.RecentUsageCredits) / in.MedianUsageCredits
		fairShare = 100 * math.Exp(-ratio)
	} else if in.RecentUsageCredits > 0 {
		fairShare = 50
	}

	qos := clamp(in.QOSScore, 0, 100)
	urgency := deadlineUrgency(in)
	fit := clamp(in.CapabilityFit, 0, 1) * 100
	backfill := clamp(in.BackfillFit, 0, 1) * 100

	// Large jobs pay a small, bounded penalty so a stream of 6-hour jobs cannot
	// monopolize the head of the queue.
	sizePenalty := math.Min(15, math.Max(0, in.EstimatedMinutes)/12)

	total := DefaultWeights.Age*age +
		DefaultWeights.FairShare*fairShare +
		DefaultWeights.QOS*qos +
		DefaultWeights.DeadlineUrgency*urgency +
		DefaultWeights.CapabilityFit*fit +
		DefaultWeights.BackfillFit*backfill -
		sizePenalty

	return Breakdown{
		Age:             round2(age),
		FairShare:       round2(fairShare),
		QOS:             round2(qos),
		DeadlineUrgency: round2(urgency),
		CapabilityFit:   round2(fit),
		BackfillFit:     round2(backfill),
		SizePenalty:     round2(sizePenalty),
		Total:           round2(clamp(total, 0, 100)),
	}
}

func deadlineUrgency(in Input) float64 {
	if in.Deadline == nil {
		return 35 // neutral: no deadline is not urgent, but not punished to zero
	}
	remaining := in.Deadline.Sub(in.Now).Minutes()
	if remaining <= 0 {
		return 100
	}
	slack := remaining - in.EstimatedMinutes
	window := 3 * math.Max(1, in.MaxRuntimeMinutes)
	return 100 * clamp(1-slack/window, 0, 1)
}

// CapabilityFit derives a 0..1 fit from VRAM headroom and startup success. A
// card that exactly satisfies the requirement scores highest; oversizing wastes
// capacity and is mildly penalized.
func CapabilityFit(vramGB, requiredGB int, successRate float64) float64 {
	if vramGB < requiredGB {
		return 0
	}
	headroom := 1.0
	if vramGB > 0 {
		headroom = float64(requiredGB) / float64(vramGB)
	}
	if requiredGB <= 0 {
		headroom = 0.8
	}
	fit := 0.7*headroom + 0.3*clamp(successRate, 0, 1)
	return clamp(fit, 0, 1)
}

// BackfillFit scores how well a short job fills a gap before the next
// high-priority reservation. gapMinutes is the available window.
func BackfillFit(estimatedMinutes, gapMinutes float64) float64 {
	if gapMinutes <= 0 || estimatedMinutes <= 0 {
		return 0
	}
	if estimatedMinutes > gapMinutes {
		return 0
	}
	// Fully used gaps are better, but leave a 10% safety margin preference.
	return clamp(estimatedMinutes/gapMinutes, 0, 1)
}

// QueueRank is a sortable row used by the scheduler and the API.
type QueueRank struct {
	JobID     string
	Breakdown Breakdown
	PolicyEnd bool
}

// Compare orders ranks descending by total, then by earlier queue entry (the
// caller supplies a stable tie-break through the slice order).
func Compare(a, b QueueRank) int {
	switch {
	case a.Breakdown.Total > b.Breakdown.Total:
		return -1
	case a.Breakdown.Total < b.Breakdown.Total:
		return 1
	default:
		return 0
	}
}

// FairShareUsage applies exponential decay with a 7-day half-life to a usage
// history. Entries older than now are ignored.
func FairShareUsage(now time.Time, usages map[time.Time]float64) float64 {
	const halfLife = 7 * 24 * time.Hour
	var total float64
	for at, credits := range usages {
		age := now.Sub(at)
		if age < 0 || credits <= 0 {
			continue
		}
		total += credits * math.Pow(0.5, age.Hours()/halfLife.Hours())
	}
	return total
}

func clamp(v, low, high float64) float64 {
	if math.IsNaN(v) {
		return low
	}
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
