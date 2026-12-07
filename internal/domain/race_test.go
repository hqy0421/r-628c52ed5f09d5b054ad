package domain

import "testing"

func TestFrameRoleNormalization(t *testing.T) {
	cases := []struct {
		signal Signal
		role   string
		ok     bool
	}{
		{Signal{Kind: TouchBefore}, FrameBefore, true},
		{Signal{Kind: TouchAfter}, FrameAfter, true},
		{Signal{Kind: VideoTouch, TouchPhase: "pre"}, FrameBefore, true},
		{Signal{Kind: VideoTouch, Phase: "next_frame"}, FrameAfter, true},
		{Signal{Kind: Touch, TouchPhase: "no_contact"}, FrameBefore, true},
		{Signal{Kind: Touch, Phase: "contact"}, FrameAfter, true},
		{Signal{Kind: Touch, TouchPhase: "bogus"}, "", false},
		{Signal{Kind: Touch}, "", false},
		{Signal{Kind: Leave}, "", false},
		{Signal{Kind: Start}, "", false},
	}
	for _, tc := range cases {
		role, ok := tc.signal.FrameRole()
		if role != tc.role || ok != tc.ok {
			t.Errorf("%+v: got (%q,%v), want (%q,%v)", tc.signal, role, ok, tc.role, tc.ok)
		}
	}
}

func bracketTrial(signals ...Signal) Trial {
	return Trial{
		ID: "brackets",
		Sources: []Source{
			{ID: "deck", Kind: Timer},
			{ID: "pad", Kind: Pad},
			{ID: "cam", Kind: Video},
		},
		Lanes: []Lane{{ID: "L1", Windows: []Window{{From: 29000, To: 32000}}}},
		Marks: []Mark{
			{ID: "p0", Source: "pad", Ref: Bounds{}},
			{ID: "p1", Source: "pad", Raw: 3000, Ref: Bounds{Lo: 60000, Hi: 60000}},
			{ID: "c0", Source: "cam", Ref: Bounds{}},
			{ID: "c1", Source: "cam", Raw: 2400, Ref: Bounds{Lo: 60000, Hi: 60000}},
		},
		Signals: append([]Signal{{ID: "horn", Source: "deck", Kind: Start, Raw: 0}}, signals...),
	}
}

func TestValidateAcceptsVideoBracketEncodings(t *testing.T) {
	trial := bracketTrial(
		Signal{ID: "f-before", Source: "cam", Lane: "L1", Kind: TouchBefore, Raw: 1198},
		Signal{ID: "f-after", Source: "cam", Lane: "L1", Kind: TouchAfter, Raw: 1199},
		Signal{ID: "alias-before", Source: "cam", Lane: "L1", Kind: Touch, TouchPhase: "no_touch", Raw: 1200},
		Signal{ID: "alias-after", Source: "cam", Lane: "L1", Kind: VideoTouch, Phase: "contact", Raw: 1201},
	)
	if err := trial.Validate(); err != nil {
		t.Fatalf("bracket encodings must validate: %v", err)
	}
}

func TestValidateRejectsMisplacedFramePhase(t *testing.T) {
	cases := []Signal{
		{ID: "pad-tagged", Source: "pad", Lane: "L1", Kind: Touch, Raw: 1498, TouchPhase: "before"},
		{ID: "leave-tagged", Source: "cam", Lane: "L1", Kind: Leave, Raw: 1206, Phase: "after"},
		{ID: "bad-phase", Source: "cam", Lane: "L1", Kind: Touch, Raw: 1200, TouchPhase: "guess"},
		{ID: "wrong-lane", Source: "cam", Lane: "L9", Kind: TouchBefore, Raw: 1200},
		{ID: "timer-frame", Source: "deck", Kind: TouchBefore, Raw: 1},
	}
	for _, sig := range cases {
		trial := bracketTrial(sig)
		if err := trial.Validate(); err == nil {
			t.Errorf("signal %s should be rejected", sig.ID)
		}
	}
}
