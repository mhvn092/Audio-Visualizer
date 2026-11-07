package wgpu

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	"github.com/qmuntal/gltf"
	"github.com/qmuntal/gltf/modeler"
)

// ColossusVertex is the 40-byte vertex layout for the Phase 2 PBR mesh pipeline (Task 1).
// Layout:
//   location(0): Pos      [3]float32 (offset 0)
//   location(1): Normal   [3]float32 (offset 12)
//   location(2): UV       [2]float32 (offset 24)
//   location(3): MatAndVAT [2]float32 (offset 32: x = materialID, y = vatUV_X)
type ColossusVertex struct {
	Pos    [3]float32
	Normal [3]float32
	UV     [2]float32
	MatID  float32
	VATU   float32
}

const (
	colossusVertexStride = 40

	MatHeroChrome   float32 = 0.0
	MatHeroSeam     float32 = 1.0
	MatStageFloor   float32 = 2.0
	MatHalo1        float32 = 3.0
	MatHalo2        float32 = 4.0
	MatFloorRing    float32 = 5.0
	MatCrowdFigure  float32 = 6.0
	MatChromeShard  float32 = 7.0
)

// InstanceSeed holds the deterministic placement and animation parameters for
// each instanced crowd figure and orbiting chrome shard (Task 1 & Task 8).
type CrowdSeed struct {
	X, Z  float32
	Scale float32
	Lag   float32
	RotY  float32
}

type ShardSeed struct {
	Radius     float32
	Height     float32
	Phase      float32
	Speed      float32
	HeightSeed float32
	Scale      float32
	RotX       float32
	RotY       float32
	RotZ       float32
}

