package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"visualizer/gfx"
	"visualizer/internal/clock"
	"visualizer/internal/ear"
	"visualizer/internal/render"
	ebitenrender "visualizer/internal/render/ebiten"
	"visualizer/internal/render/hud"
	wgpurender "visualizer/internal/render/wgpu"
	"visualizer/internal/replay"
	"visualizer/internal/show"
)

// audioSource is satisfied by both live WASAPI capture and file replay.
type audioSource interface {
	Start() error
	Stop()
	GetFeatures() clock.Features
	GetClock() clock.Clock
	GetLatencyMs() float64
}

type Game struct {
	renderer   render.Renderer
	audioCap   audioSource
	metaReader *ear.MetadataReader
	showEng    *show.Engine
	imgFetcher *gfx.ImageFetcher
	texLib     *gfx.TextureLibrary
	hud        *hud.MetricsHUD
	startTime  time.Time
	lastStep   time.Time
	tickCount  uint64
	beatCool   int
	paused     bool

	pendingImgMu    sync.Mutex
	pendingImgPaths []string

	// Written when WGSL hot-reload fires, read on the render thread.
	reloadNoticeUntil atomic.Int64 // unix nanoseconds

	// Smoothed audio values
	smoothBass   float32
	smoothMid    float32
	smoothTreble float32

	// Continuous act energy blend + discrete active world (Task 6: never blend SDFs)
	actBlend        float32
	activeAct       render.WorldID
	prevAct         render.WorldID
	lockedWorld     *render.WorldID
	transitionProg  float32
	transitionKind  render.TransitionKind
	lastArtIdx      int
	lastStats       render.Stats

	// Running energy accumulators for act selection
	energyBassAvg   float32
	energyMidAvg    float32
	energyTrebleAvg float32

	// Cumulative audio energy — evolves continuously so shapes at min 5 != min 30
	evolution float32

	// Preallocated per-frame state so Draw() does not allocate (D11)
	frame      render.Frame
	uniforms   map[string]any
	scalarBuf  [18]float32
	screenSize []float32
	artColor1  []float32
	artColor2  []float32
	artColor3  []float32
}

func (g *Game) initUniforms() {
	g.uniforms = make(map[string]any, 24)
	g.screenSize = make([]float32, 2)
	g.artColor1 = make([]float32, 3)
	g.artColor2 = make([]float32, 3)
	g.artColor3 = make([]float32, 3)

	scalarNames := [18]string{
		"Time", "Bass", "Mid", "Treble", "Onset",
		"HueOffset", "GeoMode", "SmoothedBass", "SmoothedMid", "SmoothedTreble",
		"BPM", "BeatPhase", "BarCount", "ActBlend", "Evolution",
		"ArtBrightness", "ArtWarmth", "ArtComplexity",
	}
	for i, name := range scalarNames {
		g.uniforms[name] = g.scalarBuf[i : i+1]
	}
	g.uniforms["ArtContrast"] = make([]float32, 1)
	g.uniforms["ScreenSize"] = g.screenSize
	g.uniforms["ArtColor1"] = g.artColor1
	g.uniforms["ArtColor2"] = g.artColor2
	g.uniforms["ArtColor3"] = g.artColor3
}

func (g *Game) populateUniforms(w, h int, t float32, meta ear.TrackMetadata, feat clock.Features, clk clock.Clock, artFeats gfx.ArtFeatures) {
	g.screenSize[0], g.screenSize[1] = float32(w), float32(h)
	for i := 0; i < 3; i++ {
		g.artColor1[i] = artFeats.DominantColors[0][i]
		g.artColor2[i] = artFeats.DominantColors[1][i]
		g.artColor3[i] = artFeats.DominantColors[2][i]
	}

	g.scalarBuf[0] = t
	g.scalarBuf[1] = feat.Bass
	g.scalarBuf[2] = feat.Mid
	g.scalarBuf[3] = feat.Treble
	g.scalarBuf[4] = feat.Onset
	g.scalarBuf[5] = meta.HueOffset
	g.scalarBuf[6] = float32(meta.GeoMode)
	g.scalarBuf[7] = g.smoothBass
	g.scalarBuf[8] = g.smoothMid
	g.scalarBuf[9] = g.smoothTreble
	g.scalarBuf[10] = clk.BPM
	g.scalarBuf[11] = clk.BeatPhase
	g.scalarBuf[12] = float32(clk.Bar)
	g.scalarBuf[13] = g.actBlend
	g.scalarBuf[14] = g.evolution
	g.scalarBuf[15] = artFeats.Brightness
	g.scalarBuf[16] = artFeats.Warmth
	g.scalarBuf[17] = artFeats.Complexity
	g.uniforms["ArtContrast"].([]float32)[0] = artFeats.Contrast
}

