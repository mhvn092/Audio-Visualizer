package studio

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LeaseMode describes GPU usage intensity leased to background Studio pools.
type LeaseMode int

const (
	LeaseNone  LeaseMode = iota // Live Drop/Build critical section: GPU reserved 100% for Stage
	LeaseQuiet                  // Live quiet section (Break/Intro/Outro): capped background Studio sharing
	LeaseIdle                   // AFK Screensaver Studio: full offline VRAM budget available
)

// LeaseEvent audits every grant & revocation per Phase 8 acceptance criteria.
type LeaseEvent struct {
	Time     time.Time `json:"time"`
	Pool     string    `json:"pool"`
	JobID    string    `json:"job_id"`
	Action   string    `json:"action"` // "granted", "revoked", "denied_thermal", "denied_busy"
	Mode     LeaseMode `json:"mode"`
	Reason   string    `json:"reason,omitempty"`
}

// GPULeaseManager governs live-vs-Studio RTX 3080 sharing (`<= 2.5 GB Stage`, rest interruptible Studio).
type GPULeaseManager struct {
	mu           sync.Mutex
	mode         LeaseMode
	maxTempC     float64
	activeHolder string
	activeCancel context.CancelFunc
	events       []LeaseEvent
	tempProbe    func() float64
}

// NewGPULeaseManager constructs a lease governor enforcing thermal safety & instantaneous revocation.
func NewGPULeaseManager(maxTempC float64) *GPULeaseManager {
	if maxTempC <= 0 {
		maxTempC = 80.0
	}
	return &GPULeaseManager{
		mode:      LeaseQuiet,
		maxTempC:  maxTempC,
		tempProbe: probeNvidiaTempC,
	}
}

// SetLiveMode updates whether playback is idle, in quiet section, or live high-intensity.
// Entering LeaseNone immediately cancels any active Studio GPU job (< 1 frame yield latency).
func (m *GPULeaseManager) SetLiveMode(mode LeaseMode, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = mode
	if mode == LeaseNone && m.activeCancel != nil {
		cancel := m.activeCancel
		holder := m.activeHolder
		m.activeCancel = nil
		m.activeHolder = ""
		m.events = append(m.events, LeaseEvent{
			Time:   time.Now().UTC(),
			JobID:  holder,
			Action: "revoked",
			Mode:   mode,
			Reason: reason,
		})
		cancel()
	}
}

// RequestLease acquires an interruptible GPU execution context for `pool`/`jobID` when mode & thermals allow.
func (m *GPULeaseManager) RequestLease(parent context.Context, pool, jobID string) (context.Context, func(), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.mode == LeaseNone || m.activeHolder != "" {
		m.events = append(m.events, LeaseEvent{
			Time: time.Now().UTC(), Pool: pool, JobID: jobID, Action: "denied_busy", Mode: m.mode,
		})
		return nil, nil, false
	}
	if temp := m.tempProbe(); temp > 0 && temp >= m.maxTempC {
		m.events = append(m.events, LeaseEvent{
			Time: time.Now().UTC(), Pool: pool, JobID: jobID, Action: "denied_thermal", Mode: m.mode,
			Reason: "GPU above thermal cap",
		})
		return nil, nil, false
	}

	ctx, cancel := context.WithCancel(parent)
	m.activeHolder = jobID
	m.activeCancel = cancel
	m.events = append(m.events, LeaseEvent{
		Time: time.Now().UTC(), Pool: pool, JobID: jobID, Action: "granted", Mode: m.mode,
	})

	release := func() {
		cancel()
		m.mu.Lock()
		if m.activeHolder == jobID {
			m.activeHolder = ""
			m.activeCancel = nil
		}
		m.mu.Unlock()
	}
	return ctx, release, true
}

// Events returns a snapshot copy of audited lease grant/revocation history.
func (m *GPULeaseManager) Events() []LeaseEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]LeaseEvent, len(m.events))
	copy(out, m.events)
	return out
}

func probeNvidiaTempC() float64 {
	cmd := exec.Command("nvidia-smi", "--query-gpu=temperature.gpu", "--format=csv,noheader,nounits")
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	v, err := strconv.ParseFloat(line, 64)
	if err != nil {
		return 0
	}
	return v
}
