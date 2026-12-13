package context

import (
	"image"
	"math"
	"sort"
)

// OKLab represents a color in Björn Ottosson's perceptual OKLab space.
// L is in [0..1]; a (green-red) and b (blue-yellow) are roughly in [-0.4..0.4].
type OKLab struct {
	L    float32 `json:"l"`
	A    float32 `json:"a"`
	B    float32 `json:"b"`
	Area float32 `json:"area,omitempty"` // fraction of sampled pixels in [0..1]
}

// Chroma returns perceptual saturation C = hypot(a, b).
func (c OKLab) Chroma() float32 {
	return float32(math.Hypot(float64(c.A), float64(c.B)))
}

// HueDeg returns hue angle in [0, 360) degrees.
func (c OKLab) HueDeg() float32 {
	deg := math.Atan2(float64(c.B), float64(c.A)) * 180.0 / math.Pi
	if deg < 0 {
		deg += 360.0
	}
	return float32(deg)
}

// DistanceSq returns squared Euclidean distance in OKLab (ignoring Area).
func (c OKLab) DistanceSq(o OKLab) float32 {
	dl := c.L - o.L
	da := c.A - o.A
	db := c.B - o.B
	return dl*dl + da*da + db*db
}

func srgbToLinear(u float64) float64 {
	if u <= 0.04045 {
		return u / 12.92
	}
	return math.Pow((u+0.055)/1.055, 2.4)
}

func linearToSRGB(c float64) float64 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 1
	}
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1.0/2.4) - 0.055
}

// SRGBToOKLab converts normalized 0..1 sRGB into OKLab.
func SRGBToOKLab(r, g, b float32) OKLab {
	lr := srgbToLinear(float64(r))
	lg := srgbToLinear(float64(g))
	lb := srgbToLinear(float64(b))

	l := 0.4122214708*lr + 0.5363325363*lg + 0.0514459929*lb
	m := 0.2119034982*lr + 0.6806995451*lg + 0.1073969566*lb
	s := 0.0883024619*lr + 0.2817188376*lg + 0.6299787005*lb

	l_ := math.Cbrt(l)
	m_ := math.Cbrt(m)
	s_ := math.Cbrt(s)

	return OKLab{
		L: float32(0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_),
		A: float32(1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_),
		B: float32(0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_),
	}
}

// ToSRGB converts OKLab back to clamped 0..1 sRGB.
func (c OKLab) ToSRGB() (r, g, b float32) {
	L, a, bk := float64(c.L), float64(c.A), float64(c.B)
	l_ := L + 0.3963377774*a + 0.2158037573*bk
	m_ := L - 0.1055613458*a - 0.0638541728*bk
	s_ := L - 0.0894841775*a - 1.2914855480*bk

	l := l_ * l_ * l_
	m := m_ * m_ * m_
	s := s_ * s_ * s_

	lr := +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	lg := -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	lb := -0.0041960863*l - 0.7034186147*m + 1.7076147010*s

	return float32(linearToSRGB(lr)), float32(linearToSRGB(lg)), float32(linearToSRGB(lb))
}

// PaletteStats holds perceptual summary scalars extracted alongside the OKLab palette.
type PaletteStats struct {
	Palette    [6]OKLab
	AccentIdx  int     // index in Palette of highest-chroma cluster (>= 2% area fallback to max)
	MeanLuma   float32 // 0..1 perceptual lightness (OKLab L)
	Contrast   float32 // stddev of OKLab L
	Warmth     float32 // -1 (cool) .. +1 (warm) derived from OKLab b + a
	EdgeDensity float32 // 0..1 Sobel gradient energy on L
}