// populateFrame fills the preallocated render.Frame with zero heap allocations.
func (g *Game) populateFrame(t, dt float32, meta ear.TrackMetadata, feat clock.Features, clk clock.Clock, artFeats gfx.ArtFeatures) {
	g.frame.Time = t
	g.frame.DT = dt
	g.frame.FrameIndex = g.tickCount
	g.frame.Features = feat
	g.frame.Clock = clk
	g.frame.SmoothBass = g.smoothBass
	g.frame.SmoothMid = g.smoothMid
	g.frame.SmoothTreble = g.smoothTreble
	g.frame.ActiveAct = g.activeAct
	g.frame.PrevAct = g.prevAct
	g.frame.TransitionProgress = g.transitionProg
	g.frame.TransitionKind = g.transitionKind
	g.frame.ActBlend = g.actBlend
	g.frame.Evolution = g.evolution
	g.frame.HueOffset = meta.HueOffset
	g.frame.GeoMode = meta.GeoMode
	g.frame.ArtFeatures = artFeats
	if g.hud != nil {
		g.frame.ShowHUD = g.hud.IsVisible()
	}
}

func NewGame(r render.Renderer, replayPath string, showCfg *show.Config) (*Game, error) {
	var src audioSource
	if replayPath != "" {
		wav, err := replay.ReadWAVFile(replayPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read replay file: %w", err)
		}
		src = replay.NewReplaySource(wav, true)
		log.Printf("Replaying %s (%.0f Hz, %.1fs)", replayPath, wav.SampleRate, float64(len(wav.Samples))/wav.SampleRate)
	} else {
		src = ear.NewCapturer()
	}
	if err := src.Start(); err != nil {
		log.Printf("Warning: audio source failed: %v", err)
	}

	lib, err := gfx.NewTextureLibrary()
	if err != nil {
		return nil, fmt.Errorf("failed to load textures: %w", err)
	}

	var showEng *show.Engine
	if showCfg != nil {
		se, serr := show.NewEngine(*showCfg)
		if serr != nil {
			log.Printf("Warning: Colossus v2 Show Engine fallback (%v)", serr)
		} else {
			showEng = se
		}
	}

	now := time.Now()
	game := &Game{
		renderer:        r,
		audioCap:        src,
		showEng:         showEng,
		hud:             hud.NewMetricsHUD(),
		startTime:       now,
		lastStep:        now,
		texLib:          lib,
		imgFetcher:      gfx.NewImageFetcher(),
		pendingImgPaths: make([]string, 0),
		activeAct:       render.WorldChromeColossus,
		prevAct:         render.WorldChromeColossus,
		transitionProg:  1.0,
		lastArtIdx:      -1,
	}
	game.initUniforms()

	if r != nil {
		if img := lib.GetCurrentImage(); img != nil {
			_ = r.Load(context.Background(), render.AssetRef{
				Key:   lib.GetCurrentName(),
				Image: img,
			})
			game.lastArtIdx = lib.Current
		}
	}

	metaReader := ear.NewMetadataReader(func(meta ear.TrackMetadata) {
		if game.showEng != nil {
			game.showEng.NotifyTrackMetadata(meta, "")
		}
		if meta.FullTrack != "" {
			game.imgFetcher.FetchTrackArtwork(meta, func(imgPath string) {
				game.pendingImgMu.Lock()
				game.pendingImgPaths = append(game.pendingImgPaths, imgPath)
				game.pendingImgMu.Unlock()
			})
		}
	})
	metaReader.Start()
	game.metaReader = metaReader

	return game, nil
}

func (g *Game) updateWindowTitle() {
	if g.renderer == nil {
		return
	}
	clk := g.audioCap.GetClock()
	meta := g.metaReader.GetCurrent()
	actName := g.activeAct.String()

	titleStr := fmt.Sprintf("Audio-Visualizer (%.0f BPM — %s)", clk.BPM, actName)
	if meta.FullTrack != "" {
		titleStr = fmt.Sprintf("▶ %s (%.0f BPM — %s)", meta.FullTrack, clk.BPM, actName)
	}
	if g.hud.IsVisible() {
		titleStr += " " + g.hud.FormatSummary(g.lastStats, clk, g.audioCap.GetLatencyMs())
		if g.showEng != nil {
			titleStr += " " + g.showEng.HUDStatus()
		}
	}
	if time.Now().UnixNano() < g.reloadNoticeUntil.Load() {
		titleStr += " [🔥 WGSL HOT-RELOADED]"
	}
	g.renderer.SetWindowTitle(titleStr)
}

