package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"visualizer/internal/artdir"
	vctx "visualizer/internal/context"
	"visualizer/internal/listen"
)

func runStyles(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: styles <check|sheet> [-dir styles/families] [-out styles_contact_sheet.png]")
	}
	sub := args[0]
	fs := flag.NewFlagSet("styles", flag.ContinueOnError)
	dir := fs.String("dir", filepath.Join("styles", "families"), "Directory of style family YAML files")
	out := fs.String("out", filepath.Join("docs", "plan", "screenshots", "phase-5-families-sheet.png"), "Output contact sheet PNG path")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	lib, err := artdir.LoadStyleLibrary(*dir)
	if err != nil {
		return err
	}

	switch sub {
	case "check":
		fmt.Printf("Validated %d style families in %s:\n", len(lib.Ordered), *dir)
		for _, fam := range lib.Ordered {
			fmt.Printf("  %-26s key=%-10s void=%-5v accent=%s heroes=%d\n",
				fam.ID, fam.ValueKey, fam.VoidModeDefault, fam.Palette.DefaultAccent, len(fam.Heroes))
		}
		return nil
	case "sheet":
		var tiles []artdir.ContactTile
		for i, fam := range lib.Ordered {
			cov := &vctx.CoverProfile{
				Palette:     [6]vctx.OKLab{{L: 0.25}, {L: 0.65, A: 0.14, B: 0.05}},
				AccentIndex: 1,
				MeanLuma:    0.35,
				Contrast:    0.45,
			}
			prof := &listen.TrackProfile{
				TrackKey: "preview|" + fam.ID,
				Duration: 180 * time.Second,
				BPM:      126,
				Mood: listen.MoodVector{
					Valence: 0.5, Energy: 0.72, Tension: 0.45, Warmth: 0.5, Scale: 0.75, Tempo: 126,
				},
				Cover: cov,
			}
			dna, derr := artdir.GenerateWorldDNA(fam, prof, cov, nil, artdir.VariantMain, uint64(42+i))
			if derr != nil {
				return fmt.Errorf("family %s DNA: %w", fam.ID, derr)
			}
			tiles = append(tiles, artdir.ContactTile{
				Label:    fmt.Sprintf("%s (%s)", fam.Name, fam.ValueKey),
				Sublabel: fmt.Sprintf("%s | %s", dna.Hero.Archetype, dna.Palette.AccentHex),
				DNA:      dna,
			})
		}
		if err := artdir.RenderContactSheet(*out, 4, tiles); err != nil {
			return err
		}
		fmt.Printf("Rendered %d family thumbnails -> %s\n", len(tiles), *out)
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (expected check or sheet)", sub)
	}
}

func main() {
	if err := runStyles(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
