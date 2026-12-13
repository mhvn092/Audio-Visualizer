package show

import (
	"context"
	"fmt"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"visualizer/internal/artdir"
	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
	"visualizer/internal/director"
	"visualizer/internal/ear"
	"visualizer/internal/frontier"
	"visualizer/internal/listen"
	"visualizer/internal/render"
	wgpurender "visualizer/internal/render/wgpu"
	"visualizer/internal/room"
	"visualizer/internal/source"
	"visualizer/internal/studio"
	"visualizer/internal/vault"
)

// Config configures the full Phase 4-10 live Colossus Show Engine.
type Config struct {
	StylesDir    string
	VaultDir     string
	LibraryDir   string
	ConfigJSON   string
	FeedbackJSON string
	ProfilesDir  string
	AssetsDir    string
	ReplayWAV    string
	SidecarURL   string
	AutoSidecar  bool
	AllowCloud   bool
	SpotifyToken string
	DDPAddr      string
	OSCAddr      string
	StageLink    string
	BoxMode      bool
	Calibrate    bool
	Switches     frontier.Switches
}

// DefaultConfig returns sensible workspace-relative paths.
func DefaultConfig() Config {
	return Config{
		StylesDir:    filepath.Join("styles", "families"),
		VaultDir:     filepath.Join("assets", "vault"),
		ConfigJSON:   "config.json",
		FeedbackJSON: filepath.Join("assets", "vault", "feedback.json"),
		ProfilesDir:  filepath.Join("assets", "vault", "profiles"),
		AssetsDir:    "assets",
		SidecarURL:   listen.DefaultSidecarURL,
	}
}

// Engine unifies Phase 4 (Listening/Context/Source), Phase 5 (Art Director), Phase 6 (240 Hz Director),
// Phase 7 (Stage Plate/Procedural mapping), Phase 8 (Vault/Studio/GPU Leases), Phase 9 (Room/Box/OSC),
// and Phase 10 (Frontier switches) cleanly behind zero-stall live stepping.
type Engine struct {
	cfg       Config
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup

	lib       *artdir.StyleLibrary
	artDir    *artdir.ArtDirector
	feedback  *artdir.FeedbackStore
	dir       *director.Director
	safety    *director.SafetyLimiter
	calibrator *director.LatencyCalibrator
	latency   director.LatencyConfig
	vlt       *vault.Vault
	leases    *studio.GPULeaseManager
	planner   *studio.Planner
	profiles  *listen.ProfileStore
	sidecar   *listen.SidecarClient
	resolver  *vctx.CoverResolver

	ddpSender *room.UDPRoomSender
	stageLink *frontier.StageLinkSender
	perf      *room.PerformerState
	headTrack *room.HeadTracker
	oscConn   net.PacketConn
	mlProc    *exec.Cmd

	mu           sync.RWMutex
	scanner      *source.LibraryScanner
	bible        *artdir.ShowBible
	activeTrack  string
	activeScript *artdir.ShowScript
	activeFamily string
	activeAlbum  string
	lastDNAHash  string
	recentFams   []string
	plateReady   map[string]director.PlateReadyInfo
	boxMode      bool
	calibrateOn  bool
	lastClickAt  time.Duration
	lastFrame    director.DirectorFrame
	lastStatus   studio.StudioUIStatus

	trackEvents chan trackReq
}

type trackReq struct {
	TrackKey string
	Artist   string
	Title    string
	Album    string
	FilePath string
}

