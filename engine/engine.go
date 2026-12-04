// SPDX-License-Identifier: MPL-2.0

// Package engine is the host-facing core of the Traceon electron-optics add-in: it turns a
// host body into a radially-symmetric BEM study (section → solve → trace → render) using
// only the Apache-2.0 oblikovati.org/api client and the pure-Go numerics in ../core. The
// cgo c-shared shell (../export.go) owns the C ABI; this package owns the study pipeline and
// stays cgo-free so it unit-tests on every platform.
package engine

import (
	"encoding/json"
	"fmt"
	"math"
	"sync"

	"oblikovati.org/api/client"
	"oblikovati.org/api/wire"
)

// HostCaller is the transport the engine talks to the host through — exactly the
// api/client Caller contract, supplied by the cgo shell at Activate (or a fake in tests).
type HostCaller interface {
	Call(method string, req []byte) ([]byte, error)
}

// studyParams are the user-editable simulation parameters (set from the dockable inspector).
type studyParams struct {
	voltage       float64 // potential biasing the central electrode (volts)
	energyEV      float64 // initial kinetic energy of the traced beam (eV)
	numRays       int     // number of parallel rays launched
	coilCurrent   float64 // default current for coil bodies (amperes)
	magnetisation float64 // default axial magnetisation for magnet bodies (A/m)
	permeability  float64 // default relative permeability for iron bodies
	fastTrace     bool    // trace through the fast axial-series interpolation of the field

	// Parametric-lens definition: when lens != lensHost the study ignores host geometry and
	// builds the electrodes from core/geometry (dimensions in cm).
	lens          paramLens
	lensRadius    float64
	lensThickness float64
	lensSpacing   float64

	// Face excitation assignment: role + value + picked face refs from the inspector.
	assignRefs  []string
	assignRole  string
	assignValue float64

	// Parameter sweep: vary host model parameter sweepParam linearly over [sweepStart, sweepStop].
	sweepParam string
	sweepStart float64
	sweepStop  float64
	sweepSteps int
}

func defaultParams() studyParams {
	return studyParams{
		voltage: 1000, energyEV: 1000, numRays: 7, coilCurrent: 1000, magnetisation: 1e6, permeability: 1000,
		lens: lensHost, lensRadius: 0.3, lensThickness: 0.5, lensSpacing: 0.5,
		assignRole: "electrode", assignValue: 1000,
		sweepSteps: 9,
	}
}

// Engine runs electron-optics studies against a live host.
type Engine struct {
	host HostCaller
	api  *client.Client

	mu      sync.Mutex // guards params, running, and cache
	params  studyParams
	running bool      // a study is in flight (coalesces overlapping command triggers)
	cache   *bemCache // last solved BEM field, reused when geometry + excitations are unchanged
}

// NewEngine binds the engine to the host transport with default simulation parameters.
//
//	eng := engine.NewEngine(caller)
func NewEngine(host HostCaller) *Engine {
	return &Engine{host: host, api: client.New(host), params: defaultParams()}
}

// Core study, preset, excitation, and parameter-sweep command IDs preserved for automation and MCP callers.
const (
	RunStudyCommandID        = "Traceon.RunStudy"
	EinzelLensCommandID      = "Traceon.RunEinzelLens"
	CylinderLensCommandID    = "Traceon.RunCylinderLens"
	AssignSelectionCommandID = "Traceon.AssignSelection"
	ParameterSweepCommandID  = "Traceon.RunParameterSweep"
)

func lensForCommand(id string) (paramLens, bool) {
	switch id {
	case EinzelLensCommandID:
		return lensEinzel, true
	case CylinderLensCommandID:
		return lensCylinder, true
	default:
		return lensHost, false
	}
}

func studySummary(res *StudyResult) string {
	s := fmt.Sprintf("Traceon: %d electrode(s), %d coil(s), %d magnet(s), %d iron, %d elements, %d rays",
		res.ElectrodeCount, res.CoilCount, res.MagnetCount, res.IronCount, res.ElementCount, res.RayCount)
	if res.DielectricCount > 0 {
		s += fmt.Sprintf(", %d dielectric(s)", res.DielectricCount)
	}
	if !math.IsNaN(res.FocusZ) {
		s += fmt.Sprintf(" — focus z = %.3f cm", res.FocusZ)
	}
	for _, w := range res.Warnings {
		s += " [warning: " + w + "]"
	}
	return s
}

