package wgpu

import (
	"math"

	"visualizer/internal/clock"
	"visualizer/internal/render"
)

// stageState is the fully resolved per-frame state of the Chrome Colossus world: camera, lights, hero pose and
// effect amounts. It is produced by colossusDirector from the musical clock (or from Frame overrides / look-dev
// controls) and consumed by the uniform packer. Values follow docs/plan/demo/colossus-demo.html.
type stageState struct {
	shot     string
	camPos   [3]float32
	camLook  [3]float32
	fovDeg   float32
	focusDst float32

	key, rim, env, fog, exposure, flash float32
	rimColor, accent                     [3]float32
	look                                 string

	god, beams, spread, sweep float32
	beamCount                 float32
	beamColor                 [3]float32

	lasers, laserFan float32
	laserColor       [3]float32

	seam, seamGrow    float32
	halo, haloSpin    float32
	ring              float32
	shardScale        float32
	shardRadius       float32
	shardDissolve     float32
	heroDissolve      float32
	crowd, spark, dust float32

	vatV, vatStrength float32

	kick, hat, snare, lead float32
	orbit                  float32
	beats                  float64
	blackout               bool
	section                clock.SectionKind
}

var (
	colWhite = [3]float32{1, 1, 1}
	colIce   = [3]float32{0.72, 0.84, 1.0}
	colRed   = [3]float32{1.0, 0.10, 0.06}
	colAmber = [3]float32{1.0, 0.55, 0.22}
)

func mix3(a, b [3]float32, t float32) [3]float32 { return vec3Lerp(a, b, t) }

func expDecay(dt, tau float32) float32 { return float32(math.Exp(float64(-dt / tau))) }

// colossusDirector holds the persistent envelope / sequencing state behind the automatic stage direction.
// It allocates nothing per frame.
type colossusDirector struct {
	kickEnv, hatEnv, snareEnv, leadEnv float32
	strobeEnv                          float32
	lastStrobeT                        float32
	lastCutT                           float32
	energy                             float32

	section      clock.SectionKind
	sectionStart float64
	lastShot     string
	shotStart    float64
	orbit        float32
	prevBeats    float64
	haveBeats    bool
	dropIndex    int
}

// resolveSection returns the effective section kind, falling back to an energy classifier while the
// DIRECTOR (Phase 3) has no section data yet (clock.SectionUnknown).
func (d *colossusDirector) resolveSection(f *render.Frame) clock.SectionKind {
	if f.Clock.Section != clock.SectionUnknown {
		return f.Clock.Section
	}
	e := f.SmoothBass*0.55 + f.Features.Loudness*0.45
	d.energy += (e - d.energy) * clampF(f.DT*0.6, 0, 1)
	switch {
	case d.energy > 0.42:
		return clock.SectionDrop
	case d.energy > 0.24:
		return clock.SectionBreak
	default:
		return clock.SectionIntro
	}
}

func shotCycleDrop(idx int) string {
	switch idx & 3 {
	case 0:
		return "wide"
	case 1:
		return "seam"
	case 2:
		return "top"
	default:
		return "crowd"
	}
}

