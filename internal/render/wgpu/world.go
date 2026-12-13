package wgpu

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// WorldConfig defines the complete data-driven stage world ("Chrome Colossus", Task 8).
// It is loaded from and saved to shows/worlds/chrome_colossus.yaml.
type WorldConfig struct {
	Name        string                    `yaml:"name" json:"name"`
	ID          int                       `yaml:"id" json:"id"`
	Hero        HeroConfig                `yaml:"hero" json:"hero"`
	Stage       StageConfig               `yaml:"stage" json:"stage"`
	Crowd       CrowdConfig               `yaml:"crowd" json:"crowd"`
	Shards      ShardsConfig              `yaml:"shards" json:"shards"`
	LightCards  []LightCardConfig         `yaml:"light_cards" json:"light_cards"`
	SpotLights  []SpotLightConfig         `yaml:"spot_lights" json:"spot_lights"`
	Volumetrics VolumetricsConfig         `yaml:"volumetrics" json:"volumetrics"`
	Particles   ParticlesConfig           `yaml:"particles" json:"particles"`
	Lens        LensConfig                `yaml:"lens" json:"lens"`
	Looks       map[string]LookPalette    `yaml:"looks" json:"looks"`
	CameraShots map[string]CameraShotSpec `yaml:"camera_shots" json:"camera_shots"`
}

type HeroConfig struct {
	Size               [3]float32 `yaml:"size" json:"size"`
	Bevel              float32    `yaml:"bevel" json:"bevel"`
	Center             [3]float32 `yaml:"center" json:"center"`
	GLTFPath           string     `yaml:"gltf_path" json:"gltf_path"`
	BaseColor          [3]float32 `yaml:"base_color" json:"base_color"`
	Metalness          float32    `yaml:"metalness" json:"metalness"`
	Roughness          float32    `yaml:"roughness" json:"roughness"`
	Clearcoat          float32    `yaml:"clearcoat" json:"clearcoat"`
	SeamSize           [3]float32 `yaml:"seam_size" json:"seam_size"`
	SeamCenter         [3]float32 `yaml:"seam_center" json:"seam_center"`
	SeamBaseEmission   float32    `yaml:"seam_base_emission" json:"seam_base_emission"`
	SeamMelodyGain     float32    `yaml:"seam_melody_gain" json:"seam_melody_gain"`
	SeamKickGain       float32    `yaml:"seam_kick_gain" json:"seam_kick_gain"`
	VATShatterStrength float32    `yaml:"vat_shatter_strength" json:"vat_shatter_strength"`
	VATBreathStrength  float32    `yaml:"vat_breath_strength" json:"vat_breath_strength"`
}

type HaloArcConfig struct {
	Radius   float32    `yaml:"radius" json:"radius"`
	Tube     float32    `yaml:"tube" json:"tube"`
	ArcRad   float32    `yaml:"arc_rad" json:"arc_rad"`
	Center   [3]float32 `yaml:"center" json:"center"`
	RotSpeed float32    `yaml:"rot_speed" json:"rot_speed"`
}

type StageConfig struct {
	FloorRadius    float32       `yaml:"floor_radius" json:"floor_radius"`
	FloorBaseColor [3]float32    `yaml:"floor_base_color" json:"floor_base_color"`
	FloorMetalness float32       `yaml:"floor_metalness" json:"floor_metalness"`
	FloorRoughness float32       `yaml:"floor_roughness" json:"floor_roughness"`
	RingRadius     float32       `yaml:"ring_radius" json:"ring_radius"`
	RingTube       float32       `yaml:"ring_tube" json:"ring_tube"`
	RingCenter     [3]float32    `yaml:"ring_center" json:"ring_center"`
	Halo1          HaloArcConfig `yaml:"halo1" json:"halo1"`
	Halo2          HaloArcConfig `yaml:"halo2" json:"halo2"`
}

type CrowdConfig struct {
	Count       int        `yaml:"count" json:"count"`
	RadiusMin   float32    `yaml:"radius_min" json:"radius_min"`
	RadiusMax   float32    `yaml:"radius_max" json:"radius_max"`
	AngleSpread float32    `yaml:"angle_spread" json:"angle_spread"`
	BaseColor   [3]float32 `yaml:"base_color" json:"base_color"`
	Roughness   float32    `yaml:"roughness" json:"roughness"`
}

type ShardsConfig struct {
	Count     int        `yaml:"count" json:"count"`
	RadiusMin float32    `yaml:"radius_min" json:"radius_min"`
	RadiusMax float32    `yaml:"radius_max" json:"radius_max"`
	HeightMin float32    `yaml:"height_min" json:"height_min"`
	HeightMax float32    `yaml:"height_max" json:"height_max"`
	BaseColor [3]float32 `yaml:"base_color" json:"base_color"`
	Metalness float32    `yaml:"metalness" json:"metalness"`
	Roughness float32    `yaml:"roughness" json:"roughness"`
}