// Setup registers the Parallel Environment, causal ribbon commands, Right Dock inspector, and
// Bottom Dock 2D sweep plot window. Must run off the host's session goroutine.
//
//	err := eng.Setup()
func (e *Engine) Setup() error {
	if err := e.RegisterEnvironment(); err != nil {
		return err
	}
	if err := e.RegisterCommands(); err != nil {
		return err
	}
	if _, err := e.ShowPanel(); err != nil {
		return err
	}
	_, err := e.initSweepWindow()
	return err
}

// Notify dispatches host events without making blocking host calls on the session goroutine.
//
//	eng.Notify(eventJSON)
func (e *Engine) Notify(ev []byte) {
	var hdr struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(ev, &hdr) != nil {
		return
	}
	switch hdr.Type {
	case wire.EventCommandStarted:
		e.handleCommandStartedEvent(ev)
	case wire.EventPanelValueChanged:
		e.handlePanelValueEvent(ev)
	case wire.EventPanelReferencesChanged:
		e.handlePanelReferencesEvent(ev)
	}
}

func (e *Engine) handleCommandStartedEvent(ev []byte) {
	var c struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(ev, &c) != nil {
		return
	}
	if lens, ok := lensForCommand(c.Command); ok {
		e.selectPresetAndLaunch(lens)
		return
	}
	e.dispatchWorkbenchCommand(c.Command)
}

func (e *Engine) selectPresetAndLaunch(lens paramLens) {
	e.mu.Lock()
	if !e.running {
		e.params.lens = lens
	}
	e.mu.Unlock()
	e.launchStudy()
}

func (e *Engine) dispatchWorkbenchCommand(commandID string) {
	switch commandID {
	case RunStudyCommandID:
		e.launchStudy()
	case AssignSelectionCommandID:
		e.launchAssign()
	case ParameterSweepCommandID:
		e.launchSweep()
	case OpticsInspectorCommandID:
		go e.showInspectorWindow()
	case FinishOpticsCommandID:
		go e.exitWorkbench()
	case ResetStudyParamsCommandID:
		go e.resetInspectorParams()
	}
}

func (e *Engine) handlePanelValueEvent(ev []byte) {
	var p struct {
		WindowId  string `json:"windowId"`
		ControlId string `json:"controlId"`
		Value     string `json:"value"`
	}
	if json.Unmarshal(ev, &p) == nil && p.WindowId == TraceonPanelID {
		e.applyPanelEdit(p.ControlId, p.Value)
	}
}

func (e *Engine) handlePanelReferencesEvent(ev []byte) {
	var r wire.PanelReferencesChangedEvent
	if json.Unmarshal(ev, &r) == nil && r.WindowId == TraceonPanelID && r.ControlId == "assign_faces" {
		e.applyPanelReferences(r.Refs)
	}
}

func (e *Engine) showInspectorWindow() {
	_, _ = e.api.DockableWindows().SetVisible(TraceonPanelID, true)
}

func (e *Engine) exitWorkbench() {
	_, _ = e.api.UI().ExitParallelEnvironment()
}

func (e *Engine) resetInspectorParams() {
	e.mu.Lock()
	e.params = defaultParams()
	e.mu.Unlock()
	_, _ = e.ShowPanel()
}

func (e *Engine) launchExclusive(errPrefix string, work func() (string, error)) {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return
	}
	e.running = true
	e.mu.Unlock()
	go func() {
		defer func() {
			e.mu.Lock()
			e.running = false
			e.mu.Unlock()
		}()
		msg, err := work()
		if err != nil {
			_, _ = e.api.Status().SetText(errPrefix + err.Error())
			return
		}
		_, _ = e.api.Status().SetText(msg)
	}()
}

func (e *Engine) launchStudy() {
	e.launchExclusive("Traceon study failed: ", func() (string, error) {
		res, err := e.RunStudy(0)
		if err != nil {
			return "", err
		}
		return studySummary(res), nil
	})
}

func (e *Engine) launchAssign() {
	e.launchExclusive("Traceon assign failed: ", e.assignToSelection)
}

func (e *Engine) launchSweep() {
	e.launchExclusive("Traceon sweep failed: ", e.runSweep)
}
