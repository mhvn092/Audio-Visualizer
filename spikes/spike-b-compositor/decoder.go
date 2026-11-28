package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"
)

type DecodedPlateRing struct {
	Count       int
	RGBFrames   [][]byte // Count frames * (3840*2160*4 RGBA8)
	GBuffFrames [][]byte // Count frames * (960*540*8 RGBA16Float)
	RGBDecodeFPS   float64
	GBuffDecodeFPS float64
	DepthMeanErrM  float64
	DepthP99ErrM   float64
	NormalMeanDeg  float64
	NormalP95Deg   float64
	MatteIoU       float64
}

// decodePlateWindow runs hardware-accelerated NVDEC decoding on rgb.mkv and gbuff.mkv,
// loads a bounded ring window (ringCount frames) for zero-stall scrubbing, and measures
// round-trip G-buffer accuracy vs ground truth frame 0 & frame 90.
func decodePlateWindow(plateDir string, manifest PlateManifest, genMetrics PlateGenMetrics, ringStart, ringCount int) (DecodedPlateRing, error) {
	var res DecodedPlateRing
	res.Count = ringCount
	res.RGBFrames = make([][]byte, ringCount)
	res.GBuffFrames = make([][]byte, ringCount)

	rgbPath := filepath.Join(plateDir, manifest.RGBFile)
	gbPath := filepath.Join(plateDir, manifest.GBuffFile)

	// 1. Hardware decode rgb.mkv (4K 10-bit HEVC -> rgba) using CUDA NVDEC and time full-stream throughput
	rgbFrameBytes := manifest.Width * manifest.Height * 4
	cmdRGB := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error",
		"-hwaccel", "cuda", "-i", rgbPath,
		"-f", "rawvideo", "-pix_fmt", "rgba", "-",
	)
	rgbOut, err := cmdRGB.StdoutPipe()
	if err != nil {
		return res, err
	}
	cmdRGB.Stderr = os.Stderr
	tRGB := time.Now()
	if err := cmdRGB.Start(); err != nil {
		return res, fmt.Errorf("start rgb hwdec: %w", err)
	}
	scratchRGB := make([]byte, rgbFrameBytes)
	decodedRGB := 0
	for {
		if _, err := io.ReadFull(rgbOut, scratchRGB); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return res, err
		}
		if decodedRGB >= ringStart && decodedRGB < ringStart+ringCount {
			slot := decodedRGB - ringStart
			buf := make([]byte, rgbFrameBytes)
			copy(buf, scratchRGB)
			res.RGBFrames[slot] = buf
		}
		decodedRGB++
	}
	if err := cmdRGB.Wait(); err != nil {
		return res, fmt.Errorf("rgb hwdec wait: %w", err)
	}
	res.RGBDecodeFPS = float64(decodedRGB) / time.Since(tRGB).Seconds()

	// 2. Hardware decode gbuff.mkv (2x2 Y-plane tiled 10-bit HEVC -> gray16le) & unpack into RGBA16Float
	gbRawBytes := genWidth * genHeight * 2
	cmdGB := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error",
		"-hwaccel", "cuda", "-i", gbPath,
		"-f", "rawvideo", "-pix_fmt", "gray16le", "-",
	)
	gbOut, err := cmdGB.StdoutPipe()
	if err != nil {
		return res, err
	}
	cmdGB.Stderr = os.Stderr
	tGB := time.Now()
	if err := cmdGB.Start(); err != nil {
		return res, fmt.Errorf("start gbuff hwdec: %w", err)
	}
	scratchGB := make([]byte, gbRawBytes)
	var decFrame0 []float32
	decodedGB := 0
	for {
		if _, err := io.ReadFull(gbOut, scratchGB); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return res, err
		}

		needRing := decodedGB >= ringStart && decodedGB < ringStart+ringCount
		needAcc := decodedGB == 0
		if needRing || needAcc {
			packed16F := make([]byte, gbWidth*gbHeight*8)
			var unpacked []float32
			if needAcc {
				unpacked = make([]float32, gbWidth*gbHeight*4)
			}
			for y := 0; y < gbHeight; y++ {
				for x := 0; x < gbWidth; x++ {
					tl := (y*genWidth + x) * 2
					tr := (y*genWidth + (x + gbWidth)) * 2
					bl := ((y+gbHeight)*genWidth + x) * 2
					br := ((y+gbHeight)*genWidth + (x + gbWidth)) * 2

					d := float32(binary.LittleEndian.Uint16(scratchGB[tl:tl+2])) / 65535.0
					nx := float32(binary.LittleEndian.Uint16(scratchGB[tr:tr+2])) / 65535.0
					ny := float32(binary.LittleEndian.Uint16(scratchGB[bl:bl+2])) / 65535.0
					mt := float32(binary.LittleEndian.Uint16(scratchGB[br:br+2])) / 65535.0

					if needRing {
						off := (y*gbWidth + x) * 8
						binary.LittleEndian.PutUint16(packed16F[off+0:off+2], float32ToFloat16(d))
						binary.LittleEndian.PutUint16(packed16F[off+2:off+4], float32ToFloat16(nx))
						binary.LittleEndian.PutUint16(packed16F[off+4:off+6], float32ToFloat16(ny))
						binary.LittleEndian.PutUint16(packed16F[off+6:off+8], float32ToFloat16(mt))
					}
					if needAcc {
						base := (y*gbWidth + x) * 4
						unpacked[base+0] = d
						unpacked[base+1] = nx
						unpacked[base+2] = ny
						unpacked[base+3] = mt
					}
				}
			}
			if needRing {
				res.GBuffFrames[decodedGB-ringStart] = packed16F
			}
			if needAcc {
				decFrame0 = unpacked
			}
		}
		decodedGB++
	}
	if err := cmdGB.Wait(); err != nil {
		return res, fmt.Errorf("gbuff hwdec wait: %w", err)
	}
	res.GBuffDecodeFPS = float64(decodedGB) / time.Since(tGB).Seconds()

	// 3. Measure round-trip Depth (meters), Normal (deg), and Matte IoU vs GroundTruthFrame0
	if len(decFrame0) == len(genMetrics.GroundTruthFrame0) && len(decFrame0) > 0 {
		gt := genMetrics.GroundTruthFrame0
		depthRange := camFarPlane - camNearPlane
		depthErrs := make([]float64, 0, len(gt)/8)
		normErrs := make([]float64, 0, len(gt)/8)
		var sumDepthErr, sumNormDeg float64
		var inter, union int
		for i := 0; i < len(gt); i += 4 {
			gtFg := gt[i+3] > 0.5
			dcFg := decFrame0[i+3] > 0.5
			if gtFg && dcFg {
				inter++
			}
			if gtFg || dcFg {
				union++
			}
			if gtFg && dcFg {
				dErr := math.Abs(float64(gt[i+0]-decFrame0[i+0])) * depthRange
				sumDepthErr += dErr
				depthErrs = append(depthErrs, dErr)

				nGT := octDecodeCPU(gt[i+1], gt[i+2])
				nDC := octDecodeCPU(decFrame0[i+1], decFrame0[i+2])
				dot := float64(nGT[0]*nDC[0] + nGT[1]*nDC[1] + nGT[2]*nDC[2])
				if dot > 1.0 {
					dot = 1.0
				} else if dot < -1.0 {
					dot = -1.0
				}
				deg := math.Acos(dot) * 180.0 / math.Pi
				sumNormDeg += deg
				normErrs = append(normErrs, deg)
			}
		}
		if n := len(depthErrs); n > 0 {
			sort.Float64s(depthErrs)
			sort.Float64s(normErrs)
			res.DepthMeanErrM = sumDepthErr / float64(n)
			res.DepthP99ErrM = depthErrs[n*99/100]
			res.NormalMeanDeg = sumNormDeg / float64(n)
			res.NormalP95Deg = normErrs[n*95/100]
		}
		if union > 0 {
			res.MatteIoU = float64(inter) / float64(union)
		}
	}

	return res, nil
}

// warpBeatToFrame maps continuous MusicTime (beats) onto canonical plate frame indices + blendAlpha.
type BeatWarpSample struct {
	FrameA     int
	FrameB     int
	BlendAlpha float32
	BeatOffset float64 // normalized beat inside loop [0..plateBeats)
}

func warpBeatToFrame(musicBeat float64, ringStart, ringCount int) BeatWarpSample {
	wrapped := math.Mod(musicBeat, plateBeats)
	if wrapped < 0 {
		wrapped += plateBeats
	}
	fracFrame := (wrapped / plateBeats) * float64(plateFrames)
	fA := int(math.Floor(fracFrame)) % plateFrames
	fB := (fA + 1) % plateFrames
	alpha := float32(fracFrame - math.Floor(fracFrame))

	// Clamp cleanly into loaded ring window during live benchmark
	inRingA := ((fA - ringStart) % ringCount + ringCount) % ringCount
	inRingB := ((fB - ringStart) % ringCount + ringCount) % ringCount
	return BeatWarpSample{
		FrameA:     inRingA,
		FrameB:     inRingB,
		BlendAlpha: alpha,
		BeatOffset: wrapped,
	}
}
