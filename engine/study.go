// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"

	"oblikovati.org/api/wire"

	"oblikovati.org/traceon/core/constants"
	"oblikovati.org/traceon/core/field"
	"oblikovati.org/traceon/core/geom2d"
	"oblikovati.org/traceon/core/geom3d"
	"oblikovati.org/traceon/core/radial"
	"oblikovati.org/traceon/core/solver"
	"oblikovati.org/traceon/core/tracing"
)

// StudyResult summarizes a completed study for the status bar / CLI.
type StudyResult struct {
	ElectrodeCount   int
	DielectricCount  int
	CoilCount        int
	MagnetCount      int
	IronCount        int
	ElementCount     int
	RayCount         int
	FocusZ           float64 // axial focus position (cm), NaN if the beam does not cross the axis
	Warnings         []string
	GraphicsClientID string
}

// boundsMargin pads the tracing/field box around the geometry extent (metres).
const boundsMargin = 0.02

// driftFactor extends the downstream trace region to this multiple of the geometry's axial
// span, so a focus that forms past the lens is captured. driftRadius widens the radial bound
// (× rMax) so a converging ray is not clipped before it reaches the axis.
const (
	driftFactor = 8.0
	driftRadius = 2.0
)

// beamAperture is the paraxial launch radius as a fraction of the geometry's max radius:
// rays start near the axis (well inside any bore) so they sample the paraxial focusing
// field rather than grazing the electrode wall.
const beamAperture = 0.25

// cmToMetres converts the host DB unit (cm, ADR-0042) to SI metres, the unit the BEM solve
// and the tracer (which use SI constants) require for physically-correct beam dynamics.
// metresToCm converts results back for rendering in the host's coordinate system.
const (
	cmToMetres = 0.01
	metresToCm = 100.0
)

// attrSet / attrVoltages name the document attribute holding per-electrode voltages: a JSON
// object mapping body index (as a string) to volts, e.g. {"0":0,"1":5000,"2":0}.
const (
	attrSet         = "traceon"
	attrVoltages    = "voltages"
	attrDielectrics = "dielectrics"

	defaultPermittivity  = 4.0
	relativisticWarnEV   = 40000.0
	ironSaturationWarnT  = 1.8
)

// dielectric is a sectioned insulating body: its (r, z) meridian (cm) and relative permittivity εr.
type dielectric struct {
	prof         *profile
	permittivity float64
}

// electrode is one electrode in a study: its (r, z) meridian (cm, for rendering + extent) and
// the voltage applied to it. A host-sectioned electrode derives its BEM elements from the
// profile; a parametric electrode (defined via core/geometry) carries pre-meshed line elements
// (cm) in `lines`, which take precedence over the profile when assembling the BEM system.
type electrode struct {
	prof    *profile
	voltage float64
	lines   []radial.Line // pre-meshed parametric elements (cm); nil → derive from prof
}

// electronChargeOverMass is q/m for an electron (C/kg): -e / m_e.
var electronChargeOverMass = -constants.ElementaryCharge / constants.ElectronMass

// RunStudy is the whole add-in study: section every solid body in the active part into an
// axisymmetric (r, z) electrode, solve the combined electrostatic BEM for all of them
// together (so the electrodes interact), trace a beam through the resulting field, and push
// the electrodes + trajectories + potential map back into the viewport.
//
// Per-electrode voltages come from the document attribute traceon/voltages (a JSON
// {bodyIndex: volts} map); bodies absent from it use the panel's default voltage. Geometry is
// converted from the host DB unit (cm) to SI metres for the physics, and trajectories are
// converted back to cm for rendering. The bodyIndex parameter is ignored (kept for the
// command path); the study always sections the whole part.
func (e *Engine) RunStudy(int) (*StudyResult, error) {
	e.mu.Lock()
	params := e.params
	e.mu.Unlock()

	res, nodes, err := e.computeStudy(params)
	if err != nil {
		return nil, err
	}
	if err := e.pushGraphics(nodes); err != nil {
		return nil, err
	}
	return res, nil
}

// bemCache stores the solved BEM charge distributions and field for the last geometry +
// excitation fingerprint so beam-only re-runs (energy, ray count, fastTrace) skip the O(N³) solve.
type bemCache struct {
	key          uint64
	elec         solver.EffectivePointCharges
	mag          solver.EffectivePointCharges
	current      solver.CurrentCharges
	bem          field.FieldRadialBEM
	elementCount int
	rMax, zMin, zMax float64 // study extent in cm
}

