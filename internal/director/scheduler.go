package director

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"visualizer/internal/artdir"
	"visualizer/internal/clock"
	"visualizer/internal/listen"
)

type preparedScene struct {
	artdir.Scene
	HeroArchetype string
	VoidMode      bool
	LUTName       string
	Contrast      float32
	BloomThresh   float32
	Grain         float32
	ExposureEV    float32
	HazeDensity   float32
	ParticleDens  float32
	BeamCount     int
	BaseLensMM    int
	DOFAperture   float32
	HandheldM     float32
	ValueKey      artdir.ValueKey
	AccentRGB     [3]float32
	KeyRGB        [3]float32
	RimRGB        [3]float32
	ReactKick     bool
	ReactSnare    bool
	ReactHat      bool
	ReactVocal    bool
	ReactBass     bool
	ActiveChanCnt int
}

type preparedCue struct {
	artdir.Cue
	Fired bool
}

type preparedPlate struct {
	artdir.PlateRequest
	Info PlateReadyInfo
}

// Director runs at 240 Hz on musical time, translating a ShowScript + TrackProfile into
// safety-limited, latency-compensated, zero-allocation DirectorFrame state.
type Director struct {
	tickHz   float32
	latency  LatencyConfig
	safety   *SafetyLimiter
	prewarm  func(PrewarmRequest)

	script       *artdir.ShowScript
	profile      *listen.TrackProfile
	scenes       []preparedScene
	cues         []preparedCue
	cueCursor    int
	plates       []preparedPlate
	modularRules [6]artdir.ModularRule // indexed by clock.SectionKind 0..5

	// Live stateful tracking (scalar fields only — 0 heap allocs during Tick)
	frameIndex       uint64
	activeSceneIdx   int
	activeShotIdx    int
	lastCutBeat      int64
	lastSection      clock.SectionKind
	dropArmed        bool
	blackoutActive   bool
	blackoutUntil    time.Duration
	flashPulse       float32
	heroState        string
	heroDissolve     float32
	heroEmissive     float32
	prewarmedScene   int

	// Smoothed reaction envelopes
	envKick  float32
	envSnare float32
	envHat   float32
	envVocal float32
	envBass  float32

	// Track transition / DJ clock state
	nextScript      *artdir.ShowScript
	nextTransition  string
	unknownOutro    bool
	transitionProg  float32
	inTransition    bool
	djOverlapLogged bool
}

// NewDirector constructs a live 240 Hz Director.
func NewDirector(latency LatencyConfig, safety *SafetyLimiter, prewarmFn func(PrewarmRequest)) *Director {
	if safety == nil {
		safety = NewSafetyLimiter(DefaultSafetyConfig())
	}
	return &Director{
		tickHz:         240.0,
		latency:        latency,
		safety:         safety,
		prewarm:        prewarmFn,
		lastCutBeat:    -1,
		prewarmedScene: -1,
		heroState:      "dormant",
	}
}

