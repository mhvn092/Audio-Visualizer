package frontier

// Switches gates every Phase 10 Frontier experiment behind an explicit boolean switch.
// All switches default false so the non-ML baseline (Go WebGPU Stage + Rule Composer + Phase 0 Clock)
// always works deterministically without extra GPU saturation.
type Switches struct {
	EnableStageLinkUE5    bool `json:"enable_stagelink_ue5"`
	EnableRealtimeRestyle bool `json:"enable_realtime_restyle"`
	EnableLiveStems       bool `json:"enable_live_stems"`
	EnableCausalMLBeat    bool `json:"enable_causal_ml_beat"`
	EnableGaussianSplats  bool `json:"enable_gaussian_splats"`
	EnableLearnedTaste    bool `json:"enable_learned_taste"`
	EnableAutoNewFamilies bool `json:"enable_auto_new_families"`
	EnableMusicVideoMode  bool `json:"enable_music_video_mode"`
}

// DefaultSwitches returns safe production defaults (every frontier experiment disabled).
func DefaultSwitches() Switches {
	return Switches{}
}