// update advances envelopes and resolves the complete stage state for this frame.
func (d *colossusDirector) update(f *render.Frame, cfg *WorldConfig, ctl *lookDevControl, strobeOn bool) stageState {
	var S stageState
	dt := clampF(f.DT, 0.0005, 0.1)

	// ---- musical position ----
	beats := float64(f.Clock.Beat) + float64(f.Clock.BeatPhase)
	if f.Clock.Beat == 0 {
		bpm := f.Clock.BPM
		if bpm <= 1 {
			bpm = 120
		}
		beats = float64(f.Clock.Bar*4+f.Clock.BeatInBar) + float64(f.Clock.BeatPhase) + float64(f.Time)*float64(bpm)/60.0
	}
	if ctl != nil && ctl.freezeBeat >= 0 {
		beats = float64(ctl.freezeBeat)
	}
	S.beats = beats
	if d.haveBeats && beats > d.prevBeats {
		sp := d.sectionOrbitSpeed(d.section)
		d.orbit += float32(beats-d.prevBeats) * sp * 0.11
	}
	d.prevBeats = beats
	d.haveBeats = true
	S.orbit = d.orbit

	// ---- envelopes from live features ----
	kickIn := maxF(f.Features.Kick, f.Features.Bass)
	hatIn := maxF(f.Features.Hat, f.Features.Treble)
	snareIn := maxF(f.Features.Snare, f.Features.Onset*0.85)
	leadIn := maxF(f.Features.Vocal*1.2, f.Features.Mid*0.9)
	d.kickEnv = maxF(kickIn, d.kickEnv*expDecay(dt, 0.28))
	d.hatEnv = maxF(hatIn, d.hatEnv*expDecay(dt, 0.10))
	d.snareEnv = maxF(snareIn, d.snareEnv*expDecay(dt, 0.16))
	d.leadEnv = maxF(leadIn, d.leadEnv*expDecay(dt, 1.6))
	S.kick, S.hat, S.snare, S.lead = d.kickEnv, d.hatEnv, d.snareEnv, d.leadEnv

	// ---- sections ----
	sec := d.resolveSection(f)
	if sec != d.section {
		if sec == clock.SectionDrop {
			d.dropIndex++
		}
		d.section = sec
		d.sectionStart = beats
		d.lastCutT = f.Time
		// downbeat flash on entering a drop (rate limited below)
		if sec == clock.SectionDrop {
			d.triggerStrobe(f.Time, 1.0)
		}
	}
	S.section = sec
	barsSince := float32((beats - d.sectionStart) / 4.0)
	barInPhrase := float32(f.Clock.BarInPhrase) + float32(f.Clock.BeatInBar)/4 + f.Clock.BeatPhase/4
	if f.Clock.BPM <= 1 {
		barInPhrase = float32(math.Mod(beats/4, 8))
	}
	sp := clampF(barInPhrase/8, 0, 1) // progress through an 8-bar phrase
	since := float32(beats - d.sectionStart)
	d2 := d.dropIndex%2 == 0 && d.dropIndex > 0 // alternate drops use the red palette

	// ---- shot selection ----
	shot := "reveal"
	su := clampF(sp, 0, 1)
	switch sec {
	case clock.SectionIntro, clock.SectionUnknown:
		shot, su = "reveal", sp
	case clock.SectionBuild:
		switch {
		case barInPhrase < 4:
			shot, su = "crowd", barInPhrase/4
		case barInPhrase < 6:
			shot, su = "profile", (barInPhrase-4)/2
		case barInPhrase < 7.5:
			shot, su = "seam", (barInPhrase-6)/1.5
		default:
			shot, su = "breath", 0
		}
	case clock.SectionDrop:
		shot = shotCycleDrop(int(barsSince / 4))
		su = (barsSince - float32(int(barsSince/4))*4) / 4
	case clock.SectionBreak:
		if barInPhrase < 4 {
			shot, su = "profile", barInPhrase/4
		} else {
			shot, su = "seamslow", (barInPhrase-4)/4
		}
	case clock.SectionOutro:
		shot, su = "pullback", sp
	}
	if f.CameraShot != "" {
		shot = f.CameraShot
		su = sp
	}
	if ctl != nil && ctl.shot != "" {
		shot = ctl.shot
	}
	if shot != d.lastShot {
		d.lastShot = shot
		d.shotStart = beats
		d.lastCutT = f.Time
	}
	S.shot = shot

	// ---- section looks (ported from the demo state()) ----
	S.exposure, S.env, S.fog, S.key, S.rim = 1, 0.5, 0.045, 0, 0
	S.shardRadius = 1
	S.dust = 0.35
	S.laserFan = 0.3
	S.seamGrow = 1
	S.shardScale = 0
	S.spread = 1
	S.beamColor = colIce
	S.laserColor = colRed
	S.haloSpin = float32(beats) * 0.012
	S.crowd = 0
	S.spark = 0
	lookName := "ice_white"
	accentMix := float32(0) // mix toward white
	switch sec {
	case clock.SectionIntro, clock.SectionUnknown:
		S.key = 0.12 + 0.45*smoothstepF(0, 1, sp*1.3)
		S.rim = 0.35 * sp
		S.env = 0.25 + 0.35*sp
		S.fog = 0.05
		S.god = 0.7 + 0.4*smoothstepF(0, 1, sp)
		S.halo = 0.25 * smoothstepF(0, 1, sp)
		S.ring = 0.12 * sp
		S.dust = 0.3
		S.seam = 0.45 + 0.4*sp
	case clock.SectionBuild:
		if d.dropIndex%2 == 1 {
			lookName = "warm_amber"
		}
		S.key = lerpF(0.6, 1.05, sp)
		S.rim = lerpF(0.4, 1.05, sp)
		accentMix = sp
		S.env = 0.5 + 0.4*sp
		S.fog = lerpF(0.048, 0.034, sp)
		S.beamCount = 6
		S.beams = lerpF(0.22, 0.5, smoothstepF(0, 1, sp))
		S.spread = 1 - smoothstepF(0, 1, sp)
		S.beamColor = mix3(colIce, colWhite, sp)
		S.seam = 0.7 * d.snareEnv * sp
		S.halo = 0.3 + 0.6*sp
		S.ring = 0.2 + 0.4*sp
		S.shardScale = smoothstepF(0, 1, sp*1.2)
		S.shardRadius = 1.8 - 0.8*smoothstepF(0, 1, sp)
		S.god = 0.4 * (1 - sp)
		S.dust = 0.42
		S.haloSpin = float32(beats) * 0.03
		S.flash = d.strobeAmp(f.Time, 0.04+0.42*sp*sp, d.snareEnv, strobeOn, 0.55)
		if barInPhrase >= 7.5 { // last half bar: blackout, rim light only
			S.blackout = true
			S.key, S.beams, S.flash, S.seam, S.halo, S.ring, S.god = 0, 0, 0, 0, 0, 0, 0
			S.rim, S.exposure, S.env = 1.5, 0.55, 0.08
			accentMix = 1
		}
	case clock.SectionDrop:
		if d2 {
			lookName = "laser_red"
		}
		S.key = 0.45 + 1.15*d.kickEnv
		S.rim = 1.0
		S.env = 0.95
		S.fog = 0.03
		S.beamCount = 6
		S.beams = 0.72
		S.spread = 0.55 + 0.45*float32(math.Sin(beats*math.Pi/8))
		S.sweep = float32(math.Sin(beats * math.Pi / 16))
		S.beamColor = colIce
		if d2 {
			S.beamColor = colWhite
		}
		S.lasers = 0.5 + 0.9*d.hatEnv
		S.laserFan = 0.28 + 0.22*float32(math.Sin(beats*math.Pi/8))
		S.laserColor = colRed
		if d2 && int(barsSince)%2 == 0 {
			S.laserColor = colWhite
		}
		S.seamGrow = smoothstepF(0, 1, since)
		S.seam = 5.0 * (1 + 0.08*float32(math.Sin(beats*0.8)))
		if d2 {
			S.seam = 6.5 * (1 + 0.08*float32(math.Sin(beats*0.8)))
		}
		S.halo = 1.5 + 3*float32(math.Exp(float64(-since/2)))
		if d2 {
			S.halo += 0.7
		}
		S.ring = 1.1
		S.haloSpin = float32(beats) * 0.05
		S.shardScale = 1
		if d2 {
			S.shardRadius = 1 - 0.35*(1-smoothstepF(0, 1, since/1.5))
			S.shardDissolve = 0.9 * (1 - smoothstepF(0, 1, since/1.5))
		}
		S.crowd, S.spark, S.dust = 1, 0.8, 0.3
		cutSince := f.Time - d.lastCutT
		fl := float32(math.Exp(float64(-since / 4 / 0.35)))
		if cutSince < 0.5 {
			fl = maxF(fl, 0.22*float32(math.Exp(float64(-cutSince/0.25))))
		}
		if strobeOn {
			S.flash = d.strobeAmp(f.Time, 1, d.snareEnv, true, 0.75)
		} else {
			S.exposure = 1 + 0.35*fl
		}
	case clock.SectionBreak:
		lookName = "warm_amber"
		S.key = 0.35 + 0.1*float32(math.Sin(beats*0.2))
		S.rim = 0.9
		S.env = 0.6
		S.fog = 0.056
		S.beamCount = 2
		S.beams = 0.4
		S.spread = 0.3
		S.beamColor = colAmber
		S.seam = 0.8 + 2.4*d.leadEnv
		S.halo = 0.55
		S.ring = 0.28
		S.haloSpin = float32(beats) * 0.015
		S.shardScale = 1
		S.shardDissolve = smoothstepF(0, 1, sp*1.6)
		S.dust = 0.6
		S.spark = 0.15
	case clock.SectionOutro:
		fade := 1 - smoothstepF(0, 1, sp)
		S.key = 0.45 * fade
		S.rim = 0.6 * fade
		S.env = 0.3 + 0.4*fade
		S.fog = lerpF(0.04, 0.075, sp)
		S.beamCount = 2
		S.beams = 0.3 * fade
		S.spread = 0.4
		S.seam = 3 * fade
		S.halo = 0.5 * fade
		S.ring = 0.4 * fade
		S.shardScale = fade
		S.shardDissolve = 0.5 * (1 - fade)
		S.dust = 0.5
		S.exposure = 0.4 + 0.6*fade
		lookName = "laser_red"
	}
	// close-up lighting: darker metal so the seam carries the frame
	if shot == "seam" || shot == "seamslow" {
		S.env *= 0.20
		S.key *= 0.22
		S.rim *= 0.30
		S.fog *= 0.45
		S.beams, S.god = 0, 0
		S.seam *= 0.6
	}
	if sec == clock.SectionBuild || sec == clock.SectionDrop || sec == clock.SectionBreak {
		S.seam += cfg.Hero.SeamMelodyGain * 0.04 * d.leadEnv
		if S.seam > 0.05 {
			S.seam += cfg.Hero.SeamKickGain * 0.05 * d.kickEnv
		}
	}

	// ---- look palette (Frame / look-dev overrides win) ----
	if f.LookOverride != "" {
		lookName = f.LookOverride
	}
	if ctl != nil && ctl.look != "" {
		lookName = ctl.look
	}
	pal, ok := cfg.Looks[lookName]
	if !ok {
		pal = LookPalette{Accent: colIce, Rim: [3]float32{0.35, 0.55, 0.95}}
	}
	S.look = lookName
	S.accent = mix3(pal.Accent, colWhite, accentMix)
	S.rimColor = mix3(pal.Rim, colWhite, accentMix)
	if sec == clock.SectionDrop && !d2 {
		S.accent = mix3(pal.Accent, colWhite, 0.55)
	}

	// ---- hero pose (VAT scrubbing) ----
	S.vatStrength = 1
	breathAmp := clampF(cfg.Hero.VATBreathStrength*12.5, 0, 1)
	breath := 0.5 + 0.5*float32(math.Sin(float64(f.Time)*0.6))
	S.vatV = 0.0 + 0.25*breath*breathAmp
	S.vatStrength = breathAmp
	if sec == clock.SectionDrop {
		aw := smoothstepF(0, 1, since) // awakening over one beat
		S.vatV = lerpF(S.vatV, 0.25+0.25*aw, aw)
		S.vatStrength = lerpF(S.vatStrength, 1, aw)
	}
	pose := f.PoseOverride
	if ctl != nil && ctl.pose != "" {
		pose = ctl.pose
	}
	S.heroDissolve = clampF(f.Dissolve, 0, 1)
	if sec == clock.SectionBreak {
		S.heroDissolve = maxF(S.heroDissolve, smoothstepF(0, 1, sp*1.6)*0.85)
	}
	if ctl != nil && ctl.dissolve >= 0 {
		S.heroDissolve = ctl.dissolve
	}
	switch pose {
	case "monolith", "breath":
		S.vatV, S.vatStrength = 0.1, breathAmp
	case "kneel", "awaken":
		S.vatV, S.vatStrength = 0.30, 1
	case "reach", "wings":
		S.vatV, S.vatStrength = 0.56, 1
	case "hover":
		S.vatV, S.vatStrength = 0.62, 1
	case "shatter":
		S.vatV, S.vatStrength = 0.75+0.25*maxF(S.heroDissolve, 0.2), 1
	}

	// ---- camera ----
	S.camPos, S.camLook, S.fovDeg = d.camera(cfg, shot, su, float32(beats), f.Time, d.kickEnv, sp)
	if ctl != nil && ctl.freeCam {
		S.camPos, S.camLook, S.fovDeg = ctl.freeCamera()
	}
	S.focusDst = vec3Len(vec3Sub(S.camLook, S.camPos))
	if cfg.Lens.FocusDistance > 0 && ctl != nil && ctl.freeCam {
		S.focusDst = cfg.Lens.FocusDistance
	}

	// global scene exposure / look-dev overrides
	if ctl != nil {
		S.exposure *= ctl.exposureMul
	}
	return S
}

