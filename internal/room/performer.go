package room

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"sync"
)

// DisplayRole assigns dual-screen window layout and broadcast capture outputs (Task 3).
type DisplayRole struct {
	ControlMonitor int  `json:"control_monitor"` // e.g. laptop screen 0
	StageMonitor   int  `json:"stage_monitor"`   // fullscreen stage display 1
	StageFull      bool `json:"stage_fullscreen"`
	EnableSpout    bool `json:"enable_spout"`
	EnableNDI      bool `json:"enable_ndi"`
}

// PerformerState captures live transport, manual cue triggers, overrides, and safety kill switches.
type PerformerState struct {
	mu             sync.Mutex
	Paused         bool
	IntensityFader float32 // [0..1.5], default 1.0
	StrobeKill     bool
	ForceFamilyID  string
	ManualBlackout bool
	PendingCut     bool
	PendingFlash   bool
	LastFeedback   string
}

// NewPerformerState initializes default live control state.
func NewPerformerState() *PerformerState {
	return &PerformerState{IntensityFader: 1.0}
}

// OSCCommand represents one parsed Open Sound Control message for live VJ control.
type OSCCommand struct {
	Address string
	Float   float32
	Str     string
}

// ParseOSCMessage decodes standard OSC UDP packets (`/address\0...types\0...args`) without external deps.
func ParseOSCMessage(pkt []byte) (OSCCommand, error) {
	var cmd OSCCommand
	idx := 0
	for idx < len(pkt) && pkt[idx] != 0 {
		idx++
	}
	if idx == 0 {
		return cmd, fmt.Errorf("empty OSC address")
	}
	cmd.Address = string(pkt[:idx])
	// Pad to 4-byte boundary
	pos := ((idx + 4) / 4) * 4
	if pos >= len(pkt) {
		return cmd, nil
	}
	if pkt[pos] != ',' {
		return cmd, nil
	}
	typeEnd := pos
	for typeEnd < len(pkt) && pkt[typeEnd] != 0 {
		typeEnd++
	}
	tags := string(pkt[pos+1 : typeEnd])
	argPos := ((typeEnd + 4) / 4) * 4

	for _, t := range tags {
		switch t {
		case 'f':
			if argPos+4 <= len(pkt) {
				bits := binary.BigEndian.Uint32(pkt[argPos : argPos+4])
				cmd.Float = math.Float32frombits(bits)
				argPos += 4
			}
		case 'i':
			if argPos+4 <= len(pkt) {
				iv := int32(binary.BigEndian.Uint32(pkt[argPos : argPos+4]))
				cmd.Float = float32(iv)
				argPos += 4
			}
		case 's':
			sEnd := argPos
			for sEnd < len(pkt) && pkt[sEnd] != 0 {
				sEnd++
			}
			cmd.Str = string(pkt[argPos:sEnd])
			argPos = ((sEnd + 4) / 4) * 4
		}
	}
	return cmd, nil
}

// ApplyOSC updates PerformerState from an incoming OSC control packet.
func (p *PerformerState) ApplyOSC(cmd OSCCommand) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch strings.ToLower(cmd.Address) {
	case "/colossus/cut":
		p.PendingCut = true
	case "/colossus/blackout":
		p.ManualBlackout = cmd.Float > 0.5
	case "/colossus/flash":
		if !p.StrobeKill {
			p.PendingFlash = true
		}
	case "/colossus/strobe_kill":
		p.StrobeKill = cmd.Float > 0.5
		if p.StrobeKill {
			p.PendingFlash = false
		}
	case "/colossus/intensity":
		v := cmd.Float
		if v < 0 {
			v = 0
		} else if v > 1.5 {
			v = 1.5
		}
		p.IntensityFader = v
	case "/colossus/family":
		p.ForceFamilyID = strings.TrimSpace(cmd.Str)
	}
}

// Snapshot returns current performer overrides cleanly with zero heap allocations.
func (p *PerformerState) Snapshot() (intensity float32, strobeKill, blackout bool) {
	if p == nil {
		return 1.0, false, false
	}
	p.mu.Lock()
	intensity = p.IntensityFader
	strobeKill = p.StrobeKill
	blackout = p.ManualBlackout
	p.mu.Unlock()
	return intensity, strobeKill, blackout
}

// ToggleManualBlackout flips live blackout state.
func (p *PerformerState) ToggleManualBlackout() bool {
	p.mu.Lock()
	p.ManualBlackout = !p.ManualBlackout
	v := p.ManualBlackout
	p.mu.Unlock()
	return v
}