func lerp(current, target, speed float32) float32 {
	return current + (target-current)*speed
}

func (g *Game) triggerTransition(kind render.TransitionKind) {
	g.transitionKind = kind
	g.transitionProg = 0.0
}

func (g *Game) syncCurrentArtwork() {
	if g.renderer == nil || g.texLib == nil {
		return
	}
	if g.texLib.Current != g.lastArtIdx {
		g.lastArtIdx = g.texLib.Current
		if img := g.texLib.GetCurrentImage(); img != nil {
			_ = g.renderer.Load(context.Background(), render.AssetRef{
				Key:   g.texLib.GetCurrentName(),
				Image: img,
			})
		}
	}
}

// Step advances simulation state by one frame and processes input events.
func (g *Game) Step(in render.InputEvents, dt float32) {
	g.hud.Update()

	// Process downloaded artwork on main thread
	g.pendingImgMu.Lock()
	if len(g.pendingImgPaths) > 0 {
		pathsToProcess := g.pendingImgPaths
		g.pendingImgPaths = make([]string, 0)
		g.pendingImgMu.Unlock()

		for _, path := range pathsToProcess {
			if img, feats, err := gfx.LoadArtworkImageAndAnalyze(path); err == nil {
				g.texLib.AddArtworkWithFeatures(img, feats, path)
				g.syncCurrentArtwork()
				log.Printf("Embedded artwork for track: %s (Brightness: %.2f, Warmth: %.2f, Complexity: %.2f)", path, feats.Brightness, feats.Warmth, feats.Complexity)
			}
		}
	} else {
		g.pendingImgMu.Unlock()
	}

	if in.ToggleHUD {
		g.hud.Toggle()
		g.updateWindowTitle()
	}
	if in.ResizeW > 0 && in.ResizeH > 0 && g.renderer != nil {
		g.renderer.Resize(in.ResizeW, in.ResizeH)
	}
	if in.NextArtwork {
		g.texLib.SwitchOnBeat()
		g.syncCurrentArtwork()
		g.triggerTransition(render.TransitionGlitchCut)
	}
	if in.PrevArtwork {
		g.texLib.SwitchPrev()
		g.syncCurrentArtwork()
		g.triggerTransition(render.TransitionCrossfade)
	}
	if in.TogglePause {
		g.paused = !g.paused
	}
	if g.paused {
		return
	}

	g.tickCount++

	if g.transitionProg < 1.0 {
		g.transitionProg += dt * 2.5
		if g.transitionProg > 1.0 {
			g.transitionProg = 1.0
		}
	}

	feat := g.audioCap.GetFeatures()

	// Smooth audio values (decay rate 0.07 reaches <= 0.02 within 1s / 60 ticks of silence)
	if feat.Bass > g.smoothBass {
		g.smoothBass = lerp(g.smoothBass, feat.Bass, 0.15)
	} else {
		g.smoothBass = lerp(g.smoothBass, feat.Bass, 0.07)
	}
	if feat.Mid > g.smoothMid {
		g.smoothMid = lerp(g.smoothMid, feat.Mid, 0.12)
	} else {
		g.smoothMid = lerp(g.smoothMid, feat.Mid, 0.07)
	}
	if feat.Treble > g.smoothTreble {
		g.smoothTreble = lerp(g.smoothTreble, feat.Treble, 0.12)
	} else {
		g.smoothTreble = lerp(g.smoothTreble, feat.Treble, 0.07)
	}

	// Dynamic Act Selection based on audio energy profile
	decay := float32(0.005)
	g.energyBassAvg = g.energyBassAvg*(1.0-decay) + g.smoothBass*decay
	g.energyMidAvg = g.energyMidAvg*(1.0-decay) + g.smoothMid*decay
	g.energyTrebleAvg = g.energyTrebleAvg*(1.0-decay) + g.smoothTreble*decay

	total := g.energyBassAvg + g.energyMidAvg + g.energyTrebleAvg + 0.001
	bassRatio := g.energyBassAvg / total
	midRatio := g.energyMidAvg / total
	trebleRatio := g.energyTrebleAvg / total

	targetAct := float32(0.0)*bassRatio + float32(1.0)*midRatio + float32(2.0)*trebleRatio

	artFeats := g.texLib.GetCurrentFeatures()
	artBias := (artFeats.Complexity - 0.4) * 0.4
	targetAct = float32(math.Max(0, math.Min(2.0, float64(targetAct+artBias))))

	g.actBlend = lerp(g.actBlend, targetAct, 0.008)

	// Discrete active act with hysteresis so we never blend two SDFs (Task 6)
	nextAct := render.WorldID(int(math.Round(float64(g.actBlend))))
	if nextAct < render.WorldMonolith {
		nextAct = render.WorldMonolith
	} else if nextAct > render.WorldConstellation {
		nextAct = render.WorldConstellation
	}
	if g.lockedWorld != nil {
		nextAct = *g.lockedWorld
	}
	if nextAct != g.activeAct && g.transitionProg >= 1.0 {
		_ = g.renderer.Prewarm(nextAct)
		g.prevAct = g.activeAct
		g.activeAct = nextAct
		g.triggerTransition(render.TransitionCrossfade)
	}

	g.evolution += (g.smoothBass + g.smoothMid + g.smoothTreble) * 0.0003

	if g.beatCool > 0 {
		g.beatCool--
	} else if feat.Onset > 0.78 {
		g.texLib.SwitchOnBeat()
		g.syncCurrentArtwork()
		g.triggerTransition(render.TransitionFlash)
		g.beatCool = 50
	}

	if g.tickCount%30 == 0 || g.reloadNoticeUntil.Load() != 0 {
		g.updateWindowTitle()
	}
}

