package studio

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"visualizer/internal/artdir"
	"visualizer/internal/listen"
	"visualizer/internal/vault"
)

// ReadinessLevel represents how far ahead a track is pre-produced (L0..L4).
type ReadinessLevel int

const (
	LevelL0 ReadinessLevel = 0 // TrackProfile + ShowScript
	LevelL1 ReadinessLevel = 1 // Procedural Stage World + Cover diorama (< 30s)
	LevelL2 ReadinessLevel = 2 // 360 sky + Hero glTF/textures (1-4 min)
	LevelL3 ReadinessLevel = 3 // Beat-warped 4K Relightable G-Buffer Plates (Canonical Hero or custom)
	LevelL4 ReadinessLevel = 4 // Full-length track-locked 4K cinema plates (Screensaver / pinned album)
)

// JobPool identifies hardware/worker execution lane.
type JobPool string

const (
	PoolCPU    JobPool = "cpu"
	PoolML     JobPool = "ml"
	PoolComfy  JobPool = "comfy"
	PoolUnreal JobPool = "unreal"
	PoolEncode JobPool = "encode"
	PoolCloud  JobPool = "cloud"
)

// StudioJob represents a single deduplicated, interruptible pre-production unit.
type StudioJob struct {
	ID           string         `json:"id"`
	VaultKey     string         `json:"vault_key"`
	Pool         JobPool        `json:"pool"`
	TrackKey     string         `json:"track_key"`
	AlbumID      string         `json:"album_id,omitempty"`
	TargetLevel  ReadinessLevel `json:"target_level"`
	Priority     int            `json:"priority"` // higher = sooner
	EstGPUWeight float64        `json:"est_gpu_sec"`
	Retries      int            `json:"retries"`
	Status       string         `json:"status"` // "queued", "running", "cached", "done", "preempted", "failed"
}

// TrackReadiness summarizes live UI visibility per track in queue (Task 7).
type TrackReadiness struct {
	TrackKey           string         `json:"track_key"`
	Title              string         `json:"title"`
	CurrentLevel       ReadinessLevel `json:"current_level"`
	TargetLevel        ReadinessLevel `json:"target_level"`
	ReusedVaultCache   bool           `json:"reused_vault_cache"`
	UsedCanonicalHero  bool           `json:"used_canonical_hero"`
	Pinned             bool           `json:"pinned"`
}

// StudioUIStatus snapshots queue readiness, GPU leases, Screensaver state, and Vault disk use.
type StudioUIStatus struct {
	Tracks            []TrackReadiness `json:"tracks"`
	QueuedJobs        int              `json:"queued_jobs"`
	ActiveJobID       string           `json:"active_job_id,omitempty"`
	LeaseMode         LeaseMode        `json:"lease_mode"`
	ScreensaverActive bool             `json:"screensaver_active"`
	VaultBytes        int64            `json:"vault_bytes"`
	ETAToL3Sec        float64          `json:"eta_to_l3_sec"`
}

// Planner orchestrates lookahead L0–L4 pre-production, Vault dedup/reuse, Canonical Hero Bank
// cold-start hits, and idle Screensaver Studio warmups without hurting live Stage frames.
type Planner struct {
	mu           sync.Mutex
	vault        *vault.Vault
	leases       *GPULeaseManager
	jobs         []StudioJob
	seenKeys     map[string]bool
	readiness    map[string]*TrackReadiness
	screensaver  bool
}

// NewPlanner constructs a Studio lookahead planner bound to Vault + GPULeaseManager.
func NewPlanner(v *vault.Vault, leases *GPULeaseManager) *Planner {
	return &Planner{
		vault:     v,
		leases:    leases,
		seenKeys:  make(map[string]bool),
		readiness: make(map[string]*TrackReadiness),
	}
}

