package wgpu

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"sync"
)

// lookDevControl holds live override parameters for the Task 9 -lookdev harness.
type lookDevControl struct {
	mu          sync.RWMutex
	shot        string
	look        string
	pose        string
	freezeBeat  float32
	dissolve    float32
	exposureMul float32
	freeCam     bool
	camPos      [3]float32
	camLook     [3]float32
	camFOV      float32

	server   *http.Server
	listener net.Listener
	addr     string
}

func newLookDevControl() *lookDevControl {
	return &lookDevControl{
		freezeBeat:  -1,
		dissolve:    -1,
		exposureMul: 1.0,
		camPos:      [3]float32{0.0, 2.6, 17.0},
		camLook:     [3]float32{0.0, 4.3, 0.0},
		camFOV:      34.0,
	}
}

func (c *lookDevControl) snapshot() lookDevControl {
	if c == nil {
		return lookDevControl{
			freezeBeat:  -1,
			dissolve:    -1,
			exposureMul: 1.0,
		}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return lookDevControl{
		shot:        c.shot,
		look:        c.look,
		pose:        c.pose,
		freezeBeat:  c.freezeBeat,
		dissolve:    c.dissolve,
		exposureMul: c.exposureMul,
		freeCam:     c.freeCam,
		camPos:      c.camPos,
		camLook:     c.camLook,
		camFOV:      c.camFOV,
	}
}

func (c *lookDevControl) freeCamera() ([3]float32, [3]float32, float32) {
	return c.camPos, c.camLook, c.camFOV
}

// LookDevPayload represents the JSON payload exchanged by the -lookdev web harness.
type LookDevPayload struct {
	World       WorldConfig `json:"world"`
	Shot        string      `json:"shot"`
	Look        string      `json:"look"`
	Pose        string      `json:"pose"`
	FreezeBeat  float32     `json:"freeze_beat"`
	Dissolve    float32     `json:"dissolve"`
	ExposureMul float32     `json:"exposure_mul"`
	FreeCam     bool        `json:"free_cam"`
	CamPos      [3]float32  `json:"cam_pos"`
	CamLook     [3]float32  `json:"cam_look"`
	CamFOV      float32     `json:"cam_fov"`
}

// startLookDevServer starts the localhost HTTP control panel for live parameter editing and preset saving (Task 9).
func (r *WGPURenderer) startLookDevServer(addr string) error {
	if addr == "" {
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("lookdev listen %s: %w", addr, err)
	}
	r.lookDev.mu.Lock()
	r.lookDev.listener = ln
	r.lookDev.addr = ln.Addr().String()
	r.lookDev.mu.Unlock()

	mux := http.NewServeMux()
	mux.HandleFunc("/", r.handleLookDevIndex)
	mux.HandleFunc("/api/state", r.handleLookDevState)
	mux.HandleFunc("/api/save", r.handleLookDevSave)

	srv := &http.Server{Handler: mux}
	r.lookDev.mu.Lock()
	r.lookDev.server = srv
	r.lookDev.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

func (r *WGPURenderer) stopLookDevServer() {
	if r.lookDev == nil {
		return
	}
	r.lookDev.mu.Lock()
	srv := r.lookDev.server
	r.lookDev.server = nil
	r.lookDev.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// LookDevAddr returns the bound localhost address of the look-dev server (useful when port :0 is used in tests).
func (r *WGPURenderer) LookDevAddr() string {
	if r.lookDev == nil {
		return ""
	}
	r.lookDev.mu.RLock()
	defer r.lookDev.mu.RUnlock()
	return r.lookDev.addr
}

func (r *WGPURenderer) handleLookDevState(w http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodGet:
		r.worldMu.RLock()
		wcfg := r.worldCfg
		r.worldMu.RUnlock()
		snap := r.lookDev.snapshot()
		resp := LookDevPayload{
			World:       wcfg,
			Shot:        snap.shot,
			Look:        snap.look,
			Pose:        snap.pose,
			FreezeBeat:  snap.freezeBeat,
			Dissolve:    snap.dissolve,
			ExposureMul: snap.exposureMul,
			FreeCam:     snap.freeCam,
			CamPos:      snap.camPos,
			CamLook:     snap.camLook,
			CamFOV:      snap.camFOV,
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)

	case http.MethodPost:
		var payload LookDevPayload
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if payload.World.Name != "" {
			r.UpdateWorldConfig(payload.World)
		}
		r.lookDev.mu.Lock()
		r.lookDev.shot = payload.Shot
		r.lookDev.look = payload.Look
		r.lookDev.pose = payload.Pose
		r.lookDev.freezeBeat = payload.FreezeBeat
		r.lookDev.dissolve = payload.Dissolve
		if payload.ExposureMul > 0 {
			r.lookDev.exposureMul = payload.ExposureMul
		}
		r.lookDev.freeCam = payload.FreeCam
		if payload.CamFOV > 0 {
			r.lookDev.camPos = payload.CamPos
			r.lookDev.camLook = payload.CamLook
			r.lookDev.camFOV = payload.CamFOV
		}
		r.lookDev.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (r *WGPURenderer) handleLookDevSave(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := r.cfg.WorldPath
	if path == "" {
		path = filepath.Join("shows", "worlds", "chrome_colossus.yaml")
	}
	r.worldMu.RLock()
	cfg := r.worldCfg
	r.worldMu.RUnlock()
	if err := SaveWorldConfig(path, cfg); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"saved":true}`))
}

// UpdateWorldConfig updates the live WorldConfig thread-safely and recomputes GPU light cards.
func (r *WGPURenderer) UpdateWorldConfig(cfg WorldConfig) {
	r.worldMu.Lock()
	r.worldCfg = cfg
	r.gpuCards = buildGPULightCards(cfg.LightCards)
	r.worldMu.Unlock()
}

// GetWorldConfig returns a copy of the active WorldConfig.
func (r *WGPURenderer) GetWorldConfig() WorldConfig {
	r.worldMu.RLock()
	defer r.worldMu.RUnlock()
	return r.worldCfg
}

func (r *WGPURenderer) handleLookDevIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(lookDevIndexHTML))
}

const lookDevIndexHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Colossus Look-Dev Harness</title>
<style>
  body { background:#08090c; color:#e4e8f0; font-family:system-ui,sans-serif; margin:24px; max-width:920px; }
  h1 { font-size:1.3rem; letter-spacing:0.04em; text-transform:uppercase; color:#b8d4ff; }
  .grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(280px,1fr)); gap:16px; }
  .card { background:#11141c; border:1px solid #232a3a; border-radius:8px; padding:14px; }
  label { display:flex; justify-content:space-between; font-size:0.85rem; margin:8px 0 2px; color:#9aa6bc; }
  input[type=range], select { width:100%; }
  button { background:#1f6feb; color:#fff; border:none; border-radius:6px; padding:8px 16px; cursor:pointer; font-weight:600; margin-right:8px; }
  button.secondary { background:#293246; }
</style>
</head>
<body>
<h1>Chrome Colossus · Live Look-Dev Harness</h1>
<div style="margin-bottom:14px">
  <button onclick="savePreset()">Save Preset to YAML</button>
  <span id="status" style="font-size:0.85rem;color:#7ee787"></span>
</div>
<div class="grid">
  <div class="card">
    <h3>Stage &amp; Camera</h3>
    <label>Camera Shot</label>
    <select id="shot" onchange="pushState()">
      <option value="">Auto (Director)</option>
      <option value="reveal">Reveal push-in</option>
      <option value="crowd">Crowd POV</option>
      <option value="profile">Telephoto profile</option>
      <option value="seam">Seam close-up</option>
      <option value="wide">Monumental wide</option>
      <option value="top">Overhead</option>
    </select>
    <label>Look Palette</label>
    <select id="look" onchange="pushState()">
      <option value="">Auto</option>
      <option value="ice_white">Ice White</option>
      <option value="warm_amber">Warm Amber</option>
      <option value="laser_red">Laser Red</option>
    </select>
    <label>Hero Pose</label>
    <select id="pose" onchange="pushState()">
      <option value="">Auto</option>
      <option value="monolith">Monolith</option>
      <option value="kneel">Kneel</option>
      <option value="reach">Reach</option>
      <option value="hover">Hover</option>
      <option value="shatter">Shatter</option>
    </select>
    <label>Hero Dissolve <span id="v_dissolve"></span></label>
    <input type="range" id="dissolve" min="-0.05" max="1" step="0.01" value="-0.05" oninput="pushState()">
  </div>
  <div class="card">
    <h3>Hero PBR &amp; Volumetrics</h3>
    <label>Hero Roughness <span id="v_rough"></span></label>
    <input type="range" id="rough" min="0.02" max="0.6" step="0.01" value="0.07" oninput="pushState()">
    <label>Hero Clearcoat <span id="v_cc"></span></label>
    <input type="range" id="cc" min="0" max="1" step="0.02" value="0.28" oninput="pushState()">
    <label>Haze Density <span id="v_haze"></span></label>
    <input type="range" id="haze" min="0" max="0.08" step="0.002" value="0.022" oninput="pushState()">
    <label>Anisotropy G <span id="v_aniso"></span></label>
    <input type="range" id="aniso" min="0" max="0.9" step="0.02" value="0.62" oninput="pushState()">
  </div>
  <div class="card">
    <h3>Lens &amp; Grading</h3>
    <label>Exposure <span id="v_exp"></span></label>
    <input type="range" id="exp" min="0.3" max="2.2" step="0.02" value="1.05" oninput="pushState()">
    <label>Bloom Strength <span id="v_bloom"></span></label>
    <input type="range" id="bloom" min="0" max="0.4" step="0.01" value="0.16" oninput="pushState()">
    <label>Anamorphic Streak <span id="v_streak"></span></label>
    <input type="range" id="streak" min="0" max="1" step="0.02" value="0.42" oninput="pushState()">
    <label>Halation <span id="v_hal"></span></label>
    <input type="range" id="hal" min="0" max="0.6" step="0.02" value="0.18" oninput="pushState()">
  </div>
</div>
<script>
let state = null;
async function loadState() {
  const res = await fetch('/api/state');
  state = await res.json();
  document.getElementById('rough').value = state.world.hero.roughness;
  document.getElementById('cc').value = state.world.hero.clearcoat;
  document.getElementById('haze').value = state.world.volumetrics.haze_density;
  document.getElementById('aniso').value = state.world.volumetrics.anisotropy_g;
  document.getElementById('exp').value = state.world.lens.exposure;
  document.getElementById('bloom').value = state.world.lens.bloom_strength;
  document.getElementById('streak').value = state.world.lens.anamorphic_streak;
  document.getElementById('hal').value = state.world.lens.halation;
}
async function pushState() {
  if (!state) return;
  state.shot = document.getElementById('shot').value;
  state.look = document.getElementById('look').value;
  state.pose = document.getElementById('pose').value;
  state.dissolve = parseFloat(document.getElementById('dissolve').value);
  state.world.hero.roughness = parseFloat(document.getElementById('rough').value);
  state.world.hero.clearcoat = parseFloat(document.getElementById('cc').value);
  state.world.volumetrics.haze_density = parseFloat(document.getElementById('haze').value);
  state.world.volumetrics.anisotropy_g = parseFloat(document.getElementById('aniso').value);
  state.world.lens.exposure = parseFloat(document.getElementById('exp').value);
  state.world.lens.bloom_strength = parseFloat(document.getElementById('bloom').value);
  state.world.lens.anamorphic_streak = parseFloat(document.getElementById('streak').value);
  state.world.lens.halation = parseFloat(document.getElementById('hal').value);
  await fetch('/api/state', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(state)});
}
async function savePreset() {
  const res = await fetch('/api/save', {method:'POST'});
  if (res.ok) {
    document.getElementById('status').textContent = 'Saved to chrome_colossus.yaml';
    setTimeout(() => document.getElementById('status').textContent = '', 2500);
  }
}
loadState();
</script>
</body>
</html>
`