// NewEngine initializes all subsystems non-blockingly and starts background preparation workers.
func NewEngine(cfg Config) (*Engine, error) {
	lib, err := artdir.LoadStyleLibrary(cfg.StylesDir)
	if err != nil {
		return nil, fmt.Errorf("load styles: %w", err)
	}
	vlt, err := vault.Open(cfg.VaultDir, 0)
	if err != nil {
		return nil, fmt.Errorf("open vault: %w", err)
	}
	fb, err := artdir.NewFeedbackStore(cfg.FeedbackJSON)
	if err != nil {
		fb, _ = artdir.NewFeedbackStore("")
	}
	lat, err := director.LoadLatencyConfig(cfg.ConfigJSON)
	if err != nil {
		lat = director.LatencyConfig{AudioOutputLatencyMs: 12, DisplayLatencyMs: 16}
	}
	profStore, _ := listen.NewProfileStore(cfg.ProfilesDir)

	safety := director.NewSafetyLimiter(director.DefaultSafetyConfig())
	leases := studio.NewGPULeaseManager(80.0)
	planner := studio.NewPlanner(vlt, leases)
	ad := artdir.NewArtDirector(lib, fb)
	var scClient *listen.SidecarClient
	if strings.TrimSpace(cfg.SidecarURL) != "" {
		scClient = listen.NewSidecarClient(cfg.SidecarURL)
	}

	ctx, cancel := context.WithCancel(context.Background())
	eng := &Engine{
		cfg:          cfg,
		ctx:          ctx,
		cancel:       cancel,
		lib:          lib,
		artDir:       ad,
		feedback:     fb,
		safety:       safety,
		calibrator:   director.NewLatencyCalibrator(time.Second),
		latency:      lat,
		vlt:          vlt,
		leases:       leases,
		planner:      planner,
		profiles:     profStore,
		sidecar:      scClient,
		resolver:     vctx.NewCoverResolver(cfg.AssetsDir, cfg.AllowCloud),
		perf:         room.NewPerformerState(),
		headTrack:    room.NewHeadTracker(),
		scanner:      source.NewLibraryScanner(),
		plateReady:   make(map[string]director.PlateReadyInfo),
		activeFamily: "chrome_cathedral",
		boxMode:      cfg.BoxMode,
		calibrateOn:  cfg.Calibrate,
		trackEvents:  make(chan trackReq, 16),
	}

	eng.dir = director.NewDirector(lat, safety, func(req director.PrewarmRequest) {
		// Trigger non-blocking Stage / Studio prewarm notifications
		if canon, ok := eng.vlt.LookupCanonicalHero(eng.ActiveFamily()); ok && canon.VaultKey != "" {
			if _, dirPath, hit := eng.vlt.Get(canon.VaultKey); hit {
				eng.registerPlateDir(req.PlateID, dirPath)
			}
		}
	})

	if cfg.DDPAddr != "" {
		if ds, derr := room.NewUDPRoomSender(cfg.DDPAddr, 50); derr == nil {
			eng.ddpSender = ds
		} else {
			log.Printf("[show] DDP setup warning (%s): %v", cfg.DDPAddr, derr)
		}
	}
	if cfg.StageLink != "" || cfg.Switches.EnableStageLinkUE5 {
		addr := cfg.StageLink
		if addr == "" {
			addr = "127.0.0.1:9750"
		}
		if sl, serr := frontier.NewStageLinkSender(true, addr); serr == nil {
			eng.stageLink = sl
		}
	}

	eng.seedSpikeACanonicalPlate()
	eng.startOptionalMLSidecar()
	eng.startOSCListener()
	eng.startBackgroundWorkers()

	// Seed initial track if replaying a local audio file
	if cfg.ReplayWAV != "" {
		base := strings.TrimSuffix(filepath.Base(cfg.ReplayWAV), filepath.Ext(cfg.ReplayWAV))
		eng.NotifyTrackMetadata(ear.TrackMetadata{Title: base, FullTrack: base}, cfg.ReplayWAV)
	}

	return eng, nil
}

