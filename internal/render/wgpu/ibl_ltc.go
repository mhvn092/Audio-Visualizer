package wgpu

import (
	"encoding/binary"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// GPULightCard holds the precomputed world-space basis of a rectangular emissive light card
// for both environment prefiltering and real-time Heitz 2016 LTC area-light shading (Task 2).
type GPULightCard struct {
	Center [3]float32
	HalfW  float32
	AxisX  [3]float32 // unit X axis in world space
	HalfH  float32
	AxisY  [3]float32 // unit Y axis in world space
	Normal [3]float32 // unit surface normal
	Radiance [3]float32 // color * intensity (linear HDR)
}

// buildGPULightCards converts WorldConfig light cards into world-space oriented rectangles.
func buildGPULightCards(cards []LightCardConfig) []GPULightCard {
	out := make([]GPULightCard, 0, len(cards))
	for _, c := range cards {
		rx := float64(c.RotDeg[0]) * math.Pi / 180.0
		ry := float64(c.RotDeg[1]) * math.Pi / 180.0
		rz := float64(c.RotDeg[2]) * math.Pi / 180.0

		cx, sx := math.Cos(rx), math.Sin(rx)
		cy, sy := math.Cos(ry), math.Sin(ry)
		cz, sz := math.Cos(rz), math.Sin(rz)

		// Euler XYZ rotation matrix applied to local card axes X=(1,0,0), Y=(0,1,0), Z=(0,0,1)
		rot := func(vx, vy, vz float64) [3]float32 {
			// X rotation
			y1 := vy*cx - vz*sx
			z1 := vy*sx + vz*cx
			x1 := vx
			// Y rotation
			x2 := x1*cy + z1*sy
			z2 := -x1*sy + z1*cy
			y2 := y1
			// Z rotation
			x3 := x2*cz - y2*sz
			y3 := x2*sz + y2*cz
			z3 := z2
			return [3]float32{float32(x3), float32(y3), float32(z3)}
		}

		ax := rot(1, 0, 0)
		ay := rot(0, 1, 0)
		az := rot(0, 0, 1)

		out = append(out, GPULightCard{
			Center: c.Pos,
			HalfW:  c.Size[0] * 0.5,
			AxisX:  ax,
			HalfH:  c.Size[1] * 0.5,
			AxisY:  ay,
			Normal: az,
			Radiance: [3]float32{
				c.Color[0] * c.Intensity,
				c.Color[1] * c.Intensity,
				c.Color[2] * c.Intensity,
			},
		})
	}
	return out
}

// createPrefilteredEnvMap builds a 512x256 5-mip RGBA16Float equirectangular GGX prefiltered
// environment map where a true-black stage void is punctuated by the 7 bright emissive light cards
// surrounding the hero (Task 2: "Chrome needs something to reflect").
func createPrefilteredEnvMap(device *wgpu.Device, queue *wgpu.Queue, cards []LightCardConfig) (*wgpu.Texture, *wgpu.TextureView, error) {
	const baseW, baseH = 512, 256
	const mipCount = 5 // 512x256, 256x128, 128x64, 64x32, 32x16 (all row bytes >= 256 and multiples of 256)

	tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "PrefilteredLightCardEnvGGX",
		Size:          wgpu.Extent3D{Width: baseW, Height: baseH, DepthOrArrayLayers: 1},
		MipLevelCount: mipCount,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA16Float,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, nil, err
	}

	gpuCards := buildGPULightCards(cards)
	heroOrigin := [3]float32{0.0, 4.0, 0.0}

	// Evaluate raw environment radiance in direction dir from heroOrigin, with soft angular blur for roughness
	evalEnvDir := func(dx, dy, dz, roughness float32) (float32, float32, float32) {
		// Base environment is true stage black (#000000), with a faint cool horizon/floor bounce
		var rSum, gSum, bSum float32
		if dy < 0.0 {
			bounce := (-dy) * 0.015
			rSum += 0.010 * bounce
			gSum += 0.014 * bounce
			bSum += 0.022 * bounce
		} else {
			// Subtle zenith stage truss glow
			zenith := float32(math.Pow(float64(dy), 6.0)) * 0.02
			rSum += 0.015 * zenith
			gSum += 0.020 * zenith
			bSum += 0.030 * zenith
		}

		// Softness expands the effective angular footprint of each light card with GGX roughness
		softPad := 0.06 + roughness*roughness*3.8

		for _, card := range gpuCards {
			// Ray-plane intersection from heroOrigin along d=(dx,dy,dz) with card plane
			denom := dx*card.Normal[0] + dy*card.Normal[1] + dz*card.Normal[2]
			if math.Abs(float64(denom)) < 1e-4 {
				continue
			}
			ox := card.Center[0] - heroOrigin[0]
			oy := card.Center[1] - heroOrigin[1]
			oz := card.Center[2] - heroOrigin[2]
			t := (ox*card.Normal[0] + oy*card.Normal[1] + oz*card.Normal[2]) / denom
			if t <= 0.05 {
				continue
			}
			// Intersection point relative to card center
			hx := dx*t - ox
			hy := dy*t - oy
			hz := dz*t - oz

			u := float32(math.Abs(float64(hx*card.AxisX[0] + hy*card.AxisX[1] + hz*card.AxisX[2])))
			v := float32(math.Abs(float64(hx*card.AxisY[0] + hy*card.AxisY[1] + hz*card.AxisY[2])))

			du := max(u-card.HalfW, 0.0)
			dv := max(v-card.HalfH, 0.0)
			distOutside := float32(math.Sqrt(float64(du*du + dv*dv)))
			if distOutside < softPad {
				w := 1.0 - distOutside/softPad
				w = w * w * (3.0 - 2.0*w)
				// Energy-conserving normalization as roughness blurs the strip
				norm := card.HalfW * card.HalfH / ((card.HalfW + softPad*0.5) * (card.HalfH + softPad*0.5))
				atten := w * float32(math.Max(0.18, float64(norm)))
				rSum += card.Radiance[0] * atten
				gSum += card.Radiance[1] * atten
				bSum += card.Radiance[2] * atten
			}
		}
		return rSum, gSum, bSum
	}

	for mip := uint32(0); mip < mipCount; mip++ {
		mw := uint32(baseW >> mip)
		mh := uint32(baseH >> mip)
		roughness := float32(mip) / float32(mipCount-1)
		data := make([]byte, mw*mh*8)

		for y := uint32(0); y < mh; y++ {
			v := (float64(y) + 0.5) / float64(mh)
			theta := v * math.Pi // 0 (top/+Y) .. pi (bottom/-Y)
			sinT, cosT := math.Sin(theta), math.Cos(theta)

			for x := uint32(0); x < mw; x++ {
				u := (float64(x) + 0.5) / float64(mw)
				phi := (u*2.0 - 1.0) * math.Pi // -pi .. +pi
				dx := float32(sinT * math.Sin(phi))
				dy := float32(cosT)
				dz := float32(sinT * math.Cos(phi))

				r, g, b := evalEnvDir(dx, dy, dz, roughness)
				off := (y*mw + x) * 8
				binary.LittleEndian.PutUint16(data[off+0:], float32ToFloat16(r))
				binary.LittleEndian.PutUint16(data[off+2:], float32ToFloat16(g))
				binary.LittleEndian.PutUint16(data[off+4:], float32ToFloat16(b))
				binary.LittleEndian.PutUint16(data[off+6:], float32ToFloat16(1.0))
			}
		}

		err := queue.WriteTexture(
			&wgpu.ImageCopyTexture{Texture: tex, MipLevel: mip},
			data,
			&wgpu.ImageDataLayout{
				Offset:       0,
				BytesPerRow:  mw * 8,
				RowsPerImage: mh,
			},
			&wgpu.Extent3D{Width: mw, Height: mh, DepthOrArrayLayers: 1},
		)
		if err != nil {
			tex.Release()
			return nil, nil, err
		}
	}

	view, err := device.CreateTextureView(tex, &wgpu.TextureViewDescriptor{
		Label:           "PrefilteredLightCardEnvGGXView",
		Format:          gputypes.TextureFormatRGBA16Float,
		Dimension:       gputypes.TextureViewDimension2D,
		BaseMipLevel:    0,
		MipLevelCount:   mipCount,
		BaseArrayLayer:  0,
		ArrayLayerCount: 1,
	})
	if err != nil {
		tex.Release()
		return nil, nil, err
	}
	return tex, view, nil
}

