package ear

import (
	"math"
	"sync/atomic"
	"time"

	"visualizer/internal/clock"
)

const (
	NumMelBands     = 64
	HistoryLength   = 192 // ~1.02 seconds at 187.5 Hz hop rate
	MinOnsetSpacing = 15  // ~80 ms at 5.33 ms/hop (187.5 Hz)
	LoudnessWinHops = 75  // ~400 ms
)

// MelFilter stores the start/end bin and weights for one mel band
type MelFilter struct {
	StartBin int
	Weights  []float32
}

// FeatureExtractor extracts mel bands, per-element spectral flux onsets, loudness,
// spectral centroid, flatness, and chroma with ZERO heap allocations in the hot path.
type FeatureExtractor struct {
	sampleRate float64
	binWidth   float64

	// Mel filterbank
	melFilters [NumMelBands]MelFilter
	melWeights []float32 // flat backing storage for all filter weights
	bandEnergy [NumMelBands]float32
	bandPeaks  [NumMelBands]float32

	// Spectrum history for flux
	prevMags []float32
	diffMags []float32

	// Bin ranges for elements
	kickStartBin, kickEndBin int // 40 - 120 Hz
	snare1Start, snare1End   int // 150 - 300 Hz
	snare2Start, snare2End   int // 2000 - 6000 Hz
	hatStart, hatEnd         int // 7000 - 15000 Hz
	vocalStart, vocalEnd     int // 300 - 3000 Hz

	// Flux history buffers for adaptive thresholding
	kickHistory  [HistoryLength]float32
	snareHistory [HistoryLength]float32
	hatHistory   [HistoryLength]float32
	vocalHistory [HistoryLength]float32
	histIdx      int
	histCount    int

	// QuickSelect scratch buffers (preallocated to avoid allocations)
	sortBuf1 [HistoryLength]float32
	sortBuf2 [HistoryLength]float32

	// Refractory period counters (in hops)
	kickCooldown  int
	snareCooldown int
	hatCooldown   int
	vocalCooldown int

	// Loudness
	kWeights        []float32 // K-weighting curve approximation
	loudnessHistory [LoudnessWinHops]float32
	loudnessIdx     int
	loudnessPeak    float32

	// Chroma bin mappings
	chromaBins [NumBins]int8 // 0..11 or -1 if outside chroma range

	// Atomic published features with preallocated triple-buffer to avoid heap escape
	featuresRing [3]clock.Features
	ringIdx      int
	published    atomic.Pointer[clock.Features]
}

// NewFeatureExtractor initializes the filters, bin tables, and histories.
func NewFeatureExtractor(sampleRate float64) *FeatureExtractor {
	fe := &FeatureExtractor{
		sampleRate: sampleRate,
		binWidth:   sampleRate / float64(FFTSize),
		prevMags:   make([]float32, NumBins),
		diffMags:   make([]float32, NumBins),
		kWeights:   make([]float32, NumBins),
	}

	// Initialize band AGC peaks with default baseline
	for i := 0; i < NumMelBands; i++ {
		fe.bandPeaks[i] = 1.0
	}
	fe.loudnessPeak = 0.5

	fe.initMelFilterbank()
	fe.initElementBins()
	fe.initKWeights()
	fe.initChromaMapping()

	// Initial published snapshot
	initial := &clock.Features{Silent: true}
	fe.published.Store(initial)

	return fe
}

// Convert Hz to Mel
func hzToMel(hz float64) float64 {
	return 2595.0 * math.Log10(1.0+hz/700.0)
}

// Convert Mel to Hz
func melToHz(mel float64) float64 {
	return 700.0 * (math.Pow(10.0, mel/2595.0) - 1.0)
}

func (fe *FeatureExtractor) initMelFilterbank() {
	minMel := hzToMel(30.0)
	maxMel := hzToMel(math.Min(16000.0, fe.sampleRate/2.0))

	melPoints := make([]float64, NumMelBands+2)
	binPoints := make([]int, NumMelBands+2)

	for i := 0; i < NumMelBands+2; i++ {
		mel := minMel + (maxMel-minMel)*float64(i)/float64(NumMelBands+1)
		hz := melToHz(mel)
		bin := int(math.Round(hz / fe.binWidth))
		if bin >= NumBins {
			bin = NumBins - 1
		}
		melPoints[i] = mel
		binPoints[i] = bin
	}

	// Count total weights needed
	totalWeights := 0
	for m := 0; m < NumMelBands; m++ {
		left := binPoints[m]
		right := binPoints[m+2]
		if right <= left {
			right = left + 1
		}
		totalWeights += (right - left + 1)
	}

	fe.melWeights = make([]float32, totalWeights)
	weightOffset := 0

	for m := 0; m < NumMelBands; m++ {
		left := binPoints[m]
		center := binPoints[m+1]
		right := binPoints[m+2]

		if center <= left {
			center = left + 1
		}
		if right <= center {
			right = center + 1
		}

		span := right - left + 1
		wSlice := fe.melWeights[weightOffset : weightOffset+span]
		weightOffset += span

		for b := left; b <= right; b++ {
			idx := b - left
			if b < center {
				wSlice[idx] = float32(b-left) / float32(center-left)
			} else if b == center {
				wSlice[idx] = 1.0
			} else {
				wSlice[idx] = float32(right-b) / float32(right-center)
			}
		}

		fe.melFilters[m] = MelFilter{
			StartBin: left,
			Weights:  wSlice,
		}
	}
}

