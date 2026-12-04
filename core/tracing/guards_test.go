// SPDX-License-Identifier: MPL-2.0

package tracing

import (
	"math"
	"testing"

	"oblikovati.org/traceon/core/constants"
	"oblikovati.org/traceon/core/geom3d"
)

func TestVelocityVecNonPositiveEnergyNoNaN(t *testing.T) {
	for _, ev := range []float64{0, -100, math.NaN()} {
		v := VelocityVec(ev, geom3d.Vec3{0, 0, 1}, constants.ElectronMass)
		if v != (geom3d.Vec3{}) {
			t.Fatalf("VelocityVec(%v) = %v, want zero vector", ev, v)
		}
	}
	v := VelocityVec(1000, geom3d.Vec3{}, constants.ElectronMass)
	if v != (geom3d.Vec3{}) {
		t.Fatalf("VelocityVec(zero dir) = %v, want zero vector", v)
	}
}

func TestTraceParticleZeroSpeedAndNaNFieldTerminate(t *testing.T) {
	bounds := Bounds{{-1, 1}, {-1, 1}, {-1, 1}}
	nanField := func(pos, vel geom3d.Vec3) (geom3d.Vec3, geom3d.Vec3) {
		return geom3d.Vec3{math.NaN(), 0, 0}, geom3d.Vec3{}
	}
	ts, states := TraceParticle(geom3d.Vec3{0, 0, 0}, geom3d.Vec3{0, 0, 1e6}, -constants.ElementaryCharge/constants.ElectronMass, nanField, bounds, 1e-8)
	if len(ts) != 1 || len(states) != 1 {
		t.Fatalf("expected immediate termination on NaN field, got %d states", len(states))
	}

	// Zero initial velocity in a constant electric field should accelerate cleanly and exit bounds.
	constField := func(pos, vel geom3d.Vec3) (geom3d.Vec3, geom3d.Vec3) {
		return geom3d.Vec3{0, 0, -1e4}, geom3d.Vec3{}
	}
	_, states = TraceParticle(geom3d.Vec3{0, 0, 0}, geom3d.Vec3{}, -constants.ElementaryCharge/constants.ElectronMass, constField, bounds, 1e-8)
	if len(states) < 2 {
		t.Fatalf("expected zero-speed particle in E field to accelerate, got %d states", len(states))
	}
}
