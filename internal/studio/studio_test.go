package studio

import (
	"context"
	"fmt"
	"testing"
	"time"

	"visualizer/internal/artdir"
	"visualizer/internal/listen"
	"visualizer/internal/vault"
)

func TestStudioPlanner10TrackAlbumVaultReuseAndCanonicalBank(t *testing.T) {
	v, err := vault.Open(t.TempDir(), 50*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// Seed a canonical Hero-in-the-Void plate for abyssal_bioluminescence & Vault hit for track 1.
	canonKey := vault.ComputeKey("ue5", "5.8.4", "canon_jelly", nil)
	if err := v.RegisterCanonicalHero(vault.CanonicalHeroEntry{
		HeroID: "canon_jellyfish", FamilyID: "abyssal_bioluminescence", Archetype: "colossal_jellyfish",
		CanonicalBPM: 120, Bars: 16, VaultKey: canonKey,
	}); err != nil {
		t.Fatal(err)
	}

	tracks := make([]*listen.TrackProfile, 10)
	scripts := make(map[string]*artdir.ShowScript)
	for i := 0; i < 10; i++ {
		tk := fmt.Sprintf("artist|t%02d|%d", i+1, 200+i)
		tracks[i] = &listen.TrackProfile{
			TrackKey: tk,
			Title:    fmt.Sprintf("Track %02d", i+1),
			AlbumID:  "alb_cold",
		}
		fam := "chrome_cathedral"
		if i == 2 {
			fam = "abyssal_bioluminescence"
		}
		hash := fmt.Sprintf("hash_%02d", i+1)
		scripts[tk] = &artdir.ShowScript{
			TrackKey: tk,
			FamilyID: fam,
			Variants: map[artdir.VariantRole]*artdir.WorldDNA{
				artdir.VariantMain: {DNAHash: hash},
			},
		}
		if i == 1 {
			// Pre-cache track 1 in Vault -> repeat play must skip regeneration!
			vk := vault.ComputeKey("ue5_plate", "5.8.4", tk, hash)
			_ = v.Put(vault.EntryMeta{Key: vk, Kind: vault.KindPlate, TrackKey: tk, AlbumID: "alb_cold"}, map[string][]byte{"rgb.mkv": []byte("cached")})
		}
	}

	leases := NewGPULeaseManager(80.0)
	pl := NewPlanner(v, leases)
	plan := pl.PlanQueue(tracks, scripts, map[string]bool{"alb_cold": true}, 1200)
	if len(plan) != 10 {
		t.Fatalf("expected 10 planned tracks, got %d", len(plan))
	}
	if plan[0].CurrentLevel < LevelL1 || plan[0].TargetLevel < LevelL2 {
		t.Fatalf("expected Track 0 >= L1 instant & L2 target, got %+v", plan[0])
	}
	if !plan[1].ReusedVaultCache || plan[1].CurrentLevel != LevelL3 {
		t.Fatalf("expected repeat Track 1 to reuse Vault cache cleanly, got %+v", plan[1])
	}
	if !plan[2].UsedCanonicalHero || plan[2].CurrentLevel != LevelL3 {
		t.Fatalf("expected cold Track 2 to hit Canonical Hero Bank immediately, got %+v", plan[2])
	}
	st := pl.Status()
	if len(st.Tracks) != 10 || st.QueuedJobs == 0 {
		t.Fatalf("unexpected UI status snapshot: %+v", st)
	}
}

func TestGPULeasePreemptionUnderOneFrameAndScreensaver(t *testing.T) {
	leases := NewGPULeaseManager(82.0)
	leases.tempProbe = func() float64 { return 62.0 }

	v, err := vault.Open(t.TempDir(), 50*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	pl := NewPlanner(v, leases)
	tk := "art|idle|180"
	tr := &listen.TrackProfile{TrackKey: tk, Title: "Idle Track"}
	sc := &artdir.ShowScript{
		TrackKey: tk, FamilyID: "foundry",
		Variants: map[artdir.VariantRole]*artdir.WorldDNA{artdir.VariantMain: {DNAHash: "h_idle"}},
	}
	pl.PlanQueue([]*listen.TrackProfile{tr}, map[string]*artdir.ShowScript{tk: sc}, nil, 400)

	// Simulate AFK Screensaver worker interrupted immediately when user resumes playback -> LeaseNone.
	started := make(chan struct{})
	var preemptLatency time.Duration
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, preempted := pl.RunScreensaverStep(context.Background(), 10*time.Minute, 5*time.Minute, func(ctx context.Context, job StudioJob) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
		if !preempted {
			t.Errorf("expected Screensaver job to report preempted=true")
		}
	}()

	<-started
	t0 := time.Now()
	leases.SetLiveMode(LeaseNone, "Drop started")
	<-done
	preemptLatency = time.Since(t0)
	if preemptLatency > 16*time.Millisecond {
		t.Fatalf("expected <1 frame preemption latency, took %v", preemptLatency)
	}

	evts := leases.Events()
	if len(evts) < 2 || evts[len(evts)-1].Action != "revoked" {
		t.Fatalf("expected logged lease grant + revocation, got %+v", evts)
	}
}

func TestQualityGateDetectsGrayVeilAndFlashSafety(t *testing.T) {
	goodDNA := &artdir.WorldDNA{
		FamilyID: "chrome_cathedral",
		Palette: artdir.WorldPalette{
			ValueKey:   artdir.ValueKeyLow,
			Neutrals:   []string{"#060709", "#15181F"},
			AccentHex:  "#E83E28",
			ContrastOK: 0.55,
		},
	}

	// Pass case: >55% dark pixels + true black + finite normals + safe luma curve
	goodLumas := []float32{0.01, 0.02, 0.03, 0.05, 0.06, 0.08, 0.72, 0.85, 0.04, 0.02}
	repGood := EvaluateQualityGate(QualityInput{
		DNA:            goodDNA,
		SampledLumas:   goodLumas,
		PlateFlashSeq:  []float32{0.1, 0.2, 0.15, 0.12},
		SampleHz:       4.0,
		DepthValidFrac: 0.4,
		NormalUnitOK:   true,
	})
	if !repGood.Passed {
		t.Fatalf("expected valid low-key plate to pass QualityGate, problems=%v", repGood.Problems)
	}

	// Fail case: muddy gray veil + unsafe strobe frequency
	badLumas := []float32{0.32, 0.35, 0.38, 0.40, 0.34, 0.36, 0.39, 0.41}
	badFlashes := []float32{0.1, 0.9, 0.1, 0.9, 0.1, 0.9, 0.1, 0.9, 0.1, 0.9}
	repBad := EvaluateQualityGate(QualityInput{
		DNA:           goodDNA,
		SampledLumas:  badLumas,
		PlateFlashSeq: badFlashes,
		SampleHz:      10.0,
	})
	if repBad.Passed || repBad.ValueKeyOK || repBad.FlashSafe {
		t.Fatalf("expected QualityGate to reject gray veil and strobe violations: %+v", repBad)
	}
}