func (fe *FeatureExtractor) freqToBin(hz float64) int {
	b := int(math.Round(hz / fe.binWidth))
	if b < 0 {
		return 0
	}
	if b >= NumBins {
		return NumBins - 1
	}
	return b
}

func (fe *FeatureExtractor) initElementBins() {
	fe.kickStartBin = fe.freqToBin(40.0)
	fe.kickEndBin = fe.freqToBin(120.0)

	fe.snare1Start = fe.freqToBin(150.0)
	fe.snare1End = fe.freqToBin(300.0)
	fe.snare2Start = fe.freqToBin(2000.0)
	fe.snare2End = fe.freqToBin(6000.0)

	fe.hatStart = fe.freqToBin(7000.0)
	fe.hatEnd = fe.freqToBin(15000.0)

	fe.vocalStart = fe.freqToBin(300.0)
	fe.vocalEnd = fe.freqToBin(3000.0)
}

func (fe *FeatureExtractor) initKWeights() {
	// Simple K-weighting curve approximation:
	// Low-cut below 100 Hz, high-shelf boost (+4dB = ~1.58x power) above 1500 Hz
	for b := 0; b < NumBins; b++ {
		hz := float64(b) * fe.binWidth
		w := 1.0
		if hz < 100.0 {
			w = math.Max(0.01, hz/100.0)
		} else if hz > 1500.0 {
			w = 1.58
		}
		fe.kWeights[b] = float32(w)
	}
}

func (fe *FeatureExtractor) initChromaMapping() {
	for b := 0; b < NumBins; b++ {
		hz := float64(b) * fe.binWidth
		if hz >= 65.4 && hz <= 4186.0 { // C2 to C8
			semitone := 12.0 * math.Log2(hz/440.0)
			midi := int(math.Round(semitone)) + 69
			pitchClass := (midi%12 + 12) % 12
			fe.chromaBins[b] = int8(pitchClass)
		} else {
			fe.chromaBins[b] = -1
		}
	}
}

// Reset clears onset and running histories (used on seek / discontinuity)
func (fe *FeatureExtractor) Reset() {
	fe.histCount = 0
	fe.histIdx = 0
	fe.kickCooldown = 0
	fe.snareCooldown = 0
	fe.hatCooldown = 0
	fe.vocalCooldown = 0
	for i := range fe.prevMags {
		fe.prevMags[i] = 0
	}
}

// GetFeatures returns the latest atomic snapshot of features
func (fe *FeatureExtractor) GetFeatures() clock.Features {
	if p := fe.published.Load(); p != nil {
		return *p
	}
	return clock.Features{Silent: true}
}

