package wgpu

import (
	"encoding/binary"
	"image"
	"math"

	"visualizer/internal/render"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

func float32ToFloat16(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xFF) - 127 + 15
	mant := bits & 0x7FFFFF

	if exp <= 0 {
		return sign
	}
	if exp >= 31 {
		return sign | 0x7C00
	}
	return sign | uint16(exp<<10) | uint16(mant>>13)
}

// createTiling3DNoiseTexture precomputes a 64x64x64 RGBA8Unorm seamlessly tiling C1-smooth 3D noise texture
// to replace the sin-hash vnoise in the SDF raymarcher (Task 6).
func createTiling3DNoiseTexture(device *wgpu.Device, queue *wgpu.Queue) (*wgpu.Texture, *wgpu.TextureView, error) {
	const size = 64
	const cells = 16
	tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "Tiling3DNoise64",
		Size:          wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: size},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension3D,
		Format:        gputypes.TextureFormatRGBA8Unorm,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, nil, err
	}

	hash3 := func(x, y, z, seed int) float64 {
		wx := (x%cells + cells) % cells
		wy := (y%cells + cells) % cells
		wz := (z%cells + cells) % cells
		n := float64(wx + wy*157 + wz*113 + seed*311)
		s := math.Sin(n) * 43758.5453123
		return s - math.Floor(s)
	}

	smoothVNoise := func(fx, fy, fz float64, seed int) float64 {
		ix := int(math.Floor(fx))
		iy := int(math.Floor(fy))
		iz := int(math.Floor(fz))
		tx := fx - float64(ix)
		ty := fy - float64(iy)
		tz := fz - float64(iz)
		ux := tx * tx * (3.0 - 2.0*tx)
		uy := ty * ty * (3.0 - 2.0*ty)
		uz := tz * tz * (3.0 - 2.0*tz)

		c000 := hash3(ix, iy, iz, seed)
		c100 := hash3(ix+1, iy, iz, seed)
		c010 := hash3(ix, iy+1, iz, seed)
		c110 := hash3(ix+1, iy+1, iz, seed)
		c001 := hash3(ix, iy, iz+1, seed)
		c101 := hash3(ix+1, iy, iz+1, seed)
		c011 := hash3(ix, iy+1, iz+1, seed)
		c111 := hash3(ix+1, iy+1, iz+1, seed)

		x00 := c000 + (c100-c000)*ux
		x10 := c010 + (c110-c010)*ux
		x01 := c001 + (c101-c001)*ux
		x11 := c011 + (c111-c011)*ux

		y0 := x00 + (x10-x00)*uy
		y1 := x01 + (x11-x01)*uy
		return y0 + (y1-y0)*uz
	}

	data := make([]byte, size*size*size*4)
	idx := 0
	scale := float64(cells) / float64(size)
	for z := 0; z < size; z++ {
		fz := float64(z) * scale
		for y := 0; y < size; y++ {
			fy := float64(y) * scale
			for x := 0; x < size; x++ {
				fx := float64(x) * scale
				v0 := smoothVNoise(fx, fy, fz, 0)
				v1 := smoothVNoise(fx, fy, fz, 1)
				v2 := smoothVNoise(fx, fy, fz, 2)
				data[idx+0] = uint8(math.Round(v0 * 255.0))
				data[idx+1] = uint8(math.Round(v1 * 255.0))
				data[idx+2] = uint8(math.Round(v2 * 255.0))
				data[idx+3] = 255
				idx += 4
			}
		}
	}

	err = queue.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: tex, MipLevel: 0},
		data,
		&wgpu.ImageDataLayout{
			Offset:       0,
			BytesPerRow:  uint32(size * 4),
			RowsPerImage: uint32(size),
		},
		&wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: size},
	)
	if err != nil {
		return nil, nil, err
	}

	view, err := device.CreateTextureView(tex, &wgpu.TextureViewDescriptor{
		Label:     "Tiling3DNoise64View",
		Format:    gputypes.TextureFormatRGBA8Unorm,
		Dimension: gputypes.TextureViewDimension3D,
	})
	return tex, view, err
}

