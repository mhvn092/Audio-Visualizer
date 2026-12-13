package studio

import (
	"fmt"
	"math"

	"visualizer/internal/artdir"
	"visualizer/internal/director"
)

// QualityReport holds the automated craft, palette, safety, and G-buffer validation verdict.
type QualityReport struct {
	Passed          bool     `json:"passed"`
	ValueKeyOK      bool     `json:"value_key_ok"`
	PaletteOK       bool     `json:"palette_ok"`
	FlashSafe       bool     `json:"flash_safe"`
	GBufferSanityOK bool     `json:"gbuffer_sanity_ok"`
	Score           float32  `json:"score"` // [0..1]
	Problems        []string `json:"problems,omitempty"`
}

// QualityInput provides sampled luminance/depth statistics from a rendered plate or procedural thumbnail.
type QualityInput struct {
	DNA            *artdir.WorldDNA
	SampledLumas   []float32 // pixel luminance histogram samples [0..1]
	PlateFlashSeq  []float32 // temporal mean luma sampled at SampleHz
	SampleHz       float64
	DepthValidFrac float32 // fraction of pixels with finite depth
	NormalUnitOK   bool    // whether unpacked World Normals have unit length
}

// EvaluateQualityGate checks universal craft rules (art-direction.md §1), safety flash rate,
// and G-buffer integrity before committing a plate or world to Vault (max 2 retries before Procedural fallback).
func EvaluateQualityGate(in QualityInput) QualityReport {
	rep := QualityReport{
		Passed:          true,
		ValueKeyOK:      true,
		PaletteOK:       true,
		FlashSafe:       true,
		GBufferSanityOK: true,
		Score:           0.88,
	}

	if in.DNA == nil {
		rep.Passed = false
		rep.PaletteOK = false
		rep.Problems = append(rep.Problems, "missing WorldDNA")
		rep.Score = 0
		return rep
	}

	// 1. Check Value Key compliance (dark >=55% below 0.10, high >=50% above 0.60, no gray veil).
	if len(in.SampledLumas) > 0 {
		var below10, above60, midGray int
		var minL float32 = 1.0
		for _, l := range in.SampledLumas {
			if l < minL {
				minL = l
			}
			if l <= 0.10 {
				below10++
			}
			if l >= 0.60 {
				above60++
			}
			if l >= 0.20 && l <= 0.50 {
				midGray++
			}
		}
		n := float64(len(in.SampledLumas))
		switch in.DNA.Palette.ValueKey {
		case artdir.ValueKeyLow:
			if float64(below10)/n < 0.55 || minL > 0.04 {
				rep.ValueKeyOK = false
				rep.Problems = append(rep.Problems, fmt.Sprintf("low-key failure: %.0f%% dark (<55%%) minLuma=%.2f", 100*float64(below10)/n, minL))
			}
		case artdir.ValueKeyHigh:
			if float64(above60)/n < 0.50 {
				rep.ValueKeyOK = false
				rep.Problems = append(rep.Problems, fmt.Sprintf("high-key failure: %.0f%% bright (<50%%)", 100*float64(above60)/n))
			}
		}
		if in.DNA.Palette.ValueKey != artdir.ValueKeyMist && float64(midGray)/n > 0.65 {
			rep.ValueKeyOK = false
			rep.Problems = append(rep.Problems, "gray veil detected (>65% pixels in 20-50% luma)")
		}
	}

	// 2. Palette contrast check.
	if in.DNA.Palette.ContrastOK < 0.20 {
		rep.PaletteOK = false
		rep.Problems = append(rep.Problems, "palette accent contrast below craft threshold")
	}

	// 3. Safety scan for plate flashes (>3 flashes/s forbidden).
	if len(in.PlateFlashSeq) > 2 && in.SampleHz > 0 {
		violations, peak := director.ScanPlateLumaSequence(in.PlateFlashSeq, in.SampleHz)
		if violations > 0 {
			rep.FlashSafe = false
			rep.Problems = append(rep.Problems, fmt.Sprintf("plate flash safety failure (%d violations, peak=%d/s)", violations, peak))
		}
	}

	// 4. G-Buffer sanity (if present on plate evaluation).
	if in.DepthValidFrac > 0 && (!in.NormalUnitOK || math.IsNaN(float64(in.DepthValidFrac))) {
		rep.GBufferSanityOK = false
		rep.Problems = append(rep.Problems, "G-Buffer depth/normal validation failure")
	}

	if !rep.ValueKeyOK || !rep.PaletteOK || !rep.FlashSafe || !rep.GBufferSanityOK {
		rep.Passed = false
		rep.Score = 0.25
	}
	return rep
}
