package main

import (
	_ "embed"
	"flag"
	"fmt"
	"log"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"visualizer/gfx"
	"visualizer/internal/clock"
	"visualizer/internal/ear"
	"visualizer/internal/render/hud"
	"visualizer/internal/replay"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

//go:embed shaders/visualizer.kage
var visualizerShaderSrc []byte

//go:embed shaders/postprocess.kage
var postprocessShaderSrc []byte

// audioSource is satisfied by both live WASAPI capture and file replay.
type audioSource interface {
	Start() error
	Stop()
	GetFeatures() clock.Features
	GetClock() clock.Clock
	GetLatencyMs() float64
}

type Game struct {
	shaderWatcher *gfx.ShaderWatcher
	postPipeline  *gfx.PostPipeline
	audioCap      audioSource
	metaReader    *ear.MetadataReader
	imgFetcher    *gfx.ImageFetcher
	texLib        *gfx.TextureLibrary
	hud           *hud.MetricsHUD
	startTime     time.Time
	tickCount     int
	beatCooldown  int
	paused        bool

	pendingImgMu    sync.Mutex
	pendingImgPaths []string

	// Written from the shader-watcher goroutine, read on the render thread.
	reloadNoticeUntil atomic.Int64 // unix nanoseconds

	// Smoothed audio values
	smoothBass   float32
	smoothMid    float32
	smoothTreble float32

	// Dynamic act selection driven by audio energy profile
	// 0.0 = Monolith (bass-heavy), 1.0 = Organism (mid/melodic), 2.0 = Constellation (treble/busy)
	actBlend float32

	// Running energy accumulators for act selection (longer time window)
	energyBassAvg   float32
	energyMidAvg    float32
	energyTrebleAvg float32

	// Cumulative audio energy — evolves continuously so shapes at min 5 ≠ min 30
	evolution float32

	// Preallocated per-frame state so Draw() does not allocate (D11)
	uniforms     map[string]any
	screenSize   []float32
	artColor1    []float32
	artColor2    []float32
	artColor3    []float32
	drawOpts     ebiten.DrawRectShaderOptions
	renderScene  func(target *ebiten.Image)
	frameW       int
	frameH       int
	framePhoto   *ebiten.Image
}

func NewGame(replayPath string) (*Game, error) {
	watcher, err := gfx.NewShaderWatcher("shaders/visualizer.kage", visualizerShaderSrc)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize shader watcher: %w", err)
	}

	postPipe, err := gfx.NewPostPipeline(postprocessShaderSrc)
	if err != nil {
		log.Printf("Warning: post pipeline init: %v", err)
	}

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

	game := &Game{
		shaderWatcher:   watcher,
		postPipeline:    postPipe,
		audioCap:        src,
		hud:             hud.NewMetricsHUD(),
		startTime:       time.Now(),
		texLib:          lib,
		imgFetcher:      gfx.NewImageFetcher(),
		pendingImgPaths: make([]string, 0),
		uniforms:        make(map[string]any, 32),
		screenSize:      make([]float32, 2),
		artColor1:       make([]float32, 3),
		artColor2:       make([]float32, 3),
		artColor3:       make([]float32, 3),
	}
	game.renderScene = game.drawScene

	watcher.OnReload = func() {
		game.reloadNoticeUntil.Store(time.Now().Add(2500 * time.Millisecond).UnixNano())
	}
	watcher.Start()

	// The callback runs on the metadata goroutine: it must not touch Game fields
	// that the render thread reads (D3). Track metadata itself is published atomically
	// by the MetadataReader and read via GetCurrent().
	metaReader := ear.NewMetadataReader(func(meta ear.TrackMetadata) {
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
	clk := g.audioCap.GetClock()
	meta := g.metaReader.GetCurrent()
	actNames := []string{"Monolith", "Organism", "Constellation"}
	actIdx := int(g.actBlend) % 3

	titleStr := fmt.Sprintf("Audio-Visualizer (%.0f BPM — %s)", clk.BPM, actNames[actIdx])
	if meta.FullTrack != "" {
		titleStr = fmt.Sprintf("▶ %s (%.0f BPM — %s)", meta.FullTrack, clk.BPM, actNames[actIdx])
	}
	if time.Now().UnixNano() < g.reloadNoticeUntil.Load() {
		titleStr += " [🔥 SHADER HOT-RELOADED]"
	}
	ebiten.SetWindowTitle(titleStr)
}

func lerp(current, target, speed float32) float32 {
	return current + (target-current)*speed
}

func (g *Game) Update() error {
	g.hud.Update()

	if g.tickCount%30 == 0 || g.reloadNoticeUntil.Load() != 0 {
		g.updateWindowTitle()
	}

	// Process downloaded artwork on main thread
	g.pendingImgMu.Lock()
	if len(g.pendingImgPaths) > 0 {
		pathsToProcess := g.pendingImgPaths
		g.pendingImgPaths = make([]string, 0)
		g.pendingImgMu.Unlock()

		for _, path := range pathsToProcess {
			if eimg, feats, err := gfx.LoadSingleImageWithAnalysis(path); err == nil {
				g.texLib.AddTextureWithFeatures(eimg, feats, path)
				log.Printf("Embedded artwork for track: %s (Brightness: %.2f, Warmth: %.2f, Complexity: %.2f)", path, feats.Brightness, feats.Warmth, feats.Complexity)
			}
		}
	} else {
		g.pendingImgMu.Unlock()
	}

	if inpututil.IsKeyJustPressed(ebiten.KeyF11) {
		ebiten.SetFullscreen(!ebiten.IsFullscreen())
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyF3) {
		g.hud.Toggle()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeySpace) || inpututil.IsKeyJustPressed(ebiten.KeyRight) {
		g.texLib.SwitchOnBeat()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyLeft) {
		if len(g.texLib.Textures) > 0 {
			g.texLib.Current = (g.texLib.Current - 1 + len(g.texLib.Textures)) % len(g.texLib.Textures)
			g.texLib.Next = (g.texLib.Current + 1) % len(g.texLib.Textures)
		}
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyP) {
		g.paused = !g.paused
	}
	if g.paused {
		return nil
	}

	g.tickCount++

	// Beat tracking now runs inside the audio goroutine on every hop (D1, D5);
	// Update() only reads the latest published snapshot.
	feat := g.audioCap.GetFeatures()

	// Smooth audio values
	if feat.Bass > g.smoothBass {
		g.smoothBass = lerp(g.smoothBass, feat.Bass, 0.15)
	} else {
		g.smoothBass = lerp(g.smoothBass, feat.Bass, 0.04)
	}
	if feat.Mid > g.smoothMid {
		g.smoothMid = lerp(g.smoothMid, feat.Mid, 0.12)
	} else {
		g.smoothMid = lerp(g.smoothMid, feat.Mid, 0.03)
	}
	if feat.Treble > g.smoothTreble {
		g.smoothTreble = lerp(g.smoothTreble, feat.Treble, 0.12)
	} else {
		g.smoothTreble = lerp(g.smoothTreble, feat.Treble, 0.03)
	}

	// ── Dynamic Act Selection based on audio energy profile ──
	decay := float32(0.005) // Very slow — takes several seconds to shift acts
	g.energyBassAvg = g.energyBassAvg*(1.0-decay) + g.smoothBass*decay
	g.energyMidAvg = g.energyMidAvg*(1.0-decay) + g.smoothMid*decay
	g.energyTrebleAvg = g.energyTrebleAvg*(1.0-decay) + g.smoothTreble*decay

	total := g.energyBassAvg + g.energyMidAvg + g.energyTrebleAvg + 0.001
	bassRatio := g.energyBassAvg / total
	midRatio := g.energyMidAvg / total
	trebleRatio := g.energyTrebleAvg / total

	// Bass-dominant → 0 (Monolith), Mid-dominant → 1 (Organism), Treble-dominant → 2 (Constellation)
	targetAct := float32(0.0)*bassRatio + float32(1.0)*midRatio + float32(2.0)*trebleRatio

	// Artwork complexity bias: simple covers nudge toward Monolith, complex covers toward Constellation
	artFeats := g.texLib.GetCurrentFeatures()
	artBias := (artFeats.Complexity - 0.4) * 0.4
	targetAct = float32(math.Max(0, math.Min(2.0, float64(targetAct+artBias))))

	g.actBlend = lerp(g.actBlend, targetAct, 0.008) // Very slow transition

	// Evolution: cumulative energy that grows continuously over the set
	g.evolution += (g.smoothBass + g.smoothMid + g.smoothTreble) * 0.0003

	if g.beatCooldown > 0 {
		g.beatCooldown--
	} else if feat.Onset > 0.78 {
		g.texLib.SwitchOnBeat()
		g.beatCooldown = 50
	}
	return nil
}

// drawScene renders the main visualizer shader into target. It is stored once as a
// method value (g.renderScene) so no closure is allocated per frame.
func (g *Game) drawScene(target *ebiten.Image) {
	g.drawOpts.Images[0] = g.framePhoto
	g.drawOpts.Images[1] = g.framePhoto
	g.drawOpts.Uniforms = g.uniforms
	target.DrawRectShader(g.frameW, g.frameH, g.shaderWatcher.GetShader(), &g.drawOpts)
}

func (g *Game) Draw(screen *ebiten.Image) {
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()

	meta := g.metaReader.GetCurrent()
	elapsed := float32(time.Since(g.startTime).Seconds())
	speed := meta.Speed
	if speed < 0.1 {
		speed = 1.0
	}
	t := elapsed * speed

	feat := g.audioCap.GetFeatures()
	clk := g.audioCap.GetClock()
	artFeats := g.texLib.GetCurrentFeatures()

	g.screenSize[0], g.screenSize[1] = float32(w), float32(h)
	for i := 0; i < 3; i++ {
		g.artColor1[i] = artFeats.DominantColors[0][i]
		g.artColor2[i] = artFeats.DominantColors[1][i]
		g.artColor3[i] = artFeats.DominantColors[2][i]
	}

	u := g.uniforms
	u["Time"] = t
	u["ScreenSize"] = g.screenSize
	u["Bass"] = feat.Bass
	u["Mid"] = feat.Mid
	u["Treble"] = feat.Treble
	u["Onset"] = feat.Onset
	u["HueOffset"] = meta.HueOffset
	u["GeoMode"] = float32(meta.GeoMode)
	u["SmoothedBass"] = g.smoothBass
	u["SmoothedMid"] = g.smoothMid
	u["SmoothedTreble"] = g.smoothTreble
	u["BPM"] = clk.BPM
	u["BeatPhase"] = clk.BeatPhase
	u["BarCount"] = float32(clk.Bar)
	u["ActBlend"] = g.actBlend
	u["Evolution"] = g.evolution
	u["ArtColor1"] = g.artColor1
	u["ArtColor2"] = g.artColor2
	u["ArtColor3"] = g.artColor3
	u["ArtBrightness"] = artFeats.Brightness
	u["ArtWarmth"] = artFeats.Warmth
	u["ArtComplexity"] = artFeats.Complexity
	u["ArtContrast"] = artFeats.Contrast

	g.frameW, g.frameH = w, h
	g.framePhoto = g.texLib.GetCurrentResized(w, h)

	g.postPipeline.Render(screen, g.renderScene, u)

	g.hud.Draw(screen, clk, feat, g.audioCap.GetLatencyMs())
}

func (g *Game) Layout(outsideWidth, outsideHeight int) (int, int) {
	return outsideWidth, outsideHeight
}

func main() {
	replayPath := flag.String("replay", "", "run visuals from a WAV file instead of loopback capture")
	flag.Parse()

	ebiten.SetWindowSize(1280, 720)
	ebiten.SetWindowTitle("Audio-Visualizer (3D Audio-Reactive GPU Engine)")
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)

	game, err := NewGame(*replayPath)
	if err != nil {
		log.Fatal(err)
	}
	defer game.audioCap.Stop()
	defer game.metaReader.Stop()
	defer game.shaderWatcher.Stop()
	defer game.postPipeline.Stop()

	if err := ebiten.RunGame(game); err != nil {
		log.Fatal(err)
	}
}