type LightCardConfig struct {
	Name      string     `yaml:"name" json:"name"`
	Size      [2]float32 `yaml:"size" json:"size"`
	Pos       [3]float32 `yaml:"pos" json:"pos"`
	RotDeg    [3]float32 `yaml:"rot_deg" json:"rot_deg"`
	Color     [3]float32 `yaml:"color" json:"color"`
	Intensity float32    `yaml:"intensity" json:"intensity"`
}

type SpotLightConfig struct {
	Name       string     `yaml:"name" json:"name"`
	Pos        [3]float32 `yaml:"pos" json:"pos"`
	Target     [3]float32 `yaml:"target" json:"target"`
	Intensity  float32    `yaml:"intensity" json:"intensity"`
	AngleDeg   float32    `yaml:"angle_deg" json:"angle_deg"`
	Penumbra   float32    `yaml:"penumbra" json:"penumbra"`
	CastShadow bool       `yaml:"cast_shadow" json:"cast_shadow"`
}

type TrussBeamsConfig struct {
	XPositions []float32 `yaml:"x_positions" json:"x_positions"`
	Y          float32   `yaml:"y" json:"y"`
	Z          float32   `yaml:"z" json:"z"`
	ConeRadius float32   `yaml:"cone_radius" json:"cone_radius"`
	ConeLength float32   `yaml:"cone_length" json:"cone_length"`
	Intensity  float32   `yaml:"intensity" json:"intensity"`
}

type GodRayConfig struct {
	Pos        [3]float32 `yaml:"pos" json:"pos"`
	ConeRadius float32    `yaml:"cone_radius" json:"cone_radius"`
	ConeLength float32    `yaml:"cone_length" json:"cone_length"`
	Intensity  float32    `yaml:"intensity" json:"intensity"`
}

type LasersConfig struct {
	Count       int        `yaml:"count" json:"count"`
	Origin      [3]float32 `yaml:"origin" json:"origin"`
	TargetZ     float32    `yaml:"target_z" json:"target_z"`
	SpreadX     float32    `yaml:"spread_x" json:"spread_x"`
	TargetYBase float32    `yaml:"target_y_base" json:"target_y_base"`
	Intensity   float32    `yaml:"intensity" json:"intensity"`
}

type VolumetricsConfig struct {
	HazeDensity   float32          `yaml:"haze_density" json:"haze_density"`
	AnisotropyG   float32          `yaml:"anisotropy_g" json:"anisotropy_g"`
	HeightFalloff float32          `yaml:"height_falloff" json:"height_falloff"`
	NoiseAmount   float32          `yaml:"noise_amount" json:"noise_amount"`
	TemporalBlend float32          `yaml:"temporal_blend" json:"temporal_blend"`
	TrussBeams    TrussBeamsConfig `yaml:"truss_beams" json:"truss_beams"`
	GodRay        GodRayConfig     `yaml:"god_ray" json:"god_ray"`
	Lasers        LasersConfig     `yaml:"lasers" json:"lasers"`
}

type ParticlesConfig struct {
	Count           int     `yaml:"count" json:"count"`
	CurlStrength    float32 `yaml:"curl_strength" json:"curl_strength"`
	AttractStrength float32 `yaml:"attract_strength" json:"attract_strength"`
	Drag            float32 `yaml:"drag" json:"drag"`
	PointSize       float32 `yaml:"point_size" json:"point_size"`
}

type LensConfig struct {
	FocalLengthMm    float32    `yaml:"focal_length_mm" json:"focal_length_mm"`
	SensorSizeMm     [2]float32 `yaml:"sensor_size_mm" json:"sensor_size_mm"`
	ApertureFStop    float32    `yaml:"aperture_fstop" json:"aperture_fstop"`
	FocusDistance    float32    `yaml:"focus_distance" json:"focus_distance"`
	BokehStrength    float32    `yaml:"bokeh_strength" json:"bokeh_strength"`
	MotionBlur       float32    `yaml:"motion_blur" json:"motion_blur"`
	AnamorphicStreak float32    `yaml:"anamorphic_streak" json:"anamorphic_streak"`
	Halation         float32    `yaml:"halation" json:"halation"`
	Exposure         float32    `yaml:"exposure" json:"exposure"`
	BloomStrength    float32    `yaml:"bloom_strength" json:"bloom_strength"`
}

type LookPalette struct {
	Accent [3]float32 `yaml:"accent" json:"accent"`
	Rim    [3]float32 `yaml:"rim" json:"rim"`
}

type CameraShotSpec struct {
	Pos    [3]float32 `yaml:"pos" json:"pos"`
	LookAt [3]float32 `yaml:"look_at" json:"look_at"`
	FOVDeg float32    `yaml:"fov_deg" json:"fov_deg"`
}

