package replay

import (
	"fmt"
	"sync/atomic"
	"time"

	"visualizer/internal/clock"
	"visualizer/internal/ear"
)

// ReplaySource implements the ear.Source interface for file playback.
type ReplaySource struct {
	wav       *WAVData
	analyzer  *ear.Analyzer
	stopChan  chan struct{}
	isPlaying atomic.Bool
	realTime  bool
}

// NewReplaySource creates a source that feeds a decoded WAV into an Analyzer.
func NewReplaySource(wav *WAVData, realTime bool) *ReplaySource {
	return &ReplaySource{
		wav:      wav,
		analyzer: ear.NewAnalyzer(wav.SampleRate),
		stopChan: make(chan struct{}),
		realTime: realTime,
	}
}

// GetAnalyzer returns the analyzer being fed by this replay source.
func (s *ReplaySource) GetAnalyzer() *ear.Analyzer {
	return s.analyzer
}

// GetFeatures returns the latest features.
func (s *ReplaySource) GetFeatures() clock.Features {
	return s.analyzer.GetFeatures()
}

// GetClock returns the latest clock.
func (s *ReplaySource) GetClock() clock.Clock {
	return s.analyzer.GetClock()
}

// GetLatencyMs returns the estimated audio-to-analysis latency in milliseconds.
func (s *ReplaySource) GetLatencyMs() float64 {
	return s.analyzer.LatencyMs()
}

// Start begins streaming the audio in chunks into the analyzer.
func (s *ReplaySource) Start() error {
	s.isPlaying.Store(true)

	chunkSize := 256
	samples := s.wav.Samples
	sr := s.wav.SampleRate
	chunkDuration := time.Duration(float64(chunkSize) / sr * float64(time.Second))

	go func() {
		defer s.isPlaying.Store(false)

		var audioTime time.Duration
		ticker := time.NewTicker(chunkDuration)
		defer ticker.Stop()

		for offset := 0; offset < len(samples); offset += chunkSize {
			select {
			case <-s.stopChan:
				return
			default:
			}

			end := offset + chunkSize
			if end > len(samples) {
				end = len(samples)
			}
			chunk := samples[offset:end]

			s.analyzer.ProcessSamples(chunk, audioTime, false, false)
			audioTime += time.Duration(float64(len(chunk)) / sr * float64(time.Second))

			if s.realTime {
				<-ticker.C
			}
		}
	}()

	return nil
}

// Stop halts playback.
func (s *ReplaySource) Stop() {
	if s.isPlaying.Load() {
		close(s.stopChan)
	}
}

// AnalysisResult contains offline summary statistics of a track.
type AnalysisResult struct {
	Duration   time.Duration
	BPM        float32
	LockTime   time.Duration
	TotalBeats int64
	Beats      []BeatEvent
}

// BeatEvent represents one detected beat with timestamp.
type BeatEvent struct {
	Timestamp   time.Duration
	BPM         float32
	Beat        int64
	Bar         int
	BeatInBar   int
	Confidence  float32
}

// AnalyzeTrack processes an entire WAV file as fast as possible, returning stats
// and optionally writing out an .frec and beat events.
func AnalyzeTrack(wav *WAVData, recorder *Recorder) (*AnalysisResult, error) {
	analyzer := ear.NewAnalyzer(wav.SampleRate)

	chunkSize := 256
	samples := wav.Samples
	sr := wav.SampleRate

	var audioTime time.Duration
	var lastBeat int64 = -1
	var beats []BeatEvent
	var lockTime time.Duration = -1

	for offset := 0; offset < len(samples); offset += chunkSize {
		end := offset + chunkSize
		if end > len(samples) {
			end = len(samples)
		}
		chunk := samples[offset:end]

		analyzer.ProcessSamples(chunk, audioTime, false, false)

		feat := analyzer.GetFeatures()
		clk := analyzer.GetClock()

		if recorder != nil {
			if err := recorder.WriteFrame(feat, clk); err != nil {
				return nil, fmt.Errorf("write frame: %w", err)
			}
		}

		// Detect beat transition
		if clk.Beat != lastBeat && lastBeat >= 0 {
			event := BeatEvent{
				Timestamp:  audioTime,
				BPM:        clk.BPM,
				Beat:       clk.Beat,
				Bar:        clk.Bar,
				BeatInBar:  clk.BeatInBar,
				Confidence: clk.TempoConf,
			}
			beats = append(beats, event)

			if clk.TempoConf > 0.4 && lockTime < 0 {
				lockTime = audioTime
			}
		}
		lastBeat = clk.Beat

		audioTime += time.Duration(float64(len(chunk)) / sr * float64(time.Second))
	}

	finalClock := analyzer.GetClock()
	trackDuration := time.Duration(float64(len(samples)) / sr * float64(time.Second))

	return &AnalysisResult{
		Duration:   trackDuration,
		BPM:        finalClock.BPM,
		LockTime:   lockTime,
		TotalBeats: finalClock.Beat,
		Beats:      beats,
	}, nil
}