func (e *Engine) seedSpikeACanonicalPlate() {
	spikePlate := filepath.Join("spikes", "spike-a-ue5-mrq", "out", "plate")
	rgbP := filepath.Join(spikePlate, "rgb.mkv")
	gbP := filepath.Join(spikePlate, "gbuff.mkv")
	manP := filepath.Join(spikePlate, "plate.json")
	if _, err := os.Stat(rgbP); err != nil {
		return
	}
	if _, err := os.Stat(gbP); err != nil {
		return
	}
	rawRGB, _ := os.ReadFile(rgbP)
	rawGB, _ := os.ReadFile(gbP)
	rawMan, _ := os.ReadFile(manP)
	vk := vault.ComputeKey("ue5_anyma_colossus", "5.8.4-anyma-v2", "chrome_colossus_cathedral", nil)
	_ = e.vlt.Put(vault.EntryMeta{
		Key:          vk,
		Kind:         vault.KindPlate,
		Generator:    "UnrealEditor-Cmd 5.8.4",
		Model:        "Anyma-Chrome-Colossus-Cathedral",
		Licence:      "internal",
		FamilyID:     "chrome_cathedral",
		QualityScore: 0.98,
		Pinned:       true,
	}, map[string][]byte{
		"rgb.mkv":    rawRGB,
		"gbuff.mkv":  rawGB,
		"plate.json": rawMan,
	})
	_ = e.vlt.RegisterCanonicalHero(vault.CanonicalHeroEntry{
		HeroID:       "canon_chrome_colossus_ue5",
		FamilyID:     "chrome_cathedral",
		Archetype:    "chrome_colossus",
		CanonicalBPM: 120,
		Bars:         2,
		VaultKey:     vk,
	})
}

func (e *Engine) startOptionalMLSidecar() {
	if !e.cfg.AutoSidecar || e.sidecar == nil {
		return
	}
	if e.sidecar.Healthy(e.ctx) {
		return
	}
	py := `E:\colossus-ml-venv\Scripts\python.exe`
	srv := filepath.Join("sidecars", "ml", "server.py")
	if _, err := os.Stat(py); err != nil {
		return
	}
	if _, err := os.Stat(srv); err != nil {
		return
	}
	cmd := exec.CommandContext(e.ctx, py, srv)
	if err := cmd.Start(); err == nil {
		e.mlProc = cmd
		log.Printf("[show] started Python ML sidecar (%s)", e.cfg.SidecarURL)
	}
}

func (e *Engine) startOSCListener() {
	if e.cfg.OSCAddr == "" {
		return
	}
	pc, err := net.ListenPacket("udp", e.cfg.OSCAddr)
	if err != nil {
		log.Printf("[show] OSC listen error (%s): %v", e.cfg.OSCAddr, err)
		return
	}
	e.oscConn = pc
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		buf := make([]byte, 1536)
		for {
			_ = pc.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
			n, _, rerr := pc.ReadFrom(buf)
			if rerr != nil {
				if e.ctx.Err() != nil {
					return
				}
				continue
			}
			if cmd, perr := room.ParseOSCMessage(buf[:n]); perr == nil {
				e.perf.ApplyOSC(cmd)
			}
		}
	}()
}

func (e *Engine) startBackgroundWorkers() {
	// Optional local library scan
	if e.cfg.LibraryDir != "" {
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			if refs, err := e.scanner.ScanDirs(e.cfg.LibraryDir); err == nil {
				log.Printf("[show] indexed %d local tracks in %s", len(refs), e.cfg.LibraryDir)
			}
		}()
	}

	// Optional Spotify queue poll
	if e.cfg.SpotifyToken != "" {
		prov := source.NewSpotifyQueueProvider(source.StaticTokenProvider{Token: e.cfg.SpotifyToken})
		prov.StartPolling(e.ctx)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			for {
				select {
				case <-e.ctx.Done():
					return
				case <-prov.Changes():
					if upcoming, uerr := prov.Upcoming(e.ctx, 3); uerr == nil {
						for _, tr := range upcoming {
							e.EnqueuePrepare(trackReq{
								TrackKey: tr.TrackKey,
								Artist:   tr.Artist,
								Title:    tr.Title,
								Album:    tr.Album,
								FilePath: tr.FilePath,
							})
						}
					}
				}
			}
		}()
	}

	// Track / Art Director / Studio lookahead worker
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		for {
			select {
			case <-e.ctx.Done():
				return
			case req := <-e.trackEvents:
				e.prepareAndActivateTrack(req)
			}
		}
	}()
}

// NotifyTrackMetadata updates current track identity from live GSMTC/replay and triggers async show prep.
func (e *Engine) NotifyTrackMetadata(meta ear.TrackMetadata, fallbackPath string) {
	artist := meta.Artist
	title := meta.Title
	if title == "" {
		title = meta.FullTrack
	}
	if title == "" && fallbackPath != "" {
		title = strings.TrimSuffix(filepath.Base(fallbackPath), filepath.Ext(fallbackPath))
	}
	if title == "" {
		return
	}
	tk := vctx.NormalizeTrackKey(artist, title, 0)
	e.mu.RLock()
	same := (e.activeTrack == tk)
	e.mu.RUnlock()
	if same {
		return
	}
	e.EnqueuePrepare(trackReq{
		TrackKey: tk,
		Artist:   artist,
		Title:    title,
		Album:    meta.Album,
		FilePath: fallbackPath,
	})
}

