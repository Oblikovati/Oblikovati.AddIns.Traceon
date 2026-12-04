// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"fmt"
	"math"

	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

// TraceonSweepWindowID is the Bottom Dock 2D chart window displaying parameter-sweep curves.
const (
	TraceonSweepWindowID         = "com.oblikovati.traceon.sweep"
	SweepPlotControlID           = "sweep_focus_plot"
	sweepWindowPreferredHeightPx = 220
	sweepPlotHeightPx            = 180
)

func (e *Engine) initSweepWindow() (wire.OKResult, error) {
	return e.api.DockableWindows().Set(sweepWindowSpec(emptySweepPlotSpec(), false))
}

func (e *Engine) pushSweepPlot(cfg sweepConfig, points []sweepPoint) error {
	plot := buildSweepPlotSpec(cfg, points)
	_, err := e.api.DockableWindows().Set(sweepWindowSpec(plot, true))
	return err
}

func sweepWindowSpec(plot wire.PanelPlotSpec, visible bool) wire.DockableWindowSpec {
	return wire.DockableWindowSpec{
		ID:        TraceonSweepWindowID,
		Title:     "Parameter Sweep — Axial Focus",
		IconSVG:   IconParamSweep32,
		Dock:      types.DockBottom,
		Visible:   visible,
		Placement: sweepPlacementSpec(),
		Controls: []wire.PanelControlSpec{{
			Kind: types.PanelPlot,
			ID:   SweepPlotControlID,
			Plot: &plot,
		}},
	}
}

func sweepPlacementSpec() *wire.DockPlacementSpec {
	return &wire.DockPlacementSpec{
		Slot:            types.DockBottom,
		PreferredHeight: sweepWindowPreferredHeightPx,
		MinHeight:       160,
		MaxHeight:       320,
		Startup:         types.StartupOnDemand,
		EnvironmentID:   TraceonEnvironmentID,
	}
}

func emptySweepPlotSpec() wire.PanelPlotSpec {
	return wire.PanelPlotSpec{
		Title:       "Axial Focus vs Swept Parameter",
		XAxis:       wire.PlotAxisSpec{Label: "Parameter", Scale: types.PlotScaleLinear},
		YAxis:       wire.PlotAxisSpec{Label: "Axial Focus z*", Unit: "mm", Scale: types.PlotScaleLinear},
		HeightPx:    sweepPlotHeightPx,
		AllowExport: true,
	}
}

func buildSweepPlotSpec(cfg sweepConfig, points []sweepPoint) wire.PanelPlotSpec {
	xMin := math.Min(cfg.start, cfg.stop)
	xMax := math.Max(cfg.start, cfg.stop)
	series := sweepPlotSeries(points)
	title := fmt.Sprintf("Axial Focus z* vs %s", cfg.param)
	if len(series) == 0 {
		title += " (no axis crossing)"
	}
	return wire.PanelPlotSpec{
		Title:       title,
		XAxis:       wire.PlotAxisSpec{Label: cfg.param, Unit: cfg.unit, Scale: types.PlotScaleLinear, Min: &xMin, Max: &xMax},
		YAxis:       wire.PlotAxisSpec{Label: "Axial Focus z*", Unit: "mm", Scale: types.PlotScaleLinear},
		Series:      series,
		HeightPx:    sweepPlotHeightPx,
		AllowExport: true,
	}
}

func sweepPlotSeries(points []sweepPoint) []wire.PlotSeriesSpec {
	lines := contiguousFocusLineSeries(points)
	scatter, ok := focusSampleScatterSeries(points)
	if !ok {
		return nil
	}
	return append(lines, scatter)
}

func contiguousFocusLineSeries(points []sweepPoint) []wire.PlotSeriesSpec {
	var series []wire.PlotSeriesSpec
	var xs, ys []float64
	for _, p := range points {
		if isGap(p.focusZ) {
			series = appendFocusLineSegment(series, xs, ys)
			xs, ys = nil, nil
			continue
		}
		xs = append(xs, p.value)
		ys = append(ys, p.focusZ*cmToMm)
	}
	return appendFocusLineSegment(series, xs, ys)
}

func appendFocusLineSegment(series []wire.PlotSeriesSpec, xs, ys []float64) []wire.PlotSeriesSpec {
	if len(xs) < 2 {
		return series
	}
	return append(series, wire.PlotSeriesSpec{
		ID:    fmt.Sprintf("focus_curve_%d", len(series)),
		Label: "Axial Focus z*",
		Kind:  types.PlotSeriesLine,
		X:     xs,
		Y:     ys,
	})
}

func focusSampleScatterSeries(points []sweepPoint) (wire.PlotSeriesSpec, bool) {
	var xs, ys []float64
	for _, p := range points {
		if isGap(p.focusZ) {
			continue
		}
		xs = append(xs, p.value)
		ys = append(ys, p.focusZ*cmToMm)
	}
	if len(xs) == 0 {
		return wire.PlotSeriesSpec{}, false
	}
	return wire.PlotSeriesSpec{
		ID: "focus_samples", Label: "Focused Samples", Kind: types.PlotSeriesScatter, X: xs, Y: ys,
	}, true
}

func isGap(focusZ float64) bool {
	return math.IsNaN(focusZ) || math.IsInf(focusZ, 0)
}
