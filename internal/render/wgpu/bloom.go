package wgpu

import (
	"encoding/binary"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

const bloomMipCount = 6

type bloomChain struct {
	mipTex         [bloomMipCount]*wgpu.Texture
	mipViews       [bloomMipCount]*wgpu.TextureView
	mipWidths      [bloomMipCount]uint32
	mipHeights     [bloomMipCount]uint32
	downUniforms   [bloomMipCount]*wgpu.Buffer
	upUniforms     [bloomMipCount - 1]*wgpu.Buffer
	downBindGroup0 [2]*wgpu.BindGroup
	downBindGroup  [bloomMipCount]*wgpu.BindGroup
	upBindGroup    [bloomMipCount - 1]*wgpu.BindGroup
	bgl            *wgpu.BindGroupLayout
	downPipe       *wgpu.RenderPipeline
	upPipe         *wgpu.RenderPipeline
}

func newBloomChain(device *wgpu.Device) (*bloomChain, error) {
	bc := &bloomChain{}

	bgl, err := device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "BloomBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    2,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	bc.bgl = bgl

	pl, err := device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "BloomPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{bgl},
	})
	if err != nil {
		return nil, err
	}

	mod, err := compileWGSL(device, "BloomShader", bloomWGSL)
	if err != nil {
		return nil, err
	}

	bc.downPipe, err = device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "BloomDownsamplePipe",
		Layout: pl,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_fullscreen",
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_downsample",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA16Float,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return nil, err
	}

	addBlend := gputypes.BlendState{
		Color: gputypes.BlendComponent{
			SrcFactor: gputypes.BlendFactorOne,
			DstFactor: gputypes.BlendFactorOne,
			Operation: gputypes.BlendOperationAdd,
		},
		Alpha: gputypes.BlendComponent{
			SrcFactor: gputypes.BlendFactorOne,
			DstFactor: gputypes.BlendFactorOne,
			Operation: gputypes.BlendOperationAdd,
		},
	}

	bc.upPipe, err = device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "BloomUpsamplePipe",
		Layout: pl,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_fullscreen",
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_upsample",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA16Float,
					Blend:     &addBlend,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return nil, err
	}

	return bc, nil
}

func (bc *bloomChain) allocateTargets(
	device *wgpu.Device,
	queue *wgpu.Queue,
	sceneViews [2]*wgpu.TextureView,
	sampler *wgpu.Sampler,
	width, height uint32,
) error {
	bc.releaseTargets()

	w := width / 2
	h := height / 2
	for i := 0; i < bloomMipCount; i++ {
		if w < 1 {
			w = 1
		}
		if h < 1 {
			h = 1
		}
		bc.mipWidths[i] = w
		bc.mipHeights[i] = h

		tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         "BloomMip",
			Size:          wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        gputypes.TextureFormatRGBA16Float,
			Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding,
		})
		if err != nil {
			return err
		}
		view, err := device.CreateTextureView(tex, nil)
		if err != nil {
			return err
		}
		bc.mipTex[i] = tex
		bc.mipViews[i] = view

		w /= 2
		h /= 2
	}

	makeUniform := func(srcW, srcH uint32, threshold, knee, mipIdx, upScale float32) (*wgpu.Buffer, error) {
		buf, err := device.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "BloomParamsUBO",
			Size:  32,
			Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
		})
		if err != nil {
			return nil, err
		}
		var b [32]byte
		binary.LittleEndian.PutUint32(b[0:], math.Float32bits(1.0/float32(srcW)))
		binary.LittleEndian.PutUint32(b[4:], math.Float32bits(1.0/float32(srcH)))
		binary.LittleEndian.PutUint32(b[8:], math.Float32bits(threshold))
		binary.LittleEndian.PutUint32(b[12:], math.Float32bits(knee))
		binary.LittleEndian.PutUint32(b[16:], math.Float32bits(mipIdx))
		binary.LittleEndian.PutUint32(b[20:], math.Float32bits(upScale))
		if err := queue.WriteBuffer(buf, 0, b[:]); err != nil {
			return nil, err
		}
		return buf, nil
	}

	for i := 0; i < bloomMipCount; i++ {
		srcW, srcH := width, height
		if i > 0 {
			srcW, srcH = bc.mipWidths[i-1], bc.mipHeights[i-1]
		}
		ub, err := makeUniform(srcW, srcH, 0.85, 0.45, float32(i), 1.0)
		if err != nil {
			return err
		}
		bc.downUniforms[i] = ub
		if i == 0 {
			for hIdx := 0; hIdx < 2; hIdx++ {
				bg, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
					Label:  "BloomDownBG0",
					Layout: bc.bgl,
					Entries: []wgpu.BindGroupEntry{
						{Binding: 0, Buffer: ub, Size: 32},
						{Binding: 1, TextureView: sceneViews[hIdx]},
						{Binding: 2, Sampler: sampler},
					},
				})
				if err != nil {
					return err
				}
				bc.downBindGroup0[hIdx] = bg
			}
		} else {
			bg, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
				Label:  "BloomDownBG",
				Layout: bc.bgl,
				Entries: []wgpu.BindGroupEntry{
					{Binding: 0, Buffer: ub, Size: 32},
					{Binding: 1, TextureView: bc.mipViews[i-1]},
					{Binding: 2, Sampler: sampler},
				},
			})
			if err != nil {
				return err
			}
			bc.downBindGroup[i] = bg
		}
	}

	for i := bloomMipCount - 2; i >= 0; i-- {
		srcW, srcH := bc.mipWidths[i+1], bc.mipHeights[i+1]
		srcView := bc.mipViews[i+1]
		ub, err := makeUniform(srcW, srcH, 0.0, 0.0, float32(i), 1.0)
		if err != nil {
			return err
		}
		bc.upUniforms[i] = ub
		bg, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
			Label:  "BloomUpBG",
			Layout: bc.bgl,
			Entries: []wgpu.BindGroupEntry{
				{Binding: 0, Buffer: ub, Size: 32},
				{Binding: 1, TextureView: srcView},
				{Binding: 2, Sampler: sampler},
			},
		})
		if err != nil {
			return err
		}
		bc.upBindGroup[i] = bg
	}

	return nil
}

