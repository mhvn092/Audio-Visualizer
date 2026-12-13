package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	vctx "visualizer/internal/context"
	"visualizer/internal/listen"
	"visualizer/internal/replay"
	"visualizer/internal/source"
)

type cliOptions struct {
	audioPath  string
	coverPath  string
	sidecarURL string
	outJSON    string
	allowCloud bool
	noFREC     bool
}

func parseArgs(args []string) (cliOptions, error) {
	var opts cliOptions
	fs := flag.NewFlagSet("analyze", flag.ContinueOnError)
	fs.StringVar(&opts.coverPath, "cover", "", "Optional path to album cover image (.jpg/.png)")
	fs.StringVar(&opts.sidecarURL, "sidecar", listen.DefaultSidecarURL, "Python ML sidecar base URL (set empty to skip)")
	fs.StringVar(&opts.outJSON, "out-json", "", "Output TrackProfile JSON path (default: <track>.profile.json)")
	fs.BoolVar(&opts.allowCloud, "cloud", false, "Allow optional online MusicBrainz/cover lookups")
	fs.BoolVar(&opts.noFREC, "no-frec", false, "Skip writing legacy .frec and .beats.csv outputs")

	// Extract positional arg regardless of whether flags appear before or after it.
	var flagArgs []string
	var posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flagArgs = append(flagArgs, a)
			if !strings.Contains(a, "=") && i+1 < len(args) {
				name := strings.TrimLeft(a, "-")
				if name == "cover" || name == "sidecar" || name == "out-json" {
					flagArgs = append(flagArgs, args[i+1])
					i++
				}
			}
		} else {
			posArgs = append(posArgs, a)
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return opts, err
	}
	posArgs = append(posArgs, fs.Args()...)
	if len(posArgs) < 1 {
		return opts, fmt.Errorf("missing audio track path")
	}
	opts.audioPath = posArgs[0]
	if opts.outJSON == "" {
		base := strings.TrimSuffix(opts.audioPath, filepath.Ext(opts.audioPath))
		opts.outJSON = base + ".profile.json"
	}
	return opts, nil
}

type analyzeSummary struct {
	Profile     *listen.TrackProfile
	CoverDepth  *listen.CoverDepthResult
	SidecarUsed bool
	FRECPath    string
	CSVPath     string
	JSONPath    string
	LockTime    time.Duration
	TotalBeats  int64
}

func runAnalyze(ctx context.Context, opts cliOptions) (*analyzeSummary, error) {
	meta, embeddedArt, err := source.ParseAudioTags(opts.audioPath)
	if err != nil {
		// Still synthesize minimal TrackRef when analyzing bare WAV without rich tags.
		meta = source.TrackRef{
			Source:   "local",
			FilePath: opts.audioPath,
			Format:   source.FormatFromPath(opts.audioPath),
			Title:    strings.TrimSuffix(filepath.Base(opts.audioPath), filepath.Ext(opts.audioPath)),
		}
		meta.TrackKey = vctx.NormalizeTrackKey(meta.Artist, meta.Title, 0)
	}

	// Optional legacy .frec + .beats.csv export for WAV inputs.
	baseName := strings.TrimSuffix(opts.audioPath, filepath.Ext(opts.audioPath))
	var frecPath, csvPath string
	var lockTime time.Duration = -1
	var totalBeats int64
	if !opts.noFREC && strings.EqualFold(filepath.Ext(opts.audioPath), ".wav") {
		wav, werr := replay.ReadWAVFile(opts.audioPath)
		if werr != nil {
			return nil, fmt.Errorf("reading WAV: %w", werr)
		}
		frecPath = baseName + ".frec"
		csvPath = baseName + ".beats.csv"

		rec, rerr := replay.CreateRecorder(frecPath, wav.SampleRate)
		if rerr != nil {
			return nil, fmt.Errorf("creating frec recorder: %w", rerr)
		}
		res, aerr := replay.AnalyzeTrack(wav, rec)
		_ = rec.Close()
		if aerr != nil {
			return nil, fmt.Errorf("replay analysis: %w", aerr)
		}
		lockTime = res.LockTime
		totalBeats = res.TotalBeats

		csvFile, cerr := os.Create(csvPath)
		if cerr != nil {
			return nil, fmt.Errorf("creating CSV: %w", cerr)
		}
		writer := csv.NewWriter(csvFile)
		_ = writer.Write([]string{"timestamp_sec", "bpm", "beat_index", "bar", "beat_in_bar", "confidence"})
		for _, b := range res.Beats {
			_ = writer.Write([]string{
				fmt.Sprintf("%.4f", b.Timestamp.Seconds()),
				fmt.Sprintf("%.2f", b.BPM),
				fmt.Sprintf("%d", b.Beat),
				fmt.Sprintf("%d", b.Bar),
				fmt.Sprintf("%d", b.BeatInBar),
				fmt.Sprintf("%.3f", b.Confidence),
			})
		}
		writer.Flush()
		_ = csvFile.Close()
	}

	// Resolve and analyze CoverProfile if available (explicit -cover flag, embedded art, or assets match).
	var coverProfile *vctx.CoverProfile
	if opts.coverPath != "" {
		raw, rerr := os.ReadFile(opts.coverPath)
		if rerr != nil {
			return nil, fmt.Errorf("read -cover %s: %w", opts.coverPath, rerr)
		}
		img, _, derr := image.Decode(strings.NewReader(string(raw)))
		if derr != nil {
			return nil, fmt.Errorf("decode -cover %s: %w", opts.coverPath, derr)
		}
		cp := vctx.AnalyzeCover(ctx, img, raw, opts.coverPath, meta.Title, meta.Artist)
		coverProfile = &cp
	} else {
		resolver := vctx.NewCoverResolver("assets", opts.allowCloud)
		if img, raw, srcPath, rerr := resolver.ResolveImage(ctx, embeddedArt, opts.audioPath, "", meta.Artist, meta.Album, meta.Title); rerr == nil {
			cp := vctx.AnalyzeCover(ctx, img, raw, srcPath, meta.Title, meta.Artist)
			coverProfile = &cp
		}
	}

	var sidecar *listen.SidecarClient
	sidecarUsed := false
	if strings.TrimSpace(opts.sidecarURL) != "" {
		cand := listen.NewSidecarClient(opts.sidecarURL)
		if cand.Healthy(ctx) {
			sidecar = cand
			sidecarUsed = true
		}
	}

	profile, err := listen.BuildProfile(ctx, meta, coverProfile, sidecar)
	if err != nil {
		return nil, fmt.Errorf("building TrackProfile: %w", err)
	}
	if totalBeats == 0 {
		totalBeats = int64(len(profile.Beats))
	}

	var depth *listen.CoverDepthResult
	if sidecarUsed && coverProfile != nil && coverProfile.SourcePath != "" && coverProfile.SourcePath != "embedded" {
		if d, derr := sidecar.AnalyzeCoverDepth(ctx, coverProfile.SourcePath); derr == nil {
			depth = d
		}
	}

	if opts.outJSON != "" {
		raw, jerr := json.MarshalIndent(profile, "", "  ")
		if jerr != nil {
			return nil, fmt.Errorf("marshal TrackProfile: %w", jerr)
		}
		if werr := os.WriteFile(opts.outJSON, raw, 0644); werr != nil {
			return nil, fmt.Errorf("write %s: %w", opts.outJSON, werr)
		}
	}

	return &analyzeSummary{
		Profile:     profile,
		CoverDepth:  depth,
		SidecarUsed: sidecarUsed,
		FRECPath:    frecPath,
		CSVPath:     csvPath,
		JSONPath:    opts.outJSON,
		LockTime:    lockTime,
		TotalBeats:  totalBeats,
	}, nil
}