// PlanQueue schedules readiness levels (L0–L4) nearest-first based on available GPU seconds
// across quiet sections & idle budget, immediately checking Vault cache & Canonical Hero Bank.
func (p *Planner) PlanQueue(
	tracks []*listen.TrackProfile,
	scripts map[string]*artdir.ShowScript,
	pinnedAlbums map[string]bool,
	gpuSecondsAvailable float64,
) []TrackReadiness {
	p.mu.Lock()
	defer p.mu.Unlock()

	budgetRemaining := gpuSecondsAvailable
	if budgetRemaining < 30 {
		budgetRemaining = 30 // Guarantee immediate L0/L1 headroom
	}

	out := make([]TrackReadiness, 0, len(tracks))
	for idx, tr := range tracks {
		sc := scripts[tr.TrackKey]
		famID := "chrome_cathedral"
		dnaHash := tr.TrackKey
		if sc != nil {
			famID = sc.FamilyID
			if main := sc.Variants[artdir.VariantMain]; main != nil {
				dnaHash = main.DNAHash
			}
		}

		vKey := vault.ComputeKey("ue5_plate", "5.8.4", tr.TrackKey, dnaHash)
		trStatus := &TrackReadiness{
			TrackKey:     tr.TrackKey,
			Title:        tr.Title,
			CurrentLevel: LevelL1, // Stage Procedural Mode + cover diorama always instant L1 fallback
			TargetLevel:  LevelL1,
			Pinned:       pinnedAlbums[tr.AlbumID],
		}

		// 1. Repeat plays / Vault hits require zero regeneration!
		if p.vault != nil {
			if _, _, hit := p.vault.Get(vKey); hit {
				trStatus.CurrentLevel = LevelL3
				trStatus.TargetLevel = LevelL3
				trStatus.ReusedVaultCache = true
				p.readiness[tr.TrackKey] = trStatus
				out = append(out, *trStatus)
				continue
			}
			// 2. Streamed cold-start check: reuse Canonical Hero Bank for instant L3 coverage!
			if _, canonHit := p.vault.LookupCanonicalHero(famID); canonHit {
				trStatus.CurrentLevel = LevelL3
				trStatus.TargetLevel = LevelL3
				trStatus.UsedCanonicalHero = true
			}
		}

		// Nearest tracks get first call on available GPU seconds for L2/L3 upgrades.
		prio := 100 - idx
		if idx == 0 {
			// Playing/imminent track guarantees >= L1 immediately; upgrade to L2/L3 only if cheap & budgeted.
			if trStatus.CurrentLevel < LevelL2 && budgetRemaining >= 45 {
				trStatus.TargetLevel = LevelL2
				p.enqueueLocked(StudioJob{
					ID:           fmt.Sprintf("l2_%d_%s", idx, tr.TrackKey),
					VaultKey:     vKey,
					Pool:         PoolComfy,
					TrackKey:     tr.TrackKey,
					AlbumID:      tr.AlbumID,
					TargetLevel:  LevelL2,
					Priority:     prio + 20,
					EstGPUWeight: 45,
					Status:       "queued",
				})
				budgetRemaining -= 45
			}
		} else {
			if trStatus.CurrentLevel < LevelL3 && budgetRemaining >= 120 {
				trStatus.TargetLevel = LevelL3
				p.enqueueLocked(StudioJob{
					ID:           fmt.Sprintf("l3_%d_%s", idx, tr.TrackKey),
					VaultKey:     vKey,
					Pool:         PoolUnreal,
					TrackKey:     tr.TrackKey,
					AlbumID:      tr.AlbumID,
					TargetLevel:  LevelL3,
					Priority:     prio,
					EstGPUWeight: 120,
					Status:       "queued",
				})
				budgetRemaining -= 120
			} else if trStatus.CurrentLevel < LevelL2 && budgetRemaining >= 35 {
				trStatus.TargetLevel = LevelL2
				p.enqueueLocked(StudioJob{
					ID:           fmt.Sprintf("l2_%d_%s", idx, tr.TrackKey),
					VaultKey:     vKey,
					Pool:         PoolComfy,
					TrackKey:     tr.TrackKey,
					AlbumID:      tr.AlbumID,
					TargetLevel:  LevelL2,
					Priority:     prio,
					EstGPUWeight: 35,
					Status:       "queued",
				})
				budgetRemaining -= 35
			}
		}
		if trStatus.Pinned && budgetRemaining >= 300 {
			trStatus.TargetLevel = LevelL4
		}

		p.readiness[tr.TrackKey] = trStatus
		out = append(out, *trStatus)
	}

	sort.SliceStable(p.jobs, func(i, j int) bool {
		return p.jobs[i].Priority > p.jobs[j].Priority
	})
	return out
}

