// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

func (h *fakeHost) handleUICall(method string, req []byte) ([]byte, bool, error) {
	switch method {
	case wire.MethodUIRegisterParallelEnvironment:
		var a wire.RegisterParallelEnvironmentArgs
		_ = json.Unmarshal(req, &a)
		h.envSpec = a.Environment
		out, err := json.Marshal(wire.OKResult{OK: true})
		return out, true, err
	}
	return h.handleCommandAndDockCalls(method, req)
}

func (h *fakeHost) handleCommandAndDockCalls(method string, req []byte) ([]byte, bool, error) {
	switch method {
	case wire.MethodCommandsCreate:
		var c wire.CreateCommandArgs
		_ = json.Unmarshal(req, &c)
		h.commands = append(h.commands, c)
		out, err := json.Marshal(wire.OKResult{OK: true})
		return out, true, err
	case wire.MethodDockableWindowsSet:
		var w wire.SetDockableWindowArgs
		_ = json.Unmarshal(req, &w)
		if h.windows == nil {
			h.windows = map[string]wire.DockableWindowSpec{}
		}
		h.windows[w.Window.ID] = w.Window
		out, err := json.Marshal(wire.OKResult{OK: true})
		return out, true, err
	}
	return h.handleVisibilityAndLegendCalls(method, req)
}

func (h *fakeHost) handleVisibilityAndLegendCalls(method string, req []byte) ([]byte, bool, error) {
	switch method {
	case wire.MethodDockableWindowsSetVisible:
		var v wire.SetDockableWindowVisibleArgs
		_ = json.Unmarshal(req, &v)
		if h.visibleSet == nil {
			h.visibleSet = map[string]bool{}
		}
		h.visibleSet[v.ID] = v.Visible
		out, err := json.Marshal(wire.OKResult{OK: true})
		return out, true, err
	case wire.MethodClientGraphicsSetLegend:
		var l wire.SetViewportLegendArgs
		_ = json.Unmarshal(req, &l)
		h.lastLegend = l.Legend
		out, err := json.Marshal(wire.OKResult{OK: true})
		return out, true, err
	}
	return h.handleStatusCalls(method, req)
}

func (h *fakeHost) handleStatusCalls(method string, req []byte) ([]byte, bool, error) {
	if method != wire.MethodStatusSetText {
		return nil, false, nil
	}
	var s struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(req, &s)
	h.lastStatus = s.Text
	out, err := json.Marshal(wire.OKResult{OK: true})
	return out, true, err
}

func TestSetupRegistersParallelEnvironmentAndLayout(t *testing.T) {
	h := &fakeHost{}
	if err := NewEngine(h).Setup(); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	env := h.envSpec
	if env.ID != TraceonEnvironmentID || env.DisplayName != "Electron Optics" || env.ExitLabel != "Finish Optics" {
		t.Fatalf("EnvironmentSpec = %+v", env)
	}
	if len(env.Ribbons) != 2 || env.Ribbons[0] != types.PartRibbon || env.Ribbons[1] != types.AssemblyRibbon {
		t.Fatalf("EnvironmentSpec.Ribbons = %v, want [Part Assembly]", env.Ribbons)
	}
	assertWorkspaceLayout(t, env.Layout)
}

func assertWorkspaceLayout(t *testing.T, layout *wire.WorkspaceLayoutSpec) {
	t.Helper()
	if layout == nil || layout.RightWidthPx != 310 {
		t.Fatalf("WorkspaceLayoutSpec = %+v, want RightWidthPx 310", layout)
	}
	if len(layout.RightWindowIDs) != 1 || layout.RightWindowIDs[0] != TraceonPanelID {
		t.Fatalf("RightWindowIDs = %v, want [%s]", layout.RightWindowIDs, TraceonPanelID)
	}
	if len(layout.BottomWindowIDs) != 1 || layout.BottomWindowIDs[0] != TraceonSweepWindowID {
		t.Fatalf("BottomWindowIDs = %v, want [%s]", layout.BottomWindowIDs, TraceonSweepWindowID)
	}
}

