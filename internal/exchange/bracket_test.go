package exchange_test

import (
	"testing"

	"relayclock/internal/domain"
	"relayclock/internal/exchange"
	"relayclock/internal/report"
)

// bracketTrial builds a two-leg lane with a camera calibrated at 100 ms per
// frame (marks 0->0 ms, 1000->100000 ms) and a pad at 1 ms per count.
func bracketTrial(signals ...domain.Signal) domain.Trial {
	return domain.Trial{
		ID: "bracket-edge",
		Sources: []domain.Source{
			{ID: "timer", Kind: domain.Timer},
			{ID: "pad", Kind: domain.Pad, RawRadius: 0},
			{ID: "cam", Kind: domain.Video, RawRadius: 1},
		},
		Lanes: []domain.Lane{{ID: "L1", Windows: []domain.Window{
			{From: 29000, To: 32000},
			{From: 59000, To: 63000},
		}}},
		Marks: []domain.Mark{
			{ID: "p0", Source: "pad", Ref: domain.Bounds{}},
			{ID: "p1", Source: "pad", Raw: 60000, Ref: domain.Bounds{Lo: 60000, Hi: 60000}},
			{ID: "c0", Source: "cam", Ref: domain.Bounds{}},
			{ID: "c1", Source: "cam", Raw: 1000, Ref: domain.Bounds{Lo: 100000, Hi: 100000}},
		},
		Signals: append([]domain.Signal{{ID: "horn", Source: "timer", Kind: domain.Start}}, signals...),
	}
}

func firstBoundary(t *testing.T, trial domain.Trial) (exchange.Boundary, report.Review) {
	t.Helper()
	if err := trial.Validate(); err != nil {
		t.Fatal(err)
	}
	review := report.Assemble(exchange.Build(trial))
	return review.Replay.Boundaries[0], review
}

func TestVideoBracketInfersOuterRangeFromBothFrames(t *testing.T) {
	trial := bracketTrial(
		// raw 300 with radius 1 projects to [29900,30100]; raw 301 to [30000,30200].
		domain.Signal{ID: "frame-before", Source: "cam", Lane: "L1", Kind: domain.TouchBefore, Raw: 300},
		domain.Signal{ID: "frame-after", Source: "cam", Lane: "L1", Kind: domain.TouchAfter, Raw: 301},
		domain.Signal{ID: "leave1", Source: "cam", Lane: "L1", Kind: domain.Leave, Raw: 305},
	)
	b, review := firstBoundary(t, trial)
	if b.Touch.Status != exchange.PickInferred || b.Touch.Signal != "" {
		t.Fatalf("touch must be inferred without a pad: %#v", b.Touch)
	}
	wantRange := domain.Bounds{Lo: 29900, Hi: 30200}
	if b.Touch.Time == nil || *b.Touch.Time != wantRange {
		t.Fatalf("inferred range = %#v want %v", b.Touch.Time, wantRange)
	}
	if len(b.Touch.Brackets) != 1 {
		t.Fatalf("want one bracket, got %#v", b.Touch.Brackets)
	}
	br := b.Touch.Brackets[0]
	if br.BeforeSignal != "frame-before" || br.AfterSignal != "frame-after" ||
		br.Range != wantRange || br.BeforeTime == nil || br.AfterTime == nil ||
		*br.BeforeTime != (domain.Bounds{Lo: 29900, Hi: 30100}) ||
		*br.AfterTime != (domain.Bounds{Lo: 30000, Hi: 30200}) {
		t.Fatalf("bracket did not retain both video bases: %#v", br)
	}
	if got := b.Touch.Candidates; len(got) != 2 || got[0] != "frame-before" || got[1] != "frame-after" {
		t.Fatalf("candidates must name both frames: %v", got)
	}
	swim := review.Splits[0].Swim
	if swim.Status != "bounded" || swim.Time == nil || *swim.Time != wantRange {
		t.Fatalf("swim must use the inferred range: %#v", swim)
	}
	// leave raw 305 -> [30400,30600]; exchange = leave - bracket outer.
	ex := review.Splits[0].Exchange
	if ex == nil || ex.Status != "bounded" || ex.Time == nil ||
		*ex.Time != (domain.Bounds{Lo: 30400 - 30200, Hi: 30600 - 29900}) {
		t.Fatalf("exchange from inferred touch wrong: %#v", ex)
	}
	lanes := exchange.AssessLanes(trial, review.Replay)
	if lanes[0].Touches.Inferred != 1 || lanes[0].Touches.Observed != 0 {
		t.Fatalf("lane tally must count one inferred touch: %+v", lanes[0].Touches)
	}
}