// createWorld3DLUT creates a 33x33x33 RGBA16Float 3D LUT texture tailored to each world (Task 5).
func createWorld3DLUT(device *wgpu.Device, queue *wgpu.Queue, world render.WorldID) (*wgpu.Texture, *wgpu.TextureView, error) {
	const size = 33
	tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "World3DLUT_" + world.String(),
		Size:          wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: size},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension3D,
		Format:        gputypes.TextureFormatRGBA16Float,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, nil, err
	}

	bytesPerPixel := 8 // RGBA16F
	data := make([]byte, size*size*size*bytesPerPixel)
	idx := 0
	for z := 0; z < size; z++ {
		b := float32(z) / float32(size-1)
		for y := 0; y < size; y++ {
			g := float32(y) / float32(size-1)
			for x := 0; x < size; x++ {
				r := float32(x) / float32(size-1)
				luma := 0.2126*r + 0.7152*g + 0.0722*b

				var rOut, gOut, bOut float32
				switch world {
				case render.WorldMonolith:
					// Warm amber highlights, deep obsidian-blue shadows
					rOut = r*(0.96+0.09*luma) + 0.004*(1.0-luma)
					gOut = g * 0.99
					bOut = b*(1.04-0.06*luma) + 0.010*(1.0-luma)
				case render.WorldOrganism:
					// Bioluminescent teal-cyan midtones, warm organic highlights
					rOut = r * (0.95 + 0.07*luma)
					gOut = g*(1.02+0.02*luma) + 0.006*(1.0-luma)
					bOut = b*(1.03-0.02*luma) + 0.010*(1.0-luma)
				case render.WorldChromeColossus:
					// Stage-grade Chrome Colossus LUT: true black crush in the AgX log toe (<10% luma stays crisp black),
					// high-contrast S-curve in midtones, and cool ice-silver specular highlights (Task 8).
					toe := float32(math.Max(0.0, float64(luma-0.085)/0.915))
					scurve := toe * toe * (3.0 - 2.0*toe)
					gain := float32(0.0)
					if luma > 1e-4 {
						gain = (0.35*toe + 0.65*scurve) / luma
					}
					rOut = r * gain * (0.96 + 0.06*luma)
					gOut = g * gain * (0.99 + 0.03*luma)
					bOut = b * gain * (1.04 + 0.02*(1.0-luma))
				default:
					// Crisp celestial silver-blue highlights, deep void shadows
					rOut = r * (0.97 + 0.05*luma)
					gOut = g * (0.99 + 0.03*luma)
					bOut = b*(1.05) + 0.008*(1.0-luma)
				}

				binary.LittleEndian.PutUint16(data[idx+0:], float32ToFloat16(rOut))
				binary.LittleEndian.PutUint16(data[idx+2:], float32ToFloat16(gOut))
				binary.LittleEndian.PutUint16(data[idx+4:], float32ToFloat16(bOut))
				binary.LittleEndian.PutUint16(data[idx+6:], float32ToFloat16(1.0))
				idx += 8
			}
		}
	}

	err = queue.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: tex, MipLevel: 0},
		data,
		&wgpu.ImageDataLayout{
			Offset:       0,
			BytesPerRow:  uint32(size * bytesPerPixel),
			RowsPerImage: uint32(size),
		},
		&wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: size},
	)
	if err != nil {
		return nil, nil, err
	}

	view, err := device.CreateTextureView(tex, &wgpu.TextureViewDescriptor{
		Label:     "World3DLUTView_" + world.String(),
		Format:    gputypes.TextureFormatRGBA16Float,
		Dimension: gputypes.TextureViewDimension3D,
	})
	return tex, view, err
}

// createBlueNoiseTexture creates a 64x64 RGBA8Unorm low-discrepancy blue-noise texture (Task 5).
func createBlueNoiseTexture(device *wgpu.Device, queue *wgpu.Queue) (*wgpu.Texture, *wgpu.TextureView, error) {
	const size = 64
	tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "BlueNoise64x64",
		Size:          wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA8Unorm,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, nil, err
	}

	data := make([]byte, size*size*4)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x), float64(y)
			ign1 := math.Mod(52.9829189*math.Mod(0.06711056*fx+0.00583715*fy, 1.0), 1.0)
			ign2 := math.Mod(52.9829189*math.Mod(0.06711056*(fx+19.0)+0.00583715*(fy+47.0), 1.0), 1.0)
			r2 := math.Mod(0.7548776662*fx+0.569840291*fy, 1.0)

			o := (y*size + x) * 4
			data[o+0] = uint8(ign1 * 255.0)
			data[o+1] = uint8(ign2 * 255.0)
			data[o+2] = uint8(r2 * 255.0)
			data[o+3] = 255
		}
	}

	err = queue.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: tex, MipLevel: 0},
		data,
		&wgpu.ImageDataLayout{
			Offset:       0,
			BytesPerRow:  uint32(size * 4),
			RowsPerImage: uint32(size),
		},
		&wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1},
	)
	if err != nil {
		return nil, nil, err
	}

	view, err := device.CreateTextureView(tex, nil)
	return tex, view, err
}

// uploadArtworkTexture resizes/cover-fits an image.Image into a 256x256 RGBA8Unorm GPU texture.
func uploadArtworkTexture(device *wgpu.Device, queue *wgpu.Queue, tex *wgpu.Texture, img image.Image) error {
	const targetSize = 256
	data := make([]byte, targetSize*targetSize*4)

	if img == nil {
		for i := 0; i < targetSize*targetSize; i++ {
			data[i*4+0] = 28
			data[i*4+1] = 32
			data[i*4+2] = 46
			data[i*4+3] = 255
		}
	} else {
		b := img.Bounds()
		sw, sh := b.Dx(), b.Dy()
		if sw <= 0 || sh <= 0 {
			sw, sh = 1, 1
		}
		// D8: cover-fit aspect ratio
		scale := math.Min(float64(sw)/float64(targetSize), float64(sh)/float64(targetSize))
		cropW := float64(targetSize) * scale
		cropH := float64(targetSize) * scale
		startX := float64(b.Min.X) + (float64(sw)-cropW)*0.5
		startY := float64(b.Min.Y) + (float64(sh)-cropH)*0.5

		for y := 0; y < targetSize; y++ {
			sy := int(startY + (float64(y)+0.5)*scale)
			if sy >= b.Max.Y {
				sy = b.Max.Y - 1
			}
			for x := 0; x < targetSize; x++ {
				sx := int(startX + (float64(x)+0.5)*scale)
				if sx >= b.Max.X {
					sx = b.Max.X - 1
				}
				r, g, bl, _ := img.At(sx, sy).RGBA()
				o := (y*targetSize + x) * 4
				data[o+0] = uint8(r >> 8)
				data[o+1] = uint8(g >> 8)
				data[o+2] = uint8(bl >> 8)
				data[o+3] = 255
			}
		}
	}

	return queue.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: tex, MipLevel: 0},
		data,
		&wgpu.ImageDataLayout{
			Offset:       0,
			BytesPerRow:  uint32(targetSize * 4),
			RowsPerImage: uint32(targetSize),
		},
		&wgpu.Extent3D{Width: targetSize, Height: targetSize, DepthOrArrayLayers: 1},
	)
}
