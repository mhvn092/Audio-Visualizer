package main

import (
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:embed plate_gen.wgsl
var plateGenWGSL string

type PlateGenMetrics struct {
	GPURenderMs        float64
	NVENCEncodeMs      float64
	TotalGenSec        float64
	RGBSizeMB          float64
	GBuffSizeMB        float64
	GroundTruthFrame0  []float32 // 960*540*4 float32 for round-trip error check
	GroundTruthFrame90 []float32
}

// generateRelightablePlate renders 240 frames (16 canonical beats @ 120 BPM, 30fps) of a synthetic
// Hero-in-the-Void scene at 1920x1080 RGB + 960x540 G-Buffer and encodes 4K 10-bit HEVC rgb.mkv
// + 2x2 tiled 10-bit HEVC gbuff.mkv + plate.json via NVENC.
func generateRelightablePlate(device *wgpu.Device, queue *wgpu.Queue, outDir string) (PlateManifest, PlateGenMetrics, error) {
	tStart := time.Now()
	var m PlateGenMetrics
	var manifest PlateManifest

	mod, err := compileWGSL(device, "PlateGenShader", plateGenWGSL)
	if err != nil {
		return manifest, m, err
	}
	defer mod.Release()

	bgl, err := device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "PlateGenBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
		},
	})
	if err != nil {
		return manifest, m, err
	}
	defer bgl.Release()

	pl, err := device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "PlateGenPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{bgl},
	})
	if err != nil {
		return manifest, m, err
	}
	defer pl.Release()

	pipe, err := device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "PlateGenPipe",
		Layout: pl,
		Vertex: wgpu.VertexState{Module: mod, EntryPoint: "vs_full"},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_plate_gen",
			Targets: []gputypes.ColorTargetState{
				{Format: gputypes.TextureFormatRGBA8Unorm, WriteMask: gputypes.ColorWriteMaskAll},
				{Format: gputypes.TextureFormatRGBA16Float, WriteMask: gputypes.ColorWriteMaskAll},
			},
		},
		Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return manifest, m, err
	}
	defer pipe.Release()

	ubo, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "PlateGenUBO",
		Size:  32,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return manifest, m, err
	}
	defer ubo.Release()

	bg, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "PlateGenBG",
		Layout: bgl,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: ubo, Offset: 0, Size: 32},
		},
	})
	if err != nil {
		return manifest, m, err
	}
	defer bg.Release()

	rgbTex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "GenRGB1080p",
		Size:          wgpu.Extent3D{Width: genWidth, Height: genHeight, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA8Unorm,
		Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc,
	})
	if err != nil {
		return manifest, m, err
	}
	defer rgbTex.Release()
	rgbView, err := device.CreateTextureView(rgbTex, nil)
	if err != nil {
		return manifest, m, err
	}
	defer rgbView.Release()

	gbTex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "GenGBuff1080p",
		Size:          wgpu.Extent3D{Width: genWidth, Height: genHeight, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA16Float,
		Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc,
	})
	if err != nil {
		return manifest, m, err
	}
	defer gbTex.Release()
	gbView, err := device.CreateTextureView(gbTex, nil)
	if err != nil {
		return manifest, m, err
	}
	defer gbView.Release()

	rgbBytesPerRow := uint32((genWidth*4 + 255) &^ 255)
	gbBytesPerRow := uint32((genWidth*8 + 255) &^ 255)
	rgbBufSize := uint64(rgbBytesPerRow * genHeight)
	gbBufSize := uint64(gbBytesPerRow * genHeight)

	rgbStage, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "GenRGBStage",
		Size:  rgbBufSize,
		Usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageMapRead,
	})
	if err != nil {
		return manifest, m, err
	}
	defer rgbStage.Release()

	gbStage, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "GenGBuffStage",
		Size:  gbBufSize,
		Usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageMapRead,
	})
	if err != nil {
		return manifest, m, err
	}
	defer gbStage.Release()

	rgbPath := filepath.Join(outDir, "rgb.mkv")
	gbPath := filepath.Join(outDir, "gbuff.mkv")

	// Start dual NVENC pipes:
	// 1) rgb.mkv: 1920x1080 RGBA -> 3840x2160 Lanczos upscale -> 10-bit HEVC NVENC (restrained un-bloomed plate)
	cmdRGB := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pix_fmt", "rgba", "-s", fmt.Sprintf("%dx%d", genWidth, genHeight),
		"-r", fmt.Sprintf("%d", plateFPS), "-i", "-",
		"-vf", fmt.Sprintf("scale=%d:%d:flags=lanczos", stageWidth, stageHeight),
		"-c:v", "hevc_nvenc", "-preset", "p5", "-tune", "hq", "-profile:v", "main10",
		"-pix_fmt", "p010le", "-rc", "vbr", "-cq", "18", "-b:v", "0",
		rgbPath,
	)
	rgbIn, err := cmdRGB.StdinPipe()
	if err != nil {
		return manifest, m, err
	}
	cmdRGB.Stderr = os.Stderr
	if err := cmdRGB.Start(); err != nil {
		return manifest, m, fmt.Errorf("start rgb ffmpeg: %w", err)
	}

	// 2) gbuff.mkv: 1920x1080 2x2 tiled gray16le Y-plane (Depth | OctX | OctY | Matte) -> 10-bit HEVC NVENC (zero chroma subsampling!)
	cmdGB := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pix_fmt", "gray16le", "-s", fmt.Sprintf("%dx%d", genWidth, genHeight),
		"-r", fmt.Sprintf("%d", plateFPS), "-i", "-",
		"-c:v", "hevc_nvenc", "-preset", "p5", "-tune", "hq", "-profile:v", "main10",
		"-pix_fmt", "p010le", "-rc", "constqp", "-qp", "10",
		gbPath,
	)
	gbIn, err := cmdGB.StdinPipe()
	if err != nil {
		return manifest, m, err
	}
	cmdGB.Stderr = os.Stderr
	if err := cmdGB.Start(); err != nil {
		return manifest, m, fmt.Errorf("start gbuff ffmpeg: %w", err)
	}

	var uboBytes [32]byte
	rgbTight := make([]byte, genWidth*genHeight*4)
	gbTiled16 := make([]byte, genWidth*genHeight*2)

	var gpuRenderTime time.Duration
	for frame := 0; frame < plateFrames; frame++ {
		tSec := float32(frame) / float32(plateFPS)
		beatPos := tSec * (plateBPM / 60.0)
		binary.LittleEndian.PutUint32(uboBytes[0:4], math.Float32bits(tSec))
		binary.LittleEndian.PutUint32(uboBytes[4:8], math.Float32bits(beatPos))
		binary.LittleEndian.PutUint32(uboBytes[8:12], math.Float32bits(float32(camFovRad)))
		binary.LittleEndian.PutUint32(uboBytes[12:16], math.Float32bits(float32(camNearPlane)))
		binary.LittleEndian.PutUint32(uboBytes[16:20], math.Float32bits(float32(camFarPlane)))
		binary.LittleEndian.PutUint32(uboBytes[20:24], math.Float32bits(float32(genWidth)/float32(genHeight)))
		_ = queue.WriteBuffer(ubo, 0, uboBytes[:])

		tGPU := time.Now()
		enc, err := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "PlateGenEnc"})
		if err != nil {
			return manifest, m, err
		}
		if frame > 0 {
			enc.TransitionTextures([]wgpu.TextureBarrier{
				{Texture: rgbTex, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageCopySrc, NewUsage: gputypes.TextureUsageRenderAttachment}},
				{Texture: gbTex, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageCopySrc, NewUsage: gputypes.TextureUsageRenderAttachment}},
			})
		}
		rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
			Label: "PlateGenPass",
			ColorAttachments: []wgpu.RenderPassColorAttachment{
				{View: rgbView, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore},
				{View: gbView, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore},
			},
		})
		if err != nil {
			return manifest, m, err
		}
		rp.SetPipeline(pipe)
		rp.SetBindGroup(0, bg, nil)
		rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
		_ = rp.End()

		enc.TransitionTextures([]wgpu.TextureBarrier{
			{Texture: rgbTex, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageRenderAttachment, NewUsage: gputypes.TextureUsageCopySrc}},
			{Texture: gbTex, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageRenderAttachment, NewUsage: gputypes.TextureUsageCopySrc}},
		})
		enc.CopyTextureToBuffer(rgbTex, rgbStage, []wgpu.BufferTextureCopy{
			{
				BufferLayout: wgpu.ImageDataLayout{BytesPerRow: rgbBytesPerRow, RowsPerImage: genHeight},
				TextureBase:  wgpu.ImageCopyTexture{Texture: rgbTex},
				Size:         wgpu.Extent3D{Width: genWidth, Height: genHeight, DepthOrArrayLayers: 1},
			},
		})
		enc.CopyTextureToBuffer(gbTex, gbStage, []wgpu.BufferTextureCopy{
			{
				BufferLayout: wgpu.ImageDataLayout{BytesPerRow: gbBytesPerRow, RowsPerImage: genHeight},
				TextureBase:  wgpu.ImageCopyTexture{Texture: gbTex},
				Size:         wgpu.Extent3D{Width: genWidth, Height: genHeight, DepthOrArrayLayers: 1},
			},
		})
		cb, err := enc.Finish()
		if err != nil {
			return manifest, m, err
		}
		if _, err := queue.Submit(cb); err != nil {
			return manifest, m, err
		}
		_ = device.WaitIdle()
		gpuRenderTime += time.Since(tGPU)

		// Map RGB + pack tight
		if err := rgbStage.Map(context.Background(), wgpu.MapModeRead, 0, rgbBufSize); err != nil {
			return manifest, m, err
		}
		rgbRng, err := rgbStage.MappedRange(0, rgbBufSize)
		if err != nil {
			rgbStage.Unmap()
			return manifest, m, err
		}
		rgbRaw := rgbRng.Bytes()
		for y := 0; y < genHeight; y++ {
			copy(rgbTight[y*genWidth*4:(y+1)*genWidth*4], rgbRaw[y*int(rgbBytesPerRow):y*int(rgbBytesPerRow)+genWidth*4])
		}
		rgbStage.Unmap()

		if _, err := rgbIn.Write(rgbTight); err != nil {
			return manifest, m, err
		}

		// Map G-buffer RGBA16F (1920x1080) -> downsample 2x2 (960x540) into 2x2 Y-plane tiled gray16le (1920x1080)
		if err := gbStage.Map(context.Background(), wgpu.MapModeRead, 0, gbBufSize); err != nil {
			return manifest, m, err
		}
		gbRng, err := gbStage.MappedRange(0, gbBufSize)
		if err != nil {
			gbStage.Unmap()
			return manifest, m, err
		}
		gbRaw := gbRng.Bytes()

		var captureGT []float32
		if frame == 0 || frame == 90 {
			captureGT = make([]float32, gbWidth*gbHeight*4)
		}

		for y := 0; y < gbHeight; y++ {
			srcRow := (y * 2) * int(gbBytesPerRow)
			for x := 0; x < gbWidth; x++ {
				off := srcRow + (x*2)*8
				d := clamp01(float16ToFloat32(binary.LittleEndian.Uint16(gbRaw[off+0 : off+2])))
				nx := clamp01(float16ToFloat32(binary.LittleEndian.Uint16(gbRaw[off+2 : off+4])))
				ny := clamp01(float16ToFloat32(binary.LittleEndian.Uint16(gbRaw[off+4 : off+6])))
				mt := clamp01(float16ToFloat32(binary.LittleEndian.Uint16(gbRaw[off+6 : off+8])))

				if captureGT != nil {
					base := (y*gbWidth + x) * 4
					captureGT[base+0] = d
					captureGT[base+1] = nx
					captureGT[base+2] = ny
					captureGT[base+3] = mt
				}

				uD := uint16(d * 65535.0)
				uNX := uint16(nx * 65535.0)
				uNY := uint16(ny * 65535.0)
				uMT := uint16(mt * 65535.0)

				// Quadrant layout in 1920x1080 Y-plane: TL=Depth, TR=OctX, BL=OctY, BR=Matte
				tl := (y*genWidth + x) * 2
				tr := (y*genWidth + (x + gbWidth)) * 2
				bl := ((y+gbHeight)*genWidth + x) * 2
				br := ((y+gbHeight)*genWidth + (x + gbWidth)) * 2

				binary.LittleEndian.PutUint16(gbTiled16[tl:tl+2], uD)
				binary.LittleEndian.PutUint16(gbTiled16[tr:tr+2], uNX)
				binary.LittleEndian.PutUint16(gbTiled16[bl:bl+2], uNY)
				binary.LittleEndian.PutUint16(gbTiled16[br:br+2], uMT)
			}
		}
		gbStage.Unmap()

		if frame == 0 {
			m.GroundTruthFrame0 = captureGT
		} else if frame == 90 {
			m.GroundTruthFrame90 = captureGT
		}

		if _, err := gbIn.Write(gbTiled16); err != nil {
			return manifest, m, err
		}
	}

	_ = rgbIn.Close()
	_ = gbIn.Close()
	if err := cmdRGB.Wait(); err != nil {
		return manifest, m, fmt.Errorf("rgb ffmpeg wait: %w", err)
	}
	if err := cmdGB.Wait(); err != nil {
		return manifest, m, fmt.Errorf("gbuff ffmpeg wait: %w", err)
	}

	totalDur := time.Since(tStart)
	m.GPURenderMs = float64(gpuRenderTime.Microseconds()) / 1000.0
	m.TotalGenSec = totalDur.Seconds()
	m.NVENCEncodeMs = (totalDur - gpuRenderTime).Seconds() * 1000.0

	rgbStat, _ := os.Stat(rgbPath)
	gbStat, _ := os.Stat(gbPath)
	if rgbStat != nil {
		m.RGBSizeMB = float64(rgbStat.Size()) / (1024 * 1024)
	}
	if gbStat != nil {
		m.GBuffSizeMB = float64(gbStat.Size()) / (1024 * 1024)
	}

	manifest = PlateManifest{
		PlateID:        "spike_b_hero_void_16bar",
		Width:          stageWidth,
		Height:         stageHeight,
		GBuffWidth:     gbWidth,
		GBuffHeight:    gbHeight,
		FPS:            plateFPS,
		Frames:         plateFrames,
		CanonicalBPM:   plateBPM,
		CanonicalBeats: plateBeats,
		VoidMode:       true,
		FovRad:         camFovRad,
		NearPlane:      camNearPlane,
		FarPlane:       camFarPlane,
		RGBFile:        "rgb.mkv",
		GBuffFile:      "gbuff.mkv",
		RGBBytes:       rgbStat.Size(),
		GBuffBytes:     gbStat.Size(),
	}
	manBytes, _ := json.MarshalIndent(manifest, "", "  ")
	_ = os.WriteFile(filepath.Join(outDir, "plate.json"), manBytes, 0o644)

	return manifest, m, nil
}