func (p *Planner) enqueueLocked(job StudioJob) {
	dedupKey := job.VaultKey + "|" + fmt.Sprintf("%d", job.TargetLevel)
	if p.seenKeys[dedupKey] {
		return
	}
	p.seenKeys[dedupKey] = true
	p.jobs = append(p.jobs, job)
}

// RunScreensaverStep executes pending pinned/L3 jobs while AFK (`idleDur >= idleThresh`)
// and preempts instantaneously on live playback resumption (`LeaseNone`).
func (p *Planner) RunScreensaverStep(ctx context.Context, idleDur, idleThresh time.Duration, worker func(context.Context, StudioJob) error) (ran int, preempted bool) {
	if idleDur < idleThresh {
		p.mu.Lock()
		p.screensaver = false
		p.mu.Unlock()
		return 0, false
	}

	p.mu.Lock()
	p.screensaver = true
	p.mu.Unlock()
	if p.leases != nil {
		p.leases.SetLiveMode(LeaseIdle, "AFK Screensaver Studio wakeup")
	}

	for {
		p.mu.Lock()
		if len(p.jobs) == 0 {
			p.mu.Unlock()
			return ran, false
		}
		job := p.jobs[0]
		p.jobs = p.jobs[1:]
		p.mu.Unlock()

		var leaseCtx context.Context = ctx
		var rel func()
		if p.leases != nil {
			var ok bool
			leaseCtx, rel, ok = p.leases.RequestLease(ctx, string(job.Pool), job.ID)
			if !ok {
				// Re-queue cleanly at front when lease denied/revoked
				p.mu.Lock()
				p.jobs = append([]StudioJob{job}, p.jobs...)
				p.screensaver = false
				p.mu.Unlock()
				return ran, true
			}
		}

		err := worker(leaseCtx, job)
		if rel != nil {
			rel()
		}
		if err != nil {
			// Context cancelled due to instantaneous live playback preemption!
			if leaseCtx.Err() != nil {
				p.mu.Lock()
				job.Status = "preempted"
				job.Retries++
				p.jobs = append([]StudioJob{job}, p.jobs...)
				p.screensaver = false
				p.mu.Unlock()
				return ran, true
			}
			continue
		}
		ran++
		if tr, ok := p.readiness[job.TrackKey]; ok && tr.CurrentLevel < job.TargetLevel {
			tr.CurrentLevel = job.TargetLevel
		}
	}
}

// Status returns a snapshot for Control Window UI Task 7.
func (p *Planner) Status() StudioUIStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	var tracks []TrackReadiness
	var eta float64
	for _, tr := range p.readiness {
		tracks = append(tracks, *tr)
	}
	for _, j := range p.jobs {
		eta += j.EstGPUWeight
	}
	var vb int64
	if p.vault != nil {
		vb = p.vault.TotalBytes()
	}
	var mode LeaseMode
	if p.leases != nil {
		mode = p.leases.mode
	}
	return StudioUIStatus{
		Tracks:            tracks,
		QueuedJobs:        len(p.jobs),
		LeaseMode:         mode,
		ScreensaverActive: p.screensaver,
		VaultBytes:        vb,
		ETAToL3Sec:        eta,
	}
}
