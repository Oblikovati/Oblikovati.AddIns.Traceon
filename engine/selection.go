// SPDX-License-Identifier: MPL-2.0

package engine

import (
	"encoding/base64"
	"fmt"
	"strings"

	"oblikovati.org/api/types"
	"oblikovati.org/api/wire"
)

// attrRole / attrValue name the per-body excitation a viewport or panel pick assigns.
const (
	attrRole  = "role"
	attrValue = "value"
)

// assignRoles are the excitation kinds supported by per-body assignment.
var assignRoles = map[string]bool{"electrode": true, "dielectric": true, "coil": true, "magnet": true, "iron": true}

func normalizeRef(ref string) string {
	i := strings.IndexByte(ref, '/')
	if i < 0 {
		return ref
	}
	raw, err := base64.RawURLEncoding.DecodeString(ref[i+1:])
	if err != nil {
		return ref
	}
	return string(raw)
}

func (e *Engine) faceToBody() (map[string]string, error) {
	bodies, err := e.api.Body().List()
	if err != nil {
		return nil, fmt.Errorf("list bodies: %w", err)
	}
	refs, err := e.api.Model().ReferenceKeys()
	if err != nil {
		return nil, fmt.Errorf("reference keys: %w", err)
	}
	return buildTopologyOwnerMap(bodies.Bodies, refs.Bodies), nil
}

func buildTopologyOwnerMap(bodies []wire.BodyInfo, topo []wire.BodyTopology) map[string]string {
	owner := map[string]string{}
	for i, bt := range topo {
		if i >= len(bodies) {
			break
		}
		registerBodyTopology(owner, bodies[i].Key, bt)
	}
	return owner
}

func registerBodyTopology(owner map[string]string, bodyKey string, bt wire.BodyTopology) {
	owner[bodyKey] = bodyKey
	for _, f := range bt.Faces {
		owner[f.Key] = bodyKey
	}
	for _, ed := range bt.Edges {
		owner[ed.Key] = bodyKey
	}
	for _, vx := range bt.Vertices {
		owner[vx.Key] = bodyKey
	}
}

func (e *Engine) assignToSelection() (string, error) {
	docID, ok := e.activeDocID()
	if !ok {
		return "Traceon: no active document", nil
	}
	refs, role, value, err := e.selectedRefsForAssign()
	if err != nil {
		return "", err
	}
	if len(refs) == 0 {
		return "Traceon: select a face (or body), then Assign", nil
	}
	bodies, err := e.resolveBodyKeys(refs)
	if err != nil {
		return "", err
	}
	if err := e.writeBodyExcitations(docID, bodies, role, value); err != nil {
		return "", err
	}
	return fmt.Sprintf("Traceon: assigned %s = %g to %d body(ies)", role, value, len(bodies)), nil
}

func (e *Engine) selectedRefsForAssign() ([]string, string, float64, error) {
	e.mu.Lock()
	picked := append([]string(nil), e.params.assignRefs...)
	role, value := e.params.assignRole, e.params.assignValue
	e.mu.Unlock()
	if !assignRoles[role] {
		role = "electrode"
	}
	if len(picked) > 0 {
		return picked, role, value, nil
	}
	sel, err := e.api.Model().Selection()
	if err != nil {
		return nil, "", 0, fmt.Errorf("read selection: %w", err)
	}
	return sel.Refs, role, value, nil
}

func (e *Engine) resolveBodyKeys(refs []string) ([]string, error) {
	owner, err := e.faceToBody()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var keys []string
	for _, ref := range refs {
		if key, ok := owner[normalizeRef(ref)]; ok && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func (e *Engine) writeBodyExcitations(docID uint64, bodyKeys []string, role string, value float64) error {
	for _, key := range bodyKeys {
		if _, err := e.api.Attributes().SetOn(docID, key, attrSet, attrRole, types.StringVariant(role)); err != nil {
			return fmt.Errorf("assign role: %w", err)
		}
		if _, err := e.api.Attributes().SetOn(docID, key, attrSet, attrValue, types.DoubleVariant(value)); err != nil {
			return fmt.Errorf("assign value: %w", err)
		}
	}
	return nil
}

func (e *Engine) bodyAssignment(docID uint64, bodyKey string) (role string, value float64, ok bool) {
	r, err := e.api.Attributes().GetOn(docID, bodyKey, attrSet, attrRole)
	if err != nil || !r.Found {
		return "", 0, false
	}
	role, _ = r.Attribute.Value.Str()
	if role == "" {
		return "", 0, false
	}
	v, err := e.api.Attributes().GetOn(docID, bodyKey, attrSet, attrValue)
	if err == nil && v.Found {
		value, _ = v.Attribute.Value.Double()
	}
	return role, value, true
}

func applyAssignment(role string, value float64, prof *profile, dielectrics *[]dielectric, coils *[]coil, magnets *[]magnet, irons *[]iron, electrodes *[]electrode) {
	switch role {
	case "dielectric":
		*dielectrics = append(*dielectrics, dielectric{prof: prof, permittivity: value})
	case "coil":
		*coils = append(*coils, coil{prof: prof, current: value})
	case "magnet":
		*magnets = append(*magnets, magnet{prof: prof, magnetisation: value})
	case "iron":
		*irons = append(*irons, iron{prof: prof, permeability: value})
	default:
		*electrodes = append(*electrodes, electrode{prof: prof, voltage: value})
	}
}
