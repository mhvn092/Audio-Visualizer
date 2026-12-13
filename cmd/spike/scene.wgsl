// Colossus Phase 1 Spike — Lit 3D Mesh + 1,000,000 Instanced/Indirect Particles
// Hot-reloadable WGSL shader module.

struct Globals {
    viewProj: mat4x4<f32>,
    camPos: vec4<f32>,
    lightDir: vec4<f32>,
    params: vec4<f32>, // x=time, y=dt, z=aspect, w=particleCount
};

struct Particle {
    pos: vec4<f32>, // xyz = position, w = phase/scale
    vel: vec4<f32>, // xyz = velocity, w = energy
};

@group(0) @binding(0) var<uniform> u: Globals;
@group(0) @binding(1) var<storage, read> renderParticles: array<Particle>;

struct MeshVertexIn {
    @location(0) pos: vec3<f32>,
    @location(1) normal: vec3<f32>,
};

struct MeshVertexOut {
    @builtin(position) clipPos: vec4<f32>,
    @location(0) worldPos: vec3<f32>,
    @location(1) worldNormal: vec3<f32>,
};

@vertex
fn vs_mesh(in: MeshVertexIn) -> MeshVertexOut {
    let t = u.params.x * 0.6;
    let c = cos(t);
    let s = sin(t);

    // Rotate mesh around Y
    let rx = vec3<f32>(in.pos.x * c - in.pos.z * s, in.pos.y, in.pos.x * s + in.pos.z * c);
    let nx = vec3<f32>(in.normal.x * c - in.normal.z * s, in.normal.y, in.normal.x * s + in.normal.z * c);

    var out: MeshVertexOut;
    out.worldPos = rx;
    out.worldNormal = normalize(nx);
    out.clipPos = u.viewProj * vec4<f32>(rx, 1.0);
    return out;
}

@fragment
fn fs_mesh(in: MeshVertexOut) -> @location(0) vec4<f32> {
    let n = normalize(in.worldNormal);
    let v = normalize(u.camPos.xyz - in.worldPos);
    let l = normalize(u.lightDir.xyz);
    let h = normalize(l + v);

    let ndotl = max(dot(n, l), 0.0);
    let ndoth = max(dot(n, h), 0.0);
    let fresnel = pow(1.0 - max(dot(n, v), 0.0), 4.0);

    let baseCol = vec3<f32>(0.10, 0.12, 0.16);
    let keyCol = vec3<f32>(2.4, 1.35, 0.55);   // Warm HDR amber key
    let rimCol = vec3<f32>(0.25, 0.75, 1.85);  // Cool cyan HDR rim
    let spec = pow(ndoth, 96.0) * 3.5;

    let col = baseCol * 0.15 + baseCol * keyCol * ndotl + keyCol * spec + rimCol * fresnel * 1.4;
    return vec4<f32>(col, 1.0);
}

struct ParticleVertexOut {
    @builtin(position) clipPos: vec4<f32>,
    @location(0) color: vec3<f32>,
    @location(1) uv: vec2<f32>,
};

@vertex
fn vs_particle(
    @builtin(vertex_index) vid: u32,
    @builtin(instance_index) iid: u32
) -> ParticleVertexOut {
    let p = renderParticles[iid];

    // Quad corners for 2 triangles (6 vertices)
    var corner = vec2<f32>(0.0, 0.0);
    if (vid == 0u) { corner = vec2<f32>(-1.0, -1.0); }
    else if (vid == 1u) { corner = vec2<f32>( 1.0, -1.0); }
    else if (vid == 2u) { corner = vec2<f32>(-1.0,  1.0); }
    else if (vid == 3u) { corner = vec2<f32>(-1.0,  1.0); }
    else if (vid == 4u) { corner = vec2<f32>( 1.0, -1.0); }
    else { corner = vec2<f32>( 1.0,  1.0); }

    let centerClip = u.viewProj * vec4<f32>(p.pos.xyz, 1.0);
    let size = 0.0022 * centerClip.w;
    let offset = vec2<f32>(corner.x / max(u.params.z, 0.1), corner.y) * size;

    let speed = clamp(p.vel.w * 0.8, 0.0, 1.0);
    let warm = vec3<f32>(1.8, 0.85, 0.35);
    let cool = vec3<f32>(0.25, 0.65, 1.6);

    var out: ParticleVertexOut;
    out.clipPos = vec4<f32>(centerClip.xy + offset, centerClip.z, centerClip.w);
    out.color = mix(cool, warm, speed) * (0.14 + 0.22 * speed);
    out.uv = corner;
    return out;
}

@fragment
fn fs_particle(in: ParticleVertexOut) -> @location(0) vec4<f32> {
    let r2 = dot(in.uv, in.uv);
    let falloff = max(1.0 - r2, 0.0);
    let w = falloff * falloff;
    return vec4<f32>(in.color * w, w);
}
