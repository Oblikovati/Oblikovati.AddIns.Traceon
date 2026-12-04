// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"math"
	"testing"

	"oblikovati.org/api/wire"
	"oblikovati.org/traceon/core/field"
	"oblikovati.org/traceon/core/geom2d"
	"oblikovati.org/traceon/core/geom3d"
	"oblikovati.org/traceon/core/radial"
	"oblikovati.org/traceon/core/solver"
	"oblikovati.org/traceon/core/tracing"
)

func TestEnsureOutwardLoopMagnetPolarity(t *testing.T) {
	// Clockwise vs counter-clockwise ring cross-section must produce identical magnetostatic
	// field polarity (outward normals on both).
	cw := []geom2d.Point2{{1, 0}, {1, 2}, {2, 2}, {2, 0}, {1, 0}}
	ccw := []geom2d.Point2{{1, 0}, {2, 0}, {2, 2}, {1, 2}, {1, 0}}

	mCW := buildMagnetCharges([]magnet{{prof: &profile{loops: [][]geom2d.Point2{cw}}, magnetisation: 1e6}})
	mCCW := buildMagnetCharges([]magnet{{prof: &profile{loops: [][]geom2d.Point2{ccw}}, magnetisation: 1e6}})

	fCW := field.NewFieldRadialBEMFull(solver.EffectivePointCharges{}, mCW, solver.CurrentCharges{})
	fCCW := field.NewFieldRadialBEMFull(solver.EffectivePointCharges{}, mCCW, solver.CurrentCharges{})

	probe := geom2d.Vertex{0, 0, 0.01} // on axis at z = 1 cm
	hCW := fCW.MagnetostaticFieldAtPoint(probe)
	hCCW := fCCW.MagnetostaticFieldAtPoint(probe)

	if math.Abs(hCW[2]-hCCW[2]) > 1e-3*math.Abs(hCW[2]) {
		t.Fatalf("reversed winding flipped/changed magnet field: CW=%v CCW=%v", hCW, hCCW)
	}
	if hCW[2] == 0 {
		t.Fatal("expected non-zero axial magnetic field from ring magnet")
	}
}

func TestTriangulateCrossSectionNonRectangularCoil(t *testing.T) {
	// Right triangle filling half of [1, 3] x [0, 2] (true area = 2 cm^2, AABB = 4 cm^2).
	triLoop := []geom2d.Point2{{1, 0}, {3, 0}, {1, 2}, {1, 0}}
	tris := triangulateCrossSection(&profile{loops: [][]geom2d.Point2{triLoop}}, 1.0)
	if len(tris) == 0 {
		t.Fatal("expected triangles for triangular coil cross-section")
	}
	area := 0.0
	for _, tr := range tris {
		area += geom3d.TriangleArea(tr[0], tr[1], tr[2])
	}
	// True area is 2.0; AABB would give 4.0.
	if math.Abs(area-2.0) > 0.25 {
		t.Fatalf("triangular coil area = %.3f, want ~2.0 (AABB would be 4.0)", area)
	}
}

func TestRadialFocusZHelicalRay(t *testing.T) {
	// Synthesize a 3D helical converging ray: r(z) = |1 - z/10|, rotating in phi = pi*z/4.
	// At z = 2, phi = pi/2 so x = 0 while y = 0.8 (NOT a focus!).
	// The true radial focus is at z = 10 where r reaches 0.
	var ray []tracing.State
	vz := 1.0
	for i := 0; i <= 200; i++ {
		z := float64(i) * 0.1 // 0 .. 20
		r := math.Abs(1.0 - z/10.0)
		drdz := -0.1
		if z > 10.0 {
			drdz = 0.1
		}
		phi := math.Pi * z / 4.0
		dphidz := math.Pi / 4.0
		x := r * math.Cos(phi)
		y := r * math.Sin(phi)
		vx := (drdz*math.Cos(phi) - r*dphidz*math.Sin(phi)) * vz
		vy := (drdz*math.Sin(phi) + r*dphidz*math.Cos(phi)) * vz
		ray = append(ray, tracing.State{x, y, z, vx, vy, vz})
	}
	zFocus, ok := radialFocusZ(ray)
	if !ok {
		t.Fatal("expected radial focus for converging helical ray")
	}
	if math.Abs(zFocus-10.0) > 0.15 {
		t.Fatalf("radialFocusZ = %.3f, want ~10.0 (x=0 Larmor crossing is at z=2)", zFocus)
	}
}

