package grade

import (
	"testing"

	"tici/internal/model"
	"tici/internal/seed"
)

// packByID pulls one pack out of the shipped dataset.
func packByID(t *testing.T, id string) model.Pack {
	t.Helper()
	for _, p := range seed.Packs() {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("the dataset has no pack %s", id)
	return model.Pack{}
}

func TestJudgeTheDatasetsOwnPacks(t *testing.T) {
	for _, one := range []struct {
		id         string
		soh        int64
		spread     int64
		want       Grade
		downgraded bool
		reasons    int
	}{
		{seed.PackVehicle, 8360, 30, GradeVehicle, false, 0},
		{seed.PackStorage, 7200, 100, GradeStorage, false, 0},
		{seed.PackWideSpread, 8360, 720, GradeLowPower, true, 1},
		{seed.PackMaterial, 2800, 900, GradeMaterial, false, 0},
		{seed.PackScrap, 1200, 500, GradeScrap, false, 0},
		{seed.PackHighCycles, 8360, 30, GradeStorage, true, 1},
		{seed.PackLowPower, 5200, 80, GradeLowPower, false, 0},
	} {
		got := Judge(packByID(t, one.id))
		if got.SOHPer10k != one.soh {
			t.Fatalf("%s: state of health = %d, want %d", one.id, got.SOHPer10k, one.soh)
		}
		if got.CellSpreadMAh != one.spread {
			t.Fatalf("%s: cell spread = %d, want %d", one.id, got.CellSpreadMAh, one.spread)
		}
		if got.Grade != one.want {
			t.Fatalf("%s: grade = %q, want %q (%+v)", one.id, got.Grade, one.want, got)
		}
		if got.Downgraded != one.downgraded {
			t.Fatalf("%s: downgraded = %v, want %v", one.id, got.Downgraded, one.downgraded)
		}
		if len(got.Reasons) != one.reasons {
			t.Fatalf("%s: reasons = %v, want %d of them", one.id, got.Reasons, one.reasons)
		}
	}
}

func TestJudgeStepsDownPastEveryBandItIsTooWideFor(t *testing.T) {
	// The capacity allows a vehicle, which needs 300, and storage needs 600. Cells 720
	// apart are too wide for both, so the pack lands on low-power duty.
	p := packByID(t, seed.PackWideSpread)
	got := Judge(p)
	if got.Band.Grade != GradeVehicle {
		t.Fatalf("the band its capacity allows is %q, want %q", got.Band.Grade, GradeVehicle)
	}
	if got.Grade != GradeLowPower {
		t.Fatalf("grade = %q, want %q", got.Grade, GradeLowPower)
	}
	if got.Reasons[0] != "cells are too far apart for the band the capacity allows" {
		t.Fatalf("reason = %q", got.Reasons[0])
	}
}

func TestJudgeKeepsAWornPackOutOfAVehicle(t *testing.T) {
	p := packByID(t, seed.PackHighCycles)
	if p.CycleCount <= MaxCycles {
		t.Fatalf("this case needs a pack past %d cycles, it has %d", MaxCycles, p.CycleCount)
	}
	got := Judge(p)
	if got.Band.Grade != GradeVehicle {
		t.Fatalf("the band its capacity allows is %q, want %q", got.Band.Grade, GradeVehicle)
	}
	if got.Grade != GradeStorage {
		t.Fatalf("grade = %q, want %q", got.Grade, GradeStorage)
	}
	if got.Reasons[0] != "pack has done more cycles than a vehicle is allowed" {
		t.Fatalf("reason = %q", got.Reasons[0])
	}
}

func TestJudgeDoesNotStepDownOutOfTheBandsThatHaveNoSpreadLimit(t *testing.T) {
	// Material recovery and scrap do not care how far apart the cells are: nothing is
	// going back into service.
	for _, id := range []string{seed.PackMaterial, seed.PackScrap} {
		got := Judge(packByID(t, id))
		if got.Downgraded {
			t.Fatalf("%s was stepped down: %+v", id, got)
		}
		if Reusable(got.Grade) {
			t.Fatalf("%s came back as reusable at %q", id, got.Grade)
		}
	}
}

func TestJudgeOfAPackWithNoCells(t *testing.T) {
	p := packByID(t, seed.PackVehicle)
	p.Cells = nil
	got := Judge(p)
	if got.SOHPer10k != 0 {
		t.Fatalf("state of health = %d, want 0", got.SOHPer10k)
	}
	if got.Grade != GradeScrap {
		t.Fatalf("grade = %q, want %q", got.Grade, GradeScrap)
	}
	if got.CellSpreadMAh != 0 {
		t.Fatalf("cell spread = %d, want 0", got.CellSpreadMAh)
	}
}

func TestReusableSeparatesServiceFromShredding(t *testing.T) {
	for _, g := range []Grade{GradeVehicle, GradeStorage, GradeLowPower} {
		if !Reusable(g) {
			t.Fatalf("%q puts the pack back into service", g)
		}
	}
	for _, g := range []Grade{GradeMaterial, GradeScrap, Grade("invented")} {
		if Reusable(g) {
			t.Fatalf("%q does not put the pack back into service", g)
		}
	}
}

func TestAvoidedEmissionsFollowTheDisposition(t *testing.T) {
	// 48 kg reused: 48 * 6100 = 292800 g. The same pack shredded: 48 * 2300 = 110400 g.
	if got := AvoidedCO2eG(48000, GradeVehicle); got != 292800 {
		t.Fatalf("reuse of 48 kg avoids %d g, want 292800", got)
	}
	if got := AvoidedCO2eG(48000, GradeScrap); got != 110400 {
		t.Fatalf("recovery from 48 kg avoids %d g, want 110400", got)
	}
	if got := AvoidedCO2eG(0, GradeVehicle); got != 0 {
		t.Fatalf("nothing avoids %d g", got)
	}
	// Every reusable grade counts the same way, and every non-reusable one likewise.
	for _, g := range []Grade{GradeVehicle, GradeStorage, GradeLowPower} {
		if got := AvoidedCO2eG(10000, g); got != 61000 {
			t.Fatalf("%q avoids %d g per 10 kg, want 61000", g, got)
		}
	}
	for _, g := range []Grade{GradeMaterial, GradeScrap} {
		if got := AvoidedCO2eG(10000, g); got != 23000 {
			t.Fatalf("%q avoids %d g per 10 kg, want 23000", g, got)
		}
	}
}