func TestCausalRibbonAndPopupFlyoutCommands(t *testing.T) {
	h := &fakeHost{}
	if err := NewEngine(h).Setup(); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	byID := map[string]wire.CreateCommandArgs{}
	for _, c := range h.commands {
		byID[c.ID] = c
	}
	assertRibbonCommand(t, byID, RunStudyCommandID, "Study", types.LargeIconButton)
	assertRibbonCommand(t, byID, PresetLensCommandID, "Study", types.LargeIconButton)
	assertRibbonCommand(t, byID, AssignSelectionCommandID, "Excitation", types.LargeIconButton)
	assertRibbonCommand(t, byID, ParameterSweepCommandID, "Optimization", types.LargeIconButton)
	assertRibbonCommand(t, byID, OpticsInspectorCommandID, "Windows", types.SmallIconButton)
	assertRibbonCommand(t, byID, FinishOpticsCommandID, "Exit", types.LargeIconButton)
	assertPresetFlyoutAndHiddenActions(t, byID)
}

func assertPresetFlyoutAndHiddenActions(t *testing.T, byID map[string]wire.CreateCommandArgs) {
	t.Helper()
	preset := byID[PresetLensCommandID]
	if preset.Kind != types.PopupControl || len(preset.Items) != 2 ||
		preset.Items[0] != EinzelLensCommandID || preset.Items[1] != CylinderLensCommandID {
		t.Fatalf("PresetLens flyout = %+v", preset)
	}
	if byID[EinzelLensCommandID].Placement != types.PlacementPopupItem ||
		byID[CylinderLensCommandID].Placement != types.PlacementPopupItem {
		t.Fatalf("preset items must have PlacementPopupItem")
	}
	if byID[ResetStudyParamsCommandID].Placement != types.PlacementPanelAction {
		t.Fatalf("ResetStudyParams must have PlacementPanelAction")
	}
}

func assertRibbonCommand(t *testing.T, byID map[string]wire.CreateCommandArgs, id, category string, style types.ButtonStyle) {
	t.Helper()
	cmd, ok := byID[id]
	if !ok {
		t.Fatalf("missing registered command %q", id)
	}
	if cmd.Tab != TraceonTabName || cmd.Category != category || cmd.ButtonStyle != style || cmd.Placement != types.PlacementRibbon {
		t.Errorf("command %q = (tab=%q, cat=%q, style=%v, place=%v)", id, cmd.Tab, cmd.Category, cmd.ButtonStyle, cmd.Placement)
	}
	if cmd.EnvironmentID != TraceonEnvironmentID || len(cmd.Ribbons) != 2 || cmd.IconSVG == "" {
		t.Errorf("command %q missing EnvironmentID/Ribbons/IconSVG: %+v", id, cmd)
	}
}

func TestInspectorAccordionsUnitsCheckBoxDropdownAndFooter(t *testing.T) {
	h := &fakeHost{}
	if err := NewEngine(h).Setup(); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	insp, ok := h.windows[TraceonPanelID]
	if !ok {
		t.Fatal("missing Optics Inspector window")
	}
	assertInspectorChrome(t, insp)
	assertInspectorAccordions(t, insp.Controls)
	assertInspectorLeafWidgets(t, insp.Controls)
}

func assertInspectorChrome(t *testing.T, insp wire.DockableWindowSpec) {
	t.Helper()
	if insp.Visible || insp.Dock != types.DockRight || insp.Placement == nil ||
		insp.Placement.Startup != types.StartupWithEnvironment || insp.Placement.PreferredWidth != 310 {
		t.Fatalf("inspector placement = %+v (visible=%v)", insp.Placement, insp.Visible)
	}
	if insp.Footer == nil || insp.Footer.PrimaryCommandID != RunStudyCommandID ||
		insp.Footer.SecondaryCommandID != ResetStudyParamsCommandID {
		t.Fatalf("inspector footer = %+v", insp.Footer)
	}
}