func (g *Game) Run() error {
	for {
		now := time.Now()
		dt := float32(now.Sub(g.lastStep).Seconds())
		if dt <= 0 || dt > 0.25 {
			dt = 1.0 / 60.0
		}
		g.lastStep = now

		in := g.renderer.PollInput()
		if in.Quit {
			return nil
		}

		g.Step(in, dt)

		meta := g.metaReader.GetCurrent()
		elapsed := float32(now.Sub(g.startTime).Seconds())
		speed := meta.Speed
		if speed < 0.1 {
			speed = 1.0
		}
		t := elapsed * speed

		feat := g.audioCap.GetFeatures()
		clk := g.audioCap.GetClock()
		artFeats := g.texLib.GetCurrentFeatures()

		g.populateFrame(t, dt, meta, feat, clk, artFeats)
		if g.showEng != nil && g.lockedWorld == nil {
			sf := g.showEng.Step(clk, feat, in, dt)
			sf.ArtFeatures = g.frame.ArtFeatures
			sf.ShowHUD = g.frame.ShowHUD
			sf.TestPattern = g.frame.TestPattern
			sf.LatencyMs = g.audioCap.GetLatencyMs()
			g.frame = sf
		}

		stats, err := g.renderer.Draw(&g.frame)
		if err != nil {
			return err
		}
		g.lastStats = stats
		if stats.HotReloaded {
			g.reloadNoticeUntil.Store(now.Add(2500 * time.Millisecond).UnixNano())
			g.updateWindowTitle()
		}
	}
}

