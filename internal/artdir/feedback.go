package artdir

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FeedbackKind captures in-show live user preference shortcuts ("love this world", "wrong vibe", "skip scene").
type FeedbackKind string

const (
	FeedbackLoveWorld FeedbackKind = "love_this_world"
	FeedbackWrongVibe FeedbackKind = "wrong_vibe"
	FeedbackSkipScene FeedbackKind = "skip_scene"
)

// FeedbackEvent logs a single timestamped preference signal.
type FeedbackEvent struct {
	TrackKey  string       `json:"track_key"`
	FamilyID  string       `json:"family_id"`
	DNAHash   string       `json:"dna_hash,omitempty"`
	Kind      FeedbackKind `json:"kind"`
	Timestamp time.Time    `json:"timestamp"`
}

// FeedbackStore persists user taste adjustments per track and per family without ML.
type FeedbackStore struct {
	mu           sync.RWMutex
	path         string
	FamilyScores map[string]float32 `json:"family_scores"`
	TrackBlocked map[string]bool    `json:"track_blocked"` // key: trackKey + "|" + familyID
	Events       []FeedbackEvent    `json:"events,omitempty"`
}

// NewFeedbackStore loads or initializes a feedback store on disk (or in-memory if path == "").
func NewFeedbackStore(path string) (*FeedbackStore, error) {
	fs := &FeedbackStore{
		path:         path,
		FamilyScores: make(map[string]float32),
		TrackBlocked: make(map[string]bool),
	}
	if path == "" {
		return fs, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fs, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(raw, fs); err != nil {
		return nil, err
	}
	if fs.FamilyScores == nil {
		fs.FamilyScores = make(map[string]float32)
	}
	if fs.TrackBlocked == nil {
		fs.TrackBlocked = make(map[string]bool)
	}
	return fs, nil
}

// Record stores an in-show preference signal and atomically saves if backed by a file path.
func (s *FeedbackStore) Record(trackKey, familyID, dnaHash string, kind FeedbackKind) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	switch kind {
	case FeedbackLoveWorld:
		s.FamilyScores[familyID] = clampBias(s.FamilyScores[familyID] + 0.08)
		delete(s.TrackBlocked, trackKey+"|"+familyID)
	case FeedbackWrongVibe:
		s.FamilyScores[familyID] = clampBias(s.FamilyScores[familyID] - 0.10)
		if trackKey != "" {
			s.TrackBlocked[trackKey+"|"+familyID] = true
		}
	case FeedbackSkipScene:
		s.FamilyScores[familyID] = clampBias(s.FamilyScores[familyID] - 0.04)
	}
	s.Events = append(s.Events, FeedbackEvent{
		TrackKey:  trackKey,
		FamilyID:  familyID,
		DNAHash:   dnaHash,
		Kind:      kind,
		Timestamp: time.Now().UTC(),
	})

	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// FamilyBias returns a bounded additive score modifier in [-0.25, +0.25] for familyID.
func (s *FeedbackStore) FamilyBias(trackKey, familyID string) float32 {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	if trackKey != "" && s.TrackBlocked[trackKey+"|"+familyID] {
		return -0.60
	}
	return s.FamilyScores[familyID]
}

func clampBias(v float32) float32 {
	if v < -0.25 {
		return -0.25
	}
	if v > 0.25 {
		return 0.25
	}
	return v
}