func assertInspectorAccordions(t *testing.T, controls []wire.PanelControlSpec) {
	t.Helper()
	wantGroups := []string{"Beam & Solver", "Parametric Lens", "Face Excitation", "Parameter Sweep"}
	if len(controls) != len(wantGroups) {
		t.Fatalf("inspector group count = %d, want %d", len(controls), len(wantGroups))
	}
	for i, title := range wantGroups {
		if controls[i].Kind != types.PanelAccordion || controls[i].Title != title {
			t.Errorf("group[%d] = (%v, %q), want accordion %q", i, controls[i].Kind, controls[i].Title, title)
		}
	}
}

func assertInspectorLeafWidgets(t *testing.T, groups []wire.PanelControlSpec) {
	t.Helper()
	byID := flattenControlsByID(groups)
	if byID["fast_trace"].Kind != types.PanelCheckBox || byID["fast_trace"].Value != "false" {
		t.Errorf("fast_trace = %+v, want PanelCheckBox false", byID["fast_trace"])
	}
	if byID["assign_role"].Kind != types.PanelDropdown || strings.Join(byID["assign_role"].Options, ",") != "Electrode,Coil,Magnet,Iron" {
		t.Errorf("assign_role = %+v, want PanelDropdown [Electrode,Coil,Magnet,Iron]", byID["assign_role"])
	}
	if byID["assign_faces"].Kind != types.PanelReferenceList || len(byID["assign_faces"].Accepts) != 1 || byID["assign_faces"].Accepts[0] != "face" {
		t.Errorf("assign_faces = %+v, want PanelReferenceList accepting face", byID["assign_faces"])
	}
	assertControlUnits(t, byID)
}

func flattenControlsByID(groups []wire.PanelControlSpec) map[string]wire.PanelControlSpec {
	byID := map[string]wire.PanelControlSpec{}
	for _, g := range groups {
		for _, ch := range g.Children {
			byID[ch.ID] = ch
		}
	}
	return byID
}

func assertControlUnits(t *testing.T, byID map[string]wire.PanelControlSpec) {
	t.Helper()
	wantUnits := map[string]string{
		"voltage": "V", "energy": "eV", "coil_current": "A", "magnetisation": "A/m",
		"lens_radius": "mm", "lens_thickness": "mm", "lens_spacing": "mm", "assign_value": "V",
	}
	for id, unit := range wantUnits {
		if byID[id].Unit != unit {
			t.Errorf("control %q Unit = %q, want %q", id, byID[id].Unit, unit)
		}
	}
}

func TestPanelCheckBoxDropdownAndReferenceListEdits(t *testing.T) {
	h := selectionHost()
	h.selRefs = nil
	e := NewEngine(h)
	notifyPanelValue(e, "fast_trace", "true")
	notifyPanelValue(e, "assign_role", "Magnet")
	notifyPanelValue(e, "assign_value", "8e5")
	notifyPanelValue(e, "lens", "Two-Cylinder Lens")
	notifyPanelValue(e, "lens_radius", "0.005 m")
	notifyFaceReference(e, "\x03Revolution1:wall#1")

	if !e.params.fastTrace || e.params.assignRole != "magnet" || e.params.lens != lensCylinder || e.params.lensRadius != 0.5 {
		t.Fatalf("unexpected params after edits: %+v", e.params)
	}
	if roleUnit("coil") != "A" || roleUnit("magnet") != "A/m" || roleUnit("iron") != "" {
		t.Fatal("roleUnit mismatch")
	}
	if msg, err := e.assignToSelection(); err != nil || !strings.Contains(msg, "magnet") {
		t.Fatalf("assignToSelection via PanelReferenceList = (%q, %v)", msg, err)
	}
}

func notifyPanelValue(e *Engine, controlID, value string) {
	ev, _ := json.Marshal(map[string]string{
		"type": wire.EventPanelValueChanged, "windowId": TraceonPanelID, "controlId": controlID, "value": value,
	})
	e.Notify(ev)
}