func TestWorldFromEngineRightHanded(t *testing.T) {
	// Determinant of linear map worldFromEngine on basis vectors must be +1 (proper rotation).
	ex1, ey1, ez1 := worldFromEngine(1, 0, 0)
	ex2, ey2, ez2 := worldFromEngine(0, 1, 0)
	ex3, ey3, ez3 := worldFromEngine(0, 0, 1)
	det := ex1*(ey2*ez3-ez2*ey3) - ey1*(ex2*ez3-ez2*ex3) + ez1*(ex2*ey3-ey2*ex3)
	if math.Abs(det-1.0) > 1e-12 {
		t.Fatalf("worldFromEngine determinant = %g, want +1 (right-handed)", det)
	}
}

func TestAxisCrossingNoBackwardExtrapolation(t *testing.T) {
	// a is within -axisFoldEps of 0 (still negative) and b is further negative.
	a := geom2d.Point2{-0.5 * axisFoldEps, 1.0}
	b := geom2d.Point2{-2.0 * axisFoldEps, 2.0}
	c := axisCrossing(a, b)
	if c[0] != 0 || c[1] < 1.0 || c[1] > 2.0 {
		t.Fatalf("axisCrossing extrapolated outside segment: got %v, want z in [1, 2]", c)
	}
}

func TestFullMeridianClosedLoop(t *testing.T) {
	// Tube vertices: r = 1 and r = 2 at y = 0 and y = 2.
	xyz := []float64{
		1, 0, 0, 2, 0, 0,
		1, 2, 0, 2, 2, 0,
	}
	loop := fullMeridian(xyz)
	if len(loop) < 4 {
		t.Fatalf("expected >=4 vertices, got %d", len(loop))
	}
	if !samePoint(loop[0], loop[len(loop)-1]) {
		t.Fatalf("fullMeridian loop is not closed: first=%v last=%v", loop[0], loop[len(loop)-1])
	}
}

func TestPanelValidationRejectsInvalidPhysicsParams(t *testing.T) {
	e := NewEngine(nil)
	origEnergy := e.params.energyEV
	origMu := e.params.permeability

	e.applyPanelEdit("energy", "0")
	e.applyPanelEdit("energy", "-500")
	if e.params.energyEV != origEnergy {
		t.Fatalf("energy accepted non-positive value: got %g, want %g", e.params.energyEV, origEnergy)
	}

	e.applyPanelEdit("permeability", "-1")
	e.applyPanelEdit("permeability", "0.5")
	if e.params.permeability != origMu {
		t.Fatalf("permeability accepted <=1 value: got %g, want %g", e.params.permeability, origMu)
	}

	e.applyPanelEdit("sweep_steps", "999")
	if e.params.sweepSteps != maxSweepSteps {
		t.Fatalf("sweep_steps not capped at maxSweepSteps: got %d, want %d", e.params.sweepSteps, maxSweepSteps)
	}
}

func TestBuildIronChargesRejectsInvalidPermeability(t *testing.T) {
	p := &profile{loops: [][]geom2d.Point2{{{1, 0}, {2, 0}, {2, 2}, {1, 2}, {1, 0}}}}
	_, err := buildIronCharges([]iron{{prof: p, permeability: -1}}, func(geom3d.Vec3) geom3d.Vec3 { return geom3d.Vec3{} })
	if err == nil {
		t.Fatal("expected error for permeability == -1")
	}
}