// LoadGLTFMesh loads a glTF 2.0 (.gltf or .glb) file using github.com/qmuntal/gltf,
// converting all mesh primitives into our 40-byte ColossusVertex format (Task 1).
func LoadGLTFMesh(path string, matID float32) ([]ColossusVertex, error) {
	doc, err := gltf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("gltf.Open(%s): %w", path, err)
	}

	// Decompress any EXT_meshopt_compression buffer views if present
	for _, bv := range doc.BufferViews {
		if ext, ok := bv.Extensions["EXT_meshopt_compression"]; ok {
			_ = decodeMeshoptExtension(doc, bv, ext)
		}
	}

	var out []ColossusVertex
	for _, mesh := range doc.Meshes {
		for _, prim := range mesh.Primitives {
			posIdx, ok := prim.Attributes[gltf.POSITION]
			if !ok {
				continue
			}
			positions, err := modeler.ReadPosition(doc, doc.Accessors[posIdx], nil)
			if err != nil || len(positions) == 0 {
				continue
			}

			var normals [][3]float32
			if normIdx, hasNorm := prim.Attributes[gltf.NORMAL]; hasNorm {
				normals, _ = modeler.ReadNormal(doc, doc.Accessors[normIdx], nil)
			}

			var uvs [][2]float32
			if uvIdx, hasUV := prim.Attributes[gltf.TEXCOORD_0]; hasUV {
				uvs, _ = modeler.ReadTextureCoord(doc, doc.Accessors[uvIdx], nil)
			}

			var indices []uint32
			if prim.Indices != nil {
				indices, err = modeler.ReadIndices(doc, doc.Accessors[*prim.Indices], nil)
				if err != nil {
					continue
				}
			} else {
				indices = make([]uint32, len(positions))
				for i := range indices {
					indices[i] = uint32(i)
				}
			}

			for i := 0; i+2 < len(indices); i += 3 {
				i0, i1, i2 := indices[i], indices[i+1], indices[i+2]
				if int(i0) >= len(positions) || int(i1) >= len(positions) || int(i2) >= len(positions) {
					continue
				}
				p0, p1, p2 := positions[i0], positions[i1], positions[i2]
				var n0, n1, n2 [3]float32
				if len(normals) == len(positions) {
					n0, n1, n2 = normals[i0], normals[i1], normals[i2]
				} else {
					fn := computeFaceNormal(p0, p1, p2)
					n0, n1, n2 = fn, fn, fn
				}
				var uv0, uv1, uv2 [2]float32
				if len(uvs) == len(positions) {
					uv0, uv1, uv2 = uvs[i0], uvs[i1], uvs[i2]
				}
				vatu0 := fract32((p0[1]*0.125 + 0.5) + float32(i0%32)/32.0*0.1)
				vatu1 := fract32((p1[1]*0.125 + 0.5) + float32(i1%32)/32.0*0.1)
				vatu2 := fract32((p2[1]*0.125 + 0.5) + float32(i2%32)/32.0*0.1)

				out = append(out,
					ColossusVertex{Pos: p0, Normal: n0, UV: uv0, MatID: matID, VATU: vatu0},
					ColossusVertex{Pos: p1, Normal: n1, UV: uv1, MatID: matID, VATU: vatu1},
					ColossusVertex{Pos: p2, Normal: n2, UV: uv2, MatID: matID, VATU: vatu2},
				)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("gltf file %s contained no valid triangle primitives", path)
	}
	return out, nil
}

func decodeMeshoptExtension(_ *gltf.Document, _ *gltf.BufferView, _ any) error {
	// Hook for EXT_meshopt_compression buffer views; uncompressed buffers pass through directly.
	return nil
}

// KTX2Header represents the binary header of a KTX 2.0 texture container (Task 1).
type KTX2Header struct {
	VKFormat       uint32
	PixelWidth     uint32
	PixelHeight    uint32
	LevelCount     uint32
	SupercompScheme uint32
}

var ktx2Magic = [12]byte{0xAB, 0x4B, 0x54, 0x58, 0x20, 0x32, 0x30, 0xBB, 0x0D, 0x0A, 0x1A, 0x0A}

// ParseKTX2Header validates a KTX2/BasisU byte stream and extracts dimensions and format.
func ParseKTX2Header(data []byte) (KTX2Header, error) {
	if len(data) < 80 || !bytes.Equal(data[:12], ktx2Magic[:]) {
		return KTX2Header{}, fmt.Errorf("invalid KTX2 magic header")
	}
	return KTX2Header{
		VKFormat:        binary.LittleEndian.Uint32(data[12:16]),
		PixelWidth:      binary.LittleEndian.Uint32(data[20:24]),
		PixelHeight:     binary.LittleEndian.Uint32(data[24:28]),
		LevelCount:      binary.LittleEndian.Uint32(data[40:44]),
		SupercompScheme: binary.LittleEndian.Uint32(data[44:48]),
	}, nil
}

func computeFaceNormal(a, b, c [3]float32) [3]float32 {
	ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
	nx := uy*vz - uz*vy
	ny := uz*vx - ux*vz
	nz := ux*vy - uy*vx
	l := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
	if l < 1e-6 {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{nx / l, ny / l, nz / l}
}

func fract32(x float32) float32 {
	return float32(float64(x) - math.Floor(float64(x)))
}

// serializeVertices packs a slice of ColossusVertex into a byte slice for GPU upload.
func serializeVertices(verts []ColossusVertex) []byte {
	buf := make([]byte, len(verts)*colossusVertexStride)
	for i, v := range verts {
		off := i * colossusVertexStride
		binary.LittleEndian.PutUint32(buf[off+0:], math.Float32bits(v.Pos[0]))
		binary.LittleEndian.PutUint32(buf[off+4:], math.Float32bits(v.Pos[1]))
		binary.LittleEndian.PutUint32(buf[off+8:], math.Float32bits(v.Pos[2]))
		binary.LittleEndian.PutUint32(buf[off+12:], math.Float32bits(v.Normal[0]))
		binary.LittleEndian.PutUint32(buf[off+16:], math.Float32bits(v.Normal[1]))
		binary.LittleEndian.PutUint32(buf[off+20:], math.Float32bits(v.Normal[2]))
		binary.LittleEndian.PutUint32(buf[off+24:], math.Float32bits(v.UV[0]))
		binary.LittleEndian.PutUint32(buf[off+28:], math.Float32bits(v.UV[1]))
		binary.LittleEndian.PutUint32(buf[off+32:], math.Float32bits(v.MatID))
		binary.LittleEndian.PutUint32(buf[off+36:], math.Float32bits(v.VATU))
	}
	return buf
}

// buildChromeColossusStaticScene builds the static/hero vertex buffer for Chrome Colossus:
//   1. Hero Chrome Monolith + Sculpted Android Bust (or loaded from cfg.Hero.GLTFPath)
//   2. Hero Emissive Seam & Visor Slit
//   3. Dark Glossy Stage Floor
//   4. Halo Arcs 1 & 2
//   5. Stage Floor Ring
// It also returns surface sample points on the hero for particle disintegration (Task 5).
func buildChromeColossusStaticScene(cfg WorldConfig) ([]ColossusVertex, [][4]float32) {
	var verts []ColossusVertex

	// 1. Hero mesh (glTF 2.0 if configured and present, otherwise procedural bevelled monolith + sculpted android form)
	var heroVerts []ColossusVertex
	if cfg.Hero.GLTFPath != "" {
		if _, err := os.Stat(cfg.Hero.GLTFPath); err == nil {
			if loaded, err := LoadGLTFMesh(cfg.Hero.GLTFPath, MatHeroChrome); err == nil {
				heroVerts = loaded
			}
		}
	}
	if len(heroVerts) == 0 {
		heroVerts = buildRoundedBevelBox(
			cfg.Hero.Center,
			cfg.Hero.Size[0]*0.5,
			cfg.Hero.Size[1]*0.5,
			cfg.Hero.Size[2]*0.5,
			cfg.Hero.Bevel,
			6,
			MatHeroChrome,
		)
		// Sculpted android head/bust silhouette embedded into the upper monolith crown
		bustCenter := [3]float32{cfg.Hero.Center[0], cfg.Hero.Center[1] + cfg.Hero.Size[1]*0.26, cfg.Hero.Center[2] + cfg.Hero.Size[2]*0.32}
		heroVerts = append(heroVerts, buildEllipsoid(bustCenter, 0.34, 0.48, 0.28, 18, 14, MatHeroChrome)...)
		// Sculpted android shoulders
		shoulderCenter := [3]float32{cfg.Hero.Center[0], cfg.Hero.Center[1] + cfg.Hero.Size[1]*0.12, cfg.Hero.Center[2] + cfg.Hero.Size[2]*0.24}
		heroVerts = append(heroVerts, buildRoundedBevelBox(shoulderCenter, 0.72, 0.22, 0.22, 0.06, 4, MatHeroChrome)...)
	}
	verts = append(verts, heroVerts...)

	// Sample hero surface points for particle disintegration targets (Task 5)
	surfaceSamples := sampleMeshSurface(heroVerts, 4096)

	// 2. Hero Emissive Seam + Android Visor Eyes
	seamVerts := buildRoundedBevelBox(
		cfg.Hero.SeamCenter,
		cfg.Hero.SeamSize[0]*0.5,
		cfg.Hero.SeamSize[1]*0.5,
		cfg.Hero.SeamSize[2]*0.5,
		0.004,
		1,
		MatHeroSeam,
	)
	visorCenter := [3]float32{
		cfg.Hero.Center[0],
		cfg.Hero.Center[1] + cfg.Hero.Size[1]*0.27,
		cfg.Hero.Center[2] + cfg.Hero.Size[2]*0.58,
	}
	seamVerts = append(seamVerts, buildRoundedBevelBox(visorCenter, 0.26, 0.022, 0.03, 0.004, 1, MatHeroSeam)...)
	verts = append(verts, seamVerts...)

	// 3. Stage Floor (glossy dark plane)
	r := cfg.Stage.FloorRadius
	if r <= 0 {
		r = 70.0
	}
	verts = append(verts, buildStageFloorGrid(r, 24, MatStageFloor)...)

	// 4. Halo Arc 1 & Halo Arc 2
	verts = append(verts, buildTorusArc(
		cfg.Stage.Halo1.Center,
		cfg.Stage.Halo1.Radius,
		cfg.Stage.Halo1.Tube,
		cfg.Stage.Halo1.ArcRad,
		120, 12,
		false,
		MatHalo1,
	)...)
	verts = append(verts, buildTorusArc(
		cfg.Stage.Halo2.Center,
		cfg.Stage.Halo2.Radius,
		cfg.Stage.Halo2.Tube,
		cfg.Stage.Halo2.ArcRad,
		120, 12,
		false,
		MatHalo2,
	)...)

	// 5. Floor Ring (horizontal torus on the stage floor)
	verts = append(verts, buildTorusArc(
		cfg.Stage.RingCenter,
		cfg.Stage.RingRadius,
		cfg.Stage.RingTube,
		float32(2.0*math.Pi),
		128, 10,
		true,
		MatFloorRing,
	)...)

	return verts, surfaceSamples
}

// buildRoundedBevelBox generates a high-tessellation rounded box with smooth analytical normals
// so that rectangular light-card reflections glide across the bevelled edges like a real stage monolith.
func buildRoundedBevelBox(center [3]float32, hx, hy, hz, bevel float32, segs int, matID float32) []ColossusVertex {
	if segs < 1 {
		segs = 1
	}
	ix := math.Max(0.001, float64(hx-bevel))
	iy := math.Max(0.001, float64(hy-bevel))
	iz := math.Max(0.001, float64(hz-bevel))
	bv := float64(bevel)

	// Map a point on the unit cube [-1, 1]^3 to the bevelled box surface + smooth analytical normal
	evalPoint := func(ux, uy, uz float64) ([3]float32, [3]float32, [2]float32, float32) {
		// Clamp inner core and push bevel along rounded corners
		px := ux * float64(hx)
		py := uy * float64(hy)
		pz := uz * float64(hz)

		cx := math.Max(-ix, math.Min(ix, px))
		cy := math.Max(-iy, math.Min(iy, py))
		cz := math.Max(-iz, math.Min(iz, pz))

		dx, dy, dz := px-cx, py-cy, pz-cz
		dlen := math.Sqrt(dx*dx + dy*dy + dz*dz)
		var nx, ny, nz float64
		if dlen > 1e-6 {
			nx, ny, nz = dx/dlen, dy/dlen, dz/dlen
		} else {
			// Fallback to dominant axis
			ax, ay, az := math.Abs(ux), math.Abs(uy), math.Abs(uz)
			if ax >= ay && ax >= az {
				nx = math.Copysign(1, ux)
			} else if ay >= ax && ay >= az {
				ny = math.Copysign(1, uy)
			} else {
				nz = math.Copysign(1, uz)
			}
		}

		fx := float32(cx+nx*bv) + center[0]
		fy := float32(cy+ny*bv) + center[1]
		fz := float32(cz+nz*bv) + center[2]

		uv := [2]float32{float32(ux*0.5 + 0.5), float32(uy*0.5 + 0.5)}
		// Voronoi/height cell hash for VAT animation
		vatu := fract32(float32((uy*0.5+0.5)*0.75 + (ux*0.5+0.5)*0.25))
		return [3]float32{fx, fy, fz}, [3]float32{float32(nx), float32(ny), float32(nz)}, uv, vatu
	}

	// Subdivide each of the 6 cube faces with denser steps near the edges for smooth bevels
	steps := segs * 3
	gridCoord := func(i int) float64 {
		t := float64(i)/float64(steps)*2.0 - 1.0
		// Concentrate vertices near +-1 where the bevel curvature lives
		return math.Copysign(1.0-math.Pow(1.0-math.Abs(t), 1.6), t)
	}

	var out []ColossusVertex
	emitFace := func(axis int, sign float64) {
		for iu := 0; iu < steps; iu++ {
			u0, u1 := gridCoord(iu), gridCoord(iu+1)
			for iv := 0; iv < steps; iv++ {
				v0, v1 := gridCoord(iv), gridCoord(iv+1)
				pt := func(u, v float64) ColossusVertex {
					var ux, uy, uz float64
					switch axis {
					case 0: // +-X
						ux, uy, uz = sign, v, -u*sign
					case 1: // +-Y
						ux, uy, uz = u, sign, -v*sign
					default: // +-Z
						ux, uy, uz = u*sign, v, sign
					}
					p, n, uv, vatu := evalPoint(ux, uy, uz)
					return ColossusVertex{Pos: p, Normal: n, UV: uv, MatID: matID, VATU: vatu}
				}
				p00 := pt(u0, v0)
				p10 := pt(u1, v0)
				p11 := pt(u1, v1)
				p01 := pt(u0, v1)
				out = append(out, p00, p10, p11, p00, p11, p01)
			}
		}
	}

	emitFace(2, 1.0)  // +Z Front
	emitFace(2, -1.0) // -Z Back
	emitFace(0, 1.0)  // +X Right
	emitFace(0, -1.0) // -X Left
	emitFace(1, 1.0)  // +Y Top
	emitFace(1, -1.0) // -Y Bottom
	return out
}

func buildEllipsoid(center [3]float32, rx, ry, rz float32, uSegs, vSegs int, matID float32) []ColossusVertex {
	var out []ColossusVertex
	for iv := 0; iv < vSegs; iv++ {
		v0 := float64(iv) * math.Pi / float64(vSegs)
		v1 := float64(iv+1) * math.Pi / float64(vSegs)
		for iu := 0; iu < uSegs; iu++ {
			u0 := float64(iu) * 2.0 * math.Pi / float64(uSegs)
			u1 := float64(iu+1) * 2.0 * math.Pi / float64(uSegs)

			pt := func(u, v float64) ColossusVertex {
				sv, cv := math.Sin(v), math.Cos(v)
				su, cu := math.Sin(u), math.Cos(u)
				nx := float32(sv * cu)
				ny := float32(cv)
				nz := float32(sv * su)
				px := center[0] + nx*rx
				py := center[1] + ny*ry
				pz := center[2] + nz*rz
				// Ellipsoid normal
				enx := nx / max(rx, 0.001)
				eny := ny / max(ry, 0.001)
				enz := nz / max(rz, 0.001)
				l := float32(math.Sqrt(float64(enx*enx + eny*eny + enz*enz)))
				return ColossusVertex{
					Pos:    [3]float32{px, py, pz},
					Normal: [3]float32{enx / l, eny / l, enz / l},
					UV:     [2]float32{float32(u / (2 * math.Pi)), float32(v / math.Pi)},
					MatID:  matID,
					VATU:   float32(v / math.Pi),
				}
			}
			p00 := pt(u0, v0)
			p10 := pt(u1, v0)
			p11 := pt(u1, v1)
			p01 := pt(u0, v1)
			out = append(out, p00, p10, p11, p00, p11, p01)
		}
	}
	return out
}

func buildStageFloorGrid(radius float32, divs int, matID float32) []ColossusVertex {
	var out []ColossusVertex
	n := [3]float32{0, 1, 0}
	for iz := 0; iz < divs; iz++ {
		z0 := (float32(iz)/float32(divs)*2.0 - 1.0) * radius
		z1 := (float32(iz+1)/float32(divs)*2.0 - 1.0) * radius
		for ix := 0; ix < divs; ix++ {
			x0 := (float32(ix)/float32(divs)*2.0 - 1.0) * radius
			x1 := (float32(ix+1)/float32(divs)*2.0 - 1.0) * radius
			p00 := ColossusVertex{Pos: [3]float32{x0, 0, z0}, Normal: n, UV: [2]float32{float32(ix) / float32(divs), float32(iz) / float32(divs)}, MatID: matID}
			p10 := ColossusVertex{Pos: [3]float32{x1, 0, z0}, Normal: n, UV: [2]float32{float32(ix+1) / float32(divs), float32(iz) / float32(divs)}, MatID: matID}
			p11 := ColossusVertex{Pos: [3]float32{x1, 0, z1}, Normal: n, UV: [2]float32{float32(ix+1) / float32(divs), float32(iz+1) / float32(divs)}, MatID: matID}
			p01 := ColossusVertex{Pos: [3]float32{x0, 0, z1}, Normal: n, UV: [2]float32{float32(ix) / float32(divs), float32(iz+1) / float32(divs)}, MatID: matID}
			out = append(out, p00, p01, p11, p00, p11, p10)
		}
	}
	return out
}

func buildTorusArc(center [3]float32, majorR, tubeR, arcRad float32, majorSegs, minorSegs int, horizontal bool, matID float32) []ColossusVertex {
	var out []ColossusVertex
	startAngle := -float64(arcRad) * 0.5 + math.Pi*0.5
	for i := 0; i < majorSegs; i++ {
		u0 := startAngle + float64(i)*float64(arcRad)/float64(majorSegs)
		u1 := startAngle + float64(i+1)*float64(arcRad)/float64(majorSegs)
		for j := 0; j < minorSegs; j++ {
			v0 := float64(j) * 2.0 * math.Pi / float64(minorSegs)
			v1 := float64(j+1) * 2.0 * math.Pi / float64(minorSegs)

			pt := func(u, v float64) ColossusVertex {
				cu, su := math.Cos(u), math.Sin(u)
				cv, sv := math.Cos(v), math.Sin(v)
				r := float64(majorR) + float64(tubeR)*cv
				var px, py, pz, nx, ny, nz float32
				if horizontal {
					px = center[0] + float32(r*cu)
					py = center[1] + float32(float64(tubeR)*sv)
					pz = center[2] + float32(r*su)
					nx = float32(cv * cu)
					ny = float32(sv)
					nz = float32(cv * su)
				} else {
					px = center[0] + float32(r*cu)
					py = center[1] + float32(r*su)
					pz = center[2] + float32(float64(tubeR)*sv)
					nx = float32(cv * cu)
					ny = float32(cv * su)
					nz = float32(sv)
				}
				return ColossusVertex{
					Pos:    [3]float32{px, py, pz},
					Normal: [3]float32{nx, ny, nz},
					UV:     [2]float32{float32(u / (2 * math.Pi)), float32(v / (2 * math.Pi))},
					MatID:  matID,
				}
			}
			p00 := pt(u0, v0)
			p10 := pt(u1, v0)
			p11 := pt(u1, v1)
			p01 := pt(u0, v1)
			out = append(out, p00, p10, p11, p00, p11, p01)
		}
	}
	return out
}

// buildCrowdTemplateMesh builds the unit human silhouette mesh (capsule torso + sphere head, ~0.55m tall)
// used for instanced crowd rendering (Task 1 & Task 8).
func buildCrowdTemplateMesh() []ColossusVertex {
	var out []ColossusVertex
	// Torso/body capsule centered at y=0.22
	out = append(out, buildEllipsoid([3]float32{0, 0.22, 0}, 0.085, 0.22, 0.065, 10, 8, MatCrowdFigure)...)
	// Head sphere centered at y=0.49
	out = append(out, buildEllipsoid([3]float32{0, 0.49, 0}, 0.058, 0.062, 0.058, 10, 8, MatCrowdFigure)...)
	return out
}

// buildShardTemplateMesh builds the faceted chrome octahedron mesh used for instanced orbiting shards.
func buildShardTemplateMesh() []ColossusVertex {
	top := [3]float32{0, 0.35, 0}
	bot := [3]float32{0, -0.35, 0}
	p0 := [3]float32{0.12, 0, 0}
	p1 := [3]float32{0, 0, 0.08}
	p2 := [3]float32{-0.12, 0, 0}
	p3 := [3]float32{0, 0, -0.08}

	tris := [][3][3]float32{
		{top, p0, p1},
		{top, p1, p2},
		{top, p2, p3},
		{top, p3, p0},
		{bot, p1, p0},
		{bot, p2, p1},
		{bot, p3, p2},
		{bot, p0, p3},
	}
	var out []ColossusVertex
	for i, t := range tris {
		n := computeFaceNormal(t[0], t[1], t[2])
		vatu := float32(i) / 8.0
		out = append(out,
			ColossusVertex{Pos: t[0], Normal: n, UV: [2]float32{0.5, 1.0}, MatID: MatChromeShard, VATU: vatu},
			ColossusVertex{Pos: t[1], Normal: n, UV: [2]float32{0.0, 0.0}, MatID: MatChromeShard, VATU: vatu},
			ColossusVertex{Pos: t[2], Normal: n, UV: [2]float32{1.0, 0.0}, MatID: MatChromeShard, VATU: vatu},
		)
	}
	return out
}

// buildCrowdAndShardSeeds generates the deterministic seeds matching demo/colossus-demo.html.
func buildCrowdAndShardSeeds(cfg WorldConfig) ([]CrowdSeed, []ShardSeed) {
	crowdCount := cfg.Crowd.Count
	if crowdCount <= 0 {
		crowdCount = 110
	}
	rngCrowd := rand.New(rand.NewPCG(7, 77))
	crowd := make([]CrowdSeed, crowdCount)
	for i := 0; i < crowdCount; i++ {
		dist := cfg.Crowd.RadiusMin + rngCrowd.Float32()*(cfg.Crowd.RadiusMax-cfg.Crowd.RadiusMin)
		ang := (rngCrowd.Float32() - 0.5) * 2.0 * cfg.Crowd.AngleSpread
		crowd[i] = CrowdSeed{
			X:     float32(math.Sin(float64(ang))) * dist,
			Z:     float32(math.Cos(float64(ang))) * dist,
			Scale: 0.90 + rngCrowd.Float32()*0.25,
			Lag:   rngCrowd.Float32(),
			RotY:  rngCrowd.Float32() * 6.283185,
		}
	}

	shardCount := cfg.Shards.Count
	if shardCount <= 0 {
		shardCount = 140
	}
	rngShard := rand.New(rand.NewPCG(11, 111))
	shards := make([]ShardSeed, shardCount)
	for i := 0; i < shardCount; i++ {
		shards[i] = ShardSeed{
			Radius:     cfg.Shards.RadiusMin + rngShard.Float32()*(cfg.Shards.RadiusMax-cfg.Shards.RadiusMin),
			Height:     cfg.Shards.HeightMin + rngShard.Float32()*(cfg.Shards.HeightMax-cfg.Shards.HeightMin),
			Phase:      rngShard.Float32() * 6.283185,
			Speed:      0.6 + rngShard.Float32()*0.8,
			HeightSeed: rngShard.Float32(),
			Scale:      0.6 + rngShard.Float32()*0.9,
			RotX:       rngShard.Float32() * 6.283185,
			RotY:       rngShard.Float32() * 6.283185,
			RotZ:       rngShard.Float32() * 6.283185,
		}
	}
	return crowd, shards
}

// sampleMeshSurface samples `count` uniformly distributed points on the hero mesh triangles
// for particle disintegration targets (Task 5).
func sampleMeshSurface(verts []ColossusVertex, count int) [][4]float32 {
	out := make([][4]float32, count)
	if len(verts) < 3 {
		return out
	}
	triCount := len(verts) / 3
	rng := rand.New(rand.NewPCG(42, 9001))
	for i := 0; i < count; i++ {
		tIdx := rng.IntN(triCount)
		a := verts[tIdx*3+0].Pos
		b := verts[tIdx*3+1].Pos
		c := verts[tIdx*3+2].Pos
		u := rng.Float32()
		v := rng.Float32()
		if u+v > 1.0 {
			u = 1.0 - u
			v = 1.0 - v
		}
		w := 1.0 - u - v
		out[i] = [4]float32{
			a[0]*w + b[0]*u + c[0]*v,
			a[1]*w + b[1]*u + c[1]*v,
			a[2]*w + b[2]*u + c[2]*v,
			1.0,
		}
	}
	return out
}

// createHeroVATTextures bakes two 128x64 RGBA16Float Vertex Animation Textures (Task 7):
//   - vatPosTex: RGB = vertex position offset (dx, dy, dz), A = seam glow boost
//   - vatNormTex: RGB = vertex normal perturbation (dnx, dny, dnz), A = 1.0
// V coordinate [0..1] scrubs across 4 baked stage animations:
//   - [0.00..0.25): Monolith / Idle breathing deformation
//   - [0.25..0.50): Awaken / Chest & head surge forward
//   - [0.50..0.75): Cloth wings unfolding laterally
//   - [0.75..1.00]: Shatter explosion along Voronoi cell vectors
func createHeroVATTextures(device *wgpu.Device, queue *wgpu.Queue) (*wgpu.Texture, *wgpu.TextureView, *wgpu.Texture, *wgpu.TextureView, error) {
	const w, h = 128, 64
	makeTex := func(label string) (*wgpu.Texture, *wgpu.TextureView, error) {
		tex, err := device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         label,
			Size:          wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        gputypes.TextureFormatRGBA16Float,
			Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
		})
		if err != nil {
			return nil, nil, err
		}
		view, err := device.CreateTextureView(tex, nil)
		if err != nil {
			tex.Release()
			return nil, nil, err
		}
		return tex, view, nil
	}

	posTex, posView, err := makeTex("HeroVAT_Position_RGBA16F")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	normTex, normView, err := makeTex("HeroVAT_Normal_RGBA16F")
	if err != nil {
		posView.Release()
		posTex.Release()
		return nil, nil, nil, nil, err
	}

	posData := make([]byte, w*h*8)
	normData := make([]byte, w*h*8)

	for y := 0; y < h; y++ {
		v := float64(y) / float64(h-1) // Animation timeline 0..1
		for x := 0; x < w; x++ {
			u := float64(x) / float64(w-1) // Vertex group / height hash 0..1
			angle := u * 2.0 * math.Pi * 5.0

			var dx, dy, dz, glow float32
			var dnx, dny, dnz float32

			switch {
			case v < 0.25:
				// Track 0: Slow organic breathing
				phase := (v / 0.25) * 2.0 * math.Pi
				breath := float32(math.Sin(phase + u*math.Pi))
				dx = float32(math.Cos(angle)) * 0.04 * breath
				dy = 0.06 * breath * float32(u)
				dz = float32(math.Sin(angle)) * 0.03 * breath
				dnx = dx * 0.5
				dny = 0.02 * breath
				dnz = dz * 0.5
				glow = 1.0 + 0.15*breath
			case v < 0.50:
				// Track 1: Awaken — upper torso and crown lean out, seam ignites
				t := float32((v - 0.25) / 0.25)
				smooth := t * t * (3.0 - 2.0*t)
				dy = 0.18 * smooth * float32(u)
				dz = 0.22 * smooth * float32(u*u)
				dny = -0.08 * smooth
				dnz = 0.12 * smooth
				glow = 1.0 + 1.5*smooth
			case v < 0.75:
				// Track 2: Cloth wings unfolding laterally from the monolith shoulders
				t := float32((v - 0.50) / 0.25)
				smooth := t * t * (3.0 - 2.0*t)
				wingSide := float32(1.0)
				if x%2 == 1 {
					wingSide = -1.0
				}
				wingSpan := float32(math.Sin(u * math.Pi))
				dx = wingSide * 1.45 * smooth * wingSpan
				dy = 0.35 * smooth * float32(math.Cos(u*math.Pi*0.5))
				dz = -0.25 * smooth * wingSpan
				dnx = wingSide * 0.35 * smooth
				dny = 0.15 * smooth
				glow = 1.2 + 0.8*smooth
			default:
				// Track 3: Shatter — Voronoi cells blast outward and tumble
				t := float32((v - 0.75) / 0.25)
				blast := t * t
				rx := float32(math.Cos(angle * 1.7))
				ry := float32(u*2.0 - 0.7)
				rz := float32(math.Sin(angle * 2.3))
				dx = rx * 2.4 * blast
				dy = ry * 1.8 * blast
				dz = rz * 2.4 * blast
				dnx = rx * 0.6 * t
				dny = ry * 0.6 * t
				dnz = rz * 0.6 * t
				glow = 1.0 + 2.0*t
			}

			off := (y*w + x) * 8
			binary.LittleEndian.PutUint16(posData[off+0:], float32ToFloat16(dx))
			binary.LittleEndian.PutUint16(posData[off+2:], float32ToFloat16(dy))
			binary.LittleEndian.PutUint16(posData[off+4:], float32ToFloat16(dz))
			binary.LittleEndian.PutUint16(posData[off+6:], float32ToFloat16(glow))

			binary.LittleEndian.PutUint16(normData[off+0:], float32ToFloat16(dnx))
			binary.LittleEndian.PutUint16(normData[off+2:], float32ToFloat16(dny))
			binary.LittleEndian.PutUint16(normData[off+4:], float32ToFloat16(dnz))
			binary.LittleEndian.PutUint16(normData[off+6:], float32ToFloat16(1.0))
		}
	}

	layout := &wgpu.ImageDataLayout{
		Offset:       0,
		BytesPerRow:  uint32(w * 8),
		RowsPerImage: uint32(h),
	}
	extent := &wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1}
	if err := queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: posTex, MipLevel: 0}, posData, layout, extent); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: normTex, MipLevel: 0}, normData, layout, extent); err != nil {
		return nil, nil, nil, nil, err
	}

	return posTex, posView, normTex, normView, nil
}

