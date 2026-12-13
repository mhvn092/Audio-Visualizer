// Colossus Phase 2, Task 5: GPU particle update (curl noise, hero-surface attraction, beat impulses,
// disintegration / re-form). Prepended with colossus_common.wgsl at pipeline build time.

@group(0) @binding(0) var<uniform> u: ColossusUniforms;
@group(0) @binding(1) var<storage, read_write> particles: array<ColossusParticle>;
@group(0) @binding(2) var<storage, read> surfaceTargets: array<vec4<f32>>;

const STAGE_MIN: vec3<f32> = vec3<f32>(-24.0, 0.2, -16.0);
const STAGE_MAX: vec3<f32> = vec3<f32>(24.0, 17.0, 24.0);

@compute @workgroup_size(128)
fn cs_particles(@builtin(global_invocation_id) gid: vec3<u32>) {
    let i = gid.x;
    let count = u32(u.particleParams.x);
    if (i >= count) {
        return;
    }
    var p = particles[i];
    let dt = clamp(u.timeParams.y, 0.0005, 0.05);
    let t = u.timeParams.x;
    let seed = p.pos.w;
    var pos = p.pos.xyz;
    var vel = p.vel.xyz;

    let curlStrength = u.particleParams.y;
    let attractStrength = u.particleParams.z;
    let dissolve = clamp(u.heroParams.w, 0.0, 1.0);
    let kick = u.audioParams.x;
    let heroCenter = vec3<f32>(0.0, 4.0, 0.0);

    let curl = curlNoise(pos * 0.32 + vec3<f32>(0.0, t * 0.11, t * 0.05));
    var force = vec3<f32>(0.0);

    // ~38% of particles are bound to the hero surface; the rest are ambient dust drifting in the haze.
    let isSurface = fract(seed * 7.31) < 0.38;
    if (isSurface) {
        let tgtIdx = min(u32(fract(seed * 91.7) * 4096.0), 4095u);
        let tgt = surfaceTargets[tgtIdx].xyz;
        let jitter = (hash33(vec3<f32>(seed * 13.0, seed * 7.0, f32(tgtIdx) * 0.01)) - vec3<f32>(0.5)) * 0.10;
        let toTgt = (tgt + jitter) - pos;
        // Spring back (re-form) when dissolve falls; weak when dissolved
        force += toTgt * attractStrength * (1.0 - dissolve) * (1.0 - dissolve);
        force += curl * curlStrength * (0.18 + 5.0 * dissolve);
        let outward = normalize(pos - heroCenter + vec3<f32>(0.0001));
        force += outward * dissolve * 2.4;
        force += outward * kick * 7.5 * (0.4 + 0.6 * fract(seed * 3.7));
    } else {
        force += curl * curlStrength * 0.65;
        force += vec3<f32>(0.0, 0.06 + 0.12 * fract(seed * 5.3), 0.0);
        // Dust brightens/jostles slightly on kicks
        let outward = normalize(pos - heroCenter + vec3<f32>(0.0001));
        force += outward * kick * 1.1;
    }

    // Per-frame velocity retention 0.94 at 60 Hz (critically damped with attractStrength ~3.4)
    let drag = pow(0.94, dt * 60.0);
    vel = (vel + force * dt) * drag;
    pos = pos + vel * dt;

    // Respawn ambient dust that leaves the stage volume
    if (!isSurface) {
        if (pos.x < STAGE_MIN.x || pos.y < STAGE_MIN.y || pos.z < STAGE_MIN.z || pos.x > STAGE_MAX.x || pos.y > STAGE_MAX.y || pos.z > STAGE_MAX.z) {
            let r = hash33(vec3<f32>(seed * 31.0 + t * 0.37, seed * 17.0, f32(i) * 0.013));
            pos = mix(STAGE_MIN, STAGE_MAX, r);
            vel = vec3<f32>(0.0);
        }
    }

    let speed = length(vel);
    p.pos = vec4<f32>(pos, seed);
    p.vel = vec4<f32>(vel, clamp(speed * 0.33 + kick * 0.5 + select(0.0, 0.25, isSurface), 0.05, 2.5));
    particles[i] = p;
}
