// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"strconv"
	"strings"

	"oblikovati.org/api/client"
	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

// TraceonPanelID is the stable dockable-window id the Traceon add-in owns.
const TraceonPanelID = "com.oblikovati.traceon.panel"

// ShowPanel creates (or replaces) the Traceon simulation-parameters dockable window: the
// editable study settings plus a Run button. Edits arrive as panel.valueChanged events
// (applyPanelEdit).
func (e *Engine) ShowPanel() (wire.OKResult, error) {
	e.mu.Lock()
	p := e.params
	e.mu.Unlock()
	return e.api.DockableWindows().Set(wire.DockableWindowSpec{
		ID:      TraceonPanelID,
		Title:   "Traceon Electron Optics",
		Dock:    types.DockRight,
		Visible: true,
		Controls: []wire.PanelControlSpec{
			client.PanelLabel("hdr", "— Simulation parameters —"),
			client.PanelValueEditor("voltage", "Central electrode (V)", strconv.FormatFloat(p.voltage, 'g', -1, 64)),
			client.PanelValueEditor("energy", "Beam energy (eV)", strconv.FormatFloat(p.energyEV, 'g', -1, 64)),
			client.PanelValueEditor("rays", "Number of rays", strconv.Itoa(p.numRays)),
			client.PanelValueEditor("coil_current", "Coil current (A)", strconv.FormatFloat(p.coilCurrent, 'g', -1, 64)),
			client.PanelValueEditor("magnetisation", "Magnet M (A/m)", strconv.FormatFloat(p.magnetisation, 'g', -1, 64)),
			client.PanelValueEditor("permeability", "Iron μr", strconv.FormatFloat(p.permeability, 'g', -1, 64)),
			client.PanelValueEditor("fast_trace", "Fast trace (axial) 0/1", boolField(p.fastTrace)),
			client.PanelSeparator(),
			client.PanelLabel("lens_hdr", "— Parametric lens (no host geometry) —"),
			client.PanelValueEditor("lens", "Lens (host/einzel/cylinder)", string(p.lens)),
			client.PanelValueEditor("lens_radius", "Bore radius (cm)", strconv.FormatFloat(p.lensRadius, 'g', -1, 64)),
			client.PanelValueEditor("lens_thickness", "Electrode thickness (cm)", strconv.FormatFloat(p.lensThickness, 'g', -1, 64)),
			client.PanelValueEditor("lens_spacing", "Electrode spacing (cm)", strconv.FormatFloat(p.lensSpacing, 'g', -1, 64)),
			client.PanelSeparator(),
			client.PanelLabel("assign_hdr", "— Assign to viewport selection —"),
			client.PanelValueEditor("assign_role", "Role (electrode/coil/magnet/iron)", p.assignRole),
			client.PanelValueEditor("assign_value", "Value (V/A/A·m⁻¹/μr)", strconv.FormatFloat(p.assignValue, 'g', -1, 64)),
			client.PanelButton("assign", "Assign to selected face's body", AssignSelectionCommandID),
			client.PanelSeparator(),
			client.PanelLabel("sweep_hdr", "— Parameter sweep (host geometry) —"),
			client.PanelValueEditor("sweep_param", "Parameter name", p.sweepParam),
			client.PanelValueEditor("sweep_start", "Start value", strconv.FormatFloat(p.sweepStart, 'g', -1, 64)),
			client.PanelValueEditor("sweep_stop", "Stop value", strconv.FormatFloat(p.sweepStop, 'g', -1, 64)),
			client.PanelValueEditor("sweep_steps", "Steps", strconv.Itoa(p.sweepSteps)),
			client.PanelButton("sweep", "Run parameter sweep (focus vs param)", ParameterSweepCommandID),
			client.PanelSeparator(),
			client.PanelButton("run", "Run Electron-Optics Study", RunStudyCommandID),
		},
	})
}

// applyPanelEdit writes one edited simulation parameter back into the engine, keyed by control id.
func (e *Engine) applyPanelEdit(controlID, value string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch controlID {
	case "voltage":
		e.params.voltage = simNum(value, e.params.voltage)
	case "energy":
		if v := simNum(value, e.params.energyEV); v > 0 {
			e.params.energyEV = v
		}
	case "rays":
		if n := int(simNum(value, float64(e.params.numRays))); n > 0 {
			e.params.numRays = n
		}
	case "coil_current":
		e.params.coilCurrent = simNum(value, e.params.coilCurrent)
	case "magnetisation":
		e.params.magnetisation = simNum(value, e.params.magnetisation)
	case "permeability":
		if v := simNum(value, e.params.permeability); v > 1 {
			e.params.permeability = v
		}
	case "fast_trace":
		e.params.fastTrace = simNum(value, 0) != 0
	case "lens":
		e.params.lens = parseLens(strings.TrimSpace(value))
	case "lens_radius":
		if r := simNum(value, e.params.lensRadius); r > 0 {
			e.params.lensRadius = r
		}
	case "lens_thickness":
		if t := simNum(value, e.params.lensThickness); t > 0 {
			e.params.lensThickness = t
		}
	case "lens_spacing":
		if s := simNum(value, e.params.lensSpacing); s > 0 {
			e.params.lensSpacing = s
		}
	case "assign_role":
		if r := strings.TrimSpace(strings.ToLower(value)); assignRoles[r] {
			e.params.assignRole = r
		}
	case "assign_value":
		e.params.assignValue = simNum(value, e.params.assignValue)
	case "sweep_param":
		e.params.sweepParam = strings.TrimSpace(value)
	case "sweep_start":
		e.params.sweepStart = simNum(value, e.params.sweepStart)
	case "sweep_stop":
		e.params.sweepStop = simNum(value, e.params.sweepStop)
	case "sweep_steps":
		if n := int(simNum(value, float64(e.params.sweepSteps))); n >= minSweepSteps {
			if n > maxSweepSteps {
				n = maxSweepSteps
			}
			e.params.sweepSteps = n
		}
	}
}

// boolField formats a boolean as the "0"/"1" the panel shows for a toggle.
func boolField(b bool) string {
	if b {
		return "1"
	}
	return "0"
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
