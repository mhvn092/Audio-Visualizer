package listen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
	"visualizer/internal/replay"
	"visualizer/internal/source"
)

// DefaultSidecarURL points to the local Python ML sidecar process (`sidecars/ml/server.py`).
const DefaultSidecarURL = "http://127.0.0.1:8765"

// SidecarResponse matches the JSON contract returned by `sidecars/ml/server.py` `/analyze`.
type SidecarResponse struct {
	BPM           float32          `json:"bpm"`
	Beats         []float64        `json:"beats"`
	Downbeats     []float64        `json:"downbeats"`
	DurationSec   float64          `json:"duration_sec"`
	Key           string           `json:"key"`
	Mode          string           `json:"mode"`
	Sections      []SidecarSection `json:"sections"`
	Moments       []SidecarMoment  `json:"moments"`
	Stems         *StemEnvelopes   `json:"stems,omitempty"`
	OnsetEnvelope []float32        `json:"onset_envelope,omitempty"`
	OnsetHopSec   float64          `json:"onset_hop_sec,omitempty"`
	ModelsUsed    []string         `json:"models_used,omitempty"`
}

// SidecarSection is the JSON representation of a musical section returned by Python ML.
type SidecarSection struct {
	StartSec   float64 `json:"start_sec"`
	EndSec     float64 `json:"end_sec"`
	Kind       string  `json:"kind"` // "intro", "build", "drop", "break", "outro"
	Energy     float32 `json:"energy"`
	Intensity  float32 `json:"intensity"`
	Brightness float32 `json:"brightness"`
	Label      string  `json:"label,omitempty"`
}

// SidecarMoment is the JSON representation of a transition moment returned by Python ML.
type SidecarMoment struct {
	AtSec    float64 `json:"at_sec"`
	Kind     string  `json:"kind"`
	Strength float32 `json:"strength"`
	Note     string  `json:"note,omitempty"`
}

// CoverDepthResult captures optional MiDaS depth/cutout metrics from `/cover`.
type CoverDepthResult struct {
	DepthContrast float32    `json:"depth_contrast"`
	ForegroundPct float32    `json:"foreground_pct"`
	SubjectBounds [4]float32 `json:"subject_bounds"`
	ModelUsed     string     `json:"model_used"`
}

// SidecarClient talks over localhost HTTP/JSON to the optional Python ML sidecar (`sidecars/ml`).
type SidecarClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewSidecarClient initializes a client pointing to baseURL (defaults to DefaultSidecarURL).
func NewSidecarClient(baseURL string) *SidecarClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultSidecarURL
	}
	return &SidecarClient{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTPClient: &http.Client{
			Timeout: 180 * time.Second,
		},
	}
}

// Healthy checks whether the Python ML sidecar responds 200 OK on /health within 1.5s.
func (c *SidecarClient) Healthy(ctx context.Context) bool {
	if c == nil {
		return false
	}
	hctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(hctx, http.MethodGet, c.BaseURL+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// AnalyzeAudio sends an audio file path to `/analyze` for Beat This! / HTDemucs / section inference.
func (c *SidecarClient) AnalyzeAudio(ctx context.Context, audioPath, coverPath string) (*SidecarResponse, error) {
	if c == nil {
		return nil, fmt.Errorf("nil sidecar client")
	}
	payload, err := json.Marshal(map[string]string{
		"audio_path": audioPath,
		"cover_path": coverPath,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/analyze", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("sidecar /analyze HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out SidecarResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8*1024*1024)).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AnalyzeCoverDepth calls `/cover` to run MiDaS depth / foreground separation estimation.
func (c *SidecarClient) AnalyzeCoverDepth(ctx context.Context, coverPath string) (*CoverDepthResult, error) {
	if c == nil {
		return nil, fmt.Errorf("nil sidecar client")
	}
	payload, err := json.Marshal(map[string]string{"cover_path": coverPath})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/cover", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sidecar /cover HTTP %d", resp.StatusCode)
	}
	var res CoverDepthResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&res); err != nil {
		return nil, err
	}
	return &res, nil
}

