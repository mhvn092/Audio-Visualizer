package vault

import (
	"testing"
	"time"
)

func TestVaultPutGetPinAndLRUEviction(t *testing.T) {
	dir := t.TempDir()
	// Strict 1500-byte limit to test LRU eviction while protecting pinned album entries.
	v, err := Open(dir, 1500)
	if err != nil {
		t.Fatalf("Vault Open failed: %v", err)
	}
	defer v.Close()

	k1 := ComputeKey("ue5", "5.8.4", "track1", map[string]any{"seed": 1})
	k2 := ComputeKey("ue5", "5.8.4", "track2", map[string]any{"seed": 2})
	k3 := ComputeKey("ue5", "5.8.4", "track3", map[string]any{"seed": 3})

	// Pinned track 1 (700B), unpinned track 2 (600B)
	if err := v.Put(EntryMeta{Key: k1, Kind: KindPlate, AlbumID: "alb1", Pinned: true}, map[string][]byte{"rgb.mkv": make([]byte, 700)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := v.Put(EntryMeta{Key: k2, Kind: KindPlate, AlbumID: "alb2", Pinned: false}, map[string][]byte{"rgb.mkv": make([]byte, 600)}); err != nil {
		t.Fatal(err)
	}
	// Put track 3 (600B) -> pushes total 1900 > 1500 -> must evict unpinned k2, keeping pinned k1 & new k3!
	time.Sleep(2 * time.Millisecond)
	if err := v.Put(EntryMeta{Key: k3, Kind: KindPlate, AlbumID: "alb3", Pinned: false}, map[string][]byte{"rgb.mkv": make([]byte, 600)}); err != nil {
		t.Fatal(err)
	}

	if _, _, ok := v.Get(k1); !ok {
		t.Fatalf("expected pinned entry k1 to survive LRU eviction")
	}
	if _, _, ok := v.Get(k2); ok {
		t.Fatalf("expected oldest unpinned entry k2 to be evicted")
	}
	if _, _, ok := v.Get(k3); !ok {
		t.Fatalf("expected newest entry k3 to stay cached")
	}
	if v.TotalBytes() > 1500 {
		t.Fatalf("expected total bytes <= 1500 after eviction, got %d", v.TotalBytes())
	}

	// Canonical hero lookup round-trip
	if err := v.RegisterCanonicalHero(CanonicalHeroEntry{
		HeroID: "chrome_colossus_void", FamilyID: "chrome_cathedral", Archetype: "chrome_colossus",
		CanonicalBPM: 120, Bars: 16, VaultKey: k1,
	}); err != nil {
		t.Fatal(err)
	}
	hero, ok := v.LookupCanonicalHero("chrome_cathedral")
	if !ok || hero.VaultKey != k1 {
		t.Fatalf("expected canonical hero lookup for chrome_cathedral, got %+v ok=%v", hero, ok)
	}
}