func notifyFaceReference(e *Engine, rawFace string) {
	ref := "face/" + base64.RawURLEncoding.EncodeToString([]byte(rawFace))
	ev, _ := json.Marshal(wire.PanelReferencesChangedEvent{
		Type: wire.EventPanelReferencesChanged, WindowId: TraceonPanelID, ControlId: "assign_faces", Refs: []string{ref},
	})
	e.Notify(ev)
}

func TestViewportLegendForPotentialAndMagneticStudies(t *testing.T) {
	elecHost := cylinderHost()
	if _, err := NewEngine(elecHost).RunStudy(0); err != nil {
		t.Fatalf("electrostatic RunStudy: %v", err)
	}
	assertPotentialLegend(t, elecHost)

	magHost := ringHost()
	if _, err := NewEngine(magHost).RunStudy(0); err != nil {
		t.Fatalf("magnetostatic RunStudy: %v", err)
	}
	mleg := magHost.lastLegend
	if mleg.Title != "Magnetic Flux |B|" || mleg.Unit != "T" || mleg.MapperName != types.ColormapViridis || mleg.Placement != types.LegendLowerRight {
		t.Fatalf("magnetostatic legend = %+v", mleg)
	}
}

func assertPotentialLegend(t *testing.T, h *fakeHost) {
	t.Helper()
	if !h.sawCall(wire.MethodClientGraphicsSetLegend) {
		t.Fatal("expected SetLegend call for electrostatic study")
	}
	leg := h.lastLegend
	if leg.Title != "Potential φ" || leg.Unit != "V" || leg.MapperName != types.ColormapCoolWarm || leg.Placement != types.LegendLowerRight {
		t.Fatalf("electrostatic legend = %+v", leg)
	}
	if leg.Min != -leg.Max || leg.Max <= 0 {
		t.Fatalf("expected symmetric ±peak potential legend, got [%g, %g]", leg.Min, leg.Max)
	}
}

func TestWorkbenchWindowExitAndResetCommands(t *testing.T) {
	h := sweepFakeHost()
	e := NewEngine(h)
	e.applyPanelEdit("voltage", "4500")
	for _, cmd := range []string{OpticsInspectorCommandID, FinishOpticsCommandID, ResetStudyParamsCommandID} {
		ev, _ := json.Marshal(map[string]string{"type": wire.EventCommandStarted, "command": cmd})
		e.Notify(ev)
	}
	waitForCalls(h, wire.MethodDockableWindowsSetVisible, wire.MethodUIExitParallelEnvironment, wire.MethodDockableWindowsSet)
	assertWorkbenchCommandEffects(t, h, e)
}

func waitForCalls(h *fakeHost, methods ...string) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		allDone := true
		for _, m := range methods {
			if !h.sawCall(m) {
				allDone = false
			}
		}
		if allDone {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertWorkbenchCommandEffects(t *testing.T, h *fakeHost, e *Engine) {
	t.Helper()
	if !h.sawCall(wire.MethodUIExitParallelEnvironment) {
		t.Error("FinishOpticsCommandID did not call ExitParallelEnvironment")
	}
	h.mu.Lock()
	vis := h.visibleSet[TraceonPanelID]
	h.mu.Unlock()
	if !vis {
		t.Error("OpticsInspectorCommandID did not set TraceonPanelID visible")
	}
	e.mu.Lock()
	v := e.params.voltage
	e.mu.Unlock()
	if v != 1000 {
		t.Errorf("ResetStudyParamsCommandID did not restore default voltage: got %g", v)
	}
}

func TestSetupPropagatesHostErrors(t *testing.T) {
	for _, failMethod := range []string{
		wire.MethodUIRegisterParallelEnvironment,
		wire.MethodCommandsCreate,
		wire.MethodDockableWindowsSet,
	} {
		h := &fakeHost{failOn: failMethod}
		if err := NewEngine(h).Setup(); err == nil {
			t.Errorf("Setup succeeded despite forced failure on %s", failMethod)
		}
	}
}