// DefaultChromeColossusConfig returns the canonical "Chrome Colossus" stage world config
// matching shows/worlds/chrome_colossus.yaml and docs/plan/art-direction.md.
func DefaultChromeColossusConfig() WorldConfig {
	return WorldConfig{
		Name: "Chrome Colossus",
		ID:   3,
		Hero: HeroConfig{
			Size:               [3]float32{2.2, 8.0, 0.9},
			Bevel:              0.08,
			Center:             [3]float32{0.0, 4.0, 0.0},
			GLTFPath:           "",
			BaseColor:          [3]float32{0.788, 0.820, 0.855},
			Metalness:          1.0,
			Roughness:          0.07,
			Clearcoat:          0.28,
			SeamSize:           [3]float32{0.035, 7.4, 0.02},
			SeamCenter:         [3]float32{0.0, 4.0, 0.458},
			SeamBaseEmission:   2.8,
			SeamMelodyGain:     14.0,
			SeamKickGain:       6.5,
			VATShatterStrength: 1.0,
			VATBreathStrength:  0.08,
		},
		Stage: StageConfig{
			FloorRadius:    70.0,
			FloorBaseColor: [3]float32{0.020, 0.024, 0.028},
			FloorMetalness: 0.45,
			FloorRoughness: 0.30,
			RingRadius:     7.5,
			RingTube:       0.028,
			RingCenter:     [3]float32{0.0, 0.03, 0.0},
			Halo1: HaloArcConfig{
				Radius:   5.30,
				Tube:     0.030,
				ArcRad:   5.4035,
				Center:   [3]float32{0.0, 5.2, -2.4},
				RotSpeed: 0.08,
			},
			Halo2: HaloArcConfig{
				Radius:   5.95,
				Tube:     0.018,
				ArcRad:   3.6128,
				Center:   [3]float32{0.0, 5.2, -2.4},
				RotSpeed: -0.05,
			},
		},
		Crowd: CrowdConfig{
			Count:       110,
			RadiusMin:   8.6,
			RadiusMax:   15.4,
			AngleSpread: 0.65,
			BaseColor:   [3]float32{0.039, 0.043, 0.055},
			Roughness:   0.85,
		},
		Shards: ShardsConfig{
			Count:     140,
			RadiusMin: 3.8,
			RadiusMax: 6.6,
			HeightMin: 0.9,
			HeightMax: 8.5,
			BaseColor: [3]float32{0.749, 0.780, 0.816},
			Metalness: 1.0,
			Roughness: 0.20,
		},
		LightCards: []LightCardConfig{
			{Name: "overhead_main", Size: [2]float32{18.0, 0.22}, Pos: [3]float32{0.0, 9.0, 0.6}, RotDeg: [3]float32{90.0, 0.0, 0.0}, Color: [3]float32{0.95, 0.97, 1.0}, Intensity: 9.0},
			{Name: "overhead_front", Size: [2]float32{18.0, 0.10}, Pos: [3]float32{0.0, 9.0, 3.4}, RotDeg: [3]float32{90.0, 0.0, 0.0}, Color: [3]float32{0.92, 0.96, 1.0}, Intensity: 6.0},
			{Name: "left_vertical", Size: [2]float32{0.16, 16.0}, Pos: [3]float32{-9.0, 2.0, 3.0}, RotDeg: [3]float32{0.0, 90.0, 0.0}, Color: [3]float32{0.90, 0.95, 1.0}, Intensity: 6.0},
			{Name: "right_vertical", Size: [2]float32{0.16, 16.0}, Pos: [3]float32{9.0, 2.0, -1.5}, RotDeg: [3]float32{0.0, -90.0, 0.0}, Color: [3]float32{0.90, 0.95, 1.0}, Intensity: 6.0},
			{Name: "left_rear_vertical", Size: [2]float32{0.08, 16.0}, Pos: [3]float32{-9.0, 2.0, -3.5}, RotDeg: [3]float32{0.0, 90.0, 0.0}, Color: [3]float32{0.85, 0.92, 1.0}, Intensity: 3.0},
			{Name: "back_fill", Size: [2]float32{6.0, 1.2}, Pos: [3]float32{0.0, 4.0, -11.0}, RotDeg: [3]float32{0.0, 0.0, 0.0}, Color: [3]float32{0.80, 0.88, 1.0}, Intensity: 0.5},
			{Name: "floor_bounce_strip", Size: [2]float32{16.0, 0.08}, Pos: [3]float32{0.0, 0.35, 10.0}, RotDeg: [3]float32{0.0, 180.0, 0.0}, Color: [3]float32{0.90, 0.95, 1.0}, Intensity: 3.0},
		},
		SpotLights: []SpotLightConfig{
			{Name: "key", Pos: [3]float32{5.0, 19.0, 11.0}, Target: [3]float32{0.0, 4.0, 0.0}, Intensity: 280.0, AngleDeg: 25.0, Penumbra: 0.60, CastShadow: true},
			{Name: "rim_left", Pos: [3]float32{-6.0, 9.0, -9.0}, Target: [3]float32{0.0, 4.5, 0.0}, Intensity: 220.0, AngleDeg: 29.0, Penumbra: 0.70, CastShadow: true},
			{Name: "rim_right", Pos: [3]float32{6.0, 9.0, -9.0}, Target: [3]float32{0.0, 4.5, 0.0}, Intensity: 220.0, AngleDeg: 29.0, Penumbra: 0.70, CastShadow: true},
		},
		Volumetrics: VolumetricsConfig{
			HazeDensity:   0.022,
			AnisotropyG:   0.62,
			HeightFalloff: 0.14,
			NoiseAmount:   0.28,
			TemporalBlend: 0.08,
			TrussBeams: TrussBeamsConfig{
				XPositions: []float32{-7.5, -4.5, -1.5, 1.5, 4.5, 7.5},
				Y:          15.5,
				Z:          -5.5,
				ConeRadius: 3.8,
				ConeLength: 22.0,
				Intensity:  1.0,
			},
			GodRay: GodRayConfig{
				Pos:        [3]float32{0.0, 21.0, 3.0},
				ConeRadius: 5.5,
				ConeLength: 21.0,
				Intensity:  0.25,
			},
			Lasers: LasersConfig{
				Count:       9,
				Origin:      [3]float32{0.0, 9.35, -2.9},
				TargetZ:     40.0,
				SpreadX:     3.3,
				TargetYBase: 0.2,
				Intensity:   1.0,
			},
		},
		Particles: ParticlesConfig{
			Count:           131072,
			CurlStrength:    1.6,
			AttractStrength: 3.4,
			Drag:            0.94,
			PointSize:       0.028,
		},
		Lens: LensConfig{
			FocalLengthMm:    35.0,
			SensorSizeMm:     [2]float32{36.0, 24.0},
			ApertureFStop:    2.0,
			FocusDistance:    15.0,
			BokehStrength:    0.35,
			MotionBlur:       0.25,
			AnamorphicStreak: 0.42,
			Halation:         0.18,
			Exposure:         1.05,
			BloomStrength:    0.16,
		},
		Looks: map[string]LookPalette{
			"ice_white":  {Accent: [3]float32{0.72, 0.84, 1.00}, Rim: [3]float32{0.35, 0.55, 0.95}},
			"warm_amber": {Accent: [3]float32{1.00, 0.55, 0.22}, Rim: [3]float32{0.95, 0.40, 0.12}},
			"laser_red":  {Accent: [3]float32{1.00, 0.10, 0.06}, Rim: [3]float32{0.95, 0.08, 0.04}},
		},
		CameraShots: map[string]CameraShotSpec{
			"reveal":  {Pos: [3]float32{0.0, 2.2, 16.5}, LookAt: [3]float32{0.0, 4.4, 0.0}, FOVDeg: 42.0},
			"crowd":   {Pos: [3]float32{0.0, 0.95, 11.8}, LookAt: [3]float32{0.0, 5.1, 0.0}, FOVDeg: 46.0},
			"profile": {Pos: [3]float32{8.8, 3.8, 7.6}, LookAt: [3]float32{0.0, 4.3, 0.0}, FOVDeg: 38.0},
			"seam":    {Pos: [3]float32{0.45, 4.2, 3.6}, LookAt: [3]float32{0.0, 4.3, 0.0}, FOVDeg: 30.0},
			"wide":    {Pos: [3]float32{0.0, 4.0, 20.5}, LookAt: [3]float32{0.0, 4.2, 0.0}, FOVDeg: 50.0},
			"top":     {Pos: [3]float32{0.0, 14.5, 12.5}, LookAt: [3]float32{0.0, 3.5, 0.0}, FOVDeg: 48.0},
		},
	}
}

// LoadWorldConfig loads a WorldConfig from the given YAML file path, falling back to
// DefaultChromeColossusConfig() if the file does not exist yet.
func LoadWorldConfig(path string) (WorldConfig, error) {
	cfg := DefaultChromeColossusConfig()
	if path == "" {
		path = "shows/worlds/chrome_colossus.yaml"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read world config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse world config %s: %w", path, err)
	}
	return cfg, nil
}

// SaveWorldConfig serializes and writes the WorldConfig to the given YAML file path.
func SaveWorldConfig(path string, cfg WorldConfig) error {
	if path == "" {
		path = "shows/worlds/chrome_colossus.yaml"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	out, err := yaml.Marshal(&cfg)
	if err != nil {
		return fmt.Errorf("marshal world config: %w", err)
	}
	return os.WriteFile(path, out, 0644)
}