// LoadScript binds a validated ShowScript (and optional TrackProfile for stem envelopes) before playback.
func (d *Director) LoadScript(script *artdir.ShowScript, profile *listen.TrackProfile) {
	d.script = script
	d.profile = profile
	d.scenes = d.scenes[:0]
	d.cues = d.cues[:0]
	d.plates = d.plates[:0]
	d.cueCursor = 0
	d.activeSceneIdx = 0
	d.activeShotIdx = 0
	d.lastCutBeat = -1
	d.lastSection = clock.SectionUnknown
	d.dropArmed = false
	d.blackoutActive = false
	d.flashPulse = 0
	d.heroState = "dormant"
	d.heroDissolve = 0
	d.prewarmedScene = -1
	d.inTransition = false
	d.unknownOutro = false
	d.transitionProg = 0

	if script == nil {
		return
	}

	for _, sc := range script.Scenes {
		dna := script.Variants[sc.Variant]
		if dna == nil {
			dna = script.Variants[artdir.VariantMain]
		}
		ps := preparedScene{
			Scene:         sc,
			ActiveChanCnt: len(sc.ReactionBudget),
		}
		if dna != nil {
			ps.HeroArchetype = dna.Hero.Archetype
			ps.VoidMode = dna.VoidMode
			ps.LUTName = dna.Atmosphere.Grade.LUT
			ps.Contrast = dna.Atmosphere.Grade.Contrast
			ps.BloomThresh = dna.Atmosphere.Grade.BloomThreshold
			ps.Grain = dna.Atmosphere.Grade.Grain
			ps.ExposureEV = dna.Atmosphere.Grade.ExposureEV
			ps.HazeDensity = dna.Atmosphere.HazeDensity
			ps.ParticleDens = dna.Atmosphere.ParticleAmt
			ps.BeamCount = dna.Atmosphere.BeamCount
			ps.BaseLensMM = dna.Camera.BaseLensMM
			ps.DOFAperture = dna.Camera.DOFAperture
			ps.HandheldM = dna.Camera.HandheldM
			ps.ValueKey = dna.Palette.ValueKey
			ps.AccentRGB = parseHexRGB3(dna.Palette.AccentHex)
			if len(dna.Palette.Neutrals) > 0 {
				ps.KeyRGB = parseHexRGB3(dna.Palette.Neutrals[0])
			} else {
				ps.KeyRGB = [3]float32{0.05, 0.05, 0.06}
			}
			ps.RimRGB = [3]float32{
				0.5 + 0.5*ps.AccentRGB[0],
				0.5 + 0.5*ps.AccentRGB[1],
				0.5 + 0.5*ps.AccentRGB[2],
			}
		}
		_, ps.ReactKick = sc.ReactionBudget["kick"]
		_, ps.ReactSnare = sc.ReactionBudget["snare"]
		_, ps.ReactHat = sc.ReactionBudget["hat"]
		_, ps.ReactVocal = sc.ReactionBudget["vocal"]
		_, ps.ReactBass = sc.ReactionBudget["bass"]

		d.scenes = append(d.scenes, ps)
		for _, c := range sc.Cues {
			d.cues = append(d.cues, preparedCue{Cue: c})
		}
	}

	sort.Slice(d.cues, func(i, j int) bool {
		return d.cues[i].At < d.cues[j].At
	})

	for _, pr := range script.Plates {
		d.plates = append(d.plates, preparedPlate{
			PlateRequest: pr,
			Info:         PlateReadyInfo{PlateID: pr.ID},
		})
	}

	for _, mr := range script.ModularRules {
		if int(mr.SectionKind) >= 0 && int(mr.SectionKind) < len(d.modularRules) {
			d.modularRules[mr.SectionKind] = mr
		}
	}
}

// SetPlateReady updates readiness and decoded file paths for an awaited Studio plate without blocking.
func (d *Director) SetPlateReady(info PlateReadyInfo) {
	for i := range d.plates {
		if d.plates[i].ID == info.PlateID {
			d.plates[i].Info = info
			return
		}
	}
}

// ArmNextTrack schedules a gapless handoff target from adjacent Show Bibles.
func (d *Director) ArmNextTrack(next *artdir.ShowScript, transitionKind string) {
	d.nextScript = next
	if transitionKind == "" {
		transitionKind = "dissolve"
	}
	d.nextTransition = transitionKind
	d.unknownOutro = false
}

// NotifyUnknownNextTrack puts the outro into low-intensity ambient hold until the new clock locks.
func (d *Director) NotifyUnknownNextTrack() {
	d.nextScript = nil
	d.unknownOutro = true
}

// NotifySecondClockDetected logs DJ mix overlap detection for future multi-deck transitions (Task 5).
func (d *Director) NotifySecondClockDetected(active bool) {
	if active && !d.djOverlapLogged {
		d.djOverlapLogged = true
	}
}

