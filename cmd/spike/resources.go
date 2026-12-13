package main

import (
	"encoding/binary"
	"math"
	"math/rand/v2"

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

// buildSceneMesh returns interleaved [pos.x, pos.y, pos.z, norm.x, norm.y, norm.z] vertices
// for a central monolith slab and two interlocking orbital rings.
func buildSceneMesh() ([]byte, uint32) {
	var verts []float32
	addTri := func(a, b, c [3]float32, n [3]float32) {
		verts = append(verts,
			a[0], a[1], a[2], n[0], n[1], n[2],
			b[0], b[1], b[2], n[0], n[1], n[2],
			c[0], c[1], c[2], n[0], n[1], n[2],
		)
	}
	addQuad := func(a, b, c, d [3]float32, n [3]float32) {
		addTri(a, b, c, n)
		addTri(a, c, d, n)
	}
	addBox := func(hx, hy, hz float32) {
		// Front (+Z)
		addQuad([3]float32{-hx, -hy, hz}, [3]float32{hx, -hy, hz}, [3]float32{hx, hy, hz}, [3]float32{-hx, hy, hz}, [3]float32{0, 0, 1})
		// Back (-Z)
		addQuad([3]float32{hx, -hy, -hz}, [3]float32{-hx, -hy, -hz}, [3]float32{-hx, hy, -hz}, [3]float32{hx, hy, -hz}, [3]float32{0, 0, -1})
		// Right (+X)
		addQuad([3]float32{hx, -hy, hz}, [3]float32{hx, -hy, -hz}, [3]float32{hx, hy, -hz}, [3]float32{hx, hy, hz}, [3]float32{1, 0, 0})
		// Left (-X)
		addQuad([3]float32{-hx, -hy, -hz}, [3]float32{-hx, -hy, hz}, [3]float32{-hx, hy, hz}, [3]float32{-hx, hy, -hz}, [3]float32{-1, 0, 0})
		// Top (+Y)
		addQuad([3]float32{-hx, hy, hz}, [3]float32{hx, hy, hz}, [3]float32{hx, hy, -hz}, [3]float32{-hx, hy, -hz}, [3]float32{0, 1, 0})
		// Bottom (-Y)
		addQuad([3]float32{-hx, -hy, -hz}, [3]float32{hx, -hy, -hz}, [3]float32{hx, -hy, hz}, [3]float32{-hx, -hy, hz}, [3]float32{0, -1, 0})
	}

	// Central Chrome Monolith
	addBox(0.55, 1.45, 0.22)

	// Torus ring around the monolith
	const majorSegs = 48
	const minorSegs = 16
	const R = 1.85
	const r = 0.08
	for i := 0; i < majorSegs; i++ {
		u0 := float64(i) * 2 * math.Pi / majorSegs
		u1 := float64(i+1) * 2 * math.Pi / majorSegs
		for j := 0; j < minorSegs; j++ {
			v0 := float64(j) * 2 * math.Pi / minorSegs
			v1 := float64(j+1) * 2 * math.Pi / minorSegs

			pt := func(u, v float64) ([3]float32, [3]float32) {
				cu, su := math.Cos(u), math.Sin(u)
				cv, sv := math.Cos(v), math.Sin(v)
				px := float32((R + r*cv) * cu)
				py := float32(r*sv + 0.25*math.Sin(u*2))
				pz := float32((R + r*cv) * su)
				nx := float32(cv * cu)
				ny := float32(sv)
				nz := float32(cv * su)
				return [3]float32{px, py, pz}, [3]float32{nx, ny, nz}
			}

			p00, n00 := pt(u0, v0)
			p10, _ := pt(u1, v0)
			p11, _ := pt(u1, v1)
			p01, _ := pt(u0, v1)
			addQuad(p00, p10, p11, p01, n00)
		}
	}

	buf := make([]byte, len(verts)*4)
	for i, v := range verts {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf, uint32(len(verts) / 6)
}

func buildInitialParticles(count int) []byte {
	// 32 bytes per particle: pos (vec4<f32>) + vel (vec4<f32>)
	buf := make([]byte, count*32)
	rng := rand.New(rand.NewPCG(42, 1337))
	for i := 0; i < count; i++ {
		theta := rng.Float64() * 2 * math.Pi
		radius := 1.2 + rng.Float64()*3.8
		y := (rng.Float64() - 0.5) * 3.2
		px := float32(math.Cos(theta) * radius)
		py := float32(y)
		pz := float32(math.Sin(theta) * radius)

		vx := float32(-math.Sin(theta) * 0.6)
		vy := float32((rng.Float64() - 0.5) * 0.2)
		vz := float32(math.Cos(theta) * 0.6)
		spd := float32(math.Sqrt(float64(vx*vx + vy*vy + vz*vz)))

		base := i * 32
		binary.LittleEndian.PutUint32(buf[base+0:], math.Float32bits(px))
		binary.LittleEndian.PutUint32(buf[base+4:], math.Float32bits(py))
		binary.LittleEndian.PutUint32(buf[base+8:], math.Float32bits(pz))
		binary.LittleEndian.PutUint32(buf[base+12:], math.Float32bits(1.0))
		binary.LittleEndian.PutUint32(buf[base+16:], math.Float32bits(vx))
		binary.LittleEndian.PutUint32(buf[base+20:], math.Float32bits(vy))
		binary.LittleEndian.PutUint32(buf[base+24:], math.Float32bits(vz))
		binary.LittleEndian.PutUint32(buf[base+28:], math.Float32bits(spd))
	}
	return buf
}

// create3DLUT creates a 33x33x33 RGBA16Float 3D LUT texture with subtle warm-highlight / cool-shadow split-toning.
func create3DLUT(device *wgpu.Device, queue *wgpu.Queue) (*wgpu.Texture, *wgpu.TextureView, error) {
	const size = 33
	tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "World3DLUT",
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
				// Subtle cold-shadow / warm-highlight grade
				rOut := r*(0.96+0.08*luma) + 0.005*(1.0-luma)
				gOut := g * 0.99
				bOut := b*(1.04-0.06*luma) + 0.012*(1.0-luma)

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
		Label:     "World3DLUTView",
		Format:    gputypes.TextureFormatRGBA16Float,
		Dimension: gputypes.TextureViewDimension3D,
	})
	return tex, view, err
}