// ProcessHop extracts all features for one STFT magnitude frame without heap allocation.
func (fe *FeatureExtractor) ProcessHop(mags []float64, t time.Duration, isSilent bool) clock.Features {
	feat := &fe.featuresRing[fe.ringIdx]
	fe.ringIdx = (fe.ringIdx + 1) % 3
	*feat = clock.Features{
		T:      t,
		Silent: isSilent,
	}

	if isSilent {
		// Decay band energies rapidly to zero
		for i := 0; i < NumMelBands; i++ {
			fe.bandPeaks[i] = float32(math.Max(0.1, float64(fe.bandPeaks[i])*0.95))
		}
		for i := range fe.prevMags {
			fe.prevMags[i] = 0
		}
		fe.published.Store(feat)
		return *feat
	}

	// 1. Compute half-wave rectified differences (spectral flux) and update prevMags
	var totalEnergy float32
	var totalPowerWeighted float32
	var spectralCentroidNumerator float32
	var logSumPower float64
	var sumPower float64

	for b := 0; b < NumBins; b++ {
		m := float32(mags[b])
		diff := m - fe.prevMags[b]
		if diff < 0 {
			diff = 0
		}
		fe.diffMags[b] = diff
		fe.prevMags[b] = m

		pwr := m * m
		totalEnergy += m
		totalPowerWeighted += pwr * fe.kWeights[b]
		spectralCentroidNumerator += float32(float64(b)*fe.binWidth) * m

		sumPower += float64(pwr)
		logSumPower += math.Log(float64(pwr) + 1e-12)
	}

	// Check if essentially silent
	if totalEnergy < 0.001 {
		feat.Silent = true
		fe.published.Store(feat)
		return *feat
	}

	// 2. Loudness (short-term ~400 ms RMS)
	currentLoudness := float32(math.Sqrt(float64(totalPowerWeighted) / float64(NumBins)))
	fe.loudnessHistory[fe.loudnessIdx] = currentLoudness
	fe.loudnessIdx = (fe.loudnessIdx + 1) % LoudnessWinHops

	var loudSum float32
	for i := 0; i < LoudnessWinHops; i++ {
		loudSum += fe.loudnessHistory[i]
	}
	shortTermLoudness := loudSum / float32(LoudnessWinHops)

	// AGC for loudness
	if shortTermLoudness > fe.loudnessPeak {
		fe.loudnessPeak = shortTermLoudness
	} else {
		fe.loudnessPeak = float32(math.Max(0.1, float64(fe.loudnessPeak)*0.999))
	}
	feat.Loudness = float32(math.Min(1.0, float64(shortTermLoudness/fe.loudnessPeak)))

	// 3. Spectral Centroid (normalized 0..1 relative to Nyquist)
	nyquist := float32(fe.sampleRate / 2.0)
	if totalEnergy > 0 {
		feat.Centroid = (spectralCentroidNumerator / totalEnergy) / nyquist
		if feat.Centroid > 1.0 {
			feat.Centroid = 1.0
		}
	}

	// 4. Spectral Flatness: geometric mean / arithmetic mean of power
	meanPower := sumPower / float64(NumBins)
	if meanPower > 1e-12 {
		geoMean := math.Exp(logSumPower / float64(NumBins))
		flatness := float32(geoMean / meanPower)
		if flatness > 1.0 {
			flatness = 1.0
		}
		feat.Flatness = flatness
	}

	// 5. Mel filterbank energies with log1p and per-band AGC
	for m := 0; m < NumMelBands; m++ {
		flt := &fe.melFilters[m]
		var e float32
		start := flt.StartBin
		for i, w := range flt.Weights {
			b := start + i
			if b < NumBins {
				e += float32(mags[b]) * w
			}
		}

		// Log compression: log1p(10 * energy)
		logE := float32(math.Log1p(float64(10.0 * e)))

		// Per-band running normalization (slow decay)
		if logE > fe.bandPeaks[m] {
			fe.bandPeaks[m] = logE
		} else {
			fe.bandPeaks[m] = float32(math.Max(0.05, float64(fe.bandPeaks[m])*0.9992))
		}

		normE := logE / fe.bandPeaks[m]
		if normE > 1.0 {
			normE = 1.0
		} else if normE < 0 {
			normE = 0
		}
		feat.Bands[m] = normE
	}

	// 6. Chroma feature accumulation
	var chromaSum float32
	for b := 0; b < NumBins; b++ {
		pc := fe.chromaBins[b]
		if pc >= 0 {
			m := float32(mags[b])
			feat.Chroma[pc] += m
			chromaSum += m
		}
	}
	if chromaSum > 1e-6 {
		for c := 0; c < 12; c++ {
			feat.Chroma[c] /= chromaSum
		}
	}

	// 7. Spectral Flux per element: Kick, Snare, Hat, Vocal
	var kickFlux, snareFlux, hatFlux, vocalFlux float32

	// Kick: 40 - 120 Hz
	for b := fe.kickStartBin; b <= fe.kickEndBin; b++ {
		kickFlux += fe.diffMags[b]
	}

	// Snare: 150 - 300 Hz + 2 - 6 kHz noise
	for b := fe.snare1Start; b <= fe.snare1End; b++ {
		snareFlux += fe.diffMags[b]
	}
	for b := fe.snare2Start; b <= fe.snare2End; b++ {
		snareFlux += fe.diffMags[b] * 0.5
	}

	// Hat: 7 - 15 kHz
	for b := fe.hatStart; b <= fe.hatEnd; b++ {
		hatFlux += fe.diffMags[b]
	}

	// Vocal: 300 - 3000 Hz weighted by (1 - flatness)
	vocalWeight := 1.0 - feat.Flatness
	if vocalWeight < 0.2 {
		vocalWeight = 0.2
	}
	for b := fe.vocalStart; b <= fe.vocalEnd; b++ {
		vocalFlux += fe.diffMags[b]
	}
	vocalFlux *= vocalWeight

	// Record in history buffers
	fe.kickHistory[fe.histIdx] = kickFlux
	fe.snareHistory[fe.histIdx] = snareFlux
	fe.hatHistory[fe.histIdx] = hatFlux
	fe.vocalHistory[fe.histIdx] = vocalFlux

	fe.histIdx = (fe.histIdx + 1) % HistoryLength
	if fe.histCount < HistoryLength {
		fe.histCount++
	}

	// Update cooldowns
	if fe.kickCooldown > 0 {
		fe.kickCooldown--
	}
	if fe.snareCooldown > 0 {
		fe.snareCooldown--
	}
	if fe.hatCooldown > 0 {
		fe.hatCooldown--
	}
	if fe.vocalCooldown > 0 {
		fe.vocalCooldown--
	}

	// Compute onsets with adaptive threshold: median + 1.5 * MAD
	if fe.histCount >= 30 {
		feat.Kick = fe.calcAdaptiveOnset(kickFlux, &fe.kickHistory, &fe.kickCooldown)
		feat.Snare = fe.calcAdaptiveOnset(snareFlux, &fe.snareHistory, &fe.snareCooldown)
		feat.Hat = fe.calcAdaptiveOnset(hatFlux, &fe.hatHistory, &fe.hatCooldown)
		feat.Vocal = fe.calcAdaptiveOnset(vocalFlux, &fe.vocalHistory, &fe.vocalCooldown)
	}

	// 8. Derived backward-compatible fields: Bass, Mid, Treble, Onset
	// Bass: bands 0..12 (~30 - 180 Hz)
	var bassSum float32
	for i := 0; i <= 12; i++ {
		bassSum += feat.Bands[i]
	}
	feat.Bass = bassSum / 13.0

	// Mid: bands 13..38 (~180 - 1800 Hz)
	var midSum float32
	for i := 13; i <= 38; i++ {
		midSum += feat.Bands[i]
	}
	feat.Mid = midSum / 26.0

	// Treble: bands 39..63 (~1800 - 16000 Hz)
	var trebleSum float32
	for i := 39; i < NumMelBands; i++ {
		trebleSum += feat.Bands[i]
	}
	feat.Treble = trebleSum / 25.0

	// Instantaneous onset for existing visuals: combined kick + snare
	onsetVal := float32(math.Max(float64(feat.Kick), float64(feat.Snare*0.8)))
	feat.Onset = onsetVal

	// Publish atomic snapshot
	fe.published.Store(feat)

	return *feat
}

