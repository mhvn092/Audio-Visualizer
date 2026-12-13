package main

import (
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"

	"github.com/gogpu/naga"
	"github.com/gogpu/wgpu"
)

const (
	genWidth      = 1920
	genHeight     = 1080
	gbWidth       = 960
	gbHeight      = 540
	stageWidth    = 3840
	stageHeight   = 2160
	plateFPS      = 30
	plateBeats    = 16
	plateBPM      = 120.0
	plateFrames   = 240 // 8.0s @ 30fps = 16 beats @ 120 BPM
	camFovRad     = 0.78539816 // 45 deg
	camNearPlane  = 1.0
	camFarPlane   = 12.0
)

type PlateManifest struct {
	PlateID        string  `json:"plate_id"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	GBuffWidth     int     `json:"gbuff_width"`
	GBuffHeight    int     `json:"gbuff_height"`
	FPS            int     `json:"fps"`
	Frames         int     `json:"frames"`
	CanonicalBPM   float64 `json:"canonical_bpm"`
	CanonicalBeats float64 `json:"canonical_beats"`
	VoidMode       bool    `json:"void_mode"`
	FovRad         float64 `json:"fov_rad"`
	NearPlane      float64 `json:"near_plane"`
	FarPlane       float64 `json:"far_plane"`
	RGBFile        string  `json:"rgb_file"`
	GBuffFile      string  `json:"gbuff_file"`
	RGBBytes       int64   `json:"rgb_bytes"`
	GBuffBytes     int64   `json:"gbuff_bytes"`
}

func compileWGSL(device *wgpu.Device, label, src string) (*wgpu.ShaderModule, error) {
	spvBytes, err := naga.Compile(src)
	if err != nil {
		return nil, fmt.Errorf("naga compile %s: %w", label, err)
	}
	u32s := make([]uint32, len(spvBytes)/4)
	for i := range u32s {
		o := i * 4
		u32s[i] = uint32(spvBytes[o]) |
			uint32(spvBytes[o+1])<<8 |
			uint32(spvBytes[o+2])<<16 |
			uint32(spvBytes[o+3])<<24
	}
	return device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{
		Label: label,
		SPIRV: u32s,
	})
}

func float16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1F
	mant := uint32(h) & 0x3FF

	var fbits uint32
	switch {
	case exp == 0:
		if mant == 0 {
			fbits = sign << 31
		} else {
			// Normalize subnormal
			expVal := int32(127 - 15)
			for (mant & 0x400) == 0 {
				mant <<= 1
				expVal--
			}
			mant &= 0x3FF
			fbits = (sign << 31) | (uint32(expVal+1) << 23) | (mant << 13)
		}
	case exp == 31:
		fbits = (sign << 31) | (0xFF << 23) | (mant << 13)
	default:
		fbits = (sign << 31) | ((exp + (127 - 15)) << 23) | (mant << 13)
	}
	return math.Float32frombits(fbits)
}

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

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func octDecodeCPU(ex, ey float32) [3]float32 {
	fx := float64(ex)*2.0 - 1.0
	fy := float64(ey)*2.0 - 1.0
	nz := 1.0 - math.Abs(fx) - math.Abs(fy)
	nx, ny := fx, fy
	if nz < 0.0 {
		sx := 1.0
		if nx < 0 {
			sx = -1.0
		}
		sy := 1.0
		if ny < 0 {
			sy = -1.0
		}
		ox := (1.0 - math.Abs(ny)) * sx
		oy := (1.0 - math.Abs(nx)) * sy
		nx, ny = ox, oy
	}
	l := math.Sqrt(nx*nx + ny*ny + nz*nz)
	if l < 1e-8 {
		return [3]float32{0, 0, 1}
	}
	return [3]float32{float32(nx / l), float32(ny / l), float32(nz / l)}
}

// queryVRAMUsedMB asks nvidia-smi for current GPU memory used in MiB.
func queryVRAMUsedMB() int {
	out, err := exec.Command("nvidia-smi", "--query-gpu=memory.used", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return -1
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return -1
	}
	v, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil {
		return -1
	}
	return v
}