// createBlueNoiseTexture creates a 64x64 low-discrepancy R2/IGN blue-noise-like texture for film grain and dithering.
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
			// Interleaved gradient noise + R2 quasi-random channels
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

func perspectiveMatrix(fovY, aspect, near, far float32) [16]float32 {
	f := float32(1.0 / math.Tan(float64(fovY)*0.5))
	nf := 1.0 / (near - far)
	return [16]float32{
		f / aspect, 0, 0, 0,
		0, f, 0, 0,
		0, 0, far * nf, -1,
		0, 0, far * near * nf, 0,
	}
}

func lookAtMatrix(eye, target, up [3]float32) [16]float32 {
	zx := eye[0] - target[0]
	zy := eye[1] - target[1]
	zz := eye[2] - target[2]
	zlen := float32(math.Sqrt(float64(zx*zx + zy*zy + zz*zz)))
	zx, zy, zz = zx/zlen, zy/zlen, zz/zlen

	xx := up[1]*zz - up[2]*zy
	xy := up[2]*zx - up[0]*zz
	xz := up[0]*zy - up[1]*zx
	xlen := float32(math.Sqrt(float64(xx*xx + xy*xy + xz*xz)))
	xx, xy, xz = xx/xlen, xy/xlen, xz/xlen

	yx := zy*xz - zz*xy
	yy := zz*xx - zx*xz
	yz := zx*xy - zy*xx

	return [16]float32{
		xx, yx, zx, 0,
		xy, yy, zy, 0,
		xz, yz, zz, 0,
		-(xx*eye[0] + xy*eye[1] + xz*eye[2]),
		-(yx*eye[0] + yy*eye[1] + yz*eye[2]),
		-(zx*eye[0] + zy*eye[1] + zz*eye[2]),
		1,
	}
}

func mulMat4(a, b [16]float32) [16]float32 {
	var out [16]float32
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			out[c*4+r] = a[0*4+r]*b[c*4+0] +
				a[1*4+r]*b[c*4+1] +
				a[2*4+r]*b[c*4+2] +
				a[3*4+r]*b[c*4+3]
		}
	}
	return out
}
