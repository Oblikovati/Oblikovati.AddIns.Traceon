// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"strconv"
	"strings"

	"oblikovati.org/api/client"
	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

// TraceonPanelID is the stable Right Dock inspector window ID owned by the Traceon add-in.
const (
	TraceonPanelID            = "com.oblikovati.traceon.panel"
	inspectorPreferredWidthPx = 310
	cmToMm                    = 10.0
	mmToCm                    = 0.1
)

// ShowPanel registers or refreshes the Right Dock Electron Optics property inspector.
//
//	_, err := eng.ShowPanel()
func (e *Engine) ShowPanel() (wire.OKResult, error) {
	e.mu.Lock()
	p := e.params
	e.mu.Unlock()
	return e.api.DockableWindows().Set(inspectorWindowSpec(p))
}

func inspectorWindowSpec(p studyParams) wire.DockableWindowSpec {
	return wire.DockableWindowSpec{
		ID:        TraceonPanelID,
		Title:     "Optics Inspector",
		IconSVG:   IconOpticsInspector16,
		Dock:      types.DockRight,
		Visible:   false,
		Placement: inspectorPlacementSpec(),
		Footer:    inspectorFooterSpec(),
		Controls: []wire.PanelControlSpec{
			beamSolverAccordion(p),
			parametricLensAccordion(p),
			faceExcitationAccordion(p),
			parameterSweepAccordion(p),
		},
	}
}

func inspectorPlacementSpec() *wire.DockPlacementSpec {
	return &wire.DockPlacementSpec{
		Slot:           types.DockRight,
		PreferredWidth: inspectorPreferredWidthPx,
		MinWidth:       260,
		MaxWidth:       420,
		Startup:        types.StartupWithEnvironment,
		EnvironmentID:  TraceonEnvironmentID,
	}
}

func inspectorFooterSpec() *wire.PanelFooterSpec {
	return &wire.PanelFooterSpec{
		PrimaryLabel:       "Run Study",
		PrimaryCommandID:   RunStudyCommandID,
		SecondaryLabel:     "Reset",
		SecondaryCommandID: ResetStudyParamsCommandID,
		HelpContextID:      "traceon.optics.inspector",
	}
}

func beamSolverAccordion(p studyParams) wire.PanelControlSpec {
	return wire.PanelControlSpec{
		Kind:  types.PanelAccordion,
		ID:    "grp_beam_solver",
		Title: "Beam & Solver",
		Children: []wire.PanelControlSpec{
			unitValueEditor("voltage", "Central Electrode", p.voltage, "V", "Potential biasing the central electrode"),
			unitValueEditor("energy", "Beam Kinetic Energy", p.energyEV, "eV", "Initial electron kinetic energy (> 0 eV)"),
			countValueEditor("rays", "Ray Count", p.numRays, 1, "Number of parallel paraxial rays"),
			unitValueEditor("coil_current", "Default Coil Current", p.coilCurrent, "A", "Azimuthal current for coil bodies"),
			unitValueEditor("magnetisation", "Magnet Magnetisation", p.magnetisation, "A/m", "Axial magnetisation M for permanent magnets"),
			unitValueEditor("permeability", "Iron Permeability μr", p.permeability, "", "Relative permeability (> 1) for soft-magnetic bodies"),
			fastTraceCheckBox(p.fastTrace),
		},
	}
}

func parametricLensAccordion(p studyParams) wire.PanelControlSpec {
	lensOpts := []string{"Host Geometry", "Einzel Lens", "Two-Cylinder Lens"}
	return wire.PanelControlSpec{
		Kind:  types.PanelAccordion,
		ID:    "grp_parametric_lens",
		Title: "Parametric Lens",
		Children: []wire.PanelControlSpec{
			client.PanelDropdown("lens", "Lens Geometry", lensOpts, lensDisplayLabel(p.lens)),
			unitValueEditor("lens_radius", "Bore Radius", p.lensRadius*cmToMm, "mm", "Inner aperture/cylinder radius"),
			unitValueEditor("lens_thickness", "Electrode Thickness", p.lensThickness*cmToMm, "mm", "Axial electrode thickness"),
			unitValueEditor("lens_spacing", "Electrode Spacing", p.lensSpacing*cmToMm, "mm", "Axial inter-electrode gap"),
		},
	}
}