// ExtractOKLabPalette performs deterministic 6-cluster OKLab k-means on img.
func ExtractOKLabPalette(img image.Image) PaletteStats {
	var st PaletteStats
	if img == nil {
		st.Palette = defaultPalette()
		st.AccentIdx = 1
		st.MeanLuma = 0.35
		return st
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		st.Palette = defaultPalette()
		st.AccentIdx = 1
		st.MeanLuma = 0.35
		return st
	}

	const gridN = 48
	const total = gridN * gridN
	samples := make([]OKLab, total)
	lGrid := make([]float32, total)

	var sumL, sumWarm float64
	stepX := float64(w) / float64(gridN)
	stepY := float64(h) / float64(gridN)
	idx := 0
	for ty := 0; ty < gridN; ty++ {
		iy := b.Min.Y + int(float64(ty)*stepY)
		for tx := 0; tx < gridN; tx++ {
			ix := b.Min.X + int(float64(tx)*stepX)
			r16, g16, b16, _ := img.At(ix, iy).RGBA()
			lab := SRGBToOKLab(float32(r16)/65535.0, float32(g16)/65535.0, float32(b16)/65535.0)
			samples[idx] = lab
			lGrid[idx] = lab.L
			sumL += float64(lab.L)
			sumWarm += float64(lab.A*0.7 + lab.B*1.2)
			idx++
		}
	}

	st.MeanLuma = float32(sumL / float64(total))
	wNorm := (sumWarm / float64(total)) * 4.5
	if wNorm > 1 {
		wNorm = 1
	} else if wNorm < -1 {
		wNorm = -1
	}
	st.Warmth = float32(wNorm)

	var varL float64
	for _, lv := range lGrid {
		d := float64(lv - st.MeanLuma)
		varL += d * d
	}
	st.Contrast = float32(math.Sqrt(varL / float64(total)))

	var edgeSum float64
	for y := 1; y < gridN-1; y++ {
		for x := 1; x < gridN-1; x++ {
			gx := -lGrid[(y-1)*gridN+(x-1)] + lGrid[(y-1)*gridN+(x+1)] -
				2*lGrid[y*gridN+(x-1)] + 2*lGrid[y*gridN+(x+1)] -
				lGrid[(y+1)*gridN+(x-1)] + lGrid[(y+1)*gridN+(x+1)]
			gy := -lGrid[(y-1)*gridN+(x-1)] - 2*lGrid[(y-1)*gridN+x] - lGrid[(y-1)*gridN+(x+1)] +
				lGrid[(y+1)*gridN+(x-1)] + 2*lGrid[(y+1)*gridN+x] + lGrid[(y+1)*gridN+(x+1)]
			edgeSum += math.Hypot(float64(gx), float64(gy))
		}
	}
	edgeNorm := edgeSum / float64((gridN-2)*(gridN-2)) * 2.0
	if edgeNorm > 1 {
		edgeNorm = 1
	}
	st.EdgeDensity = float32(edgeNorm)

	// Deterministic farthest-point k-means++ seeding in OKLab
	var centers [6]OKLab
	centers[0] = samples[total/2] // center pixel
	minDist := make([]float32, total)
	for i := range minDist {
		minDist[i] = samples[i].DistanceSq(centers[0])
	}
	for k := 1; k < 6; k++ {
		bestIdx := 0
		bestD := float32(-1)
		for i, d := range minDist {
			if d > bestD {
				bestD = d
				bestIdx = i
			}
		}
		centers[k] = samples[bestIdx]
		for i := range minDist {
			d := samples[i].DistanceSq(centers[k])
			if d < minDist[i] {
				minDist[i] = d
			}
		}
	}

	assign := make([]int, total)
	var counts [6]int
	var sums [6]OKLab
	for iter := 0; iter < 18; iter++ {
		counts = [6]int{}
		sums = [6]OKLab{}
		for i, s := range samples {
			bestK := 0
			bestD := s.DistanceSq(centers[0])
			for k := 1; k < 6; k++ {
				if d := s.DistanceSq(centers[k]); d < bestD {
					bestD = d
					bestK = k
				}
			}
			assign[i] = bestK
			counts[bestK]++
			sums[bestK].L += s.L
			sums[bestK].A += s.A
			sums[bestK].B += s.B
		}
		for k := 0; k < 6; k++ {
			if counts[k] > 0 {
				inv := float32(1.0) / float32(counts[k])
				centers[k].L = sums[k].L * inv
				centers[k].A = sums[k].A * inv
				centers[k].B = sums[k].B * inv
			}
		}
	}

	for k := 0; k < 6; k++ {
		centers[k].Area = float32(counts[k]) / float32(total)
	}
	sort.SliceStable(centers[:], func(i, j int) bool {
		if centers[i].Area != centers[j].Area {
			return centers[i].Area > centers[j].Area
		}
		return centers[i].Chroma() > centers[j].Chroma()
	})

	st.Palette = centers
	bestAccent := 0
	bestChroma := float32(-1)
	for i, c := range centers {
		if c.Area >= 0.02 && c.Chroma() > bestChroma {
			bestChroma = c.Chroma()
			bestAccent = i
		}
	}
	if bestChroma < 0 {
		for i, c := range centers {
			if c.Chroma() > bestChroma {
				bestChroma = c.Chroma()
				bestAccent = i
			}
		}
	}
	st.AccentIdx = bestAccent
	return st
}

func defaultPalette() [6]OKLab {
	return [6]OKLab{
		{L: 0.14, A: 0.00, B: -0.01, Area: 0.45},
		{L: 0.68, A: 0.11, B: 0.08, Area: 0.20},
		{L: 0.42, A: -0.02, B: -0.05, Area: 0.15},
		{L: 0.85, A: 0.00, B: 0.01, Area: 0.10},
		{L: 0.25, A: 0.02, B: -0.04, Area: 0.06},
		{L: 0.55, A: 0.04, B: 0.02, Area: 0.04},
	}
}
