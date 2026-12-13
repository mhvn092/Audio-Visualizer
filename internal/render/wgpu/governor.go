package wgpu

// QualityTier defines a preset target frame time and initial render scale (Task 7).
type QualityTier string

const (
	TierLow    QualityTier = "Low"    // iGPU, 1080p60 (16.67 ms budget)
	TierMedium QualityTier = "Medium" // 1080p120 / 1440p60 (11.11 ms budget)
	TierHigh   QualityTier = "High"   // 1440p120 (8.33 ms budget)
	TierUltra  QualityTier = "Ultra"  // 4K60 / high-end (8.33 ms budget, 100% scale)
)

// Governor dynamically adjusts RenderScale based on an EMA of GPU frame time
// with hysteresis and minimum hold times to prevent oscillation (Task 7).
type Governor struct {
	tier          QualityTier
	budgetMs      float32
	emaMs         float32
	renderScale   float32
	minScale      float32
	maxScale      float32
	overDuration  float32 // seconds continuously > budgetMs
	underDuration float32 // seconds continuously < 0.70 * budgetMs
	cooldownSec   float32 // hysteresis hold timer after any scale change

	// Auto-benchmark state on first run
	autoBenchmarking bool
	benchElapsed     float32
	benchSumMs       float32
	benchFrames      int
}

// NewGovernor creates a budget governor for the given quality tier ("Auto", "Low", "Medium", "High", "Ultra").
func NewGovernor(tierName string) *Governor {
	g := &Governor{
		minScale: 0.50,
		maxScale: 1.00,
	}
	switch QualityTier(tierName) {
	case TierLow:
		g.applyTier(TierLow)
	case TierMedium:
		g.applyTier(TierMedium)
	case TierHigh:
		g.applyTier(TierHigh)
	case TierUltra:
		g.applyTier(TierUltra)
	default:
		// Start at Ultra tier (100% native scale) while running the initial GPU benchmark
		g.applyTier(TierUltra)
		g.autoBenchmarking = true
	}
	return g
}

func (g *Governor) applyTier(tier QualityTier) {
	g.tier = tier
	switch tier {
	case TierLow:
		g.budgetMs = 16.67 // 60 Hz
		g.renderScale = 0.50
	case TierMedium:
		g.budgetMs = 11.11 // 90 Hz
		g.renderScale = 0.65
	case TierHigh:
		g.budgetMs = 8.33 // 120 Hz
		g.renderScale = 0.75
	case TierUltra:
		g.budgetMs = 8.33 // 120 Hz
		g.renderScale = 1.00
	}
	g.emaMs = g.budgetMs * 0.5
}

// Observe records a frame's GPU duration (in ms) and dt (in seconds), returning true
// if RenderScale changed on this step.
func (g *Governor) Observe(gpuMs float32, dtSec float32) bool {
	if dtSec <= 0 || dtSec > 0.25 {
		dtSec = 1.0 / 120.0
	}

	// EMA smoothing (alpha = 0.12)
	if g.emaMs <= 0 {
		g.emaMs = gpuMs
	} else {
		g.emaMs = g.emaMs*0.88 + gpuMs*0.12
	}

	// Handle initial 5-second auto-tier benchmark
	if g.autoBenchmarking {
		g.benchElapsed += dtSec
		g.benchSumMs += gpuMs
		g.benchFrames++
		if g.benchElapsed >= 5.0 && g.benchFrames > 0 {
			avgMs := g.benchSumMs / float32(g.benchFrames)
			g.autoBenchmarking = false
			prevScale := g.renderScale
			if avgMs < 3.5 {
				g.applyTier(TierUltra)
			} else if avgMs < 6.5 {
				g.applyTier(TierHigh)
			} else if avgMs < 11.0 {
				g.applyTier(TierMedium)
			} else {
				g.applyTier(TierLow)
			}
			return g.renderScale != prevScale
		}
	}

	if g.cooldownSec > 0 {
		g.cooldownSec -= dtSec
		if g.cooldownSec < 0 {
			g.cooldownSec = 0
		}
	}

	if g.emaMs > g.budgetMs {
		g.overDuration += dtSec
		g.underDuration = 0
	} else if g.emaMs < g.budgetMs*0.70 {
		g.underDuration += dtSec
		g.overDuration = 0
	} else {
		// Inside deadband [0.70*budget .. 1.00*budget]: reset accumulators (hysteresis)
		g.overDuration = 0
		g.underDuration = 0
	}

	if g.cooldownSec > 0 {
		return false
	}

	// Exceeds budget for 0.5 s -> reduce render scale by 10% (min 50%)
	if g.overDuration >= 0.5 {
		g.overDuration = 0
		next := g.renderScale - 0.10
		if next < g.minScale {
			next = g.minScale
		}
		if next != g.renderScale {
			g.renderScale = next
			g.cooldownSec = 1.0 // minimum hold time before next adjustment
			return true
		}
	}

	// Under 70% of budget for 3.0 s -> increase render scale by 5% (max 100%)
	if g.underDuration >= 3.0 {
		g.underDuration = 0
		next := g.renderScale + 0.05
		if next > g.maxScale {
			next = g.maxScale
		}
		if next != g.renderScale {
			g.renderScale = next
			g.cooldownSec = 1.0 // minimum hold time before next adjustment
			return true
		}
	}

	return false
}

func (g *Governor) RenderScale() float32 { return g.renderScale }
func (g *Governor) Tier() QualityTier    { return g.tier }
func (g *Governor) EMAMs() float32       { return g.emaMs }
func (g *Governor) BudgetMs() float32    { return g.budgetMs }