func faceExcitationAccordion(p studyParams) wire.PanelControlSpec {
	roleOpts := []string{"Electrode", "Coil", "Magnet", "Iron"}
	facePicker := client.PanelReferenceList("assign_faces", "Selected Faces", []string{"face"}, referenceRows(p.assignRefs))
	facePicker.Placeholder = "Pick electrode, coil, magnet, or iron faces"
	return wire.PanelControlSpec{
		Kind:  types.PanelAccordion,
		ID:    "grp_face_excitation",
		Title: "Face Excitation",
		Children: []wire.PanelControlSpec{
			facePicker,
			client.PanelDropdown("assign_role", "Excitation Kind", roleOpts, roleDisplayLabel(p.assignRole)),
			unitValueEditor("assign_value", "Excitation Value", p.assignValue, roleUnit(p.assignRole), "Boundary potential, current, magnetisation, or permeability"),
			client.PanelButton("assign", "Assign Excitation to Selection", AssignSelectionCommandID),
		},
	}
}

func parameterSweepAccordion(p studyParams) wire.PanelControlSpec {
	paramBox := client.PanelTextBox("sweep_param", "Model Parameter", p.sweepParam)
	paramBox.Placeholder = "First user parameter (auto)"
	stepsCtrl := countValueEditor("sweep_steps", "Sweep Steps", p.sweepSteps, minSweepSteps, "Number of parameter samples")
	stepsCtrl.Max = maxSweepSteps
	return wire.PanelControlSpec{
		Kind:  types.PanelAccordion,
		ID:    "grp_param_sweep",
		Title: "Parameter Sweep",
		Children: []wire.PanelControlSpec{
			paramBox,
			unitValueEditor("sweep_start", "Start Value", p.sweepStart, "mm", "Sweep range start"),
			unitValueEditor("sweep_stop", "Stop Value", p.sweepStop, "mm", "Sweep range stop"),
			stepsCtrl,
			client.PanelButton("sweep", "Run Parameter Sweep", ParameterSweepCommandID),
		},
	}
}

func unitValueEditor(id, label string, val float64, unit, tooltip string) wire.PanelControlSpec {
	ctrl := client.PanelValueEditor(id, label, strconv.FormatFloat(val, 'g', -1, 64))
	ctrl.Unit = unit
	ctrl.Tooltip = tooltip
	return ctrl
}

func countValueEditor(id, label string, count, minVal int, tooltip string) wire.PanelControlSpec {
	ctrl := client.PanelValueEditor(id, label, strconv.Itoa(count))
	ctrl.Min = float64(minVal)
	ctrl.Step = 1
	ctrl.Tooltip = tooltip
	return ctrl
}

func fastTraceCheckBox(checked bool) wire.PanelControlSpec {
	ctrl := client.PanelCheckBox("fast_trace", "Fast Axial Derivative Trace", checked)
	ctrl.Tooltip = "Accelerate paraxial ray tracing via hybrid axial-series field evaluation"
	return ctrl
}

func referenceRows(refs []string) []wire.PanelReferenceRow {
	rows := make([]wire.PanelReferenceRow, len(refs))
	for i, r := range refs {
		rows[i] = wire.PanelReferenceRow{Ref: r}
	}
	return rows
}

func lensDisplayLabel(l paramLens) string {
	switch l {
	case lensEinzel:
		return "Einzel Lens"
	case lensCylinder:
		return "Two-Cylinder Lens"
	default:
		return "Host Geometry"
	}
}

func roleDisplayLabel(role string) string {
	switch strings.ToLower(role) {
	case "coil":
		return "Coil"
	case "magnet":
		return "Magnet"
	case "iron":
		return "Iron"
	default:
		return "Electrode"
	}
}