// createSplitSumBRDFLUT precomputes a 64x64 RGBA16Float Split-Sum BRDF integration LUT
// (Karis 2013) mapping (NdotV, roughness) -> (scale, bias) for GGX IBL + clearcoat (Task 2).
func createSplitSumBRDFLUT(device *wgpu.Device, queue *wgpu.Queue) (*wgpu.Texture, *wgpu.TextureView, error) {
	const size = 64
	tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "SplitSumBRDFLUT64",
		Size:          wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA16Float,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return nil, nil, err
	}

	radicalInverseVdC := func(bits uint32) float64 {
		bits = (bits << 16) | (bits >> 16)
		bits = ((bits & 0x55555555) << 1) | ((bits & 0xAAAAAAAA) >> 1)
		bits = ((bits & 0x33333333) << 2) | ((bits & 0xCCCCCCCC) >> 2)
		bits = ((bits & 0x0F0F0F0F) << 4) | ((bits & 0xF0F0F0F0) >> 4)
		bits = ((bits & 0x00FF00FF) << 8) | ((bits & 0xFF00FF00) >> 8)
		return float64(bits) * 2.3283064365386963e-10
	}

	integrateBRDF := func(ndotv, roughness float64) (float32, float32) {
		vx := math.Sqrt(math.Max(0.0, 1.0-ndotv*ndotv))
		vz := ndotv
		a := math.Max(0.001, roughness*roughness)
		k := (roughness * roughness) * 0.5 // IBL Smith geometry k = a/2

		var scale, bias float64
		const numSamples = 64
		for i := uint32(0); i < numSamples; i++ {
			xi1 := float64(i) / float64(numSamples)
			xi2 := radicalInverseVdC(i)

			phi := 2.0 * math.Pi * xi1
			cosTheta := math.Sqrt((1.0 - xi2) / (1.0 + (a*a-1.0)*xi2))
			sinTheta := math.Sqrt(math.Max(0.0, 1.0-cosTheta*cosTheta))

			hx := math.Cos(phi) * sinTheta
			hz := cosTheta

			vdoth := math.Max(0.0, vx*hx+vz*hz)
			lz := 2.0*vdoth*hz - vz

			ndotl := math.Max(0.0, lz)
			ndoth := math.Max(0.0, hz)
			if ndotl > 0.0 {
				gv := ndotv / (ndotv*(1.0-k) + k)
				gl := ndotl / (ndotl*(1.0-k) + k)
				g := gv * gl
				gVis := (g * vdoth) / math.Max(1e-5, ndoth*ndotv)
				fc := math.Pow(1.0-vdoth, 5.0)
				scale += (1.0 - fc) * gVis
				bias += fc * gVis
			}
		}
		return float32(scale / numSamples), float32(bias / numSamples)
	}

	data := make([]byte, size*size*8)
	for y := 0; y < size; y++ {
		roughness := (float64(y) + 0.5) / float64(size)
		for x := 0; x < size; x++ {
			ndotv := math.Max(0.001, (float64(x)+0.5)/float64(size))
			s, b := integrateBRDF(ndotv, roughness)
			off := (y*size + x) * 8
			binary.LittleEndian.PutUint16(data[off+0:], float32ToFloat16(s))
			binary.LittleEndian.PutUint16(data[off+2:], float32ToFloat16(b))
			binary.LittleEndian.PutUint16(data[off+4:], float32ToFloat16(0.0))
			binary.LittleEndian.PutUint16(data[off+6:], float32ToFloat16(1.0))
		}
	}

	err = queue.WriteTexture(
		&wgpu.ImageCopyTexture{Texture: tex, MipLevel: 0},
		data,
		&wgpu.ImageDataLayout{
			Offset:       0,
			BytesPerRow:  size * 8,
			RowsPerImage: size,
		},
		&wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1},
	)
	if err != nil {
		tex.Release()
		return nil, nil, err
	}

	view, err := device.CreateTextureView(tex, nil)
	return tex, view, err
}

