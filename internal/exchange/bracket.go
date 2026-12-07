package exchange

import (
	"sort"

	"relayclock/internal/clock"
	"relayclock/internal/domain"
)

const (
	// PickInferred marks a touch endpoint reconstructed from a video bracket.
	PickInferred = "inferred"
	// ConflictTouchEvidence is the conflict type when pad and video evidence
	// for one lane/leg cannot both hold.
	ConflictTouchEvidence = "touch_evidence"
	// MeasurementEvidenceConflict marks a handover interval whose touch
	// endpoint has incompatible pad and video evidence.
	MeasurementEvidenceConflict = "evidence_conflict"
)

// Bracket is the inferred wall-touch interval from the two video frames that
// bracket contact: the last frame without touch and the next frame with
// contact already visible. Both frame identities stay attached so the segment
// always shows its two video bases.
type Bracket struct {
	Status       string         `json:"status"`
	Range        domain.Bounds  `json:"range_ms"`
	BeforeSignal string         `json:"before_signal"`
	AfterSignal  string         `json:"after_signal"`
	BeforeTime   *domain.Bounds `json:"before_time,omitempty"`
	AfterTime    *domain.Bounds `json:"after_time,omitempty"`
	Source       string         `json:"source,omitempty"`
}

// Conflict records incompatible touch evidence for one lane/leg.
type Conflict struct {
	Type      string         `json:"type"`
	Lane      string         `json:"lane"`
	Leg       int            `json:"leg"`
	Message   string         `json:"message"`
	PadSignal string         `json:"pad_signal"`
	PadTime   *domain.Bounds `json:"pad_time,omitempty"`
	Bracket   Bracket        `json:"bracket"`
}

type frameSide struct {
	observation clock.Observation
	role        string // domain.FrameBefore or domain.FrameAfter; "" for order-inferred frames
}

// windowOverlaps reports whether a projected observation interval meets a
// half-open planning window, using the same closed-interval convention as
// candidate selection.
func windowOverlaps(time *domain.Bounds, window domain.Window) bool {
	return time != nil && !(time.Hi < window.From || time.Lo >= window.To)
}

func intervalsOverlap(a *domain.Bounds, b domain.Bounds) bool {
	return a != nil && a.Lo <= b.Hi && a.Hi >= b.Lo
}

// buildBrackets pairs the before/after video frames collected for one
// lane/leg window. Only pairs whose two frames are both successfully
// projected produce an inferred range. Pairing stays within one camera source
// and follows native frame order.
func buildBrackets(sides []frameSide) []Bracket {
	bySource := make(map[string][]frameSide)
	for _, side := range sides {
		source := side.observation.Signal.Source
		bySource[source] = append(bySource[source], side)
	}
	sources := make([]string, 0, len(bySource))
	for source := range bySource {
		sources = append(sources, source)
	}
	sort.Strings(sources)

	var brackets []Bracket
	for _, source := range sources {
		frames := bySource[source]
		sort.SliceStable(frames, func(i, j int) bool {
			if frames[i].observation.Signal.Raw != frames[j].observation.Signal.Raw {
				return frames[i].observation.Signal.Raw < frames[j].observation.Signal.Raw
			}
			return frames[i].observation.Signal.ID < frames[j].observation.Signal.ID
		})

		// Explicitly labelled sides pair a before with the nearest later
		// after frame in native order.
		var pendingBefore []frameSide
		used := make(map[string]bool)
		for _, frame := range frames {
			sig := frame.observation.Signal
			if used[sig.ID] {
				continue
			}
			switch frame.role {
			case domain.FrameBefore:
				pendingBefore = append(pendingBefore, frame)
			case domain.FrameAfter:
				for i := len(pendingBefore) - 1; i >= 0; i-- {
					before := pendingBefore[i]
					if before.observation.Signal.Raw < sig.Raw {
						bracket, ok := makeBracket(before, frame)
						if ok {
							brackets = append(brackets, bracket)
							used[before.observation.Signal.ID] = true
							used[sig.ID] = true
						}
						pendingBefore = append(pendingBefore[:i], pendingBefore[i+1:]...)
						break
					}
				}
			}
		}

		// Untyped video touch frames (two contact-bracket frames encoded as
		// plain video "touch" signals) get roles from frame order: the lower
		// frame number is the no-contact boundary, the higher one the contact.
		var untyped []frameSide
		for _, frame := range frames {
			if used[frame.observation.Signal.ID] || frame.role != "" {
				continue
			}
			untyped = append(untyped, frame)
		}
		for i := 0; i+1 < len(untyped); i += 2 {
			before, after := untyped[i], untyped[i+1]
			if before.observation.Signal.Raw >= after.observation.Signal.Raw {
				continue
			}
			if bracket, ok := makeBracket(before, after); ok {
				brackets = append(brackets, bracket)
			}
		}
	}

	sort.SliceStable(brackets, func(i, j int) bool {
		if brackets[i].Range.Lo != brackets[j].Range.Lo {
			return brackets[i].Range.Lo < brackets[j].Range.Lo
		}
		return brackets[i].BeforeSignal < brackets[j].BeforeSignal
	})
	return brackets
}

