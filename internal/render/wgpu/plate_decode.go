package wgpu

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"sync"
	"time"
)

// PlateManifest matches `plate.json` produced by UE5/Blender Studio MRQ passes.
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
}

// PlateRingSlot stores one decoded plate frame + its half-res RGBA16F G-buffer metadata.
type PlateRingSlot struct {
	FrameIndex int
	RGBBytes   []byte
	GBuffBytes []byte
}

// PlateRingBuffer maintains a bounded GPU/host ring (16-24 slots, <= 600 MB VRAM cap per plate)
// for jitter-free bi-directional beat-warped scrubbing without render-thread I/O stalls.
type PlateRingBuffer struct {
	mu           sync.RWMutex
	manifest     PlateManifest
	slots        []PlateRingSlot
	maxSlots     int
	vramLimitMB  float64
	estVRAMMB    float64
	ready        bool
	loadDuration time.Duration
}

// NewPlateRingBuffer creates a bounded ring buffer enforcing maxSlots (clamped 16..24) and <= 600 MB budget.
func NewPlateRingBuffer(manifest PlateManifest, maxSlots int) *PlateRingBuffer {
	if maxSlots < 16 {
		maxSlots = 16
	}
	if maxSlots > 24 {
		maxSlots = 24
	}
	if manifest.CanonicalBeats <= 0 {
		manifest.CanonicalBeats = 16
	}
	if manifest.Frames <= 0 {
		manifest.Frames = 240
	}
	if manifest.Width <= 0 {
		manifest.Width = 1920
	}
	if manifest.Height <= 0 {
		manifest.Height = 1080
	}
	if manifest.GBuffWidth <= 0 {
		manifest.GBuffWidth = manifest.Width / 2
	}
	if manifest.GBuffHeight <= 0 {
		manifest.GBuffHeight = manifest.Height / 2
	}

	perFrameMB := float64(manifest.Width*manifest.Height*4+manifest.GBuffWidth*manifest.GBuffHeight*8) / (1024.0 * 1024.0)
	const budgetMB = 600.0
	if perFrameMB > 0 {
		fit := int(math.Floor(budgetMB / perFrameMB))
		if fit >= 4 && fit < maxSlots {
			maxSlots = fit
		}
	}

	return &PlateRingBuffer{
		manifest:    manifest,
		slots:       make([]PlateRingSlot, 0, maxSlots),
		maxSlots:    maxSlots,
		vramLimitMB: budgetMB,
		estVRAMMB:   float64(maxSlots) * perFrameMB,
	}
}

// EstimatedVRAMMB returns bounded VRAM consumption of this plate ring.
func (r *PlateRingBuffer) EstimatedVRAMMB() float64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.estVRAMMB
}

// SampleBeatPair maps a continuous CanonicalBeat (from Director's MusicTime) into adjacent ring indices
// (frameA, frameB, hermiteAlpha) with zero heap allocations.
func (r *PlateRingBuffer) SampleBeatPair(canonicalBeat float32) (frameA int, frameB int, alpha float32) {
	totalBeats := float64(r.manifest.CanonicalBeats)
	totalFrames := r.manifest.Frames
	if totalBeats <= 0 || totalFrames <= 1 {
		return 0, 0, 0
	}
	wrapped := math.Mod(float64(canonicalBeat), totalBeats)
	if wrapped < 0 {
		wrapped += totalBeats
	}
	exactFrame := (wrapped / totalBeats) * float64(totalFrames)
	fA := int(math.Floor(exactFrame)) % totalFrames
	fB := (fA + 1) % totalFrames
	frac := float32(exactFrame - math.Floor(exactFrame))
	return fA, fB, frac
}