func main() {
	opts, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Println("Usage: analyze [-cover img.jpg] [-sidecar http://127.0.0.1:8765] [-out-json out.profile.json] [-no-frec] <track.wav|flac|mp3>")
		os.Exit(1)
	}

	fmt.Printf("Analyzing %s...\n", opts.audioPath)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sum, err := runAnalyze(ctx, opts)
	if err != nil {
		log.Fatalf("Error: %v", err)
	}
	p := sum.Profile

	fmt.Println("──────────────────────────────────────────")
	fmt.Printf("Track Key:        %s\n", p.TrackKey)
	fmt.Printf("Pipeline:         sidecar=%v (source=%s)\n", sum.SidecarUsed, p.Source.String())
	fmt.Printf("Audio Duration:   %.2fs\n", p.Duration.Seconds())
	fmt.Printf("Detected BPM:     %.2f\n", p.BPM)
	if sum.LockTime >= 0 {
		fmt.Printf("Tempo Lock Time:  %.2fs\n", sum.LockTime.Seconds())
	}
	fmt.Printf("Beats / Bars:     %d beats, %d downbeats\n", len(p.Beats), len(p.Downbeats))
	fmt.Printf("Mood Vector:      valence=%.2f energy=%.2f tension=%.2f warmth=%.2f euphoria=%.2f scale=%.2f key=%s %s\n",
		p.Mood.Valence, p.Mood.Energy, p.Mood.Tension, p.Mood.Warmth, p.Mood.Euphoria, p.Mood.Scale, p.Mood.Key, p.Mood.Mode)
	fmt.Printf("Sections (%d):\n", len(p.Sections))
	for _, s := range p.Sections {
		fmt.Printf("  [%6.2fs -> %6.2fs] %-5s E=%.2f I=%.2f B=%.2f\n",
			s.Start.Seconds(), s.End.Seconds(), s.Kind.String(), s.Energy, s.Intensity, s.Brightness)
	}
	if len(p.Moments) > 0 {
		fmt.Printf("Moments (%d):\n", len(p.Moments))
		for _, m := range p.Moments {
			fmt.Printf("  [%6.2fs] %-11s strength=%.2f %s\n", m.At.Seconds(), m.Kind, m.Strength, m.Note)
		}
	}
	if p.Cover != nil {
		acc := p.Cover.Palette[p.Cover.AccentIndex]
		fmt.Printf("Cover Profile:    %dx%d luma=%.2f contrast=%.2f warmth=%.2f accent=OKLab(%.2f,%.2f,%.2f) setting=%q seeds=%v\n",
			p.Cover.Resolution[0], p.Cover.Resolution[1], p.Cover.MeanLuma, p.Cover.Contrast, p.Cover.Warmth,
			acc.L, acc.A, acc.B, p.Cover.Setting, p.Cover.WorldSeeds)
	}
	if sum.CoverDepth != nil {
		fmt.Printf("Cover Depth:      contrast=%.2f fg=%.1f%% model=%s\n",
			sum.CoverDepth.DepthContrast, sum.CoverDepth.ForegroundPct*100, sum.CoverDepth.ModelUsed)
	}
	if sum.FRECPath != "" {
		fmt.Printf("Recorded FREC:    %s\n", sum.FRECPath)
		fmt.Printf("Recorded CSV:     %s\n", sum.CSVPath)
	}
	if sum.JSONPath != "" {
		fmt.Printf("Recorded Profile: %s\n", sum.JSONPath)
	}
	fmt.Println("──────────────────────────────────────────")
}