// fieldFingerprint hashes all geometry profiles and field excitations (everything that affects
// the BEM solve, excluding beam-only parameters like energyEV, numRays, and fastTrace).
func fieldFingerprint(electrodes []electrode, dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron) uint64 {
	h := fnv.New64a()
	var buf [8]byte
	writeF64 := func(v float64) {
		binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
		_, _ = h.Write(buf[:])
	}
	writeInt := func(n int) {
		binary.LittleEndian.PutUint64(buf[:], uint64(n))
		_, _ = h.Write(buf[:])
	}
	writeProfile := func(p *profile) {
		if p == nil {
			writeInt(0)
			return
		}
		writeInt(len(p.loops))
		for _, loop := range p.loops {
			writeInt(len(loop))
			for _, pt := range loop {
				writeF64(pt[0])
				writeF64(pt[1])
			}
		}
	}
	writeInt(len(electrodes))
	for _, el := range electrodes {
		writeF64(el.voltage)
		writeProfile(el.prof)
		writeInt(len(el.lines))
		for _, l := range el.lines {
			for _, v := range l {
				writeF64(v[0])
				writeF64(v[1])
				writeF64(v[2])
			}
		}
	}
	writeInt(len(dielectrics))
	for _, d := range dielectrics {
		writeF64(d.permittivity)
		writeProfile(d.prof)
	}
	writeInt(len(coils))
	for _, c := range coils {
		writeF64(c.current)
		writeProfile(c.prof)
	}
	writeInt(len(magnets))
	for _, m := range magnets {
		writeF64(m.magnetisation)
		writeProfile(m.prof)
	}
	writeInt(len(irons))
	for _, ir := range irons {
		writeF64(ir.permeability)
		writeProfile(ir.prof)
	}
	return h.Sum64()
}

// computeStudy runs the whole electron-optics pipeline for one parameter set — section/build →
// solve → trace — and returns the result plus the overlay nodes WITHOUT pushing them. RunStudy
// pushes them; a parameter sweep calls computeStudy per step and discards the nodes (it renders
// its own focus-vs-parameter plot instead), so each sweep step does not flicker the viewport.
func (e *Engine) computeStudy(params studyParams) (*StudyResult, []wire.GraphicsNode, error) {
	var (
		electrodes  []electrode
		dielectrics []dielectric
		coils       []coil
		magnets     []magnet
		irons       []iron
		err         error
	)
	if params.lens != lensHost {
		electrodes, err = buildParametricLens(params)
		if err != nil {
			return nil, nil, err
		}
	} else if electrodes, dielectrics, coils, magnets, irons, err = e.collectBodies(params); err != nil {
		return nil, nil, err
	}
	if len(electrodes)+len(dielectrics)+len(coils)+len(magnets)+len(irons) == 0 {
		return nil, nil, fmt.Errorf("no electrodes: select a parametric lens or open a part with solid bodies")
	}

	// Reuse the solved BEM field when geometry + excitations are identical (e.g. changing only
	// beam energy, ray count, or fastTrace).
	fp := fieldFingerprint(electrodes, dielectrics, coils, magnets, irons)
	e.mu.Lock()
	cached := e.cache
	e.mu.Unlock()

	var (
		elec         solver.EffectivePointCharges
		mag          solver.EffectivePointCharges
		current      solver.CurrentCharges
		bem          field.FieldRadialBEM
		elementCount int
	)
	if cached != nil && cached.key == fp {
		elec, mag, current, bem, elementCount = cached.elec, cached.mag, cached.current, cached.bem, cached.elementCount
	} else {
		lines, types, values, err := assembleElements(electrodes, dielectrics)
		if err != nil {
			return nil, nil, err
		}
		elementCount = len(lines)
		if len(lines) > 0 {
			elec, err = solver.SolveElectrostatic(lines, types, values)
			if err != nil {
				return nil, nil, fmt.Errorf("solve electrostatic: %w", err)
			}
		}
		current = buildCoilCharges(coils)
		mag = buildMagnetCharges(magnets)
		if len(irons) > 0 {
			mag, err = solveIronResponse(mag, current, irons)
			if err != nil {
				return nil, nil, fmt.Errorf("solve magnetizable iron: %w", err)
			}
		}
		bem = field.NewFieldRadialBEMFull(elec, mag, current)
		rMax, zMin, zMax := studyExtent(electrodes, dielectrics, coils, magnets, irons)
		e.mu.Lock()
		e.cache = &bemCache{
			key: fp, elec: elec, mag: mag, current: current, bem: bem,
			elementCount: elementCount, rMax: rMax, zMin: zMin, zMax: zMax,
		}
		e.mu.Unlock()
	}

	// Field evaluators: direct boundary integral, or — when fast tracing is on — a hybrid
	// axial-series evaluator that uses O(1) axial interpolation inside the safe convergence
	// radius (0.6·R_min(z)) and automatically falls back to direct BEM off-axis.
	eEval := bem.FieldAtPoint
	hEval := bem.MagnetostaticFieldAtPoint
	if params.fastTrace {
		if ha, ferr := e.hybridAxialField(elec, mag, current, bem, electrodes, dielectrics, coils, magnets, irons); ferr == nil {
			eEval = ha.electricField
			hEval = ha.magneticField
		}
	}

	rays := e.traceBeam(eEval, hEval, electrodes, dielectrics, coils, magnets, irons, params)

	nodes := renderNodes(electrodes, dielectrics, coils, magnets, irons, bem, rays)
	return &StudyResult{
		ElectrodeCount:   len(electrodes),
		DielectricCount:  len(dielectrics),
		CoilCount:        len(coils),
		MagnetCount:      len(magnets),
		IronCount:        len(irons),
		ElementCount:     elementCount,
		RayCount:         len(rays),
		FocusZ:           focusZcm(rays),
		Warnings:         studyWarnings(params, irons, bem),
		GraphicsClientID: graphicsClientID,
	}, nodes, nil
}

