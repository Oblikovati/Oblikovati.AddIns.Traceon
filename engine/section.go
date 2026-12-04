// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"fmt"
	"math"

	"oblikovati.org/api/wire"
	"oblikovati.org/traceon/core/geom2d"
	"oblikovati.org/traceon/core/radial"
)

// sectionTolerance is the chord tolerance (cm, the host DB unit) for the surface
// tessellation the meridian is extracted from.
const sectionTolerance = 0.1

// meridianBins is the number of axial bands used to extract the outer (r, z) profile.
const meridianBins = 60

// profile is the axisymmetric electrode meridian extracted from a host body: the outer
// (r, z) boundary of its revolved surface. A single body becomes one charged BEM electrode.
type profile struct {
	loops [][]geom2d.Point2 // the meridian as one ordered (r, z) polyline (in loops[0])
}

// extractProfile derives the axisymmetric (r, z) meridian of a host body. It first tries an EXACT
// section — intersecting the body with the world XY plane (which contains the optical Y axis) and
// folding the section wires onto the r ≥ 0 half-plane (see sectionMeridian) — and falls back to the
// faceted axial-band envelope only when the section yields nothing usable. The surface facets are
// computed regardless because they drive the axisymmetry guard (a box or bracket has no meaningful
// meridian, so the study skips it rather than solving garbage).
func (e *Engine) extractProfile(bodyIndex int) (*profile, error) {
	facets, err := e.api.Body().CalculateFacets(wire.CalculateFacetsArgs{BodyIndex: bodyIndex, Tolerance: sectionTolerance})
	if err != nil {
		return nil, fmt.Errorf("calculate facets: %w", err)
	}
	if facets.VertexCount == 0 {
		return nil, fmt.Errorf("body %d has no surface facets to section", bodyIndex)
	}
	if nonAxisymmetric(facets) {
		return nil, fmt.Errorf("body %d is not axisymmetric about the Y axis (its cross-section radius varies with angle); Traceon simulates surfaces of revolution", bodyIndex)
	}
	if loops := e.exactMeridian(bodyIndex); len(loops) > 0 {
		return &profile{loops: loops}, nil
	}
	loop := fullMeridian(facets.VertexCoordinates)
	if len(loop) < 2 {
		return nil, fmt.Errorf("body %d produced a degenerate (r,z) profile", bodyIndex)
	}
	return &profile{loops: [][]geom2d.Point2{loop}}, nil
}

// exactMeridian returns the brep-sectioned (r, z) meridian loops, or nil when the section is
// unavailable or yields fewer than two points total (then extractProfile uses the facet envelope).
// A section error is swallowed deliberately: an exact meridian is an accuracy upgrade, never a
// requirement, so a body the kernel cannot section still solves via its facets.
func (e *Engine) exactMeridian(bodyIndex int) [][]geom2d.Point2 {
	loops, err := e.sectionMeridian(bodyIndex)
	if err != nil {
		return nil
	}
	points := 0
	for _, l := range loops {
		points += len(l)
	}
	if points < 2 {
		return nil
	}
	return loops
}

// azimuthSectors divides the revolution into this many angular bins for the axisymmetry test.
const azimuthSectors = 12

// axisymRadiusTol is the largest fractional spread of the boundary radius across azimuth (per
// axial band) a surface of revolution may show: generous enough that a coarsely faceted round
// body passes, tight enough that a box (corner ≈ √2 × edge ≈ 41 %) or bracket is rejected.
const axisymRadiusTol = 0.2

// nonAxisymmetric reports whether the facets describe a body that is NOT a surface of revolution
// about the optical (Y) axis: at some axial level the boundary radius varies with azimuth beyond
// axisymRadiusTol. Sectioning such a body (a box, a deflector, a bracket) to an (r, z) meridian
// would be meaningless, so the study skips it rather than solving garbage. It samples both the
// facet vertices AND each face's edge midpoints — a flat side of a box keeps its corner vertices
// equidistant from the axis, so the dip to the inscribed radius at the edge midpoints is what
// exposes the asymmetry.
func nonAxisymmetric(f wire.FacetSetResult) bool {
	xyz := f.VertexCoordinates
	if len(xyz) < 9 {
		return false
	}
	zMin, zMax := math.Inf(1), math.Inf(-1)
	for i := 0; i < len(xyz)/3; i++ {
		y := xyz[i*3+1]
		zMin, zMax = math.Min(zMin, y), math.Max(zMax, y)
	}
	if zMax <= zMin {
		return false
	}

	// maxR per (axial band, azimuth sector): the boundary radius sampled around the revolution.
	maxR := make([][]float64, meridianBins)
	for b := range maxR {
		maxR[b] = make([]float64, azimuthSectors)
	}
	sample := func(x, y, z float64) {
		r := math.Hypot(x, z)
		b := clampi(int((y-zMin)/(zMax-zMin)*float64(meridianBins-1)), meridianBins)
		s := clampi(int((math.Atan2(z, x)+math.Pi)/(2*math.Pi)*azimuthSectors), azimuthSectors)
		maxR[b][s] = math.Max(maxR[b][s], r)
	}
	for i := 0; i < len(xyz)/3; i++ {
		sample(xyz[i*3], xyz[i*3+1], xyz[i*3+2])
	}
	forEachFaceEdgeMidpoint(f, sample)

	// A band whose radius is consistent across (most) sectors is rotationally symmetric; a band
	// whose radius spreads beyond the tolerance is not — and one such band condemns the body.
	for b := 0; b < meridianBins; b++ {
		lo, hi, populated := math.Inf(1), 0.0, 0
		for _, r := range maxR[b] {
			if r > 0 {
				lo, hi, populated = math.Min(lo, r), math.Max(hi, r), populated+1
			}
		}
		if populated >= azimuthSectors/2 && hi > 0 && (hi-lo)/hi > axisymRadiusTol {
			return true
		}
	}
	return false
}