func TestHybridFieldMagnetostaticFastTrace(t *testing.T) {
	coilProf := &profile{loops: [][]geom2d.Point2{{{2, 0}, {3, 0}, {3, 2}, {2, 2}, {2, 0}}}}
	coils := []coil{{prof: coilProf, current: 1000}}
	cur := buildCoilCharges(coils)
	bem := field.NewFieldRadialBEMFull(solver.EffectivePointCharges{}, solver.EffectivePointCharges{}, cur)

	e := NewEngine(nil)
	ha, err := e.hybridAxialField(solver.EffectivePointCharges{}, solver.EffectivePointCharges{}, cur, bem, nil, nil, coils, nil, nil)
	if err != nil {
		t.Fatalf("hybridAxialField: %v", err)
	}
	// On-axis point inside safe radius should match direct BEM closely via axial series.
	nearAxis := geom2d.Vertex{0.002, 0, 0.01}
	if !ha.inSafeRadius(nearAxis) {
		t.Fatal("expected near-axis point to be inside safe axial radius")
	}
	hAxial := ha.magneticField(nearAxis)
	hDirect := bem.MagnetostaticFieldAtPoint(nearAxis)
	if math.Abs(hAxial[2]-hDirect[2]) > 1e-2*math.Abs(hDirect[2]) {
		t.Fatalf("hybrid axial Hz=%g disagrees with direct BEM Hz=%g", hAxial[2], hDirect[2])
	}
	// Off-axis point near coil must fall back to direct BEM (exact match).
	offAxis := geom2d.Vertex{0.019, 0, 0.01}
	if ha.inSafeRadius(offAxis) {
		t.Fatal("expected off-axis point near coil to fall outside safe axial radius")
	}
	hFallback := ha.magneticField(offAxis)
	hDirectOff := bem.MagnetostaticFieldAtPoint(offAxis)
	if hFallback != hDirectOff {
		t.Fatalf("off-axis fallback %v != direct BEM %v", hFallback, hDirectOff)
	}
	_ = radial.VoltageFixed
}

func TestClipRayAtBodiesStopsAtWall(t *testing.T) {
	// Tube wall occupying r in [1, 2] cm, z in [0, 4] cm (bore is r < 1 cm).
	wall := &profile{loops: [][]geom2d.Point2{{{1, 0}, {2, 0}, {2, 4}, {1, 4}, {1, 0}}}}

	// Ray inside bore (r = 0.5 cm) passes through untouched.
	boreRay := []tracing.State{
		{0.005, 0, -0.01, 0, 0, 1},
		{0.005, 0, 0.02, 0, 0, 1},
		{0.005, 0, 0.05, 0, 0, 1},
	}
	if got := clipRayAtBodies(boreRay, []*profile{wall}); len(got) != len(boreRay) {
		t.Fatalf("bore ray clipped unexpectedly: got %d states, want %d", len(got), len(boreRay))
	}

	// Ray hitting wall at index 2 (r = 1.5 cm, z = 2 cm) is truncated to [:2].
	wallRay := []tracing.State{
		{0.005, 0, -0.01, 0, 0, 1},
		{0.008, 0, 0.01, 0, 0, 1},
		{0.015, 0, 0.02, 0, 0, 1}, // inside wall
		{0.025, 0, 0.05, 0, 0, 1},
	}
	if got := clipRayAtBodies(wallRay, []*profile{wall}); len(got) != 2 {
		t.Fatalf("wall ray not clipped at collision: got %d states, want 2", len(got))
	}
}

func TestStudyWarningsRelativistic(t *testing.T) {
	p := defaultParams()
	p.energyEV = 10000
	if w := studyWarnings(p, nil, field.FieldRadialBEM{}); len(w) != 0 {
		t.Fatalf("unexpected warnings at 10 keV: %v", w)
	}
	p.energyEV = 50000
	if w := studyWarnings(p, nil, field.FieldRadialBEM{}); len(w) == 0 {
		t.Fatal("expected relativistic warning at 50 keV")
	}
}