// makeBracket derives the conservative outer touch interval from the two
// projected frame intervals. For point projections this is exactly the span
// between the last no-touch frame and the next contact frame.
func makeBracket(before, after frameSide) (Bracket, bool) {
	bt := before.observation.Time
	at := after.observation.Time
	if bt == nil || at == nil {
		return Bracket{}, false
	}
	lo, hi := bt.Lo, at.Hi
	if lo > hi {
		lo, hi = hi, lo
	}
	return Bracket{
		Status:       PickInferred,
		Range:        domain.Bounds{Lo: lo, Hi: hi},
		BeforeSignal: before.observation.Signal.ID,
		AfterSignal:  after.observation.Signal.ID,
		BeforeTime:   bt,
		AfterTime:    at,
		Source:       before.observation.Signal.Source,
	}, true
}

// ResolveTouch merges the pad pick with the video brackets of one lane/leg.
//
//   - No brackets: the pad pick is returned unchanged.
//   - No selected pad but at least one valid bracket: the touch endpoint is
//     the primary inferred range; every bracket keeps both frame IDs.
//   - A unique selected pad compatible with a bracket: the pad remains the
//     authoritative touch evidence and the brackets stay attached as the two
//     video bases.
//   - A selected pad incompatible with every bracket: the pad stays the
//     numeric endpoint but the pick carries a Conflict; the handover
//     measurement is marked by the report layer.
//   - An ambiguous pad pick stays ambiguous while the brackets remain
//     available for review.
func ResolveTouch(pad Pick, padTime *domain.Bounds, brackets []Bracket, lane string, leg int) Pick {
	if len(brackets) == 0 {
		return pad
	}
	pad.Brackets = brackets

	if pad.Status == "missing" {
		primary := brackets[0]
		frameIDs := make([]string, 0, len(brackets)*2)
		for _, b := range brackets {
			frameIDs = append(frameIDs, b.BeforeSignal, b.AfterSignal)
		}
		r := primary.Range
		return Pick{
			Status:     PickInferred,
			Time:       &r,
			Brackets:   brackets,
			Candidates: frameIDs,
		}
	}

	if pad.Status == "observed" && pad.Signal != "" {
		for i := range brackets {
			if intervalsOverlap(padTime, brackets[i].Range) {
				return pad
			}
		}
		bracket := brackets[0]
		pad.Conflict = &Conflict{
			Type:      ConflictTouchEvidence,
			Lane:      lane,
			Leg:       leg,
			Message:   "The backfilled pad touch lies outside the video frame bracket for this lane and leg.",
			PadSignal: pad.Signal,
			PadTime:   padTime,
			Bracket:   bracket,
		}
	}
	return pad
}