func TestSingleOrUnmappedFrameGivesNoRange(t *testing.T) {
	// Only the before frame exists: no valid front/back pair.
	trial := bracketTrial(
		domain.Signal{ID: "lonely-before", Source: "cam", Lane: "L1", Kind: domain.TouchBefore, Raw: 300},
	)
	b, review := firstBoundary(t, trial)
	if b.Touch.Status != "missing" || len(b.Touch.Brackets) != 0 {
		t.Fatalf("one frame must not infer a range: %#v", b.Touch)
	}
	if review.Splits[0].Swim.Status != "unresolved" || review.Splits[0].Swim.Time != nil {
		t.Fatalf("swim must stay unresolved: %#v", review.Splits[0].Swim)
	}

	// Both frames exist but the camera has no calibration: no valid boundaries.
	uncalibrated := bracketTrial(
		domain.Signal{ID: "u-before", Source: "cam", Lane: "L1", Kind: domain.TouchBefore, Raw: 300},
		domain.Signal{ID: "u-after", Source: "cam", Lane: "L1", Kind: domain.TouchAfter, Raw: 301},
	)
	uncalibrated.Marks = nil
	b2, review2 := firstBoundary(t, uncalibrated)
	if b2.Touch.Status != "missing" || len(b2.Touch.Brackets) != 0 {
		t.Fatalf("uncalibrated frames must not infer a range: %#v", b2.Touch)
	}
	if review2.Splits[0].Swim.Status != "unresolved" {
		t.Fatalf("uncalibrated bracket must not produce a split: %#v", review2.Splits[0].Swim)
	}
}

func TestBracketIsScopedToSameLaneAndLeg(t *testing.T) {
	trial := bracketTrial(
		domain.Signal{ID: "b1", Source: "cam", Lane: "L1", Kind: domain.TouchBefore, Raw: 300},
		domain.Signal{ID: "a1", Source: "cam", Lane: "L1", Kind: domain.TouchAfter, Raw: 301},
		domain.Signal{ID: "leave1", Source: "cam", Lane: "L1", Kind: domain.Leave, Raw: 305},
		// Leg-2 pad touch at raw 60000 -> 60000 ms, inside the second window.
		domain.Signal{ID: "pad2", Source: "pad", Lane: "L1", Kind: domain.Touch, Raw: 60000},
	)
	review := report.Assemble(exchange.Build(trial))
	if len(review.Replay.Boundaries) != 2 {
		t.Fatalf("want two boundaries, got %d", len(review.Replay.Boundaries))
	}
	first, second := review.Replay.Boundaries[0], review.Replay.Boundaries[1]
	if first.Leg != 1 || first.Touch.Status != exchange.PickInferred {
		t.Fatalf("leg 1 should use the bracket: %#v", first.Touch)
	}
	if second.Leg != 2 || second.Touch.Status != "observed" || second.Touch.Signal != "pad2" ||
		len(second.Touch.Brackets) != 0 {
		t.Fatalf("leg 2 must not borrow the leg-1 bracket: %#v", second.Touch)
	}
	// Leg 2 swims from the leg-1 leave [30400,30600] to pad2 at 60000.
	if swim := review.Splits[1].Swim; swim.Status != "bounded" || swim.Time == nil ||
		*swim.Time != (domain.Bounds{Lo: 60000 - 30600, Hi: 60000 - 30400}) {
		t.Fatalf("leg 2 swim wrong: %#v", swim)
	}
}