func TestAssembleElementsDielectric(t *testing.T) {
	elecProf := &profile{loops: [][]geom2d.Point2{{{2, 0}, {3, 0}, {3, 1}, {2, 1}, {2, 0}}}}
	dielProf := &profile{loops: [][]geom2d.Point2{{{2, 2}, {3, 2}, {3, 3}, {2, 3}, {2, 2}}}}

	lines, types, values, err := assembleElements(
		[]electrode{{prof: elecProf, voltage: 1000}},
		[]dielectric{{prof: dielProf, permittivity: 4.5}},
	)
	if err != nil {
		t.Fatalf("assembleElements with dielectric failed: %v", err)
	}
	hasDiel := false
	for i := range lines {
		if types[i] == radial.Dielectric && values[i] == 4.5 {
			hasDiel = true
			break
		}
	}
	if !hasDiel {
		t.Fatal("expected radial.Dielectric elements with permittivity 4.5")
	}

	if _, _, _, err := assembleElements(nil, []dielectric{{prof: dielProf, permittivity: -1}}); err == nil {
		t.Fatal("expected error for dielectric permittivity <= 1")
	}
}

func TestRenderNodesMagneticOnlyHeatmap(t *testing.T) {
	coilProf := &profile{loops: [][]geom2d.Point2{{{2, 0}, {3, 0}, {3, 2}, {2, 2}, {2, 0}}}}
	coils := []coil{{prof: coilProf, current: 1000}}
	bem := field.NewFieldRadialBEMFull(solver.EffectivePointCharges{}, solver.EffectivePointCharges{}, buildCoilCharges(coils))

	nodes := renderNodes(nil, nil, coils, nil, nil, bem, nil)
	found := false
	for _, n := range nodes {
		if n.Id == "traceon.magnetic_field" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected traceon.magnetic_field heatmap node for magnetic-only study")
	}
}

func TestBEMCacheHitAndInvalidation(t *testing.T) {
	e := NewEngine(nil)
	p := defaultParams()
	p.lens = lensEinzel
	p.numRays = 3

	if _, _, err := e.computeStudy(p); err != nil {
		t.Fatalf("first computeStudy: %v", err)
	}
	firstCache := e.cache
	if firstCache == nil {
		t.Fatal("expected BEM cache to be populated")
	}

	// Changing only beam parameters (energyEV, numRays, fastTrace) must reuse the cached BEM solve.
	p.energyEV = 2000
	p.numRays = 5
	p.fastTrace = true
	if _, _, err := e.computeStudy(p); err != nil {
		t.Fatalf("second computeStudy: %v", err)
	}
	if e.cache != firstCache {
		t.Fatal("expected BEM cache hit when only beam parameters changed")
	}

	// Changing electrode voltage must invalidate the cache and re-solve.
	p.voltage = 2500
	if _, _, err := e.computeStudy(p); err != nil {
		t.Fatalf("third computeStudy: %v", err)
	}
	if e.cache == firstCache {
		t.Fatal("expected BEM cache miss when electrode voltage changed")
	}
}

func TestSweepBoxForExtentScalesWithModel(t *testing.T) {
	// Large 20 cm model sitting at z in [10, 30] cm.
	box := sweepBoxForExtent(5, 10, 30)
	if box.x1 >= 0 || box.x0 >= box.x1 {
		t.Fatalf("expected plot box in x < 0, got [%g, %g]", box.x0, box.x1)
	}
	if math.Abs((box.z1-box.z0)-20) > 1e-9 || box.z0 != 10 {
		t.Fatalf("expected plot box z in [10, 30], got [%g, %g]", box.z0, box.z1)
	}
	// Invalid extent falls back to default sweepBox().
	if fb := sweepBoxForExtent(0, math.Inf(1), math.Inf(-1)); fb != sweepBox() {
		t.Fatalf("invalid extent fallback = %+v, want %+v", fb, sweepBox())
	}
}

func TestSweepRangeNegativeDefaultAscending(t *testing.T) {
	p := defaultParams()
	lo, hi, err := sweepRange(p, wire.ParameterDetail{Name: "offset", Value: "-10 mm"})
	if err != nil {
		t.Fatalf("sweepRange: %v", err)
	}
	if !(lo < hi) {
		t.Fatalf("expected ascending range for negative default, got [%g, %g]", lo, hi)
	}
}