// studyWarnings returns non-blocking physics-regime advisories for the completed study:
// relativistic inaccuracy above 40 keV (matching upstream Traceon) and linear-μr iron
// saturation above 1.8 T.
func studyWarnings(params studyParams, irons []iron, bem field.FieldRadialBEM) []string {
	var warnings []string
	if params.energyEV > relativisticWarnEV {
		warnings = append(warnings, fmt.Sprintf("beam energy %.0f eV exceeds 40 keV (non-relativistic tracer)", params.energyEV))
	}
	if len(irons) > 0 {
		peakB := 0.0
		for _, ir := range irons {
			il, _, _ := ir.prof.lineElements(0, cmToMetres)
			for _, l := range il {
				c := radial.ElementCenter(l)
				h := bem.MagnetostaticFieldAtPoint(geom2d.Vertex{c[0], 0, c[1]})
				b := constants.VacuumPermeability * geom3d.Norm3D(h[0], h[1], h[2])
				if b > peakB && !math.IsNaN(b) && !math.IsInf(b, 0) {
					peakB = b
				}
			}
		}
		if peakB > ironSaturationWarnT {
			warnings = append(warnings, fmt.Sprintf("peak iron |B| = %.2f T exceeds 1.8 T (linear μr saturation regime)", peakB))
		}
	}
	return warnings
}

// solveIronResponse solves for the magnetisation induced in the magnetizable iron by the
// pre-existing field (permanent magnets + coil currents) and returns the combined
// magnetostatic surface charges (permanent magnets + induced iron).
func solveIronResponse(pm solver.EffectivePointCharges, current solver.CurrentCharges, irons []iron) (solver.EffectivePointCharges, error) {
	preBem := field.NewFieldRadialBEMFull(solver.EffectivePointCharges{}, pm, current)
	preField := func(p geom3d.Vec3) geom3d.Vec3 {
		h := preBem.MagnetostaticFieldAtPoint(geom2d.Vertex{p[0], p[1], p[2]})
		return geom3d.Vec3{h[0], h[1], h[2]}
	}
	ironCharges, err := buildIronCharges(irons, preField)
	if err != nil {
		return solver.EffectivePointCharges{}, err
	}
	return combineCharges(pm, ironCharges), nil
}