// forEachFaceEdgeMidpoint calls sample at the midpoint of every edge of every face polygon, using
// the per-face vertex index runs. A no-op when the facet set carries no connectivity.
func forEachFaceEdgeMidpoint(f wire.FacetSetResult, sample func(x, y, z float64)) {
	xyz, idx := f.VertexCoordinates, f.VertexIndices
	nVerts := len(xyz) / 3
	at := func(v int) (float64, float64, float64) { return xyz[v*3], xyz[v*3+1], xyz[v*3+2] }
	pos := 0
	for _, count := range f.IndexCountPerFace {
		for k := 0; k < count && pos+count <= len(idx); k++ {
			a, b := idx[pos+k], idx[pos+(k+1)%count]
			if a < 0 || a >= nVerts || b < 0 || b >= nVerts {
				continue
			}
			ax, ay, az := at(a)
			bx, by, bz := at(b)
			sample((ax+bx)/2, (ay+by)/2, (az+bz)/2)
		}
		pos += count
	}
}

// clampi clamps an index into [0, n).
func clampi(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

// fullMeridian maps flat xyz vertices to (r = √(x²+z²), z = y) and returns the closed
// cross-section boundary as an ordered (r, z) loop: the outer wall (max radius per axial
// band, z increasing) followed by the inner wall / bore (min radius per band, z decreasing).
// For a solid electrode the inner wall hugs the axis; for a tube it traces the bore — so the
// aperture that focuses the beam is captured, not only the outer silhouette.
func fullMeridian(xyz []float64) []geom2d.Point2 {
	n := len(xyz) / 3
	if n == 0 {
		return nil
	}
	zMin, zMax := math.Inf(1), math.Inf(-1)
	for i := 0; i < n; i++ {
		y := xyz[i*3+1]
		zMin, zMax = math.Min(zMin, y), math.Max(zMax, y)
	}
	if zMax <= zMin {
		return nil
	}
	minR := make([]float64, meridianBins)
	maxR := make([]float64, meridianBins)
	seen := make([]bool, meridianBins)
	for i := 0; i < n; i++ {
		x, y, z := xyz[i*3], xyz[i*3+1], xyz[i*3+2]
		r := math.Hypot(x, z)
		b := int((y - zMin) / (zMax - zMin) * float64(meridianBins-1))
		if b < 0 {
			b = 0
		}
		if b >= meridianBins {
			b = meridianBins - 1
		}
		if !seen[b] {
			minR[b], maxR[b], seen[b] = r, r, true
			continue
		}
		minR[b] = math.Min(minR[b], r)
		maxR[b] = math.Max(maxR[b], r)
	}
	zOf := func(b int) float64 { return zMin + (zMax-zMin)*float64(b)/float64(meridianBins-1) }

	// Outer wall up, then inner wall back down — a closed boundary loop.
	var loop []geom2d.Point2
	for b := 0; b < meridianBins; b++ {
		if seen[b] {
			loop = append(loop, geom2d.Point2{maxR[b], zOf(b)})
		}
	}
	for b := meridianBins - 1; b >= 0; b-- {
		if seen[b] {
			loop = append(loop, geom2d.Point2{minR[b], zOf(b)})
		}
	}
	pts := dedupeLoop(loop)
	if len(pts) >= 3 && !samePoint(pts[0], pts[len(pts)-1]) {
		pts = append(pts, pts[0])
	}
	return pts
}

// coincidentTol is the (r, z) distance (cm) below which two profile points are treated as
// the same — used to collapse the inner wall onto the outer where a body has no bore (a
// solid mid-band or a zero-thickness shell), which would otherwise duplicate BEM elements
// and make the influence matrix singular.
const coincidentTol = 1e-4

// dedupeLoop drops any point that lies within coincidentTol of a point already kept, so
// coincident outer/inner walls collapse to a single wall while a genuine bore (distinct
// inner radius) is preserved.
func dedupeLoop(loop []geom2d.Point2) []geom2d.Point2 {
	out := make([]geom2d.Point2, 0, len(loop))
	for _, p := range loop {
		dup := false
		for _, q := range out {
			if math.Hypot(p[0]-q[0], p[1]-q[1]) < coincidentTol {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, p)
		}
	}
	return out
}

// segmentDivisions subdivides each meridian segment into this many BEM elements, so a flat
// electrode wall (which tessellates to only its two rims) is still discretized finely enough
// for an accurate boundary-element solve. maxElementsPerProfile caps total elements per body
// so finely tessellated/filleted B-Rep wires don't blow up the dense O(N³) BEM solve.
const (
	segmentDivisions      = 12
	maxElementsPerProfile = 240
)

// ensureOutwardLoop orients a closed meridian loop (or an open arc whose endpoints sit on
// r = 0) so that radial.ElementNormal points outward from the enclosed body, using the
// divergence-theorem flux ∮ r·n_r dl > 0 (mirroring core/mesh/orientation.go).
func ensureOutwardLoop(loop []geom2d.Point2) []geom2d.Point2 {
	if len(loop) < 3 {
		return loop
	}
	closed := samePoint(loop[0], loop[len(loop)-1])
	axisArc := loop[0][0] <= axisFoldEps && loop[len(loop)-1][0] <= axisFoldEps
	if !closed && !axisArc {
		return loop
	}
	flux := 0.0
	for i := 0; i+1 < len(loop); i++ {
		a, b := loop[i], loop[i+1]
		length := geom2d.Length2D(a, b)
		if length == 0 {
			continue
		}
		n := geom2d.Normal2D(a, b)
		flux += 0.5 * (a[0] + b[0]) * n[0] * length
	}
	if flux >= 0 {
		return loop
	}
	rev := make([]geom2d.Point2, len(loop))
	for i := range loop {
		rev[i] = loop[len(loop)-1-i]
	}
	return rev
}

// lineElements builds the radial BEM line elements (GMSH line4 cubics) from the profile,
// scaling the (r, z) points by `scale` (e.g. cm→metres) so the solve runs in SI units.
// Closed loops and axis-anchored arcs are oriented with outward normals, degenerate zero-length
// and on-axis (r = 0) segments are skipped, and subdivision is capped for dense B-Rep wires.
func (p *profile) lineElements(voltage, scale float64) ([]radial.Line, []radial.ExcitationType, []float64) {
	totalSegs := 0
	for _, loop := range p.loops {
		if len(loop) >= 2 {
			totalSegs += len(loop) - 1
		}
	}
	divs := segmentDivisions
	if totalSegs > 0 && totalSegs*divs > maxElementsPerProfile {
		divs = maxElementsPerProfile / totalSegs
		if divs < 1 {
			divs = 1
		}
	}
	var lines []radial.Line
	for _, rawLoop := range p.loops {
		loop := ensureOutwardLoop(rawLoop)
		for i := 0; i+1 < len(loop); i++ {
			a, b := loop[i], loop[i+1]
			if math.Hypot(b[0]-a[0], b[1]-a[1]) < 1e-12 {
				continue
			}
			if a[0] <= 1e-12 && b[0] <= 1e-12 {
				continue // on-axis edge has zero ring radius and would create a singular BEM row
			}
			for s := 0; s < divs; s++ {
				t0 := float64(s) / float64(divs)
				t1 := float64(s+1) / float64(divs)
				sa := geom2d.Point2{a[0] + (b[0]-a[0])*t0, a[1] + (b[1]-a[1])*t0}
				sb := geom2d.Point2{a[0] + (b[0]-a[0])*t1, a[1] + (b[1]-a[1])*t1}
				lines = append(lines, straightLine4(sa, sb, scale))
			}
		}
	}
	types := make([]radial.ExcitationType, len(lines))
	values := make([]float64, len(lines))
	for i := range lines {
		types[i] = radial.VoltageFixed
		values[i] = voltage
	}
	return lines, types, values
}

// straightLine4 builds a GMSH line4 element for the straight (r, z) segment a→b (scaled by
// `scale`): the two interior control points sit at the 1/3 and 2/3 parameter positions. The
// vertex layout is [start, end, 1/3, 2/3] with y = 0 (radial elements use r=v[0], z=v[2]).
func straightLine4(a, b geom2d.Point2, scale float64) radial.Line {
	lerp := func(t float64) geom2d.Vertex {
		return geom2d.Vertex{(a[0] + (b[0]-a[0])*t) * scale, 0, (a[1] + (b[1]-a[1])*t) * scale}
	}
	return radial.Line{lerp(0), lerp(1), lerp(1.0 / 3), lerp(2.0 / 3)}
}

// extent returns the (r, z) bounding box of the profile (cm), used to place the beam launch
// plane and the field-sampling grid.
func (p *profile) extent() (rMax, zMin, zMax float64) {
	rMax, zMin, zMax = 0, math.Inf(1), math.Inf(-1)
	for _, loop := range p.loops {
		for _, pt := range loop {
			rMax = math.Max(rMax, pt[0])
			zMin = math.Min(zMin, pt[1])
			zMax = math.Max(zMax, pt[1])
		}
	}
	return rMax, zMin, zMax
}
