package vault

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// AssetKind identifies the type of pre-produced artifact in the Vault.
type AssetKind string

const (
	KindPlate      AssetKind = "plate"       // 10-bit rgb.mkv + half-res gbuff.mkv + plate.json
	KindHeroMesh   AssetKind = "hero_mesh"   // glTF (+ meshopt) cover-lifted 3D mesh
	KindCoverDior  AssetKind = "cover_diorama"
	KindSkyEXR     AssetKind = "sky_hdr"     // 360° equirectangular HDR/EXR sky
	KindTextureSet AssetKind = "textures"
	KindLUT        AssetKind = "lut"
	KindThumbnail  AssetKind = "thumbnail"
)

// EntryMeta matches `meta.json` stored beside every Vault artifact bundle.
type EntryMeta struct {
	Key          string            `json:"key"`
	Kind         AssetKind         `json:"kind"`
	CreatedAt    time.Time         `json:"created_at"`
	LastUsedAt   time.Time         `json:"last_used_at"`
	Generator    string            `json:"generator"`
	Model        string            `json:"model"`
	Licence      string            `json:"licence,omitempty"`
	Inputs       map[string]string `json:"inputs,omitempty"`
	TrackKey     string            `json:"track_key,omitempty"`
	AlbumID      string            `json:"album_id,omitempty"`
	FamilyID     string            `json:"family_id,omitempty"`
	DNAHash      string            `json:"dna_hash,omitempty"`
	QualityScore float32           `json:"quality_score"`
	SizeBytes    int64             `json:"size_bytes"`
	Pinned       bool              `json:"pinned"`
	RelPath      string            `json:"rel_path"`
}

// CanonicalHeroEntry registers a pre-rendered Hero-in-the-Void plate reusable across cold-start streams.
type CanonicalHeroEntry struct {
	HeroID       string   `json:"hero_id"`
	FamilyID     string   `json:"family_id"`
	Archetype    string   `json:"archetype"`
	MoodTags     []string `json:"mood_tags"`
	CanonicalBPM float64  `json:"canonical_bpm"`
	Bars         int      `json:"bars"`
	VaultKey     string   `json:"vault_key"`
}

// Vault provides content-addressed disk storage (`assets/vault/`) backed by pure-Go SQLite indexing,
// album pinning, and LRU size-capped eviction.
type Vault struct {
	mu       sync.Mutex
	rootDir  string
	db       *sql.DB
	maxBytes int64
}

// DefaultMaxBytes is 200 GB per Phase 8 Task 1.
const DefaultMaxBytes int64 = 200 * 1024 * 1024 * 1024