// collectBodies sections every solid body in the active part and sorts each into an electrode
// (voltage boundary), a current coil, a permanent magnet, or magnetizable iron, by attribute
// or name convention. Electrode voltages come from traceon/voltages (else the einzel
// convention biases the central electrode); coil currents, magnetisations and permeabilities
// from their attributes, else the panel defaults.
func (e *Engine) collectBodies(params studyParams) ([]electrode, []dielectric, []coil, []magnet, []iron, error) {
	list, err := e.api.Body().List()
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("list bodies: %w", err)
	}
	docID, _ := e.activeDocID()
	dielectricPerms := e.floatAttributeMapForDoc(docID, attrDielectrics)
	currents := e.floatAttributeMapForDoc(docID, attrCurrents)
	magnetisations := e.floatAttributeMapForDoc(docID, attrMagnets)
	permeabilities := e.floatAttributeMapForDoc(docID, attrPermeability)
	voltages := e.floatAttributeMapForDoc(docID, attrVoltages)

	var elecProfs []*profile
	var elecIdx []int
	var dielectrics []dielectric
	var coils []coil
	var magnets []magnet
	var irons []iron
	var assigned []electrode // viewport-assigned electrodes carry their own voltage
	for _, b := range list.Bodies {
		if !b.Solid {
			continue
		}
		prof, err := e.extractProfile(b.Index)
		if err != nil {
			continue // a body that cannot be sectioned (e.g. non-axisymmetric) is skipped
		}
		// A viewport assignment (face-pick → Assign) takes precedence over every convention.
		if role, value, ok := e.bodyAssignment(docID, b.Key); ok {
			applyAssignment(role, value, prof, &dielectrics, &coils, &magnets, &irons, &assigned)
			continue
		}
		switch {
		case isDielectricBody(b, dielectricPerms, defaultPermittivity, &dielectrics, prof):
		case isCoilBody(b, currents, params.coilCurrent, &coils, prof):
		case isMagnetBody(b, magnetisations, params.magnetisation, &magnets, prof):
		case isIronBody(b, permeabilities, params.permeability, &irons, prof):
		case e.classifyByMaterial(b, &magnets, &irons, prof):
		default:
			elecProfs = append(elecProfs, prof)
			elecIdx = append(elecIdx, b.Index)
		}
	}

	central := -1
	if len(voltages) == 0 {
		central = centralElectrode(elecProfs)
	}
	electrodes := make([]electrode, len(elecProfs))
	for i, prof := range elecProfs {
		var v float64
		switch {
		case len(voltages) > 0:
			v = voltages[elecIdx[i]]
		case i == central:
			v = params.voltage
		}
		electrodes[i] = electrode{prof: prof, voltage: v}
	}
	electrodes = append(electrodes, assigned...) // the explicitly-assigned electrodes
	return electrodes, dielectrics, coils, magnets, irons, nil
}

// isDielectricBody appends prof as a dielectric when b has a traceon/dielectrics entry or its
// name contains "dielectric", "insulator", or "ceramic".
func isDielectricBody(b wire.BodyInfo, perms map[int]float64, def float64, dielectrics *[]dielectric, prof *profile) bool {
	if er, ok := perms[b.Index]; ok {
		*dielectrics = append(*dielectrics, dielectric{prof: prof, permittivity: er})
		return true
	}
	n := strings.ToLower(b.Name)
	if strings.Contains(n, "dielectric") || strings.Contains(n, "insulator") || strings.Contains(n, "ceramic") {
		*dielectrics = append(*dielectrics, dielectric{prof: prof, permittivity: def})
		return true
	}
	return false
}

// isCoilBody appends prof as a coil when b is a coil, returning whether it matched.
func isCoilBody(b wire.BodyInfo, currents map[int]float64, def float64, coils *[]coil, prof *profile) bool {
	if amps, ok := isCoil(b.Index, b.Name, currents, def); ok {
		*coils = append(*coils, coil{prof: prof, current: amps})
		return true
	}
	return false
}

// isMagnetBody appends prof as a magnet when b is a magnet, returning whether it matched.
func isMagnetBody(b wire.BodyInfo, magnetisations map[int]float64, def float64, magnets *[]magnet, prof *profile) bool {
	if m, ok := isMagnet(b.Index, b.Name, magnetisations, def); ok {
		*magnets = append(*magnets, magnet{prof: prof, magnetisation: m})
		return true
	}
	return false
}

// isIronBody appends prof as iron when b is magnetizable, returning whether it matched.
func isIronBody(b wire.BodyInfo, perms map[int]float64, def float64, irons *[]iron, prof *profile) bool {
	if mu, ok := isIron(b.Index, b.Name, perms, def); ok {
		*irons = append(*irons, iron{prof: prof, permeability: mu})
		return true
	}
	return false
}

