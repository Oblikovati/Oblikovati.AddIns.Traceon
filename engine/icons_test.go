// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"strings"
	"testing"

	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

func TestManifestConformsToWorkbenchContract(t *testing.T) {
	raw, err := os.ReadFile("../manifest.json")
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var m wire.AddInManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if m.ID != "com.oblikovati.traceon" {
		t.Fatalf("manifest id = %q, must remain com.oblikovati.traceon", m.ID)
	}
	if m.UITier != types.UITierWorkbench || !m.UITier.Valid() || m.APICompat != "0.168" || m.IconSVG != "icon.svg" {
		t.Fatalf("manifest UI fields = %+v", m)
	}
}

func TestAllIconsConformToPureSVG11DualThemeSpec(t *testing.T) {
	catalogIcon, err := os.ReadFile("../icon.svg")
	if err != nil {
		t.Fatalf("read ../icon.svg: %v", err)
	}
	assertPureSVG11DualTheme(t, "icon.svg", string(catalogIcon), "0 0 64 64")

	for _, ic := range CommandIcons() {
		wantViewBox := "0 0 32 32"
		if strings.HasSuffix(ic.Name, "-16.svg") {
			wantViewBox = "0 0 16 16"
		}
		assertPureSVG11DualTheme(t, ic.Name, ic.SVG, wantViewBox)
	}
}

func assertPureSVG11DualTheme(t *testing.T, name, svg, wantViewBox string) {
	t.Helper()
	if len(svg) == 0 || len(svg) > 8192 {
		t.Fatalf("%s byte length = %d, want 1..8192", name, len(svg))
	}
	forbidden := []string{
		"<style", "<filter", "<mask", "<foreignObject", "<image", "<text", "<script",
		"rgba(", "currentColor", "fill-opacity", "stroke-opacity",
	}
	for _, bad := range forbidden {
		if strings.Contains(svg, bad) {
			t.Errorf("%s contains forbidden SVG token %q", name, bad)
		}
	}
	assertSVGStructureAndTokens(t, name, svg, wantViewBox)
}

type svgScanFlags struct {
	root, title, tokenClass, hexFallback bool
}

func assertSVGStructureAndTokens(t *testing.T, name, svg, wantViewBox string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(svg))
	var flags svgScanFlags
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("%s invalid XML: %v", name, err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			inspectSVGElement(t, name, se, wantViewBox, &flags)
		}
	}
	if !flags.root || !flags.title || !flags.tokenClass || !flags.hexFallback {
		t.Errorf("%s failed dual-theme check: %+v", name, flags)
	}
}

func inspectSVGElement(t *testing.T, name string, se xml.StartElement, wantViewBox string, flags *svgScanFlags) {
	t.Helper()
	switch se.Name.Local {
	case "svg":
		flags.root = true
		if got := xmlAttr(se, "viewBox"); got != wantViewBox {
			t.Errorf("%s viewBox = %q, want %q", name, got, wantViewBox)
		}
	case "title":
		flags.title = true
	default:
		cls := xmlAttr(se, "class")
		flags.tokenClass = flags.tokenClass || strings.Contains(cls, "f-") || strings.Contains(cls, "s-")
		flags.hexFallback = flags.hexFallback || strings.HasPrefix(xmlAttr(se, "fill"), "#") || strings.HasPrefix(xmlAttr(se, "stroke"), "#")
	}
}

func xmlAttr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