func maxF(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func (d *colossusDirector) sectionOrbitSpeed(sec clock.SectionKind) float32 {
	switch sec {
	case clock.SectionIntro, clock.SectionUnknown:
		return 0.15
	case clock.SectionBuild:
		return 0.3
	case clock.SectionDrop:
		return 1.0
	case clock.SectionBreak:
		return 0.25
	default:
		return 0.35
	}
}

// triggerStrobe starts a strobe pulse if the photosensitivity limiter allows it (min 0.45 s between flashes,
// i.e. never more than ~2.2 flashes per second; art-direction.md section 7).
func (d *colossusDirector) triggerStrobe(now float32, level float32) {
	if d.strobeEnv == 0 || now-d.lastStrobeT >= strobeMinInterval || now < d.lastStrobeT {
		d.lastStrobeT = now
		d.strobeEnv = level
	}
}

const strobeMinInterval = 0.45

// strobeAmp converts the limited strobe envelope into the final additive flash amount.
func (d *colossusDirector) strobeAmp(now float32, amp, env float32, strobeOn bool, trigger float32) float32 {
	if !strobeOn {
		return 0
	}
	if trigger > 0 && env >= trigger {
		d.triggerStrobe(now, 1.0)
	}
	dt := now - d.lastStrobeT
	if dt < 0 {
		dt = 0
	}
	e := d.strobeEnv * float32(math.Exp(float64(-dt/0.045)))
	return amp * e * 0.45
}

func handheld(x float32) (float32, float32) {
	hx := float32(math.Sin(float64(x)*0.61))*0.04 + float32(math.Sin(float64(x)*0.23))*0.05
	hy := float32(math.Sin(float64(x)*0.47+1.3)) * 0.03
	return hx, hy
}

// camera resolves the shot rig. World-file shots (cfg.CameraShots) define the end pose of each move; the move itself
// (push-in, orbit, overhead slide, pull-back) follows the demo choreography.
func (d *colossusDirector) camera(cfg *WorldConfig, shot string, u, beats, time, kick, sp float32) ([3]float32, [3]float32, float32) {
	e := smoothstepF(0, 1, u)
	name := shot
	switch shot {
	case "seamslow":
		name = "seam"
	case "reveal2":
		name = "reveal"
	case "wide2":
		name = "wide"
	case "pullback", "breath":
		name = "reveal"
	}
	spec, ok := cfg.CameraShots[name]
	if !ok {
		spec = CameraShotSpec{Pos: [3]float32{0, 3, 18}, LookAt: [3]float32{0, 4.4, 0}, FOVDeg: 36}
	}
	pos, look, fov := spec.Pos, spec.LookAt, spec.FOVDeg
	hx, hy := handheld(time)
	mirror := float32(1)
	if shot == "seamslow" {
		mirror = -1
	}
	switch name {
	case "reveal":
		dir := vec3Sub(pos, look)
		start := vec3Add(look, vec3Scale(dir, 1.8))
		start[1] = pos[1] - 0.9
		switch shot {
		case "pullback":
			pos = vec3Lerp(pos, vec3Add(look, vec3Scale(dir, 2.2)), e)
		case "breath":
			pos = [3]float32{0, 1.1, 17}
			fov = 32
		default:
			pos = vec3Lerp(start, pos, e)
			look[1] = lerpF(look[1]-0.4, look[1]+0.3, e)
			fov = lerpF(fov-8, fov, e)
		}
	case "crowd":
		start := vec3Add(pos, [3]float32{2.2, 0, 1.7})
		pos = vec3Lerp(start, pos, e)
		pos[0] += hx
		pos[1] += hy
		look[1] = 6.2
	case "profile":
		start := vec3Add(pos, [3]float32{2.5, -0.8, -3.0})
		pos = vec3Lerp(start, pos, e)
	case "seam":
		start := [3]float32{pos[0]*mirror + 0.6, pos[1] - 1.2, pos[2] + 0.9}
		end := [3]float32{pos[0] * mirror, pos[1] + 1.2, pos[2] - 0.9}
		pos = vec3Lerp(start, end, e)
		look = [3]float32{0, lerpF(look[1]-0.1, look[1]+0.6, e), look[2] + 0.15}
	case "wide":
		radius := float32(math.Hypot(float64(pos[0]-look[0]), float64(pos[2]-look[2])))
		a := lerpF(-0.42, 0.42, u)
		if shot == "wide2" {
			a = lerpF(0.75, -0.55, u)
			radius *= 0.75
			pos[1] = 1.2
		}
		pos[0] = float32(math.Sin(float64(a))) * radius
		pos[2] = float32(math.Cos(float64(a))) * radius
	case "top":
		pos[0] = lerpF(0.6, -0.6, u)
		pos[1] = lerpF(pos[1]+8, pos[1], e)
		pos[2] = lerpF(pos[2]+0.5, pos[2]-0.5, e)
	}
	// subtle kick shake
	pos[1] += kick * 0.012
	return pos, look, fov
}