// centralElectrode returns the index of the electrode whose axial mid-point is closest to
// the centroid of all electrode mid-points — the one the einzel default biases.
func centralElectrode(profs []*profile) int {
	if len(profs) == 0 {
		return -1
	}
	mids := make([]float64, len(profs))
	centroid := 0.0
	for i, p := range profs {
		_, lo, hi := p.extent()
		mids[i] = (lo + hi) / 2
		centroid += mids[i]
	}
	centroid /= float64(len(profs))
	best, bestDist := 0, math.Inf(1)
	for i, m := range mids {
		if d := math.Abs(m - centroid); d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

// assembleElements flattens every electrode into one combined BEM element set (lines in
// metres) so all electrodes are solved together in a single influence matrix. A parametric
// electrode supplies its own meshed elements (cm, scaled here to metres); a host-sectioned one
// derives them from its profile. Both are biased at the electrode's fixed voltage.
func assembleElements(electrodes []electrode, dielectrics []dielectric) ([]radial.Line, []radial.ExcitationType, []float64, error) {
	var lines []radial.Line
	var types []radial.ExcitationType
	var values []float64
	for _, el := range electrodes {
		var elLines []radial.Line
		if len(el.lines) > 0 {
			elLines = scaleLines(el.lines, cmToMetres)
		} else {
			elLines, _, _ = el.prof.lineElements(el.voltage, cmToMetres)
		}
		for _, line := range elLines {
			lines = append(lines, line)
			types = append(types, radial.VoltageFixed)
			values = append(values, el.voltage)
		}
	}
	for _, d := range dielectrics {
		if d.permittivity <= 1 || math.IsNaN(d.permittivity) || math.IsInf(d.permittivity, 0) {
			return nil, nil, nil, fmt.Errorf("dielectric relative permittivity must be > 1, got %g", d.permittivity)
		}
		dl, _, _ := d.prof.lineElements(0, cmToMetres)
		for _, line := range dl {
			lines = append(lines, line)
			types = append(types, radial.Dielectric)
			values = append(values, d.permittivity)
		}
	}
	return lines, types, values, nil
}

// scaleLines returns the line4 elements with every vertex coordinate multiplied by scale (e.g.
// cm→metres), so a parametric mesh defined in the host unit solves in SI metres.
func scaleLines(lines []radial.Line, scale float64) []radial.Line {
	out := make([]radial.Line, len(lines))
	for i, l := range lines {
		for k := 0; k < 4; k++ {
			out[i][k] = geom2d.Vertex{l[k][0] * scale, l[k][1] * scale, l[k][2] * scale}
		}
	}
	return out
}

// electrodeVoltages reads the per-electrode voltage map (body index → volts) from the active
// document's traceon/voltages attribute. Returns an empty map when unset or unreadable.
func (e *Engine) electrodeVoltages() map[int]float64 {
	out := map[int]float64{}
	docID, ok := e.activeDocID()
	if !ok {
		return out
	}
	res, err := e.api.Attributes().Get(docID, attrSet, attrVoltages)
	if err != nil || !res.Found {
		return out
	}
	s, ok := res.Attribute.Value.Str()
	if !ok {
		return out
	}
	var byKey map[string]float64
	if json.Unmarshal([]byte(s), &byKey) != nil {
		return out
	}
	for k, v := range byKey {
		if i, err := strconv.Atoi(k); err == nil {
			out[i] = v
		}
	}
	return out
}

// activeDocID returns the active document's id, if any.
func (e *Engine) activeDocID() (uint64, bool) {
	docs, err := e.api.Documents().List()
	if err != nil {
		return 0, false
	}
	for _, d := range docs.Documents {
		if d.Active {
			return d.ID, true
		}
	}
	return 0, false
}

// traceBeam launches params.numRays parallel rays from below the geometry (in metres), spread
// across the radial aperture, along +z, and traces each through the BEM field. Returns the
// trajectories (in metres).
// axialSamples is the number of on-axis sample points the fast axial-series field is built
// from over the trace span. axialSafeRadiusFactor is the fraction of the local distance to
// the nearest electrode/coil within which the axial Taylor series is trusted before falling
// back to direct BEM evaluation.
const (
	axialSamples          = 200
	axialSafeRadiusFactor = 0.6
)

// hybridField wraps an axial-series field together with a per-z safe convergence radius and
// a direct BEM fallback for off-axis / out-of-span points.
type hybridField struct {
	axial  field.FieldRadialAxial
	bem    field.FieldRadialBEM
	zMin   float64
	zMax   float64
	rSafe  []float64 // safe radius at each uniform z sample (metres)
}

func (h hybridField) inSafeRadius(p geom2d.Vertex) bool {
	z := p[2]
	if z < h.zMin || z > h.zMax || len(h.rSafe) < 2 {
		return false
	}
	r := math.Hypot(p[0], p[1])
	t := (z - h.zMin) / (h.zMax - h.zMin) * float64(len(h.rSafe)-1)
	i := int(t)
	if i >= len(h.rSafe)-1 {
		i = len(h.rSafe) - 2
	}
	frac := t - float64(i)
	safe := h.rSafe[i]*(1-frac) + h.rSafe[i+1]*frac
	return r <= safe
}

func (h hybridField) electricField(p geom2d.Vertex) geom2d.Vertex {
	if h.inSafeRadius(p) {
		return h.axial.FieldAtPoint(p)
	}
	return h.bem.FieldAtPoint(p)
}

func (h hybridField) magneticField(p geom2d.Vertex) geom2d.Vertex {
	if h.inSafeRadius(p) {
		return h.axial.MagnetostaticFieldAtPoint(p)
	}
	return h.bem.MagnetostaticFieldAtPoint(p)
}

// hybridAxialField builds the fast axial-series interpolation for both electrostatic and
// magnetostatic fields over the trace span (in metres), along with the per-z safe convergence
// radius computed from all sectioned body profiles.
func (e *Engine) hybridAxialField(elec, mag solver.EffectivePointCharges, current solver.CurrentCharges, bem field.FieldRadialBEM, electrodes []electrode, dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron) (hybridField, error) {
	rMaxCm, zMinCm, zMaxCm := studyExtent(electrodes, dielectrics, coils, magnets, irons)
	rMax, zMin, zMax := rMaxCm*cmToMetres, zMinCm*cmToMetres, zMaxCm*cmToMetres
	span := math.Max(zMax-zMin, rMax)
	drift := driftFactor * span
	zLo, zHi := zMin-boundsMargin, zMax+drift
	fa, err := field.NewFieldRadialAxialFull(elec, mag, current, zLo, zHi, axialSamples)
	if err != nil {
		return hybridField{}, err
	}
	rSafe := make([]float64, axialSamples)
	for k := range rSafe {
		rSafe[k] = math.Inf(1)
	}
	updateProfile := func(prof *profile) {
		for _, loop := range prof.loops {
			for _, pt := range loop {
				pr, pz := pt[0]*cmToMetres, pt[1]*cmToMetres
				for k := 0; k < axialSamples; k++ {
					zk := zLo + (zHi-zLo)*float64(k)/float64(axialSamples-1)
					d := math.Hypot(pr, pz-zk)
					if d < rSafe[k] {
						rSafe[k] = d
					}
				}
			}
		}
	}
	for _, el := range electrodes {
		updateProfile(el.prof)
	}
	for _, d := range dielectrics {
		updateProfile(d.prof)
	}
	for _, c := range coils {
		updateProfile(c.prof)
	}
	for _, m := range magnets {
		updateProfile(m.prof)
	}
	for _, ir := range irons {
		updateProfile(ir.prof)
	}
	for k := range rSafe {
		rSafe[k] *= axialSafeRadiusFactor
	}
	return hybridField{axial: fa, bem: bem, zMin: zLo, zMax: zHi, rSafe: rSafe}, nil
}

// fieldEval evaluates a 3D field vector at an (x, y, z) point (metres).
type fieldEval func(geom2d.Vertex) geom2d.Vertex

// minBoreRadius returns the smallest positive inner radius (cm) across profiles that have a
// clear bore (all vertices away from r = 0), or 0 if no bore is detected.
func minBoreRadius(electrodes []electrode, dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron) float64 {
	bore := math.Inf(1)
	check := func(prof *profile) {
		for _, loop := range prof.loops {
			loopMin := math.Inf(1)
			for _, pt := range loop {
				if pt[0] < loopMin {
					loopMin = pt[0]
				}
			}
			if loopMin > 1e-4 && loopMin < bore {
				bore = loopMin
			}
		}
	}
	for _, el := range electrodes {
		check(el.prof)
	}
	for _, d := range dielectrics {
		check(d.prof)
	}
	for _, c := range coils {
		check(c.prof)
	}
	for _, m := range magnets {
		check(m.prof)
	}
	for _, ir := range irons {
		check(ir.prof)
	}
	if math.IsInf(bore, 1) {
		return 0
	}
	return bore
}

// clipRayAtBodies truncates a traced trajectory (positions in metres) at the first step where
// its cylindrical (r, z) coordinate enters any solid body cross-section (in cm), so rays stop
// at electrode/coil/iron walls instead of passing through singular boundary fields.
func clipRayAtBodies(states []tracing.State, profs []*profile) []tracing.State {
	if len(states) <= 1 || len(profs) == 0 {
		return states
	}
	for i := 1; i < len(states); i++ {
		pt := geom2d.Point2{math.Hypot(states[i][0], states[i][1]) * metresToCm, states[i][2] * metresToCm}
		for _, p := range profs {
			if pointInClosedProfile(pt, p) {
				return states[:i]
			}
		}
	}
	return states
}

// pointInClosedProfile reports whether pt lies inside any closed meridian loop of p.
func pointInClosedProfile(pt geom2d.Point2, p *profile) bool {
	inside := false
	for _, loop := range p.loops {
		n := len(loop)
		if n < 4 || !samePoint(loop[0], loop[n-1]) {
			continue
		}
		for i := 0; i < n-1; i++ {
			a, b := loop[i], loop[i+1]
			if (a[1] > pt[1]) != (b[1] > pt[1]) {
				rCross := a[0] + (pt[1]-a[1])*(b[0]-a[0])/(b[1]-a[1])
				if pt[0] < rCross {
					inside = !inside
				}
			}
		}
	}
	return inside
}

func (e *Engine) traceBeam(eEval, hEval fieldEval, electrodes []electrode, dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron, params studyParams) [][]tracing.State {
	rMaxCm, zMinCm, zMaxCm := studyExtent(electrodes, dielectrics, coils, magnets, irons)
	rMax, zMin, zMax := rMaxCm*cmToMetres, zMinCm*cmToMetres, zMaxCm*cmToMetres
	// Trace through a generous downstream drift region so the focus (which forms past the
	// lens) is captured. Both X and Y radial bounds scale with rMax so 3D helical magnetic
	// trajectories are not clipped prematurely.
	span := math.Max(zMax-zMin, rMax)
	drift := driftFactor * span
	rBound := math.Max(driftRadius*rMax, boundsMargin)
	bounds := tracing.Bounds{
		{-rBound, rBound},
		{-rBound, rBound},
		{zMin - boundsMargin, zMax + drift},
	}
	// The field the particle feels: E from the electrodes and H from the coils + magnets + iron.
	// The tracer applies the Lorentz force a = q/m·(E + μ₀·v×H).
	fieldFn := func(pos, _ geom3d.Vec3) (elec, mag geom3d.Vec3) {
		p := geom2d.Vertex{pos[0], pos[1], pos[2]}
		ef := eEval(p)
		hf := hEval(p)
		return geom3d.Vec3{ef[0], ef[1], ef[2]}, geom3d.Vec3{hf[0], hf[1], hf[2]}
	}
	v0 := tracing.VelocityVec(params.energyEV, geom3d.Vec3{0, 0, 1}, constants.ElectronMass)
	startZ := zMin - 0.5*boundsMargin

	// Collect all solid cross-sections so rays terminate cleanly on wall collisions.
	allProfs := make([]*profile, 0, len(electrodes)+len(dielectrics)+len(coils)+len(magnets)+len(irons))
	for _, el := range electrodes {
		allProfs = append(allProfs, el.prof)
	}
	for _, d := range dielectrics {
		allProfs = append(allProfs, d.prof)
	}
	for _, c := range coils {
		allProfs = append(allProfs, c.prof)
	}
	for _, m := range magnets {
		allProfs = append(allProfs, m.prof)
	}
	for _, ir := range irons {
		allProfs = append(allProfs, ir.prof)
	}

	// Launch a PARAXIAL beam inside the bore. Clamp to the detected bore radius when the outer
	// housing (rMax) would otherwise place rays inside solid metal.
	rLaunch := rMax
	if boreCm := minBoreRadius(electrodes, dielectrics, coils, magnets, irons); boreCm > 0 {
		bore := boreCm * cmToMetres
		if (0.04+beamAperture)*rMax >= 0.8*bore {
			rLaunch = bore
		}
	}
	aperture := beamAperture * rLaunch
	var rays [][]tracing.State
	for i := 0; i < params.numRays; i++ {
		frac := 0.0
		if params.numRays > 1 {
			frac = float64(i) / float64(params.numRays-1)
		}
		r0 := 0.04*rLaunch + frac*aperture
		_, states := tracing.TraceParticle(geom3d.Vec3{r0, 0, startZ}, v0, electronChargeOverMass, fieldFn, bounds, 1e-8)
		states = clipRayAtBodies(states, allProfs)
		if len(states) > 1 {
			rays = append(rays, states)
		}
	}
	return rays
}

// dielectricExtent returns the (r, z) bounding box (cm) spanning every dielectric body.
func dielectricExtent(dielectrics []dielectric) (rMax, zMin, zMax float64) {
	rMax, zMin, zMax = 0, math.Inf(1), math.Inf(-1)
	for _, d := range dielectrics {
		r, lo, hi := d.prof.extent()
		rMax = math.Max(rMax, r)
		zMin = math.Min(zMin, lo)
		zMax = math.Max(zMax, hi)
	}
	return rMax, zMin, zMax
}

// combinedExtent returns the (r, z) bounding box (cm) spanning every electrode.
func combinedExtent(electrodes []electrode) (rMax, zMin, zMax float64) {
	rMax, zMin, zMax = 0, math.Inf(1), math.Inf(-1)
	for _, el := range electrodes {
		r, lo, hi := el.prof.extent()
		rMax = math.Max(rMax, r)
		zMin = math.Min(zMin, lo)
		zMax = math.Max(zMax, hi)
	}
	return rMax, zMin, zMax
}

// studyExtent returns the (r, z) bounding box (cm) spanning every body in the study.
func studyExtent(electrodes []electrode, dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron) (rMax, zMin, zMax float64) {
	er, ez0, ez1 := combinedExtent(electrodes)
	dr, dz0, dz1 := dielectricExtent(dielectrics)
	cr, cz0, cz1 := coilExtent(coils)
	mr, mz0, mz1 := magnetExtent(magnets)
	ir, iz0, iz1 := ironExtent(irons)
	rMax = math.Max(er, math.Max(dr, math.Max(cr, math.Max(mr, ir))))
	zMin = math.Min(ez0, math.Min(dz0, math.Min(cz0, math.Min(mz0, iz0))))
	zMax = math.Max(ez1, math.Max(dz1, math.Max(cz1, math.Max(mz1, iz1))))
	return rMax, zMin, zMax
}

// focusZcm returns the axial (z) focus of the ray bundle in cm, or NaN if it cannot be
// determined (fewer than two rays, or no axis crossover).
func focusZcm(rays [][]tracing.State) float64 {
	if len(rays) < 2 {
		return math.NaN()
	}
	// Average the per-ray primary radial waist / axis crossover (works for both planar
	// electrostatic rays and 3D helical magnetic rays).
	sum, n := 0.0, 0
	for _, ray := range rays {
		if z, ok := radialFocusZ(ray); ok {
			sum += z
			n++
		}
	}
	if n == 0 {
		return math.NaN()
	}
	return sum / float64(n) * metresToCm
}

// radialFocusZ finds the primary axial crossover of a 3D trajectory by locating the first
// point where the radial velocity component d(r²/2)/dt = x·vx + y·vy crosses from negative
// (converging toward the optical axis) to positive (diverging past the axis/waist), and
// linearly interpolating z. For planar electrostatic rays (y == 0) this coincides with x = 0;
// for helical magnetic rays it finds the true radial waist rather than a 90° Larmor x = 0 plane.
func radialFocusZ(ray []tracing.State) (float64, bool) {
	if len(ray) < 2 {
		return 0, false
	}
	rDot := func(s tracing.State) float64 { return s[0]*s[3] + s[1]*s[4] }
	prev := rDot(ray[0])
	for i := 1; i < len(ray); i++ {
		cur := rDot(ray[i])
		if prev < 0 && cur >= 0 {
			denom := cur - prev
			t := 0.0
			if denom > 0 {
				t = -prev / denom
			}
			z := ray[i-1][2] + t*(ray[i][2]-ray[i-1][2])
			return z, true
		}
		prev = cur
	}
	return 0, false
}
