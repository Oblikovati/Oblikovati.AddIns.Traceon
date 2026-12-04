// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

// Parallel Environment and causal ribbon command identifiers for the Electron Optics workbench.
const (
	TraceonEnvironmentID      = "com.oblikovati.traceon.env"
	TraceonTabName            = "Electron Optics"
	PresetLensCommandID       = "Traceon.PresetLens"
	OpticsInspectorCommandID  = "Traceon.OpticsInspector"
	FinishOpticsCommandID     = "Traceon.FinishOptics"
	ResetStudyParamsCommandID = "Traceon.ResetParams"
)

func workbenchRibbons() []types.RibbonKey {
	return []types.RibbonKey{types.PartRibbon, types.AssemblyRibbon}
}

func workspaceLayoutSpec() *wire.WorkspaceLayoutSpec {
	return &wire.WorkspaceLayoutSpec{
		EnvironmentID:   TraceonEnvironmentID,
		RightWindowIDs:  []string{TraceonPanelID},
		RightActiveID:   TraceonPanelID,
		RightWidthPx:    inspectorPreferredWidthPx,
		BottomWindowIDs: []string{TraceonSweepWindowID},
		BottomActiveID:  TraceonSweepWindowID,
		BottomHeightPx:  sweepWindowPreferredHeightPx,
	}
}

func environmentSpec() wire.EnvironmentSpec {
	return wire.EnvironmentSpec{
		ID:           TraceonEnvironmentID,
		DisplayName:  TraceonTabName,
		Description:  "Axisymmetric electrostatic and magnetostatic BEM solver and charged-particle ray tracer.",
		ExitLabel:    "Finish Optics",
		IconSVG:      IconRunOptics32,
		IconSmallSVG: IconEinzel16,
		Ribbons:      workbenchRibbons(),
		InheritTabs:  []string{"View", "Tools"},
		Layout:       workspaceLayoutSpec(),
	}
}

// RegisterEnvironment registers the Tier 4 Electron Optics Parallel Environment and its 1+1+1 dock layout.
//
//	err := eng.RegisterEnvironment()
func (e *Engine) RegisterEnvironment() error {
	_, err := e.api.UI().RegisterParallelEnvironment(environmentSpec())
	return err
}

func ribbonButton(id, name, category, icon string, style types.ButtonStyle, tipTitle, tip string) wire.CreateCommandArgs {
	return wire.CreateCommandArgs{
		ID: id, DisplayName: name, Tab: TraceonTabName, Category: category,
		IconSVG: icon, ButtonStyle: style,
		Tooltip: tip, TooltipTitle: tipTitle, TooltipExpanded: tip,
		Ribbons: workbenchRibbons(), EnvironmentID: TraceonEnvironmentID,
	}
}

func popupPresetItem(id, name, icon, tipTitle, tip string) wire.CreateCommandArgs {
	return wire.CreateCommandArgs{
		ID: id, DisplayName: name,
		IconSVG: icon, IconSmallSVG: icon,
		ButtonStyle: types.SmallIconButton, Placement: types.PlacementPopupItem,
		Tooltip: tip, TooltipTitle: tipTitle, TooltipExpanded: tip,
		Ribbons: workbenchRibbons(), EnvironmentID: TraceonEnvironmentID,
	}
}

func presetItemCommands() []wire.CreateCommandArgs {
	return []wire.CreateCommandArgs{
		popupPresetItem(EinzelLensCommandID, "Einzel Lens", IconEinzel16, "Einzel 3-Electrode Lens",
			"Build a symmetric three-aperture lens from the inspector dimensions and run the BEM study."),
		popupPresetItem(CylinderLensCommandID, "Two-Cylinder Lens", IconTwoCyl16, "Two-Cylinder Immersion Lens",
			"Build two coaxial cylinders across an accelerating gap and trace paraxial rays."),
		{
			ID: ResetStudyParamsCommandID, DisplayName: "Reset Optics Parameters",
			Tooltip:   "Restore all Electron Optics study parameters to defaults.",
			Placement: types.PlacementPanelAction, EnvironmentID: TraceonEnvironmentID,
		},
	}
}

func studyPanelCommands() []wire.CreateCommandArgs {
	run := ribbonButton(RunStudyCommandID, "Run Study", "Study", IconRunOptics32, types.LargeIconButton,
		"Run Electron-Optics Study", "Solve the radial BEM field for the active geometry and trace trajectories.")
	preset := ribbonButton(PresetLensCommandID, "Preset Lens", "Study", IconPresetLens32, types.LargeIconButton,
		"Parametric Lens Presets", "Choose an Einzel or Two-Cylinder parametric electrostatic lens benchmark.")
	preset.Kind = types.PopupControl
	preset.Items = []string{EinzelLensCommandID, CylinderLensCommandID}
	return []wire.CreateCommandArgs{run, preset}
}

func excitationAndSweepCommands() []wire.CreateCommandArgs {
	assign := ribbonButton(AssignSelectionCommandID, "Assign Excitation to Selection", "Excitation",
		IconAssignExcitation32, types.LargeIconButton, "Assign Face Excitation",
		"Bind Electrode potential, Coil current, Magnet magnetisation, or Iron permeability to selected faces.")
	sweep := ribbonButton(ParameterSweepCommandID, "Run Parameter Sweep", "Optimization",
		IconParamSweep32, types.LargeIconButton, "Run Parameter Sweep",
		"Sweep a host model parameter and plot axial focus z* [mm] in the Bottom Dock 2D chart.")
	return []wire.CreateCommandArgs{assign, sweep}
}

func windowAndExitCommands() []wire.CreateCommandArgs {
	insp := ribbonButton(OpticsInspectorCommandID, "Optics Inspector", "Windows",
		IconOpticsInspector16, types.SmallIconButton, "Optics Inspector",
		"Reopen the Right Dock Electron Optics property inspector.")
	insp.IconSmallSVG = IconOpticsInspector16
	exit := ribbonButton(FinishOpticsCommandID, "Finish Optics", "Exit",
		IconFinishOptics32, types.LargeIconButton, "Finish Electron Optics",
		"Exit the Electron Optics Parallel Environment and restore the modeling workspace.")
	return []wire.CreateCommandArgs{insp, exit}
}

func workbenchCommands() []wire.CreateCommandArgs {
	cmds := make([]wire.CreateCommandArgs, 0, 9)
	cmds = append(cmds, presetItemCommands()...)
	cmds = append(cmds, studyPanelCommands()...)
	cmds = append(cmds, excitationAndSweepCommands()...)
	cmds = append(cmds, windowAndExitCommands()...)
	return cmds
}

// RegisterCommands registers all Electron Optics contextual ribbon, flyout, and panel commands.
//
//	err := eng.RegisterCommands()
func (e *Engine) RegisterCommands() error {
	for _, c := range workbenchCommands() {
		if _, err := e.api.Commands().Create(c); err != nil {
			return err
		}
	}
	return nil
}