// Tick advances the 240 Hz live Director and returns an allocation-free DirectorFrame.
func (d *Director) Tick(clk clock.Clock, feat clock.Features, dtSec float32) DirectorFrame {
	d.frameIndex++
	if dtSec <= 0 {
		dtSec = 1.0 / d.tickHz
	}

	lead := d.latency.NetLeadDuration("stage")
	compTime := clk.T + lead
	if compTime < 0 {
		compTime = 0
	}

	freeFlow := clk.TempoConf > 0 && clk.TempoConf < 0.5
	out := DirectorFrame{
		AudioTime:       clk.T,
		CompensatedTime: compTime,
		FrameIndex:      d.frameIndex,
		TickHz:          d.tickHz,
		Clock:           clk,
		FreeFlow:        freeFlow,
		Hero: HeroState{
			State: d.heroState,
		},
	}

	if d.script == nil || len(d.scenes) == 0 {
		return out
	}

	// 1. Choose active scene & handle phrase-quantized / Drop Beat-1 transitions.
	cutFlag := false
	isBeat1 := clk.BeatInBar == 0
	isPhraseStart := clk.BarInPhrase == 0 && isBeat1 && clk.Beat != d.lastCutBeat

	if d.script.Modular && !clk.FromMemory {
		// Streamed first play: bind scene by live section classification + DropIn forecast >= 1 bar ahead.
		if clk.DropIn[0] >= 0.65 && !d.dropArmed && clk.Section != clock.SectionDrop {
			d.dropArmed = true
			// Half-bar pre-drop blackout breath when <= 0.5 bar to drop.
			if clk.BeatInBar >= 2 {
				d.blackoutActive = true
				d.blackoutUntil = compTime + 250*time.Millisecond
			}
		}
		targetIdx := d.findSceneForSection(clk.Section)
		if targetIdx >= 0 && targetIdx != d.activeSceneIdx && !freeFlow {
			isDropEntry := clk.Section == clock.SectionDrop && (isBeat1 || d.dropArmed)
			if isDropEntry && clk.Beat != d.lastCutBeat {
				d.activeSceneIdx = targetIdx
				d.lastCutBeat = clk.Beat
				d.dropArmed = false
				d.blackoutActive = false
				cutFlag = true
				d.flashPulse = 0.72
				d.heroState = "awaken"
			} else if isPhraseStart && clk.SectionConf >= 0.55 {
				d.activeSceneIdx = targetIdx
				d.lastCutBeat = clk.Beat
				cutFlag = true
			}
		}
	} else {
		// Known audio / Song Memory replay: align scene strictly to exact beat/timeline boundaries.
		targetIdx := d.findSceneAtTime(compTime)
		if targetIdx != d.activeSceneIdx {
			targetSec := d.scenes[targetIdx].SectionKind
			if freeFlow {
				// Smooth envelope handoff without hard cut when tempo confidence collapsed.
				d.activeSceneIdx = targetIdx
			} else if targetSec == clock.SectionDrop {
				// Drop Beat-1 cut within +-1 frame of beat 1 (or immediate exact boundary).
				if isBeat1 || compTime >= d.scenes[targetIdx].Start {
					d.activeSceneIdx = targetIdx
					d.lastCutBeat = clk.Beat
					cutFlag = true
					d.heroState = "awaken"
				}
			} else if isPhraseStart || compTime >= d.scenes[targetIdx].Start+30*time.Millisecond {
				d.activeSceneIdx = targetIdx
				d.lastCutBeat = clk.Beat
				cutFlag = true
			}
		}
	}

	if d.blackoutActive && compTime >= d.blackoutUntil {
		d.blackoutActive = false
	}

	// 2. Fire scheduled cues strictly once as compTime crosses them.
	for d.cueCursor < len(d.cues) && d.cues[d.cueCursor].At <= compTime {
		c := &d.cues[d.cueCursor]
		if !c.Fired {
			c.Fired = true
			switch c.Kind {
			case artdir.CueBlackout:
				d.blackoutActive = true
				d.blackoutUntil = c.At + 220*time.Millisecond
			case artdir.CueFlash:
				if c.Strength > d.flashPulse {
					d.flashPulse = c.Strength
				}
			case artdir.CueHeroAwaken:
				d.heroState = "awaken"
				d.heroDissolve = 0
			case artdir.CueHeroTransform:
				d.heroState = "transform"
				d.heroDissolve = 0.15
			case artdir.CueHeroDissolve:
				d.heroState = "dissolve"
				d.heroDissolve = 0.75
			case artdir.CueHeroReForm:
				d.heroState = "re_form"
				d.heroDissolve = 0
			case artdir.CueTransitionCut:
				if !freeFlow && isPhraseStart {
					cutFlag = true
				}
			}
		}
		d.cueCursor++
	}

	// 3. Look-ahead 1 phrase (~8 bars): Prewarm upcoming scene & plate cleanly without blocking.
	nextSceneIdx := d.activeSceneIdx + 1
	if nextSceneIdx < len(d.scenes) && d.prewarmedScene != nextSceneIdx {
		scNext := &d.scenes[nextSceneIdx]
		bpm := clk.BPM
		if bpm < 40 {
			bpm = d.script.BPM
		}
		onePhrase := time.Duration((8.0 * 240.0 / float64(bpm)) * float64(time.Second))
		if compTime+onePhrase >= scNext.Start {
			d.prewarmedScene = nextSceneIdx
			if d.prewarm != nil {
				d.prewarm(PrewarmRequest{
					TrackKey:     d.script.TrackKey,
					SceneIndex:   nextSceneIdx,
					WorldDNAHash: scNext.WorldDNAHash,
					PlateID:      scNext.PlateID,
				})
			}
		}
	}

	sc := &d.scenes[d.activeSceneIdx]
	out.SceneIndex = sc.Index
	out.SceneIntent = sc.Intent
	out.Intensity = sc.Intensity
	out.ActiveChannels = sc.ActiveChanCnt

	// 4. Reaction channels (stems when TrackProfile.Stems present, else live clock.Features).
	inKick, inSnare, inHat, inVocal, inBass := feat.Kick, feat.Snare, feat.Hat, feat.Vocal, feat.Bass
	if d.profile != nil && d.profile.Stems != nil && d.profile.Stems.SampleRateHz > 0 {
		sIdx := int(compTime.Seconds() * float64(d.profile.Stems.SampleRateHz))
		if sIdx >= 0 {
			if sIdx < len(d.profile.Stems.Drums) {
				dEnv := d.profile.Stems.Drums[sIdx]
				if dEnv > inKick {
					inKick = dEnv
				}
			}
			if sIdx < len(d.profile.Stems.Bass) {
				bEnv := d.profile.Stems.Bass[sIdx]
				if bEnv > inBass {
					inBass = bEnv
				}
			}
			if sIdx < len(d.profile.Stems.Vocals) {
				vEnv := d.profile.Stems.Vocals[sIdx]
				if vEnv > inVocal {
					inVocal = vEnv
				}
			}
		}
	}

	decay := float32(math.Exp(float64(-dtSec / 0.085)))
	if !sc.ReactKick {
		inKick = 0
	}
	if !sc.ReactSnare {
		inSnare = 0
	}
	if !sc.ReactHat {
		inHat = 0
	}
	if !sc.ReactVocal {
		inVocal = 0
	}
	if !sc.ReactBass {
		inBass = 0
	}
	d.envKick = stepEnv(d.envKick, inKick, decay)
	d.envSnare = stepEnv(d.envSnare, inSnare, decay)
	d.envHat = stepEnv(d.envHat, inHat, decay)
	d.envVocal = stepEnv(d.envVocal, inVocal, decay)
	d.envBass = stepEnv(d.envBass, inBass, decay)

	if sc.ReactSnare && inSnare > 0.72 && float32(sc.Intensity) >= 3 && d.flashPulse < 0.55 {
		d.flashPulse = inSnare * 0.7
	}
	d.flashPulse *= float32(math.Exp(float64(-dtSec / 0.055)))

	// 5. Interpolate active Shot & Camera Rig (smoothstep easing on musical span, handheld <= 5 cm).
	shotIdx, shot := d.findShotAtTime(sc, compTime)
	if shotIdx != d.activeShotIdx && !freeFlow && isPhraseStart {
		d.activeShotIdx = shotIdx
		cutFlag = true
	}
	out.Camera = computeCameraState(sc, shot, compTime, clk.BeatPhase, cutFlag, freeFlow)

	// 6. Beat-warped PlateCue & zero-stall procedural fallback when plate isn't ready.
	plateBright := false
	if sc.PlateID != "" {
		if pl := d.findPlate(sc.PlateID); pl != nil {
			bpm := clk.BPM
			if bpm < 40 {
				bpm = d.script.BPM
			}
			if bpm < 40 {
				bpm = 124
			}
			spanSec := math.Max(1.0, (sc.End - sc.Start).Seconds())
			localSec := math.Max(0.0, (compTime - sc.Start).Seconds())
			canonTotalBeats := float64(maxInt(4, pl.CanonicalBars) * 4)
			canonBeat := math.Mod((localSec/spanSec)*canonTotalBeats, canonTotalBeats)
			plateBright = sc.SectionKind == clock.SectionDrop && d.envKick > 0.75

			out.Plate = PlateCue{
				Active:               pl.Info.Ready,
				PlateID:              pl.ID,
				DNAHash:              pl.DNAHash,
				RGBPath:              pl.Info.RGBPath,
				GBuffPath:            pl.Info.GBuffPath,
				CanonicalBeat:        float32(canonBeat),
				Rate:                 bpm / 128.0,
				RelightGain:          0.35 + 0.55*d.envKick + 0.25*d.envSnare,
				Opacity:              1.0,
				VoidMode:             pl.VoidMode,
				DimFactor:            1.0,
				FallbackToProcedural: !pl.Info.Ready,
			}
		}
	}

	// 7. Safety limiter output stage (<= 3 flashes/s across procedural & plates).
	safeFlash, plateDim, recentFlashes := d.safety.Evaluate(compTime, d.flashPulse, plateBright)
	if out.Plate.Active {
		out.Plate.DimFactor = plateDim
	}

	out.Strobe = StrobeState{
		Flash:            safeFlash,
		Blackout:         d.blackoutActive,
		RecentFlashCount: recentFlashes,
		SuppressedCount:  d.safety.SuppressedTotal(),
	}

	// Unknown next track outro hold smoothly drops intensity without cutting to black.
	intensityScale := float32(sc.Intensity) / 5.0
	if d.unknownOutro && sc.SectionKind == clock.SectionOutro {
		intensityScale *= 0.35
	}
	if d.blackoutActive {
		intensityScale = 0.04
	}

	out.Lights = LightingState{
		KeyGain:     (0.35 + 0.65*d.envKick) * intensityScale,
		RimGain:     (0.30 + 0.70*d.envVocal) * intensityScale,
		AmbientGain: 0.20 + 0.20*intensityScale,
		KeyColor:    sc.KeyRGB,
		RimColor:    sc.RimRGB,
		AccentColor: sc.AccentRGB,
		ExposureEV:  sc.ExposureEV,
	}
	out.Lasers = LaserState{
		Gain:      (0.15 + 0.85*d.envHat) * intensityScale,
		FanSpread: 0.25 + 0.55*intensityScale,
		Sweep:     float32(math.Sin(float64(compTime.Seconds()) * 1.4)),
		Count:     sc.BeamCount,
		Color:     sc.AccentRGB,
	}
	out.Hero = HeroState{
		Archetype:  sc.HeroArchetype,
		State:      d.heroState,
		Emissive:   (0.25 + 0.75*d.envVocal) * intensityScale,
		Dissolve:   d.heroDissolve,
		PoseWeight: clamp32(0.35 + 0.65*d.envKick),
		VoidMode:   sc.VoidMode,
	}
	out.FX = FXState{
		HazeDensity:     sc.HazeDensity + 0.20*d.envBass,
		ParticleDensity: sc.ParticleDens * (0.4 + 0.6*intensityScale),
		GlowPulse:       safeFlash*0.6 + d.envKick*0.35,
		AudioReactive:   intensityScale,
	}
	out.Look = LookState{
		FamilyID:       d.script.FamilyID,
		ValueKey:       sc.ValueKey,
		LUTName:        sc.LUTName,
		Contrast:       sc.Contrast,
		BloomThreshold: sc.BloomThresh,
		Grain:          sc.Grain,
		WorldDNAHash:   sc.WorldDNAHash,
	}

	// Track-to-track outro handoff (zero black frames on gapless album).
	if d.nextScript != nil && sc.SectionKind == clock.SectionOutro && compTime >= sc.End-3*time.Second {
		d.inTransition = true
		rem := (sc.End - compTime).Seconds()
		d.transitionProg = clamp32(float32(1.0 - rem/3.0))
		out.Transition = TransitionState{
			Active:       true,
			Kind:         d.nextTransition,
			Progress:     d.transitionProg,
			NextTrackKey: d.nextScript.TrackKey,
		}
	} else if d.unknownOutro && sc.SectionKind == clock.SectionOutro {
		out.Transition = TransitionState{
			Active: true,
			Kind:   "ambient_hold",
		}
	}

	d.lastSection = clk.Section
	return out
}

