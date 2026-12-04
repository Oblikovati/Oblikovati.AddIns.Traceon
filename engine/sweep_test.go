// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"encoding/json"
	"math"
	"testing"

	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

func TestSweepConfigValueAt(t *testing.T) {
	cfg := sweepConfig{start: 0.3, stop: 0.6, steps: 4}
	want := []float64{0.3, 0.4, 0.5, 0.6}
	for i, w := range want {
		if got := cfg.valueAt(i); math.Abs(got-w) > 1e-12 {
			t.Errorf("valueAt(%d) = %g, want %g", i, got, w)
		}
	}
}

func TestSweepConfigExpression(t *testing.T) {
	withUnit := sweepConfig{unit: "cm"}
	if got := withUnit.expression(0.45); got != "0.45 cm" {
		t.Errorf("expression with unit = %q, want %q", got, "0.45 cm")
	}
	bare := sweepConfig{}
	if got := bare.expression(0.45); got != "0.45" {
		t.Errorf("bare expression = %q, want %q", got, "0.45")
	}
}

func TestFocusSpanIgnoresGaps(t *testing.T) {
	points := []sweepPoint{
		{value: 0, focusZ: math.NaN()},
		{value: 1, focusZ: 8.0},
		{value: 2, focusZ: 4.0},
		{value: 3, focusZ: math.Inf(1)},
	}
	lo, hi, found := focusSpan(points)
	if !found || lo != 4.0 || hi != 8.0 {
		t.Errorf("focusSpan = (%g, %g, %v), want (4, 8, true)", lo, hi, found)
	}
}

// TestSweepPlotSpecBreaksAtGapsAndConvertsToMm proves the 2D PanelPlotSpec splits line series at
// NaN gaps, converts internal cm focus coordinates to mm, and marshals cleanly to JSON.
func TestSweepPlotSpecBreaksAtGapsAndConvertsToMm(t *testing.T) {
	cfg := sweepConfig{param: "bore", unit: "mm", start: 3, stop: 7, steps: 5}
	points := []sweepPoint{
		{value: 3, focusZ: 8}, {value: 4, focusZ: 6},
		{value: 5, focusZ: math.NaN()},
		{value: 6, focusZ: 5}, {value: 7, focusZ: 4},
	}
	spec := buildSweepPlotSpec(cfg, points)
	if spec.YAxis.Unit != "mm" || spec.YAxis.Label != "Axial Focus z*" || spec.XAxis.Label != "bore" {
		t.Fatalf("axes = (%+v, %+v)", spec.XAxis, spec.YAxis)
	}
	assertSweepSeriesShape(t, spec.Series)
	if _, err := json.Marshal(spec); err != nil {
		t.Fatalf("PanelPlotSpec failed JSON marshal: %v", err)
	}
}

func assertSweepSeriesShape(t *testing.T, series []wire.PlotSeriesSpec) {
	t.Helper()
	lineCount, scatterCount := 0, 0
	for _, s := range series {
		if s.Kind == types.PlotSeriesLine {
			lineCount++
		}
		if s.Kind == types.PlotSeriesScatter {
			scatterCount++
			if len(s.Y) != 4 || s.Y[0] != 80 || s.Y[3] != 40 {
				t.Errorf("scatter Y (mm) = %v, want [80 60 50 40]", s.Y)
			}
		}
	}
	if lineCount != 2 || scatterCount != 1 {
		t.Errorf("series counts = (%d lines, %d scatter), want (2, 1)", lineCount, scatterCount)
	}
}

// sweepFakeHost is a cylinder fake wired with a host parameter "bore" = 0.3 cm (displayed 3 mm).
func sweepFakeHost() *fakeHost {
	h := cylinderHost()
	h.paramExpr = "0.3 cm"
	h.paramUnit = "mm"
	h.paramValue = "3 mm"
	h.paramList = []wire.ParameterInfo{{Name: "bore", Kind: "user", Expression: "0.3 cm", Value: "3 mm"}}
	return h
}

