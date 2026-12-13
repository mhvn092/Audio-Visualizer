package main

import (
	"os"
	"sync/atomic"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type scenePipelines struct {
	shaderModule *wgpu.ShaderModule
	meshPipe     *wgpu.RenderPipeline
	particlePipe *wgpu.RenderPipeline
}

func buildScenePipelines(
	device *wgpu.Device,
	layout *wgpu.PipelineLayout,
	wgslSrc string,
) (*scenePipelines, error) {
	mod, err := compileWGSL(device, "SceneAndParticlesShader", wgslSrc)
	if err != nil {
		return nil, err
	}

	meshPipe, err := device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "LitMeshPipeline",
		Layout: layout,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_mesh",
			Buffers: []gputypes.VertexBufferLayout{
				{
					ArrayStride: 24,
					StepMode:    gputypes.VertexStepModeVertex,
					Attributes: []gputypes.VertexAttribute{
						{Format: gputypes.VertexFormatFloat32x3, Offset: 0, ShaderLocation: 0},
						{Format: gputypes.VertexFormatFloat32x3, Offset: 12, ShaderLocation: 1},
					},
				},
			},
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_mesh",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA16Float,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology:  gputypes.PrimitiveTopologyTriangleList,
			FrontFace: gputypes.FrontFaceCCW,
			CullMode:  gputypes.CullModeNone,
		},
		DepthStencil: &wgpu.DepthStencilState{
			Format:            gputypes.TextureFormatDepth32Float,
			DepthWriteEnabled: true,
			DepthCompare:      gputypes.CompareFunctionLess,
		},
		Multisample: gputypes.MultisampleState{
			Count: 1,
			Mask:  0xFFFFFFFF,
		},
	})
	if err != nil {
		mod.Release()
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

	particlePipe, err := device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "InstancedParticlesPipeline",
		Layout: layout,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_particle",
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_particle",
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
		DepthStencil: &wgpu.DepthStencilState{
			Format:            gputypes.TextureFormatDepth32Float,
			DepthWriteEnabled: false,
			DepthCompare:      gputypes.CompareFunctionLessEqual,
		},
		Multisample: gputypes.MultisampleState{
			Count: 1,
			Mask:  0xFFFFFFFF,
		},
	})
	if err != nil {
		meshPipe.Release()
		mod.Release()
		return nil, err
	}

	return &scenePipelines{
		shaderModule: mod,
		meshPipe:     meshPipe,
		particlePipe: particlePipe,
	}, nil
}

// startHotReloadWatcher polls scenePath for changes in a background goroutine,
// compiles the updated WGSL asynchronously off the render thread, and swaps
// the active scenePipelines pointer on success.
func startHotReloadWatcher(
	scenePath string,
	device *wgpu.Device,
	layout *wgpu.PipelineLayout,
	active *atomic.Pointer[scenePipelines],
	reloadCount *atomic.Uint64,
	stopCh <-chan struct{},
) {
	info, err := os.Stat(scenePath)
	var lastMod time.Time
	if err == nil {
		lastMod = info.ModTime()
	}

	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				st, err := os.Stat(scenePath)
				if err != nil {
					continue
				}
				if !st.ModTime().After(lastMod) {
					continue
				}
				lastMod = st.ModTime()
				srcBytes, err := os.ReadFile(scenePath)
				if err != nil || len(srcBytes) == 0 {
					continue
				}
				next, err := buildScenePipelines(device, layout, string(srcBytes))
				if err != nil {
					continue
				}
				active.Store(next)
				reloadCount.Add(1)
			}
		}
	}()
}