func TestPadInsideBracketRemainsAuthoritativeWithVideoBases(t *testing.T) {
	trial := bracketTrial(
		domain.Signal{ID: "frame-before", Source: "cam", Lane: "L1", Kind: domain.TouchBefore, Raw: 300},
		domain.Signal{ID: "frame-after", Source: "cam", Lane: "L1", Kind: domain.TouchAfter, Raw: 301},
		domain.Signal{ID: "leave1", Source: "cam", Lane: "L1", Kind: domain.Leave, Raw: 302},
		// Pad raw 29900 with the pad scale (1 ms/count on this fixture) -> 29900,
		// inside the outer bracket [29900,30200] (edge inclusive).
		domain.Signal{ID: "pad-touch", Source: "pad", Lane: "L1", Kind: domain.Touch, Raw: 29900},
	)
	b, review := firstBoundary(t, trial)
	if b.Touch.Status != "observed" || b.Touch.Signal != "pad-touch" || b.Touch.Conflict != nil {
		t.Fatalf("compatible pad must be the touch evidence without conflict: %#v", b.Touch)
	}
	if len(b.Touch.Brackets) != 1 || b.Touch.Brackets[0].BeforeSignal != "frame-before" ||
		b.Touch.Brackets[0].AfterSignal != "frame-after" {
		t.Fatalf("both video bases must remain on the segment: %#v", b.Touch.Brackets)
	}
	swim := review.Splits[0].Swim
	if swim.Time == nil || *swim.Time != (domain.Bounds{Lo: 29900, Hi: 29900}) {
		t.Fatalf("swim must use the pad time: %#v", swim)
	}
	// leave raw 302 radius 1 -> [30100,30300]; exchange vs pad 29900.
	ex := review.Splits[0].Exchange
	if ex == nil || ex.Status != "bounded" || ex.Conflict != nil ||
		ex.Time == nil || *ex.Time != (domain.Bounds{Lo: 30100 - 29900, Hi: 30300 - 29900}) {
		t.Fatalf("compatible exchange must be bounded without conflict: %#v", ex)
	}
}

func TestPadOutsideBracketMarksExchangeConflict(t *testing.T) {
	trial := bracketTrial(
		domain.Signal{ID: "frame-before", Source: "cam", Lane: "L1", Kind: domain.TouchBefore, Raw: 300},
		domain.Signal{ID: "frame-after", Source: "cam", Lane: "L1", Kind: domain.TouchAfter, Raw: 301},
		domain.Signal{ID: "leave1", Source: "cam", Lane: "L1", Kind: domain.Leave, Raw: 302},
		// Pad at 30500 is disjoint from the bracket outer range [29900,30200].
		domain.Signal{ID: "pad-late", Source: "pad", Lane: "L1", Kind: domain.Touch, Raw: 30500},
	)
	b, review := firstBoundary(t, trial)
	if b.Touch.Conflict == nil || b.Touch.Conflict.Type != exchange.ConflictTouchEvidence ||
		b.Touch.Conflict.PadSignal != "pad-late" || b.Touch.Conflict.Lane != "L1" || b.Touch.Conflict.Leg != 1 {
		t.Fatalf("touch pick must carry the conflict: %#v", b.Touch.Conflict)
	}
	ex := review.Splits[0].Exchange
	if ex == nil || ex.Status != exchange.MeasurementEvidenceConflict || ex.Conflict == nil {
		t.Fatalf("handover interval must be marked evidence_conflict: %#v", ex)
	}
	if ex.Time == nil || *ex.Time != (domain.Bounds{Lo: 30100 - 30500, Hi: 30300 - 30500}) {
		t.Fatalf("conflict row still carries pad-based bounds: %#v", ex.Time)
	}
	if len(review.Conflicts) != 1 || review.Conflicts[0].PadSignal != "pad-late" {
		t.Fatalf("review must aggregate one conflict: %#v", review.Conflicts)
	}
	lanes := exchange.AssessLanes(trial, review.Replay)
	if lanes[0].Touches.Conflict != 1 || lanes[0].ExchangeConflicts != 1 {
		t.Fatalf("lane monitor must count the exchange conflict: %+v", lanes[0])
	}
}

func TestAliasPhaseEncodingBuildsBracket(t *testing.T) {
	trial := bracketTrial(
		domain.Signal{ID: "alias-before", Source: "cam", Lane: "L1", Kind: domain.Touch, TouchPhase: "last_frame", Raw: 300},
		domain.Signal{ID: "alias-after", Source: "cam", Lane: "L1", Kind: domain.VideoTouch, Phase: "contact", Raw: 301},
	)
	if err := trial.Validate(); err != nil {
		t.Fatal(err)
	}
	b, _ := firstBoundary(t, trial)
	if b.Touch.Status != exchange.PickInferred || len(b.Touch.Brackets) != 1 ||
		b.Touch.Brackets[0].BeforeSignal != "alias-before" ||
		b.Touch.Brackets[0].AfterSignal != "alias-after" {
		t.Fatalf("phase-alias pair must infer the bracket: %#v", b.Touch)
	}
}