// ComputeKey produces a deterministic SHA-256 hex digest from generator + version + inputs + params.
func ComputeKey(generator, version string, inputs any, params any) string {
	payload, _ := json.Marshal(struct {
		Generator string `json:"g"`
		Version   string `json:"v"`
		Inputs    any    `json:"i"`
		Params    any    `json:"p"`
	}{
		Generator: generator,
		Version:   version,
		Inputs:    inputs,
		Params:    params,
	})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// Open opens or initializes the content-addressed Vault directory and SQLite index.
func Open(rootDir string, maxBytes int64) (*Vault, error) {
	if rootDir == "" {
		rootDir = filepath.Join("assets", "vault")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if err := os.MkdirAll(rootDir, 0755); err != nil {
		return nil, fmt.Errorf("mkdir vault: %w", err)
	}
	dbPath := filepath.Join(rootDir, "vault.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	schema := `
	CREATE TABLE IF NOT EXISTS vault_entries (
		key TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		track_key TEXT,
		album_id TEXT,
		family_id TEXT,
		dna_hash TEXT,
		quality_score REAL,
		size_bytes INTEGER NOT NULL,
		pinned INTEGER NOT NULL DEFAULT 0,
		rel_path TEXT NOT NULL,
		meta_json TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_vault_lru ON vault_entries(pinned, last_used_at);
	CREATE INDEX IF NOT EXISTS idx_vault_track ON vault_entries(track_key);
	CREATE TABLE IF NOT EXISTS canonical_heroes (
		hero_id TEXT PRIMARY KEY,
		family_id TEXT NOT NULL,
		archetype TEXT NOT NULL,
		vault_key TEXT NOT NULL,
		meta_json TEXT NOT NULL
	);`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init vault schema: %w", err)
	}
	return &Vault{
		rootDir:  rootDir,
		db:       db,
		maxBytes: maxBytes,
	}, nil
}

// Close closes the backing SQLite handle cleanly.
func (v *Vault) Close() error {
	if v == nil || v.db == nil {
		return nil
	}
	return v.db.Close()
}

// EntryDir returns the on-disk bundle directory for a given SHA-256 Vault key.
func (v *Vault) EntryDir(key string) string {
	return filepath.Join(v.rootDir, string(key[:2]), key)
}

// Put stores files/metadata for meta.Key, updates SQLite, and runs LRU eviction if over MaxBytes.
func (v *Vault) Put(meta EntryMeta, payloadFiles map[string][]byte) error {
	if meta.Key == "" {
		return fmt.Errorf("EntryMeta.Key required")
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	now := time.Now().UTC()
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = now
	}
	meta.LastUsedAt = now

	bundleDir := v.EntryDir(meta.Key)
	if err := os.MkdirAll(bundleDir, 0755); err != nil {
		return err
	}

	var totalSize int64
	for name, data := range payloadFiles {
		fp := filepath.Join(bundleDir, filepath.Base(name))
		if err := os.WriteFile(fp, data, 0644); err != nil {
			return err
		}
		totalSize += int64(len(data))
	}
	if totalSize > 0 {
		meta.SizeBytes = totalSize
	}
	rel, _ := filepath.Rel(v.rootDir, bundleDir)
	meta.RelPath = rel

	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "meta.json"), metaBytes, 0644); err != nil {
		return err
	}

	pinnedInt := 0
	if meta.Pinned {
		pinnedInt = 1
	}
	_, err = v.db.Exec(`
		INSERT INTO vault_entries (key, kind, track_key, album_id, family_id, dna_hash, quality_score, size_bytes, pinned, rel_path, meta_json, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			quality_score=excluded.quality_score,
			size_bytes=excluded.size_bytes,
			pinned=MAX(vault_entries.pinned, excluded.pinned),
			meta_json=excluded.meta_json,
			last_used_at=excluded.last_used_at`,
		meta.Key, string(meta.Kind), meta.TrackKey, meta.AlbumID, meta.FamilyID, meta.DNAHash,
		meta.QualityScore, meta.SizeBytes, pinnedInt, meta.RelPath, string(metaBytes),
		meta.CreatedAt.UnixNano(), meta.LastUsedAt.UnixNano(),
	)
	if err != nil {
		return err
	}
	return v.evictLRULocked()
}

// Get retrieves an existing EntryMeta by key and refreshes LastUsedAt for LRU accuracy.
func (v *Vault) Get(key string) (*EntryMeta, string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	var metaRaw string
	err := v.db.QueryRow(`SELECT meta_json FROM vault_entries WHERE key = ?`, key).Scan(&metaRaw)
	if err != nil {
		return nil, "", false
	}
	var meta EntryMeta
	if json.Unmarshal([]byte(metaRaw), &meta) != nil {
		return nil, "", false
	}
	now := time.Now().UTC()
	_, _ = v.db.Exec(`UPDATE vault_entries SET last_used_at = ? WHERE key = ?`, now.UnixNano(), key)
	meta.LastUsedAt = now
	return &meta, v.EntryDir(key), true
}

// SetAlbumPinned marks all entries matching albumID (or individual key) as pinned/unpinned.
func (v *Vault) SetAlbumPinned(albumID string, pinned bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	pi := 0
	if pinned {
		pi = 1
	}
	_, err := v.db.Exec(`UPDATE vault_entries SET pinned = ? WHERE album_id = ?`, pi, albumID)
	return err
}

// TotalBytes returns total disk footprint tracked by the Vault index.
func (v *Vault) TotalBytes() int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	var sum sql.NullInt64
	_ = v.db.QueryRow(`SELECT COALESCE(SUM(size_bytes), 0) FROM vault_entries`).Scan(&sum)
	return sum.Int64
}

// RegisterCanonicalHero stores or updates a reusable Hero-in-the-Void entry in SQLite.
func (v *Vault) RegisterCanonicalHero(entry CanonicalHeroEntry) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = v.db.Exec(`
		INSERT INTO canonical_heroes (hero_id, family_id, archetype, vault_key, meta_json)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(hero_id) DO UPDATE SET vault_key=excluded.vault_key, meta_json=excluded.meta_json`,
		entry.HeroID, entry.FamilyID, entry.Archetype, entry.VaultKey, string(raw))
	return err
}

// LookupCanonicalHero finds a ready canonical hero plate matching familyID without running UE5 offline MRQ.
func (v *Vault) LookupCanonicalHero(familyID string) (*CanonicalHeroEntry, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var raw string
	err := v.db.QueryRow(`SELECT meta_json FROM canonical_heroes WHERE family_id = ? LIMIT 1`, familyID).Scan(&raw)
	if err != nil {
		return nil, false
	}
	var e CanonicalHeroEntry
	if json.Unmarshal([]byte(raw), &e) != nil {
		return nil, false
	}
	return &e, true
}

func (v *Vault) evictLRULocked() error {
	var total int64
	if err := v.db.QueryRow(`SELECT COALESCE(SUM(size_bytes), 0) FROM vault_entries`).Scan(&total); err != nil {
		return err
	}
	if total <= v.maxBytes {
		return nil
	}
	rows, err := v.db.Query(`SELECT key, size_bytes, rel_path FROM vault_entries WHERE pinned = 0 ORDER BY last_used_at ASC`)
	if err != nil {
		return err
	}
	type victim struct {
		key  string
		size int64
		rel  string
	}
	var victims []victim
	for rows.Next() {
		var it victim
		if err := rows.Scan(&it.key, &it.size, &it.rel); err == nil {
			victims = append(victims, it)
		}
	}
	_ = rows.Close()

	for _, vic := range victims {
		if total <= v.maxBytes {
			break
		}
		_, _ = v.db.Exec(`DELETE FROM vault_entries WHERE key = ?`, vic.key)
		if vic.rel != "" {
			_ = os.RemoveAll(filepath.Join(v.rootDir, vic.rel))
		}
		total -= vic.size
	}
	return nil
}