func (d *Director) findSceneAtTime(t time.Duration) int {
	for i := range d.scenes {
		if t >= d.scenes[i].Start && t < d.scenes[i].End {
			return i
		}
	}
	if len(d.scenes) > 0 && t >= d.scenes[len(d.scenes)-1].End {
		return len(d.scenes) - 1
	}
	return d.activeSceneIdx
}

func (d *Director) findSceneForSection(sec clock.SectionKind) int {
	for i := range d.scenes {
		if d.scenes[i].SectionKind == sec {
			return i
		}
	}
	return 0
}

func (d *Director) findShotAtTime(sc *preparedScene, t time.Duration) (int, artdir.Shot) {
	for i, sh := range sc.Shots {
		if t >= sh.Start && t < sh.End {
			return i, sh
		}
	}
	if len(sc.Shots) > 0 {
		return len(sc.Shots) - 1, sc.Shots[len(sc.Shots)-1]
	}
	return 0, artdir.Shot{LensMM: sc.BaseLensMM, Move: "hold"}
}

func (d *Director) findPlate(id string) *preparedPlate {
	for i := range d.plates {
		if d.plates[i].ID == id {
			return &d.plates[i]
		}
	}
	return nil
}

func computeCameraState(sc *preparedScene, sh artdir.Shot, t time.Duration, beatPhase float32, cutFlag, freeFlow bool) CameraState {
	span := (sh.End - sh.Start).Seconds()
	prog := float32(0)
	if span > 0 {
		prog = clamp32(float32((t - sh.Start).Seconds() / span))
	}
	// Smoothstep easing so moves accelerate/decelerate cleanly on musical boundaries.
	eased := prog * prog * (3.0 - 2.0*prog)

	rig := parseCameraRig(sh.Move)
	pos := [3]float32{0, 2.2, 9.5}
	look := [3]float32{0, 2.0, 0}

	switch rig {
	case RigDolly:
		pos[2] = 11.0 - 3.6*eased
	case RigCrane:
		pos[1] = 1.6 + 3.2*eased
		pos[2] = 10.5 - 1.5*eased
	case RigOrbit:
		ang := float64(eased) * 0.55
		pos[0] = float32(math.Sin(ang) * 8.5)
		pos[2] = float32(math.Cos(ang) * 8.5)
	case RigFlyThrough:
		// Smooth Hermite curve through world arch
		pos[0] = float32(math.Sin(float64(eased)*math.Pi)) * 3.0
		pos[1] = 3.2 - 1.1*eased
		pos[2] = 13.0 - 7.5*eased
	case RigHandheld:
		// Micro-shake strictly capped <= 5 cm (0.05 m)
		amp := sc.HandheldM
		if amp > 0.05 {
			amp = 0.05
		}
		if amp <= 0 {
			amp = 0.025
		}
		pos[0] += amp * float32(math.Sin(float64(t.Seconds())*3.7))
		pos[1] += amp * float32(math.Cos(float64(t.Seconds())*4.3))
	default:
		pos[2] = 9.0 + 0.15*beatPhase
	}

	lensMM := sh.LensMM
	if lensMM <= 0 {
		lensMM = sc.BaseLensMM
	}
	if lensMM <= 0 {
		lensMM = 35
	}
	fov := float32(2.0 * math.Atan(18.0/float64(lensMM)) * 180.0 / math.Pi)
	focusDist := float32(math.Hypot(float64(pos[0]), float64(pos[2])))
	if freeFlow {
		cutFlag = false
	}

	return CameraState{
		Rig:          rig,
		Pos:          pos,
		LookAt:       look,
		FOVDeg:       fov,
		FocalMM:      float32(lensMM),
		FocusDistM:   focusDist,
		Aperture:     sc.DOFAperture,
		MoveProgress: eased,
		CutFlag:      cutFlag,
	}
}