// calcAdaptiveOnset computes onset strength (0..1) using median + 1.5 * MAD adaptive threshold
func (fe *FeatureExtractor) calcAdaptiveOnset(val float32, hist *[HistoryLength]float32, cooldown *int) float32 {
	n := fe.histCount
	if n < 2 {
		return 0
	}

	// Copy to sortBuf1
	copy(fe.sortBuf1[:n], hist[:n])
	med := quickSelect(fe.sortBuf1[:n], n/2)

	// Compute absolute deviations in sortBuf2
	for i := 0; i < n; i++ {
		dev := fe.sortBuf1[i] - med
		if dev < 0 {
			dev = -dev
		}
		fe.sortBuf2[i] = dev
	}
	mad := quickSelect(fe.sortBuf2[:n], n/2)

	threshold := med + 1.5*mad
	denom := 3.0*mad + 0.05
	excess := (val - threshold) / denom

	// Relative peak floor: ignore ripples in a decaying tail; a real onset must be a
	// substantial fraction of the strongest flux seen in the last second.
	var peak float32
	for i := 0; i < n; i++ {
		if hist[i] > peak {
			peak = hist[i]
		}
	}

	if excess > 0.05 && val > 0.35*peak && *cooldown == 0 {
		*cooldown = MinOnsetSpacing
		if excess > 1.0 {
			return 1.0
		}
		return excess
	}
	return 0
}

// quickSelect finds the k-th smallest element in a in-place without heap allocations
func quickSelect(a []float32, k int) float32 {
	left := 0
	right := len(a) - 1

	for left < right {
		pivotIdx := partition(a, left, right)
		if pivotIdx == k {
			return a[k]
		} else if pivotIdx < k {
			left = pivotIdx + 1
		} else {
			right = pivotIdx - 1
		}
	}
	return a[k]
}

func partition(a []float32, left, right int) int {
	pivot := a[right]
	i := left
	for j := left; j < right; j++ {
		if a[j] < pivot {
			a[i], a[j] = a[j], a[i]
			i++
		}
	}
	a[i], a[right] = a[right], a[i]
	return i
}
