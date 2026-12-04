// SPDX-License-Identifier: MPL-2.0

package engine

import _ "embed"

// Embedded Pure SVG 1.1 Dual-Theme command glyphs for the Electron Optics workbench.
var (
	//go:embed icons/cmd-run-optics-32.svg
	IconRunOptics32 string

	//go:embed icons/cmd-preset-lens-32.svg
	IconPresetLens32 string

	//go:embed icons/cmd-assign-excitation-32.svg
	IconAssignExcitation32 string

	//go:embed icons/cmd-param-sweep-32.svg
	IconParamSweep32 string

	//go:embed icons/cmd-einzel-16.svg
	IconEinzel16 string

	//go:embed icons/cmd-two-cyl-16.svg
	IconTwoCyl16 string

	//go:embed icons/cmd-optics-inspector-16.svg
	IconOpticsInspector16 string

	//go:embed icons/cmd-finish-optics-32.svg
	IconFinishOptics32 string
)

// NamedSVG pairs an embedded command icon's asset filename with its SVG markup.
type NamedSVG struct {
	Name string
	SVG  string
}

// CommandIcons returns all embedded Electron Optics command SVGs for catalog and test inspection.
//
//	icons := engine.CommandIcons()
func CommandIcons() []NamedSVG {
	return []NamedSVG{
		{Name: "cmd-run-optics-32.svg", SVG: IconRunOptics32},
		{Name: "cmd-preset-lens-32.svg", SVG: IconPresetLens32},
		{Name: "cmd-assign-excitation-32.svg", SVG: IconAssignExcitation32},
		{Name: "cmd-param-sweep-32.svg", SVG: IconParamSweep32},
		{Name: "cmd-einzel-16.svg", SVG: IconEinzel16},
		{Name: "cmd-two-cyl-16.svg", SVG: IconTwoCyl16},
		{Name: "cmd-optics-inspector-16.svg", SVG: IconOpticsInspector16},
		{Name: "cmd-finish-optics-32.svg", SVG: IconFinishOptics32},
	}
}
