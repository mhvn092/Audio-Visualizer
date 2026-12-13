package artdir

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// ContactTile summarizes one WorldDNA thumbnail slot on a review contact sheet.
type ContactTile struct {
	Label    string
	Sublabel string
	DNA      *WorldDNA
}

// RenderContactSheet draws a crisp PNG contact sheet previewing value key, limited palette,
// volumetric beam cones, horizon shell, VoidMode framing, and Layer 2 hero silhouette per tile.
func RenderContactSheet(outPath string, cols int, tiles []ContactTile) error {
	if len(tiles) == 0 {
		return fmt.Errorf("no tiles to render")
	}
	if cols <= 0 {
		cols = 4
	}
	const tileW, tileH = 360, 220
	const pad = 12
	rows := (len(tiles) + cols - 1) / cols
	w := cols*tileW + (cols+1)*pad
	h := rows*tileH + (rows+1)*pad

	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.RGBA{10, 12, 16, 255}}, image.Point{}, draw.Src)

	for idx, tile := range tiles {
		r := idx / cols
		c := idx % cols
		x0 := pad + c*(tileW+pad)
		y0 := pad + r*(tileH+pad)
		drawTile(canvas, image.Rect(x0, y0, x0+tileW, y0+tileH), tile)
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, canvas)
}

func drawTile(dst *image.RGBA, rect image.Rectangle, tile ContactTile) {
	dna := tile.DNA
	if dna == nil {
		return
	}
	bgHex := "#080A0E"
	midHex := "#1A1E28"
	if len(dna.Palette.Neutrals) > 0 {
		bgHex = dna.Palette.Neutrals[0]
	}
	if len(dna.Palette.Neutrals) > 1 {
		midHex = dna.Palette.Neutrals[1]
	}
	bgCol := parseHexRGBA(bgHex)
	midCol := parseHexRGBA(midHex)
	accCol := parseHexRGBA(dna.Palette.AccentHex)

	tw := rect.Dx()
	th := rect.Dy()
	// Background sky/horizon gradient respecting ValueKey (low / high / mist) and VoidMode.
	for py := 0; py < th-38; py++ {
		t := float64(py) / float64(th-38)
		mixT := t * 0.55
		if dna.VoidMode && t < 0.72 {
			mixT = t * 0.15
		}
		rowCol := lerpRGBA(bgCol, midCol, mixT)
		for px := 0; px < tw; px++ {
			cx := float64(px) - float64(tw)*0.5
			beamCone := math.Exp(-math.Pow(cx/(22.0+t*95.0), 2.0)) * (0.28 + 0.15*float64(dna.Atmosphere.HazeDensity))
			col := lerpRGBA(rowCol, accCol, math.Min(0.65, beamCone*0.45))
			dst.SetRGBA(rect.Min.X+px, rect.Min.Y+py, col)
		}
	}

	// Ground plane or Void plinth reflection strip.
	groundY := rect.Min.Y + int(float64(th-38)*0.72)
	for py := groundY; py < rect.Max.Y-38; py++ {
		for px := rect.Min.X; px < rect.Max.X; px++ {
			distCenter := math.Abs(float64(px-rect.Min.X)-float64(tw)*0.5) / float64(tw)
			refl := math.Max(0, 1.0-distCenter*3.2) * 0.35
			col := lerpRGBA(bgCol, accCol, refl)
			dst.SetRGBA(px, py, col)
		}
	}

	// Stylized Layer 2 Hero silhouette centered within <= 1/3 frame rule.
	hx := rect.Min.X + tw/2
	hy := rect.Min.Y + int(float64(th-38)*0.44)
	hw := tw / 11
	hh := (th - 38) / 4
	heroCol := lerpRGBA(midCol, color.RGBA{235, 238, 245, 255}, 0.45)
	if dna.Palette.ValueKey == ValueKeyHigh {
		heroCol = lerpRGBA(midCol, color.RGBA{25, 28, 36, 255}, 0.70)
	}
	for py := hy - hh; py <= groundY; py++ {
		for px := hx - hw; px <= hx+hw; px++ {
			dx := float64(px-hx) / float64(hw)
			dy := float64(py-hy) / float64(hh)
			if dx*dx*1.4+dy*dy*0.75 <= 1.0 {
				edge := math.Abs(dx)
				c := heroCol
				if edge > 0.78 {
					c = accCol
				}
				dst.SetRGBA(px, py, c)
			}
		}
	}

	if dna.VoidMode {
		ringR := float64(hh) * 0.95
		for deg := 0; deg < 360; deg += 2 {
			rad := float64(deg) * math.Pi / 180.0
			rx := hx + int(math.Cos(rad)*ringR)
			ry := hy - int(math.Sin(rad)*ringR*0.65)
			if rx >= rect.Min.X && rx < rect.Max.X && ry >= rect.Min.Y && ry < rect.Max.Y-38 {
				dst.SetRGBA(rx, ry, accCol)
			}
		}
	}

	footRect := image.Rect(rect.Min.X, rect.Max.Y-38, rect.Max.X, rect.Max.Y)
	draw.Draw(dst, footRect, &image.Uniform{C: color.RGBA{16, 18, 24, 255}}, image.Point{}, draw.Src)
	swatch := image.Rect(rect.Min.X+6, rect.Max.Y-30, rect.Min.X+16, rect.Max.Y-8)
	draw.Draw(dst, swatch, &image.Uniform{C: accCol}, image.Point{}, draw.Src)

	drawText5x7(dst, rect.Min.X+22, rect.Max.Y-31, tile.Label, color.RGBA{240, 242, 246, 255})
	drawText5x7(dst, rect.Min.X+22, rect.Max.Y-16, tile.Sublabel, color.RGBA{165, 174, 190, 255})
}

