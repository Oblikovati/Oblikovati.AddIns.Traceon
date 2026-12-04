// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"math"

	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
	"oblikovati.org/traceon/core/constants"
	"oblikovati.org/traceon/core/field"
	"oblikovati.org/traceon/core/geom2d"
	"oblikovati.org/traceon/core/geom3d"
	"oblikovati.org/traceon/core/tracing"
)

// Viewport overlay and 2D scalar HUD colorbar identifiers.
const (
	graphicsClientID = "com.oblikovati.traceon.study"
	TraceonLegendID  = "com.oblikovati.traceon.legend"
	potentialGrid    = 40
)

// worldFromEngine maps an engine-frame point (optical axis +Z) to the host world frame (revolution
// axis +Y) via a right-handed rotation (det = +1) that preserves 3D magnetic-ray chirality.
func worldFromEngine(x, y, z float64) (float64, float64, float64) {
	return x, z, -y
}

func appendWorld(coords []float64, x, y, z float64) []float64 {
	wx, wy, wz := worldFromEngine(x, y, z)
	return append(coords, wx, wy, wz)
}

func renderNodes(electrodes []electrode, dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron, bem field.FieldRadialBEM, rays [][]tracing.State) []wire.GraphicsNode {
	nodes := fieldAndElectrodeNodes(electrodes, dielectrics, coils, magnets, irons, bem)
	nodes = append(nodes, domainOutlineNodes(dielectrics, coils, magnets, irons)...)
	return append(nodes, trajectoryNodes(rays)...)
}

func fieldAndElectrodeNodes(electrodes []electrode, dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron, bem field.FieldRadialBEM) []wire.GraphicsNode {
	if len(electrodes) > 0 {
		return []wire.GraphicsNode{potentialNode(electrodes, bem), electrodeNode(electrodes)}
	}
	if len(coils)+len(magnets)+len(irons) > 0 {
		rMaxCm, zMinCm, zMaxCm := studyExtent(electrodes, dielectrics, coils, magnets, irons)
		return []wire.GraphicsNode{magneticFieldNode(rMaxCm, zMinCm, zMaxCm, bem)}
	}
	return nil
}

func domainOutlineNodes(dielectrics []dielectric, coils []coil, magnets []magnet, irons []iron) []wire.GraphicsNode {
	var nodes []wire.GraphicsNode
	if lines, ok := dielectricNode(dielectrics); ok {
		nodes = append(nodes, outlineNode("traceon.dielectrics", lines, types.OverlayRoleSupport, []float32{0.2, 0.75, 0.85, 1}))
	}
	if lines, ok := coilNode(coils); ok {
		nodes = append(nodes, outlineNode("traceon.coils", lines, types.OverlayRoleLoad, []float32{0.85, 0.45, 0.2, 1}))
	}
	if lines, ok := magnetNode(magnets); ok {
		nodes = append(nodes, outlineNode("traceon.magnets", lines, types.OverlayRoleDomain, []float32{0.6, 0.3, 0.8, 1}))
	}
	if lines, ok := ironNode(irons); ok {
		nodes = append(nodes, outlineNode("traceon.iron", lines, types.OverlayRoleStock, []float32{0.5, 0.55, 0.6, 1}))
	}
	return nodes
}

func dielectricNode(dielectrics []dielectric) (graphicsLines, bool) {
	return profilesNode(func(yield func(*profile)) {
		for _, d := range dielectrics {
			yield(d.prof)
		}
	})
}

func outlineNode(id string, lines graphicsLines, role types.OverlayColorRole, color []float32) wire.GraphicsNode {
	return wire.GraphicsNode{Id: id, Primitives: []wire.GraphicsPrimitive{{
		Kind: string(types.GraphicsLines), Coordinates: lines.coords, Indices: lines.indices,
		ColorRole: role, Color: color, OnTop: true,
	}}}
}

func (e *Engine) pushGraphics(nodes []wire.GraphicsNode) error {
	_, err := e.api.Graphics().Set(wire.SetClientGraphicsArgs{
		ClientId: graphicsClientID,
		Lane:     string(types.GraphicsLanePersistent),
		Nodes:    nodes,
	})
	if err != nil {
		return err
	}
	if legend, ok := legendForNodes(nodes); ok {
		_, err = e.api.Graphics().SetLegend(legend)
	}
	return err
}

func electrodeNode(electrodes []electrode) wire.GraphicsNode {
	var lines graphicsLines
	for _, el := range electrodes {
		for _, loop := range el.prof.loops {
			for i := 0; i+1 < len(loop); i++ {
				lines.add(loop[i], loop[i+1])
			}
		}
	}
	return outlineNode("traceon.electrode", lines, types.OverlayRoleDomain, []float32{1, 0.85, 0.2, 1})
}

func trajectoryNodes(rays [][]tracing.State) []wire.GraphicsNode {
	nodes := make([]wire.GraphicsNode, 0, len(rays))
	for i, ray := range rays {
		coords := make([]float64, 0, len(ray)*3)
		for _, s := range ray {
			coords = appendWorld(coords, s[0]*metresToCm, s[1]*metresToCm, s[2]*metresToCm)
		}
		nodes = append(nodes, wire.GraphicsNode{
			Id: "traceon.ray." + itoa(i),
			Primitives: []wire.GraphicsPrimitive{{
				Kind: string(types.GraphicsLineStrip), Coordinates: coords,
				ColorRole: types.OverlayRoleToolpathFeed, Color: []float32{0.2, 1.0, 0.4, 1}, OnTop: true,
			}},
		})
	}
	return nodes
}