// TestRunSweepRestoresParameter runs a full sweep and asserts it sampled every step, pushed a
// Bottom Dock 2D PanelPlot window (with zero 3D plot lines!), and restored the swept parameter.
func TestRunSweepRestoresParameter(t *testing.T) {
	h := sweepFakeHost()
	e := NewEngine(h)
	e.params.sweepParam, e.params.sweepStart, e.params.sweepStop, e.params.sweepSteps = "bore", 0.3, 0.6, 4

	msg, err := e.runSweep()
	if err != nil || msg == "" {
		t.Fatalf("runSweep = (%q, %v)", msg, err)
	}
	if len(h.paramSets) != 5 || h.paramSets[4].Expression != "0.3 cm" {
		t.Fatalf("parameter sets = %+v, want 5 calls ending with restore 0.3 cm", h.paramSets)
	}
	assertSweepPlotWindowNo3DLines(t, h)
}

func assertSweepPlotWindowNo3DLines(t *testing.T, h *fakeHost) {
	t.Helper()
	if h.sawCall(wire.MethodClientGraphicsSet) {
		t.Error("sweep must not push 3D wireframe plot lines via clientGraphics.set")
	}
	win, ok := h.windows[TraceonSweepWindowID]
	if !ok || win.Dock != types.DockBottom || !win.Visible {
		t.Fatalf("sweep dockable window missing or not docked bottom/visible: %+v", win)
	}
	if len(win.Controls) != 1 || win.Controls[0].Kind != types.PanelPlot || win.Controls[0].Plot == nil {
		t.Fatalf("expected 2D PanelPlot control in sweep window, got %+v", win.Controls)
	}
}

// TestRunSweepNeedsHostGeometry refuses a sweep in parametric-lens mode (no host parameter to vary).
func TestRunSweepNeedsHostGeometry(t *testing.T) {
	h := sweepFakeHost()
	e := NewEngine(h)
	e.params.lens = lensEinzel
	e.params.sweepParam = "bore"
	e.params.sweepStop = 0.6
	msg, err := e.runSweep()
	if err != nil {
		t.Fatalf("runSweep: %v", err)
	}
	if msg == "" || h.sawCall(wire.MethodParametersSet) {
		t.Errorf("parametric-lens sweep should be refused without touching parameters; msg=%q", msg)
	}
}

// TestRunSweepAutoPicksParameter runs with no panel name or range: it should auto-select the
// model's user parameter and default the range to ±50 % of its current value (3 mm → [1.5, 4.5]).
func TestRunSweepAutoPicksParameter(t *testing.T) {
	h := sweepFakeHost()
	e := NewEngine(h)
	msg, err := e.runSweep()
	if err != nil {
		t.Fatalf("runSweep: %v", err)
	}
	if !h.sawCall(wire.MethodParametersList) {
		t.Error("expected the sweep to auto-pick a parameter via parameters.list")
	}
	first := h.paramSets[0].Expression
	if first != "1.5 mm" {
		t.Errorf("default range should start at 50%% of 3 mm = 1.5 mm; first set = %q", first)
	}
	if last := h.paramSets[len(h.paramSets)-1].Expression; last != "0.3 cm" {
		t.Errorf("parameter not restored: last set = %q", last)
	}
	if msg == "" {
		t.Error("expected a summary")
	}
}

// TestRunSweepRejectsNoParameter reports a friendly message when the model has no user parameter
// to sweep, without erroring or mutating the model.
func TestRunSweepRejectsNoParameter(t *testing.T) {
	h := cylinderHost()
	e := NewEngine(h)
	msg, err := e.runSweep()
	if err != nil {
		t.Fatalf("runSweep: %v", err)
	}
	if msg == "" || h.sawCall(wire.MethodParametersSet) {
		t.Errorf("a model with no parameter should be rejected without setting parameters; msg=%q", msg)
	}
}
