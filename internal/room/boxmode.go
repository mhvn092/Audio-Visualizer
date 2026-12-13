package room

import (
	"math"
	"time"
)

// HeadTracker maintains viewer eye coordinates for Box Mode off-axis projection,
// with exponential smoothing and automatic fallback to a fixed sweet spot on tracking loss.
type HeadTracker struct {
	SweetSpotM      [3]float32 // Default viewer position relative to display center (Z > 0 in front of glass)
	CurEyeM         [3]float32
	SmoothAlpha     float32
	LossTimeout     time.Duration
	lastObservation time.Time
	TrackingActive  bool
}

// NewHeadTracker initializes a smoothed Box Mode viewer tracker with 0.65m default sweet spot.
func NewHeadTracker() *HeadTracker {
	sweet := [3]float32{0.0, 0.05, 0.65}
	return &HeadTracker{
		SweetSpotM:  sweet,
		CurEyeM:     sweet,
		SmoothAlpha: 0.25,
		LossTimeout: 400 * time.Millisecond,
	}
}

// Observe records a raw head/eye landmark measurement (in meters relative to screen center).
func (h *HeadTracker) Observe(now time.Time, eyeM [3]float32) {
	if eyeM[2] < 0.20 {
		eyeM[2] = 0.20 // prevent near-plane singularity
	}
	a := h.SmoothAlpha
	h.CurEyeM[0] = h.CurEyeM[0]*(1-a) + eyeM[0]*a
	h.CurEyeM[1] = h.CurEyeM[1]*(1-a) + eyeM[1]*a
	h.CurEyeM[2] = h.CurEyeM[2]*(1-a) + eyeM[2]*a
	h.lastObservation = now
	h.TrackingActive = true
}

// Step advances tracker state, easing smoothly back to SweetSpotM when tracking is lost.
func (h *HeadTracker) Step(now time.Time) [3]float32 {
	if h.lastObservation.IsZero() || now.Sub(h.lastObservation) > h.LossTimeout {
		h.TrackingActive = false
		const settle = float32(0.08)
		h.CurEyeM[0] = h.CurEyeM[0]*(1-settle) + h.SweetSpotM[0]*settle
		h.CurEyeM[1] = h.CurEyeM[1]*(1-settle) + h.SweetSpotM[1]*settle
		h.CurEyeM[2] = h.CurEyeM[2]*(1-settle) + h.SweetSpotM[2]*settle
	}
	return h.CurEyeM
}

// OffAxisFrustum stores the asymmetric frustum bounds and column-major 4x4 projection matrix
// creating a true fourth-wall window illusion in Stage (both Plate Compositor and Procedural Mode).
type OffAxisFrustum struct {
	Left, Right, Bottom, Top, Near, Far float32
	ProjColMajor                        [16]float32
}

// ComputeOffAxisProjection computes Kooima generalized perspective projection for viewer eyeM
// facing a vertical display centered at origin with physical dimensions screenWM x screenHM meters.
func ComputeOffAxisProjection(eyeM [3]float32, screenWM, screenHM, nearM, farM float32) OffAxisFrustum {
	if nearM <= 0.01 {
		nearM = 0.05
	}
	if farM <= nearM {
		farM = 100.0
	}
	d := eyeM[2]
	if d < 0.15 {
		d = 0.15
	}
	scale := nearM / d
	halfW := screenWM * 0.5
	halfH := screenHM * 0.5

	left := (-halfW - eyeM[0]) * scale
	right := (halfW - eyeM[0]) * scale
	bottom := (-halfH - eyeM[1]) * scale
	top := (halfH - eyeM[1]) * scale

	// Column-major WebGPU [0..1] depth asymmetric frustum projection
	w := right - left
	h := top - bottom
	if math.Abs(float64(w)) < 1e-6 {
		w = 1e-6
	}
	if math.Abs(float64(h)) < 1e-6 {
		h = 1e-6
	}

	var m [16]float32
	m[0] = (2.0 * nearM) / w
	m[5] = (2.0 * nearM) / h
	m[8] = (right + left) / w
	m[9] = (top + bottom) / h
	m[10] = farM / (nearM - farM)
	m[11] = -1.0
	m[14] = (farM * nearM) / (nearM - farM)

	return OffAxisFrustum{
		Left: left, Right: right, Bottom: bottom, Top: top, Near: nearM, Far: farM,
		ProjColMajor: m,
	}
}