func parseCameraRig(move string) CameraRigKind {
	m := strings.ToLower(move)
	switch {
	case strings.Contains(m, "crane"), strings.Contains(m, "descent"), strings.Contains(m, "tilt"):
		return RigCrane
	case strings.Contains(m, "orbit"), strings.Contains(m, "circl"):
		return RigOrbit
	case strings.Contains(m, "handheld"):
		return RigHandheld
	case strings.Contains(m, "fly"):
		return RigFlyThrough
	case strings.Contains(m, "push"), strings.Contains(m, "dolly"), strings.Contains(m, "track"), strings.Contains(m, "glide"):
		return RigDolly
	default:
		return RigHold
	}
}

func stepEnv(cur, target, decay float32) float32 {
	if target >= cur {
		return cur*0.35 + target*0.65
	}
	return cur * decay
}

func parseHexRGB3(hx string) [3]float32 {
	hx = strings.TrimPrefix(strings.TrimSpace(hx), "#")
	if len(hx) != 6 {
		return [3]float32{1, 1, 1}
	}
	v, err := strconv.ParseUint(hx, 16, 32)
	if err != nil {
		return [3]float32{1, 1, 1}
	}
	return [3]float32{
		float32((v>>16)&0xFF) / 255.0,
		float32((v>>8)&0xFF) / 255.0,
		float32(v&0xFF) / 255.0,
	}
}

func clamp32(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