// Compact 5x7 uppercase/ASCII bitmap glyphs for zero-dep contact-sheet captions.
var glyphs5x7 = map[rune][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x06, 0x06},
	':': {0x00, 0x06, 0x06, 0x00, 0x06, 0x06, 0x00},
	'/': {0x01, 0x02, 0x04, 0x04, 0x08, 0x10, 0x00},
	'|': {0x04, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'#': {0x0A, 0x1F, 0x0A, 0x0A, 0x1F, 0x0A, 0x00},
	'&': {0x0C, 0x12, 0x14, 0x08, 0x15, 0x12, 0x0D},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x12, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
}

func drawText5x7(dst *image.RGBA, x, y int, text string, col color.RGBA) {
	upper := strings.ToUpper(text)
	if len(upper) > 54 {
		upper = upper[:51] + "..."
	}
	cx := x
	for _, r := range upper {
		g, ok := glyphs5x7[r]
		if !ok {
			g = glyphs5x7[' ']
		}
		for row := 0; row < 7; row++ {
			bits := g[row]
			for colIdx := 0; colIdx < 5; colIdx++ {
				if (bits>>(4-colIdx))&1 == 1 {
					dst.SetRGBA(cx+colIdx, y+row, col)
				}
			}
		}
		cx += 6
	}
}

func parseHexRGBA(hx string) color.RGBA {
	ok := hexToOKLab(hx)
	r, g, b := ok.ToSRGB()
	return color.RGBA{
		R: uint8(math.Round(float64(clamp01(r)) * 255.0)),
		G: uint8(math.Round(float64(clamp01(g)) * 255.0)),
		B: uint8(math.Round(float64(clamp01(b)) * 255.0)),
		A: 255,
	}
}

func lerpRGBA(a, b color.RGBA, t float64) color.RGBA {
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return color.RGBA{
		R: uint8(float64(a.R)*(1-t) + float64(b.R)*t),
		G: uint8(float64(a.G)*(1-t) + float64(b.G)*t),
		B: uint8(float64(a.B)*(1-t) + float64(b.B)*t),
		A: 255,
	}
}
