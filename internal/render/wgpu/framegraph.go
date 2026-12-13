package wgpu

import (
	"fmt"
	"time"

	"github.com/gogpu/wgpu"
)

// PassNode represents a named GPU pass in the FrameGraph with declared inputs and outputs.
type PassNode struct {
	Name    string
	Inputs  []string
	Outputs []string
	Record  func(enc *wgpu.CommandEncoder) error
}

// FrameGraph manages the ordered execution of render/compute passes, validates
// resource dependencies, and records per-pass GPU timings (Task 3).
type FrameGraph struct {
	passes    []PassNode
	resources map[string]*wgpu.TextureView
	gpuTimings map[string]float32
}

// NewFrameGraph creates an empty FrameGraph.
func NewFrameGraph() *FrameGraph {
	return &FrameGraph{
		passes:     make([]PassNode, 0, 8),
		resources:  make(map[string]*wgpu.TextureView, 16),
		gpuTimings: make(map[string]float32, 8),
	}
}

// Reset clears registered passes while keeping preallocated maps.
func (fg *FrameGraph) Reset() {
	fg.passes = fg.passes[:0]
}

// SetResource registers or updates a named TextureView in the frame graph.
func (fg *FrameGraph) SetResource(name string, view *wgpu.TextureView) {
	fg.resources[name] = view
}

// Resource returns a named TextureView registered in the frame graph.
func (fg *FrameGraph) Resource(name string) *wgpu.TextureView {
	return fg.resources[name]
}

// AddPass appends a pass node to the frame graph.
func (fg *FrameGraph) AddPass(node PassNode) {
	fg.passes = append(fg.passes, node)
}

// Validate checks that every declared input resource is either registered externally
// or produced by an earlier pass in the graph.
func (fg *FrameGraph) Validate() error {
	produced := make(map[string]bool, len(fg.resources)+len(fg.passes)*2)
	for k := range fg.resources {
		produced[k] = true
	}
	for _, p := range fg.passes {
		for _, in := range p.Inputs {
			if !produced[in] {
				return fmt.Errorf("framegraph: pass %q requires unproduced input %q", p.Name, in)
			}
		}
		for _, out := range p.Outputs {
			produced[out] = true
		}
	}
	return nil
}

// Execute runs all passes in order. When sampleGPU is true, each pass is submitted
// individually (with swapchain semaphore suppression on offscreen passes) and timed
// on the GPU hardware fence; otherwise all passes are recorded into a single CommandEncoder
// for zero-overhead frame pacing.
func (fg *FrameGraph) Execute(device *wgpu.Device, queue *wgpu.Queue, sampleGPU bool) (float32, error) {
	if sampleGPU {
		var totalMs float32
		suppressed := false
		for i, p := range fg.passes {
			isLast := i == len(fg.passes)-1
			wantSuppress := !isLast
			if wantSuppress != suppressed {
				queue.SetSwapchainSuppressed(wantSuppress)
				suppressed = wantSuppress
			}

			t0 := qpcNow()
			enc, err := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: p.Name})
			if err != nil {
				if suppressed {
					queue.SetSwapchainSuppressed(false)
				}
				return 0, err
			}
			if err := p.Record(enc); err != nil {
				if suppressed {
					queue.SetSwapchainSuppressed(false)
				}
				return 0, err
			}
			cb, err := enc.Finish()
			if err != nil {
				if suppressed {
					queue.SetSwapchainSuppressed(false)
				}
				return 0, err
			}
			if _, err := queue.Submit(cb); err != nil {
				if suppressed {
					queue.SetSwapchainSuppressed(false)
				}
				return 0, err
			}
			_ = device.WaitIdle()
			ms := float32(qpcSinceMs(t0))
			fg.gpuTimings[p.Name] = ms
			totalMs += ms
		}
		if suppressed {
			queue.SetSwapchainSuppressed(false)
		}
		return totalMs, nil
	}

	t0 := time.Now()
	enc, err := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "FrameGraphEncoder"})
	if err != nil {
		return 0, err
	}
	for _, p := range fg.passes {
		if err := p.Record(enc); err != nil {
			return 0, err
		}
	}
	cb, err := enc.Finish()
	if err != nil {
		return 0, err
	}
	if _, err := queue.Submit(cb); err != nil {
		return 0, err
	}
	_ = device.WaitIdle()
	totalMs := float32(time.Since(t0).Nanoseconds()) / 1e6
	return totalMs, nil
}

// Timings returns the latest per-pass GPU timings in milliseconds.
func (fg *FrameGraph) Timings() map[string]float32 {
	return fg.gpuTimings
}