func (bc *bloomChain) releaseTargets() {
	for hIdx := 0; hIdx < 2; hIdx++ {
		if bc.downBindGroup0[hIdx] != nil {
			bc.downBindGroup0[hIdx].Release()
			bc.downBindGroup0[hIdx] = nil
		}
	}
	for i := range bc.downBindGroup {
		if bc.downBindGroup[i] != nil {
			bc.downBindGroup[i].Release()
			bc.downBindGroup[i] = nil
		}
		if bc.downUniforms[i] != nil {
			bc.downUniforms[i].Release()
			bc.downUniforms[i] = nil
		}
		if bc.mipViews[i] != nil {
			bc.mipViews[i].Release()
			bc.mipViews[i] = nil
		}
		if bc.mipTex[i] != nil {
			bc.mipTex[i].Release()
			bc.mipTex[i] = nil
		}
	}
	for i := range bc.upBindGroup {
		if bc.upBindGroup[i] != nil {
			bc.upBindGroup[i].Release()
			bc.upBindGroup[i] = nil
		}
		if bc.upUniforms[i] != nil {
			bc.upUniforms[i].Release()
			bc.upUniforms[i] = nil
		}
	}
}

func transitionGeneralToSampled(enc *wgpu.CommandEncoder, tex *wgpu.Texture) {
	enc.TransitionTextures([]wgpu.TextureBarrier{
		{
			Texture: tex,
			Usage: wgpu.TextureUsageTransition{
				OldUsage: gputypes.TextureUsageStorageBinding,
				NewUsage: gputypes.TextureUsageTextureBinding,
			},
		},
	})
}

func transitionSampledToGeneral(enc *wgpu.CommandEncoder, tex *wgpu.Texture) {
	enc.TransitionTextures([]wgpu.TextureBarrier{
		{
			Texture: tex,
			Usage: wgpu.TextureUsageTransition{
				OldUsage: gputypes.TextureUsageTextureBinding,
				NewUsage: gputypes.TextureUsageStorageBinding,
			},
		},
	})
}

func (bc *bloomChain) record(enc *wgpu.CommandEncoder, currHist int) error {
	for i := 0; i < bloomMipCount; i++ {
		rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
			Label: "BloomDownPass",
			ColorAttachments: []wgpu.RenderPassColorAttachment{
				{
					View:    bc.mipViews[i],
					LoadOp:  gputypes.LoadOpClear,
					StoreOp: gputypes.StoreOpStore,
				},
			},
		})
		if err != nil {
			return err
		}
		rp.SetPipeline(bc.downPipe)
		if i == 0 {
			rp.SetBindGroup(0, bc.downBindGroup0[currHist], nil)
		} else {
			rp.SetBindGroup(0, bc.downBindGroup[i], nil)
		}
		rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
		_ = rp.End()
		transitionGeneralToSampled(enc, bc.mipTex[i])
	}

	for i := bloomMipCount - 2; i >= 0; i-- {
		transitionSampledToGeneral(enc, bc.mipTex[i])
		rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
			Label: "BloomUpPass",
			ColorAttachments: []wgpu.RenderPassColorAttachment{
				{
					View:    bc.mipViews[i],
					LoadOp:  gputypes.LoadOpLoad,
					StoreOp: gputypes.StoreOpStore,
				},
			},
		})
		if err != nil {
			return err
		}
		rp.SetPipeline(bc.upPipe)
		rp.SetBindGroup(0, bc.upBindGroup[i], nil)
		rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
		_ = rp.End()
		transitionGeneralToSampled(enc, bc.mipTex[i])
	}
	return nil
}