// BuildProfile builds a complete TrackProfile for a local audio track.
// If sidecar != nil and Healthy(), it enriches beats, downbeats, 4-stem envelopes, sections,
// and moments via Beat This! + HTDemucs + librosa; otherwise it computes everything purely in Go.
func BuildProfile(ctx context.Context, meta source.TrackRef, cover *vctx.CoverProfile, sidecar *SidecarClient) (*TrackProfile, error) {
	if sidecar != nil && meta.FilePath != "" && sidecar.Healthy(ctx) {
		var coverPath string
		if cover != nil {
			coverPath = cover.SourcePath
		}
		if res, err := sidecar.AnalyzeAudio(ctx, meta.FilePath, coverPath); err == nil {
			return profileFromSidecar(meta, cover, res), nil
		}
	}
	return AnalyzeWAVOffline(meta, cover)
}

func profileFromSidecar(meta source.TrackRef, cover *vctx.CoverProfile, res *SidecarResponse) *TrackProfile {
	sections := make([]Section, 0, len(res.Sections))
	var eSum float64
	for _, s := range res.Sections {
		sections = append(sections, Section{
			Start:      time.Duration(math.Round(s.StartSec * float64(time.Second))),
			End:        time.Duration(math.Round(s.EndSec * float64(time.Second))),
			Kind:       parseSectionKind(s.Kind),
			Energy:     clamp01(s.Energy),
			Intensity:  clamp01(s.Intensity),
			Brightness: clamp01(s.Brightness),
			Label:      s.Label,
		})
		eSum += float64(s.Energy)
	}
	meanEnergy := float32(0.5)
	if len(sections) > 0 {
		meanEnergy = float32(eSum / float64(len(sections)))
	}

	moments := make([]Moment, 0, len(res.Moments))
	for _, m := range res.Moments {
		moments = append(moments, Moment{
			At:       time.Duration(math.Round(m.AtSec * float64(time.Second))),
			Kind:     m.Kind,
			Strength: clamp01(m.Strength),
			Note:     m.Note,
		})
	}

	modeProb := float32(0.5)
	if strings.EqualFold(res.Mode, "major") {
		modeProb = 0.8
	} else if strings.EqualFold(res.Mode, "minor") {
		modeProb = 0.2
	}
	mood := FuseMood(AudioMoodInput{
		BPM:            res.BPM,
		Loudness:       meanEnergy,
		Centroid:       0.52,
		DynamicRange:   0.55,
		BassRatio:      0.50,
		Percussiveness: 0.60,
		ModeMajorProb:  modeProb,
		Key:            res.Key,
		Mode:           res.Mode,
	}, cover, meta.Genres, DefaultFusionWeights())

	now := time.Now().UTC()
	return &TrackProfile{
		TrackKey:      meta.TrackKey,
		Title:         meta.Title,
		Artist:        meta.Artist,
		Album:         meta.Album,
		AlbumID:       meta.AlbumID,
		Source:        SourceKnownAudio,
		Duration:      time.Duration(math.Round(res.DurationSec * float64(time.Second))),
		BPM:           res.BPM,
		Beats:         res.Beats,
		Downbeats:     res.Downbeats,
		Sections:      sections,
		Moments:       moments,
		Stems:         res.Stems,
		Mood:          mood,
		MoodCurve:     ComputeMoodCurve(sections, mood),
		Cover:         cover,
		OnsetEnvelope: res.OnsetEnvelope,
		OnsetHopSec:   res.OnsetHopSec,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
}

// AnalyzeWAVOffline runs deterministic pure-Go offline track analysis on a WAV file using
// `internal/replay` + `internal/ear` without requiring Python or network access.
func AnalyzeWAVOffline(meta source.TrackRef, cover *vctx.CoverProfile) (*TrackProfile, error) {
	wav, err := replay.ReadWAVFile(meta.FilePath)
	if err != nil {
		return nil, err
	}
	res, err := replay.AnalyzeTrack(wav, nil)
	if err != nil {
		return nil, err
	}

	durSec := res.Duration.Seconds()
	if durSec <= 0 && wav.SampleRate > 0 {
		durSec = float64(len(wav.Samples)) / wav.SampleRate
	}
	dur := time.Duration(math.Round(durSec * float64(time.Second)))
	beats := make([]float64, len(res.Beats))
	var downbeats []float64
	for i, b := range res.Beats {
		ts := b.Timestamp.Seconds()
		beats[i] = ts
		if b.BeatInBar == 0 {
			downbeats = append(downbeats, ts)
		}
	}

	// Build 50 Hz onset + bass/loudness envelopes directly from waveform frames so
	// Song Memory replay alignment & offline section/moment detection work with zero deps.
	hopSec := defaultMemoryHopSec
	hopSamples := int(math.Round(wav.SampleRate * hopSec))
	if hopSamples < 64 {
		hopSamples = 64
	}
	nHops := len(wav.Samples) / hopSamples
	onsets := make([]float32, nHops)
	loudness := make([]float32, nHops)
	var prevEnergy float64
	var sumLoud, maxLoud float64
	for h := 0; h < nHops; h++ {
		base := h * hopSamples
		var sq float64
		for s := 0; s < hopSamples; s++ {
			v := float64(wav.Samples[base+s])
			sq += v * v
		}
		rms := math.Sqrt(sq / float64(hopSamples))
		normL := math.Min(1.0, rms*3.2)
		loudness[h] = float32(normL)
		flux := math.Max(0, normL-prevEnergy)
		onsets[h] = float32(math.Min(1.0, flux*4.0))
		prevEnergy = normL
		sumLoud += normL
		if normL > maxLoud {
			maxLoud = normL
		}
	}

	sections, moments := deriveSectionsAndMoments(loudness, onsets, hopSec, durSec, res.BPM)
	meanLoud := float32(0.45)
	if nHops > 0 {
		meanLoud = float32(sumLoud / float64(nHops))
	}
	dynRange := clamp01(float32(maxLoud) - meanLoud)
	mood := FuseMood(AudioMoodInput{
		BPM:            res.BPM,
		Loudness:       meanLoud,
		Centroid:       0.50,
		DynamicRange:   dynRange,
		BassRatio:      0.55,
		Percussiveness: clamp01(float32(len(beats)) / float32(math.Max(1, durSec*2.5))),
		ModeMajorProb:  0.50,
	}, cover, meta.Genres, DefaultFusionWeights())

	// Build condensed ~4-second bar-level fallback stem approximations from loudness/onset.
	stems := buildApproxStems(loudness, onsets, hopSec, durSec, res.BPM)

	now := time.Now().UTC()
	return &TrackProfile{
		TrackKey:      meta.TrackKey,
		Title:         meta.Title,
		Artist:        meta.Artist,
		Album:         meta.Album,
		AlbumID:       meta.AlbumID,
		Source:        SourceKnownAudio,
		Duration:      dur,
		BPM:           res.BPM,
		Beats:         beats,
		Downbeats:     downbeats,
		Sections:      sections,
		Moments:       moments,
		Stems:         stems,
		Mood:          mood,
		MoodCurve:     ComputeMoodCurve(sections, mood),
		Cover:         cover,
		OnsetEnvelope: onsets,
		OnsetHopSec:   hopSec,
		CreatedAt:     now,
		UpdatedAt:     now,
	}, nil
}

func deriveSectionsAndMoments(loudness, onsets []float32, hopSec, durSec float64, bpm float32) ([]Section, []Moment) {
	if len(loudness) == 0 || durSec <= 0 {
		return nil, nil
	}
	// Segment into bar-aligned chunks (default 8 bars or ~16 s when BPM unknown).
	barSec := 2.0
	if bpm > 30 {
		barSec = (60.0 / float64(bpm)) * 4.0
	}
	winSec := barSec * 8.0
	if winSec < 8.0 {
		winSec = 8.0
	}
	if winSec > durSec*0.5 {
		winSec = math.Max(2.0, durSec*0.25)
	}
	winHops := maxInt(1, int(math.Round(winSec/hopSec)))

	type winStat struct {
		startSec float64
		endSec   float64
		energy   float32
	}
	var wins []winStat
	for i := 0; i < len(loudness); i += winHops {
		j := minInt(len(loudness), i+winHops)
		var sum float64
		for k := i; k < j; k++ {
			sum += float64(loudness[k])
		}
		wins = append(wins, winStat{
			startSec: float64(i) * hopSec,
			endSec:   float64(j) * hopSec,
			energy:   float32(sum / float64(j-i)),
		})
	}
	if len(wins) == 0 {
		return nil, nil
	}

	var meanE float32
	for _, w := range wins {
		meanE += w.energy
	}
	meanE /= float32(len(wins))

	sections := make([]Section, 0, len(wins))
	var moments []Moment
	for i, w := range wins {
		kind := clock.SectionBreak
		switch {
		case i == 0 && w.energy < meanE*0.95:
			kind = clock.SectionIntro
		case i == len(wins)-1 && w.energy < meanE*0.95 && len(wins) > 2:
			kind = clock.SectionOutro
		case w.energy >= meanE*1.12 || w.energy >= 0.55:
			kind = clock.SectionDrop
		case i+1 < len(wins) && wins[i+1].energy-w.energy > 0.14:
			kind = clock.SectionBuild
			moments = append(moments, Moment{
				At:       time.Duration(math.Round(w.startSec * float64(time.Second))),
				Kind:     "riser",
				Strength: clamp01((wins[i+1].energy - w.energy) * 3.0),
			})
		}

		// Merge adjacent identical section kinds to avoid jittery choppy fragments.
		if len(sections) > 0 && sections[len(sections)-1].Kind == kind {
			prev := &sections[len(sections)-1]
			prev.End = time.Duration(math.Round(w.endSec * float64(time.Second)))
			prev.Energy = (prev.Energy + w.energy) * 0.5
			prev.Intensity = prev.Energy
			continue
		}
		sections = append(sections, Section{
			Start:      time.Duration(math.Round(w.startSec * float64(time.Second))),
			End:        time.Duration(math.Round(w.endSec * float64(time.Second))),
			Kind:       kind,
			Energy:     w.energy,
			Intensity:  w.energy,
			Brightness: clamp01(0.35 + w.energy*0.5),
		})
		if kind == clock.SectionDrop && i > 0 && w.energy-wins[i-1].energy > 0.12 {
			moments = append(moments, Moment{
				At:       time.Duration(math.Round(w.startSec * float64(time.Second))),
				Kind:     "drop",
				Strength: clamp01(0.45 + w.energy*0.55),
			})
		}
	}

	// Detect strong isolated impacts & silences on the hop grid cleanly.
	cooldownSec := 4.0
	lastImpactSec := -cooldownSec
	for i := 1; i < len(onsets); i++ {
		tSec := float64(i) * hopSec
		if onsets[i] > 0.72 && loudness[i] > 0.55 && tSec-lastImpactSec >= cooldownSec {
			moments = append(moments, Moment{
				At:       time.Duration(math.Round(tSec * float64(time.Second))),
				Kind:     "impact",
				Strength: onsets[i],
			})
			lastImpactSec = tSec
		}
	}
	return sections, moments
}

func buildApproxStems(loudness, onsets []float32, hopSec, durSec float64, bpm float32) *StemEnvelopes {
	if len(loudness) == 0 || durSec <= 0 {
		return nil
	}
	barSec := 2.0
	if bpm > 30 {
		barSec = (60.0 / float64(bpm)) * 4.0
	}
	step := maxInt(1, int(math.Round(barSec/hopSec)))
	n := (len(loudness) + step - 1) / step
	drums := make([]float32, 0, n)
	bass := make([]float32, 0, n)
	other := make([]float32, 0, n)
	for i := 0; i < len(loudness); i += step {
		j := minInt(len(loudness), i+step)
		var lSum, oSum float64
		for k := i; k < j; k++ {
			lSum += float64(loudness[k])
			oSum += float64(onsets[k])
		}
		mL := float32(lSum / float64(j-i))
		mO := float32(oSum / float64(j-i))
		drums = append(drums, clamp01(mO*2.2))
		bass = append(bass, clamp01(mL*0.9))
		other = append(other, clamp01(mL*0.65))
	}
	return &StemEnvelopes{
		SampleRateHz: float32(1.0 / barSec),
		Drums:        drums,
		Bass:         bass,
		Other:        other,
	}
}

func parseSectionKind(s string) clock.SectionKind {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "intro":
		return clock.SectionIntro
	case "build":
		return clock.SectionBuild
	case "drop", "chorus":
		return clock.SectionDrop
	case "break", "verse", "bridge":
		return clock.SectionBreak
	case "outro":
		return clock.SectionOutro
	default:
		return clock.SectionUnknown
	}
}