func potentialNode(electrodes []electrode, bem field.FieldRadialBEM) wire.GraphicsNode {
	rMaxCm, zMinCm, zMaxCm := combinedExtent(electrodes)
	r1 := driftRadius * rMaxCm
	z0, z1 := zMinCm-boundsMargin*metresToCm, zMaxCm+driftFactor*(zMaxCm-zMinCm)
	coords, scalars := sampleGridScalars(0, r1, z0, z1, func(pt geom2d.Vertex) float64 {
		return sanitizeScalar(bem.PotentialAtPoint(pt))
	})
	return floodPlotNode("traceon.potential", coords, scalars, types.ColormapCoolWarm)
}

func magneticFieldNode(rMaxCm, zMinCm, zMaxCm float64, bem field.FieldRadialBEM) wire.GraphicsNode {
	span := math.Max(zMaxCm-zMinCm, rMaxCm)
	r1 := driftRadius * rMaxCm
	z0, z1 := zMinCm-boundsMargin*metresToCm, zMaxCm+driftFactor*span
	coords, scalars := sampleGridScalars(0, r1, z0, z1, func(pt geom2d.Vertex) float64 {
		h := bem.MagnetostaticFieldAtPoint(pt)
		return sanitizeScalar(constants.VacuumPermeability * geom3d.Norm3D(h[0], h[1], h[2]))
	})
	return floodPlotNode("traceon.magnetic_field", coords, scalars, types.ColormapViridis)
}

func sampleGridScalars(r0, r1, z0, z1 float64, eval func(geom2d.Vertex) float64) ([]float64, []float64) {
	coords := make([]float64, 0, potentialGrid*potentialGrid*3)
	scalars := make([]float64, 0, potentialGrid*potentialGrid)
	for iz := 0; iz < potentialGrid; iz++ {
		zCm := z0 + (z1-z0)*float64(iz)/float64(potentialGrid-1)
		for ir := 0; ir < potentialGrid; ir++ {
			rCm := r0 + (r1-r0)*float64(ir)/float64(potentialGrid-1)
			coords = appendWorld(coords, rCm, 0, zCm)
			scalars = append(scalars, eval(geom2d.Vertex{rCm * cmToMetres, 0, zCm * cmToMetres}))
		}
	}
	return coords, scalars
}

func floodPlotNode(id string, coords, scalars []float64, mapperName string) wire.GraphicsNode {
	return wire.GraphicsNode{
		Id:      id,
		Opacity: 0.5,
		Primitives: []wire.GraphicsPrimitive{{
			Kind:         string(types.GraphicsTriangles),
			Coordinates:  coords,
			Indices:      gridTriangles(potentialGrid, potentialGrid),
			Scalars:      scalars,
			MapperName:   mapperName,
			ColorBinding: string(types.GraphicsColorPerVertex),
		}},
	}
}

func legendForNodes(nodes []wire.GraphicsNode) (wire.ViewportLegendSpec, bool) {
	for _, n := range nodes {
		if len(n.Primitives) == 0 {
			continue
		}
		if n.Id == "traceon.potential" {
			return potentialLegendSpec(n.Primitives[0].Scalars), true
		}
		if n.Id == "traceon.magnetic_field" {
			return magneticLegendSpec(n.Primitives[0].Scalars), true
		}
	}
	return wire.ViewportLegendSpec{}, false
}

func potentialLegendSpec(scalars []float64) wire.ViewportLegendSpec {
	minVal, maxVal := scalarBounds(scalars)
	peak := math.Max(math.Abs(minVal), math.Abs(maxVal))
	if peak == 0 {
		peak = 1
	}
	return wire.ViewportLegendSpec{
		ID: TraceonLegendID, ClientID: graphicsClientID,
		Title: "Potential φ", Unit: "V", MapperName: types.ColormapCoolWarm,
		Min: -peak, Max: peak, TickCount: 5,
		ShowPeak: true, PeakValue: &maxVal, MinValue: &minVal,
		Placement: types.LegendLowerRight,
	}
}

func magneticLegendSpec(scalars []float64) wire.ViewportLegendSpec {
	_, maxVal := scalarBounds(scalars)
	peak := maxVal
	if peak <= 0 {
		peak = 1
	}
	return wire.ViewportLegendSpec{
		ID: TraceonLegendID, ClientID: graphicsClientID,
		Title: "Magnetic Flux |B|", Unit: "T", MapperName: types.ColormapViridis,
		Min: 0, Max: peak, TickCount: 5,
		ShowPeak: true, PeakValue: &maxVal,
		Placement: types.LegendLowerRight,
	}
}

func scalarBounds(scalars []float64) (minVal, maxVal float64) {
	minVal, maxVal = math.Inf(1), math.Inf(-1)
	for _, v := range scalars {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		minVal = math.Min(minVal, v)
		maxVal = math.Max(maxVal, v)
	}
	if minVal > maxVal {
		return 0, 0
	}
	return minVal, maxVal
}

func sanitizeScalar(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func gridTriangles(rows, cols int) []int {
	indices := make([]int, 0, (rows-1)*(cols-1)*6)
	for iz := 0; iz < rows-1; iz++ {
		for ir := 0; ir < cols-1; ir++ {
			a := iz*cols + ir
			b := a + 1
			c := a + cols
			d := c + 1
			indices = append(indices, a, b, c, b, d, c)
		}
	}
	return indices
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