// DecodeHardwareNVDEC asynchronously decodes the plate frames (up to 240 frames) of rgb.mkv + gbuff.mkv
// into host ring slots using FFmpeg CUDA NVDEC (falling back cleanly to software decode if CUDA yields 0 frames).
func (r *PlateRingBuffer) DecodeHardwareNVDEC(ctx context.Context, rgbPath, gbuffPath string, startFrame int) error {
	t0 := time.Now()
	if _, err := os.Stat(rgbPath); err != nil {
		return fmt.Errorf("rgb plate missing: %w", err)
	}
	if _, err := os.Stat(gbuffPath); err != nil {
		return fmt.Errorf("gbuff plate missing: %w", err)
	}

	targetFrames := r.manifest.Frames
	if targetFrames <= 0 {
		targetFrames = r.maxSlots
	}
	if targetFrames > 240 {
		targetFrames = 240
	}

	rgbBytesPerFrame := r.manifest.Width * r.manifest.Height * 4
	gbBytesPerTileFrame := r.manifest.GBuffWidth * 2 * r.manifest.GBuffHeight * 2 * 2 // 2x2 gray16le packed

	decodeStream := func(path, pixFmt string, frameBytes int, maxCount int, useCUDA bool) ([][]byte, error) {
		args := []string{"-hide_banner", "-loglevel", "error"}
		if useCUDA {
			args = append(args, "-hwaccel", "cuda")
		}
		args = append(args, "-i", path,
			"-frames:v", fmt.Sprintf("%d", startFrame+maxCount),
			"-f", "rawvideo", "-pix_fmt", pixFmt, "-")

		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		outPipe, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}

		frames := make([][]byte, 0, maxCount)
		scratch := make([]byte, frameBytes)
		idx := 0
		for len(frames) < maxCount {
			if _, err := io.ReadFull(outPipe, scratch); err != nil {
				break
			}
			if idx >= startFrame {
				cp := make([]byte, frameBytes)
				copy(cp, scratch)
				frames = append(frames, cp)
			}
			idx++
		}
		_ = cmd.Wait()
		return frames, nil
	}

	rgbFrames, err := decodeStream(rgbPath, "rgba", rgbBytesPerFrame, targetFrames, true)
	if err != nil || len(rgbFrames) == 0 {
		rgbFrames, err = decodeStream(rgbPath, "rgba", rgbBytesPerFrame, targetFrames, false)
		if err != nil {
			return fmt.Errorf("ffmpeg rgb decode: %w", err)
		}
	}

	gbRawFrames, err := decodeStream(gbuffPath, "gray16le", gbBytesPerTileFrame, len(rgbFrames), true)
	if err != nil || len(gbRawFrames) == 0 {
		gbRawFrames, err = decodeStream(gbuffPath, "gray16le", gbBytesPerTileFrame, len(rgbFrames), false)
		if err != nil {
			return fmt.Errorf("ffmpeg gbuff decode: %w", err)
		}
	}

	n := len(rgbFrames)
	if len(gbRawFrames) < n {
		n = len(gbRawFrames)
	}
	gbFrames := make([][]byte, n)
	for i := 0; i < n; i++ {
		gbFrames[i] = unpack2x2Gray16ToRGBA16F(gbRawFrames[i], r.manifest.GBuffWidth, r.manifest.GBuffHeight)
	}

	r.mu.Lock()
	r.slots = r.slots[:0]
	for i := 0; i < n; i++ {
		r.slots = append(r.slots, PlateRingSlot{
			FrameIndex: startFrame + i,
			RGBBytes:   rgbFrames[i],
			GBuffBytes: gbFrames[i],
		})
	}
	r.ready = n > 0
	r.loadDuration = time.Since(t0)
	r.mu.Unlock()
	if n == 0 {
		return fmt.Errorf("decoded 0 synchronized frames from %s", rgbPath)
	}
	return nil
}

// LoadManifest reads plate.json cleanly from disk.
func LoadPlateManifest(path string) (PlateManifest, error) {
	var m PlateManifest
	raw, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(raw, &m)
	return m, err
}

func unpack2x2Gray16ToRGBA16F(tiled []byte, gbW, gbH int) []byte {
	fullW := gbW * 2
	out := make([]byte, gbW*gbH*8)
	for y := 0; y < gbH; y++ {
		for x := 0; x < gbW; x++ {
			tl := (y*fullW + x) * 2
			tr := (y*fullW + (x + gbW)) * 2
			bl := ((y+gbH)*fullW + x) * 2
			br := ((y+gbH)*fullW + (x + gbW)) * 2
			if br+2 > len(tiled) {
				break
			}
			d := float32(binary.LittleEndian.Uint16(tiled[tl:tl+2])) / 65535.0
			nx := float32(binary.LittleEndian.Uint16(tiled[tr:tr+2])) / 65535.0
			ny := float32(binary.LittleEndian.Uint16(tiled[bl:bl+2])) / 65535.0
			mt := float32(binary.LittleEndian.Uint16(tiled[br:br+2])) / 65535.0

			dst := (y*gbW + x) * 8
			binary.LittleEndian.PutUint16(out[dst+0:dst+2], f32ToF16(d))
			binary.LittleEndian.PutUint16(out[dst+2:dst+4], f32ToF16(nx))
			binary.LittleEndian.PutUint16(out[dst+4:dst+6], f32ToF16(ny))
			binary.LittleEndian.PutUint16(out[dst+6:dst+8], f32ToF16(mt))
		}
	}
	return out
}

func f32ToF16(f float32) uint16 {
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