func main() {
	runtime.LockOSThread()

	rendererBackend := flag.String("renderer", "wgpu", "renderer backend: wgpu (default) or ebiten (requires -tags legacy)")
	replayPath := flag.String("replay", "", "run visuals from a WAV file instead of loopback capture")
	testPattern := flag.String("testpattern", "", "optional test pattern (e.g. 'ramp' for 0-5% gray ramp)")
	qualityTier := flag.String("tier", "Ultra", "quality tier: Auto, Low, Medium, High, Ultra")
	winWidth := flag.Int("width", 1920, "window width in physical pixels")
	winHeight := flag.Int("height", 1080, "window height in physical pixels")
	vsync := flag.Bool("vsync", true, "enable vertical sync frame pacing")
	worldFlag := flag.String("world", "auto", "active world: auto (v2 Show Engine, default), colossus, monolith, organism, or constellation")
	worldFile := flag.String("world-file", "shows/worlds/chrome_colossus.yaml", "path to world YAML file for look-dev and presets")
	lookDev := flag.Bool("lookdev", false, "enable live look-dev web control panel on 127.0.0.1:7777")
	lookDevAddr := flag.String("lookdev-addr", "", "custom listen address for live look-dev panel (e.g. 127.0.0.1:7777)")
	enableShow := flag.Bool("show", true, "enable full Phase 4-10 Art Director + Director + Vault Show Engine")
	libraryDir := flag.String("library", "", "local music library root directory for matching GSMTC playback & pre-analysis")
	spotifyTok := flag.String("spotify-token", os.Getenv("SPOTIFY_ACCESS_TOKEN"), "optional Spotify OAuth bearer token for live queue lookahead")
	sidecarURL := flag.String("sidecar", "http://127.0.0.1:8765", "Python ML sidecar URL")
	autoSidecar := flag.Bool("auto-sidecar", false, "automatically start sidecars/ml/server.py if cached CUDA venv is available")
	ddpAddr := flag.String("ddp", "", "optional WLED DDP target host:port (e.g. 192.168.1.50:4048)")
	oscAddr := flag.String("osc", ":9001", "UDP OSC performer control listen address (empty to disable)")
	stageLink := flag.String("stagelink", "", "optional Phase 10 live UE5 StageLink UDP target (e.g. 127.0.0.1:9750)")
	boxMode := flag.Bool("box-mode", false, "start in Phase 9 Fourth-Wall Box Mode off-axis projection")
	calibrate := flag.Bool("calibrate", false, "enable Phase 6 synchronized click+flash latency calibration pulses")
	allowCloud := flag.Bool("cloud", false, "allow optional online cover / MusicBrainz / Claude Vision lookups")
	flag.Parse()

	var r render.Renderer
	switch *rendererBackend {
	case "wgpu":
		r = wgpurender.New()
	case "ebiten":
		r = ebitenrender.New()
	default:
		log.Fatalf("unknown -renderer=%q (want wgpu or ebiten)", *rendererBackend)
	}

	ldAddr := *lookDevAddr
	if *lookDev && ldAddr == "" {
		ldAddr = "127.0.0.1:7777"
	}

	if err := r.Init(render.Config{
		Width:       *winWidth,
		Height:      *winHeight,
		Title:       "Audio-Visualizer (Colossus WebGPU HDR Engine)",
		VSync:       *vsync,
		QualityTier: *qualityTier,
		TestPattern: *testPattern,
		ShaderDir:   "shaders",
		WorldPath:   *worldFile,
		LookDevAddr: ldAddr,
	}); err != nil {
		log.Fatal(err)
	}
	defer r.Close()

	if wr, ok := r.(*wgpurender.WGPURenderer); ok && wr.LookDevAddr() != "" {
		log.Printf("Look-dev control panel listening at http://%s (saving to %s)", wr.LookDevAddr(), *worldFile)
	}

	var showCfg *show.Config
	if *enableShow {
		sc := show.DefaultConfig()
		sc.LibraryDir = *libraryDir
		sc.SpotifyToken = *spotifyTok
		sc.SidecarURL = *sidecarURL
		sc.AutoSidecar = *autoSidecar
		sc.ReplayWAV = *replayPath
		sc.DDPAddr = *ddpAddr
		sc.OSCAddr = *oscAddr
		sc.StageLink = *stageLink
		sc.BoxMode = *boxMode
		sc.Calibrate = *calibrate
		sc.AllowCloud = *allowCloud
		showCfg = &sc
	}

	game, err := NewGame(r, *replayPath, showCfg)
	if err != nil {
		log.Fatal(err)
	}
	if game.showEng != nil {
		defer game.showEng.Close()
	}
	var activeWorldInit render.WorldID = render.WorldChromeColossus
	switch *worldFlag {
	case "colossus", "chrome_colossus":
		w := render.WorldChromeColossus
		game.lockedWorld = &w
		activeWorldInit = w
	case "monolith":
		w := render.WorldMonolith
		game.lockedWorld = &w
		activeWorldInit = w
	case "organism":
		w := render.WorldOrganism
		game.lockedWorld = &w
		activeWorldInit = w
	case "constellation":
		w := render.WorldConstellation
		game.lockedWorld = &w
		activeWorldInit = w
	case "auto":
		// Start in Chrome Colossus stage cleanly while Show Engine loads ShowScripts asynchronously
		activeWorldInit = render.WorldChromeColossus
	default:
		log.Fatalf("unknown -world=%q (want colossus, monolith, organism, constellation, or auto)", *worldFlag)
	}
	game.activeAct = activeWorldInit
	game.prevAct = activeWorldInit
	defer game.audioCap.Stop()
	defer game.metaReader.Stop()

	if err := game.Run(); err != nil {
		log.Fatal(err)
	}
}