func roleUnit(role string) string {
	switch strings.ToLower(role) {
	case "electrode":
		return "V"
	case "coil":
		return "A"
	case "magnet":
		return "A/m"
	default:
		return ""
	}
}

func (e *Engine) applyPanelReferences(refs []string) {
	e.mu.Lock()
	e.params.assignRefs = append([]string(nil), refs...)
	e.mu.Unlock()
}

func (e *Engine) applyPanelEdit(controlID, value string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if applyElectricBeamEdit(&e.params, controlID, value) {
		return
	}
	if applyMagneticSolverEdit(&e.params, controlID, value) {
		return
	}
	if applyParametricLensEdit(&e.params, controlID, value) {
		return
	}
	applyExcitationAndSweepEdit(&e.params, controlID, value)
}

func applyElectricBeamEdit(p *studyParams, controlID, value string) bool {
	switch controlID {
	case "voltage":
		p.voltage = simNum(value, p.voltage)
	case "energy":
		if v := simNum(value, p.energyEV); v > 0 {
			p.energyEV = v
		}
	case "rays":
		if n := int(simNum(value, float64(p.numRays))); n > 0 {
			p.numRays = n
		}
	case "fast_trace":
		p.fastTrace = parseBoolValue(value, p.fastTrace)
	default:
		return false
	}
	return true
}

func applyMagneticSolverEdit(p *studyParams, controlID, value string) bool {
	switch controlID {
	case "coil_current":
		p.coilCurrent = simNum(value, p.coilCurrent)
	case "magnetisation":
		p.magnetisation = simNum(value, p.magnetisation)
	case "permeability":
		if v := simNum(value, p.permeability); v > 1 {
			p.permeability = v
		}
	default:
		return false
	}
	return true
}

func applyParametricLensEdit(p *studyParams, controlID, value string) bool {
	switch controlID {
	case "lens":
		p.lens = parseLens(value)
	case "lens_radius":
		if r := parseLengthCm(value, p.lensRadius); r > 0 {
			p.lensRadius = r
		}
	case "lens_thickness":
		if t := parseLengthCm(value, p.lensThickness); t > 0 {
			p.lensThickness = t
		}
	case "lens_spacing":
		if s := parseLengthCm(value, p.lensSpacing); s > 0 {
			p.lensSpacing = s
		}
	default:
		return false
	}
	return true
}

func applyExcitationAndSweepEdit(p *studyParams, controlID, value string) {
	switch controlID {
	case "assign_role":
		if r := strings.ToLower(strings.TrimSpace(value)); assignRoles[r] {
			p.assignRole = r
		}
	case "assign_value":
		p.assignValue = simNum(value, p.assignValue)
	case "sweep_param":
		p.sweepParam = strings.TrimSpace(value)
	case "sweep_start":
		p.sweepStart = simNum(value, p.sweepStart)
	case "sweep_stop":
		p.sweepStop = simNum(value, p.sweepStop)
	case "sweep_steps":
		p.sweepSteps = clampSweepSteps(simNum(value, float64(p.sweepSteps)), p.sweepSteps)
	}
}

func clampSweepSteps(raw float64, fallback int) int {
	n := int(raw)
	if n < minSweepSteps {
		return fallback
	}
	if n > maxSweepSteps {
		return maxSweepSteps
	}
	return n
}

func parseBoolValue(value string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return fallback
	}
}

func parseLengthCm(value string, fallbackCm float64) float64 {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return fallbackCm
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return fallbackCm
	}
	if len(fields) > 1 {
		switch strings.ToLower(fields[1]) {
		case "cm":
			return v
		case "m":
			return v * metresToCm
		}
	}
	return v * mmToCm
}

// simNum reads the leading number from a form value (e.g. "1000 V" → 1000), keeping fallback
// when the field is empty or half-typed.
func simNum(value string, fallback float64) float64 {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return fallback
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return fallback
	}
	return v
}