// EnqueuePrepare queues asynchronous listening/art-direction prep non-blockingly.
func (e *Engine) EnqueuePrepare(req trackReq) {
	select {
	case e.trackEvents <- req:
	default:
	}
}

func (e *Engine) prepareAndActivateTrack(req trackReq) {
	// Resolve matched local audio file from library if streamed metadata matches one
	filePath := req.FilePath
	metaRef := source.TrackRef{
		TrackKey: req.TrackKey,
		Artist:   req.Artist,
		Title:    req.Title,
		Album:    req.Album,
		FilePath: filePath,
	}
	if filePath == "" && e.scanner != nil {
		if matched, ok := e.scanner.MatchSnapshot(ear.MediaSnapshot{Artist: req.Artist, Title: req.Title, Album: req.Album}); ok && matched != nil {
			metaRef = *matched
			filePath = matched.FilePath
		}
	}

	var embeddedArt []byte
	if filePath != "" {
		if parsed, artBytes, err := source.ParseAudioTags(filePath); err == nil {
			if parsed.Title != "" {
				metaRef = parsed
			}
			embeddedArt = artBytes
		}
	}

	// Resolve cover art + CoverProfile
	var cover *vctx.CoverProfile
	if img, raw, srcPath, err := e.resolver.ResolveImage(e.ctx, embeddedArt, filePath, "", metaRef.Artist, metaRef.Album, metaRef.Title); err == nil {
		cp := vctx.AnalyzeCover(e.ctx, img, raw, srcPath, metaRef.Title, metaRef.Artist)
		cover = &cp
	}

	// Load cached TrackProfile or build via Python ML sidecar / pure-Go fallback
	var profile *listen.TrackProfile
	if e.profiles != nil {
		if cached, ok := e.profiles.Get(metaRef.TrackKey); ok {
			profile = cached
		}
	}
	if profile == nil {
		if metaRef.FilePath != "" {
			if built, err := listen.BuildProfile(e.ctx, metaRef, cover, e.sidecar); err == nil {
				profile = built
			}
		}
		if profile == nil {
			profile = &listen.TrackProfile{
				TrackKey: metaRef.TrackKey,
				Title:    metaRef.Title,
				Artist:   metaRef.Artist,
				Album:    metaRef.Album,
				AlbumID:  metaRef.AlbumID,
				Source:   listen.SourceStreamed,
				Duration: 210 * time.Second,
				BPM:      124,
				Mood: listen.FuseMood(listen.AudioMoodInput{
					BPM: 124, Loudness: 0.68, Centroid: 0.55, DynamicRange: 0.5, BassRatio: 0.6, Percussiveness: 0.65,
				}, cover, metaRef.Genres, listen.DefaultFusionWeights()),
				Cover: cover,
			}
		}
		if e.profiles != nil {
			_ = e.profiles.Save(profile)
		}
	}

	e.mu.RLock()
	recent := append([]string(nil), e.recentFams...)
	bible := e.bible
	e.mu.RUnlock()

	if bible == nil || (metaRef.Album != "" && bible.Title != metaRef.Album) {
		if b, berr := artdir.BuildShowBible(e.lib, "live_"+metaRef.TrackKey, metaRef.Album, metaRef.Album != "", []*listen.TrackProfile{profile}, e.feedback, 42); berr == nil {
			bible = b
		}
	}

	seed := uint64(42 + len(recent))
	draft, err := e.artDir.ComposeTrack(e.ctx, profile, bible, recent, false, seed, e.cfg.AllowCloud)
	if err != nil {
		log.Printf("[show] ComposeTrack error (%s): %v", metaRef.Title, err)
		return
	}

	// Schedule Studio L0-L4 planner & check Canonical Hero Bank plate availability
	scriptsMap := map[string]*artdir.ShowScript{profile.TrackKey: draft.Script}
	_ = e.planner.PlanQueue([]*listen.TrackProfile{profile}, scriptsMap, nil, 240)
	st := e.planner.Status()

	e.dir.LoadScript(draft.Script, profile)
	if canon, ok := e.vlt.LookupCanonicalHero(draft.Script.FamilyID); ok {
		if _, dirPath, hit := e.vlt.Get(canon.VaultKey); hit {
			for _, pr := range draft.Script.Plates {
				e.registerPlateDir(pr.ID, dirPath)
			}
		}
	}

	e.mu.Lock()
	e.activeTrack = req.TrackKey
	e.bible = bible
	e.activeScript = draft.Script
	e.activeFamily = draft.Script.FamilyID
	e.activeAlbum = metaRef.AlbumID
	if mainDNA := draft.Script.Variants[artdir.VariantMain]; mainDNA != nil {
		e.lastDNAHash = mainDNA.DNAHash
	}
	e.recentFams = append(e.recentFams, draft.Script.FamilyID)
	if len(e.recentFams) > 20 {
		e.recentFams = e.recentFams[len(e.recentFams)-20:]
	}
	e.lastStatus = st
	e.mu.Unlock()

	log.Printf("[show] Active: %q by %s -> family=%s mood(E=%.2f V=%.2f) plates=%d",
		metaRef.Title, metaRef.Artist, draft.Script.FamilyID, profile.Mood.Energy, profile.Mood.Valence, len(draft.Script.Plates))
}

