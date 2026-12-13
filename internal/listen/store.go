package listen

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ProfileStore persists TrackProfiles (including Song Memory fingerprints) on disk keyed
// by normalized TrackKey.
type ProfileStore struct {
	mu      sync.RWMutex
	rootDir string
	mem     map[string]*TrackProfile
}

// NewProfileStore opens or creates a persistent JSON Vault directory for TrackProfiles.
func NewProfileStore(rootDir string) (*ProfileStore, error) {
	if rootDir != "" {
		if err := os.MkdirAll(rootDir, 0o755); err != nil {
			return nil, err
		}
	}
	return &ProfileStore{
		rootDir: rootDir,
		mem:     make(map[string]*TrackProfile),
	}, nil
}

// Get retrieves a TrackProfile by TrackKey from memory or disk.
func (s *ProfileStore) Get(trackKey string) (*TrackProfile, bool) {
	if trackKey == "" {
		return nil, false
	}
	s.mu.RLock()
	if p, ok := s.mem[trackKey]; ok {
		cp := *p
		s.mu.RUnlock()
		return &cp, true
	}
	s.mu.RUnlock()

	if s.rootDir == "" {
		return nil, false
	}
	data, err := os.ReadFile(s.profilePath(trackKey))
	if err != nil {
		return nil, false
	}
	var prof TrackProfile
	if err := json.Unmarshal(data, &prof); err != nil {
		return nil, false
	}
	s.mu.Lock()
	s.mem[trackKey] = &prof
	s.mu.Unlock()
	cp := prof
	return &cp, true
}

// Save atomically persists a TrackProfile in memory and on disk.
func (s *ProfileStore) Save(prof *TrackProfile) error {
	if prof == nil || prof.TrackKey == "" {
		return nil
	}
	cp := *prof
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	cp.UpdatedAt = time.Now().UTC()

	s.mu.Lock()
	s.mem[cp.TrackKey] = &cp
	s.mu.Unlock()

	if s.rootDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.rootDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(&cp, "", "  ")
	if err != nil {
		return err
	}
	dst := s.profilePath(cp.TrackKey)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// SaveOrMergeMemory stores a finalized Song Memory session without downgrading an existing
// higher-fidelity SourceKnownAudio profile; instead, it merges Visit count / missing onset envelope.
func (s *ProfileStore) SaveOrMergeMemory(memProf *TrackProfile) error {
	if memProf == nil || memProf.TrackKey == "" {
		return nil
	}
	if existing, ok := s.Get(memProf.TrackKey); ok {
		if existing.Source == SourceKnownAudio {
			existing.MemoryVisits++
			if len(existing.OnsetEnvelope) == 0 && len(memProf.OnsetEnvelope) > 0 {
				existing.OnsetEnvelope = memProf.OnsetEnvelope
				existing.OnsetHopSec = memProf.OnsetHopSec
			}
			return s.Save(existing)
		}
		memProf.MemoryVisits = existing.MemoryVisits + 1
	}
	return s.Save(memProf)
}

func (s *ProfileStore) profilePath(trackKey string) string {
	sum := sha1.Sum([]byte(trackKey))
	return filepath.Join(s.rootDir, hex.EncodeToString(sum[:12])+".json")
}