// createLTCLUTs precomputes the 64x64 RGBA16Float Linearly Transformed Cosines (LTC, Heitz et al. 2016)
// inverse matrix LUT (m00, m02, m20, m22) and magnitude/Fresnel LUT for rectangular area lights (Task 2).
func createLTCLUTs(device *wgpu.Device, queue *wgpu.Queue) (*wgpu.Texture, *wgpu.TextureView, *wgpu.Texture, *wgpu.TextureView, error) {
	const size = 64
	makeTex := func(label string) (*wgpu.Texture, *wgpu.TextureView, error) {
		tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         label,
			Size:          wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        gputypes.TextureFormatRGBA16Float,
			Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
		})
		if err != nil {
			return nil, nil, err
		}
		view, err := device.CreateTextureView(tex, nil)
		if err != nil {
			tex.Release()
			return nil, nil, err
		}
		return tex, view, nil
	}

	matTex, matView, err := makeTex("LTC_InvMatrixLUT64")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	magTex, magView, err := makeTex("LTC_MagnitudeLUT64")
	if err != nil {
		matView.Release()
		matTex.Release()
		return nil, nil, nil, nil, err
	}

	matData := make([]byte, size*size*8)
	magData := make([]byte, size*size*8)

	// Parameterized by u = roughness in [0,1], v = sqrt(1 - NdotV) in [0,1] (Heitz et al. 2016)
	for y := 0; y < size; y++ {
		v := (float64(y) + 0.5) / float64(size)
		sinTheta := math.Min(0.999, v*(2.0-v))
		cosTheta := math.Sqrt(math.Max(0.001, 1.0-sinTheta*sinTheta))

		for x := 0; x < size; x++ {
			roughness := math.Max(0.02, (float64(x)+0.5)/float64(size))
			alpha := roughness * roughness

			// Fitted GGX-to-cosine LTC matrix M and its inverse M^-1
			// For small alpha (mirror chrome), M^-1 scales the cosine lobe into a narrow specular cone
			// aligned with the reflection direction R = (-sinTheta, 0, cosTheta).
			m00 := float32(1.0 / math.Max(0.015, alpha*(0.85+0.15*cosTheta)))
			m22 := float32(1.0 / math.Max(0.015, alpha))
			// Off-diagonal shear tilts the clamped cosine lobe toward the mirror reflection angle
			m02 := float32(-sinTheta / math.Max(0.08, cosTheta) * (1.0 - alpha*0.65))
			m20 := float32(sinTheta * (1.0 - alpha) * 0.45)

			// Normalize M^-1 so m11 = 1.0 (as standard in Heitz 2016 4-parameter representation)
			invM11 := float32(math.Max(0.015, alpha))
			m00 *= invM11
			m02 *= invM11
			m20 *= invM11
			m22 *= invM11

			// Norm & Fresnel terms
			fresnel := float32(math.Pow(1.0-cosTheta, 5.0))
			norm := float32(1.0 - 0.15*roughness*(1.0-cosTheta))

			off := (y*size + x) * 8
			binary.LittleEndian.PutUint16(matData[off+0:], float32ToFloat16(m00))
			binary.LittleEndian.PutUint16(matData[off+2:], float32ToFloat16(m02))
			binary.LittleEndian.PutUint16(matData[off+4:], float32ToFloat16(m20))
			binary.LittleEndian.PutUint16(matData[off+6:], float32ToFloat16(m22))

			binary.LittleEndian.PutUint16(magData[off+0:], float32ToFloat16(norm))
			binary.LittleEndian.PutUint16(magData[off+2:], float32ToFloat16(fresnel))
			binary.LittleEndian.PutUint16(magData[off+4:], float32ToFloat16(0.0))
			binary.LittleEndian.PutUint16(magData[off+6:], float32ToFloat16(1.0))
		}
	}

	layout := &wgpu.ImageDataLayout{
		Offset:       0,
		BytesPerRow:  size * 8,
		RowsPerImage: size,
	}
	extent := &wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1}
	if err := queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: matTex, MipLevel: 0}, matData, layout, extent); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: magTex, MipLevel: 0}, magData, layout, extent); err != nil {
		return nil, nil, nil, nil, err
	}

	return matTex, matView, magTex, magView, nil
}