func (e *Engine) registerPlateDir(plateID, dirPath string) {
	if plateID == "" || dirPath == "" {
		return
	}
	rgb := filepath.Join(dirPath, "rgb.mkv")
	gb := filepath.Join(dirPath, "gbuff.mkv")
	if _, err := os.Stat(rgb); err != nil {
		return
	}
	if _, err := os.Stat(gb); err != nil {
		return
	}
	info := director.PlateReadyInfo{
		PlateID:   plateID,
		RGBPath:   rgb,
		GBuffPath: gb,
		Ready:     true,
	}
	e.dir.SetPlateReady(info)
	e.mu.Lock()
	e.plateReady[plateID] = info
	e.mu.Unlock()
}

// ActiveFamily returns current Art Director style family ID cleanly.
func (e *Engine) ActiveFamily() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.activeFamily == "" {
		return "chrome_cathedral"
	}
	return e.activeFamily
}

// Step advances live show direction, handles Performer/Room/Safety/BoxMode state, and produces a
// Stage-ready render.Frame with zero critical-path blocking.
func (e *Engine) Step(clk clock.Clock, feat clock.Features, in render.InputEvents, dtSec float32) render.Frame {
	e.handleInputs(in)

	// Enforce live vs Studio GPU Lease boundaries based on current section energy
	if clk.Section == clock.SectionDrop || clk.Section == clock.SectionBuild {
		e.leases.SetLiveMode(studio.LeaseNone, "Drop/Build Stage priority")
	} else if feat.Silent {
		e.leases.SetLiveMode(studio.LeaseIdle, "Audio idle")
	} else {
		e.leases.SetLiveMode(studio.LeaseQuiet, "Quiet section")
	}

	df := e.dir.Tick(clk, feat, dtSec)
	if df.Look.FamilyID == "" {
		df.Look.FamilyID = e.ActiveFamily()
	}

	// Apply live PerformerState overrides safely
	e.applyPerformerOverrides(&df)

	// Calibration click+flash pulse overlay (Task 6)
	if e.calibrateOn {
		pulse := e.calibrator.Step(clk.T)
		if pulse.Active {
			df.Strobe.Flash = 0.85
			e.lastClickAt = pulse.ClickAt
		}
	}

	// Send Room DDP lighting (40-60 Hz) & StageLink (if enabled) non-blockingly
	if e.ddpSender != nil {
		_, _ = e.ddpSender.SendDDPIfDue(time.Now(), 30, df)
	}
	if e.stageLink != nil {
		e.stageLink.SendFrame(df)
	}

	e.mu.Lock()
	e.lastFrame = df
	boxOn := e.boxMode
	e.mu.Unlock()

	rf := wgpurender.DirectorToRenderFrame(df, feat, dtSec)
	if boxOn {
		eye := e.headTrack.Step(time.Now())
		frust := room.ComputeOffAxisProjection(eye, 1.20, 0.68, 0.35, 140.0)
		rf.OffAxisEnabled = true
		rf.OffAxisProj = frust.ProjColMajor
	}
	return rf
}

func (e *Engine) handleInputs(in render.InputEvents) {
	e.mu.RLock()
	tk, fam, dnaHash, alb := e.activeTrack, e.activeFamily, e.lastDNAHash, e.activeAlbum
	e.mu.RUnlock()

	if in.LoveWorld && fam != "" && e.feedback != nil {
		_ = e.feedback.Record(tk, fam, dnaHash, artdir.FeedbackLoveWorld)
		log.Printf("[show] Feedback logged: LOVE %s (%s)", fam, tk)
	}
	if in.WrongVibe && fam != "" && e.feedback != nil {
		_ = e.feedback.Record(tk, fam, dnaHash, artdir.FeedbackWrongVibe)
		e.EnqueuePrepare(trackReq{TrackKey: tk})
		log.Printf("[show] Feedback logged: WRONG VIBE %s -> replanning", fam)
	}
	if in.SkipScene && fam != "" && e.feedback != nil {
		_ = e.feedback.Record(tk, fam, dnaHash, artdir.FeedbackSkipScene)
	}
	if in.ToggleBlackout {
		_ = e.perf.ToggleManualBlackout()
	}
	if in.ToggleStrobeKill {
		e.safety.SetStrobeOff(true)
		e.perf.ApplyOSC(room.OSCCommand{Address: "/colossus/strobe_kill", Float: 1})
		log.Printf("[show] Safety strobe kill activated")
	}
	if in.PinAlbum && alb != "" {
		_ = e.vlt.SetAlbumPinned(alb, true)
		log.Printf("[show] Pinned album %q in Vault", alb)
	}
	if in.ToggleBoxMode {
		e.mu.Lock()
		e.boxMode = !e.boxMode
		on := e.boxMode
		e.mu.Unlock()
		log.Printf("[show] Box Mode off-axis projection: %v", on)
	}
	if in.ToggleCalibrate {
		e.mu.Lock()
		e.calibrateOn = !e.calibrateOn
		e.mu.Unlock()
	}
}

func (e *Engine) applyPerformerOverrides(df *director.DirectorFrame) {
	fader, strobeKill, blackout := e.perf.Snapshot()
	if fader != 1.0 {
		df.Lights.KeyGain *= fader
		df.Lights.RimGain *= fader
		df.Lasers.Gain *= fader
		df.FX.ParticleDensity *= fader
	}
	if strobeKill {
		df.Strobe.Flash = 0
	}
	if blackout {
		df.Strobe.Blackout = true
		df.Lights.KeyGain *= 0.05
		df.Lights.RimGain *= 0.05
	}
}

// HUDStatus formats concise live Art Director / Stage / Studio metrics for window title & HUD.
func (e *Engine) HUDStatus() string {
	e.mu.RLock()
	fam := e.activeFamily
	box := e.boxMode
	df := e.lastFrame
	e.mu.RUnlock()
	if fam == "" {
		fam = "preparing"
	}
	mode := "Proc"
	if df.Plate.Active {
		mode = fmt.Sprintf("Plate4K[%.1fb]", df.Plate.CanonicalBeat)
	}
	st := e.planner.Status()
	return fmt.Sprintf("[%s | %s | %s | Vault:%.1fMB | Box:%v]",
		fam, df.SceneIntent, mode, float64(st.VaultBytes)/(1024*1024), box)
}

// Close releases sockets, SQLite Vault, and optional child ML sidecar cleanly.
func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.cancel()
	if e.oscConn != nil {
		_ = e.oscConn.Close()
	}
	if e.ddpSender != nil {
		_ = e.ddpSender.Close()
	}
	if e.stageLink != nil {
		_ = e.stageLink.Close()
	}
	e.wg.Wait()
	if e.vlt != nil {
		_ = e.vlt.Close()
	}
}
