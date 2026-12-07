package exchange

import (
	"sort"

	"relayclock/internal/clock"
	"relayclock/internal/domain"
)

type Pick struct {
	Status string `json:"status"`
	Signal string `json:"signal,omitempty"`
	// Time is the composite endpoint interval when the pick is reconstructed
	// from video brackets rather than from one signal.
	Time       *domain.Bounds `json:"time,omitempty"`
	Candidates []string       `json:"candidates,omitempty"`
	// Brackets are the valid video touch brackets behind this boundary; each
	// one retains both frame signal IDs.
	Brackets []Bracket `json:"brackets,omitempty"`
	Conflict *Conflict `json:"conflict,omitempty"`
}

type Boundary struct {
	Lane   string        `json:"lane"`
	Leg    int           `json:"leg"`
	Window domain.Window `json:"window"`
	Touch  Pick          `json:"touch"`
	Leave  *Pick         `json:"leave,omitempty"`
}

type Replay struct {
	Trial        string              `json:"trial"`
	Revision     uint64              `json:"revision"`
	Observations []clock.Observation `json:"observations"`
	Start        Pick                `json:"start"`
	Boundaries   []Boundary          `json:"boundaries"`
}

func Build(t domain.Trial) Replay {
	r := Replay{
		Trial:        t.ID,
		Revision:     t.Revision,
		Observations: make([]clock.Observation, 0, len(t.Signals)),
	}
	mapper := clock.New(t)
	sourceKind := make(map[string]domain.SourceKind, len(t.Sources))
	for _, source := range t.Sources {
		sourceKind[source.ID] = source.Kind
	}
	for _, signal := range t.Signals {
		r.Observations = append(r.Observations, mapper.Project(signal))
	}
	sort.Slice(r.Observations, func(i, j int) bool {
		return r.Observations[i].Signal.ID < r.Observations[j].Signal.ID
	})
	times := make(map[string]*domain.Bounds, len(r.Observations))
	for _, o := range r.Observations {
		times[o.Signal.ID] = o.Time
	}

	var starts []clock.Observation
	byLane := make(map[string][]clock.Observation)
	for _, o := range r.Observations {
		if o.Signal.Kind == domain.Start {
			if o.Time != nil {
				starts = append(starts, o)
			}
			continue
		}
		if o.Time != nil {
			byLane[o.Signal.Lane] = append(byLane[o.Signal.Lane], o)
		}
	}
	r.Start = pick(starts, nil)
	for _, lane := range t.Lanes {
		for i, w := range lane.Windows {
			padTouches, leaves, sides := partitionWindow(byLane[lane.ID], sourceKind, w)
			padPick := pick(padTouches, &w)
			var padTime *domain.Bounds
			if padPick.Signal != "" {
				padTime = times[padPick.Signal]
			}
			brackets := buildBrackets(sides)
			touch := ResolveTouch(padPick, padTime, brackets, lane.ID, i+1)
			b := Boundary{Lane: lane.ID, Leg: i + 1, Window: w, Touch: touch}
			if i < len(lane.Windows)-1 {
				outgoing := pick(leaves, &w)
				b.Leave = &outgoing
			}
			r.Boundaries = append(r.Boundaries, b)
		}
	}
	return r
}

// partitionWindow assigns projected lane observations overlapping a planning
// window to pad touches, video departures and video touch-bracket frames.
func partitionWindow(observations []clock.Observation, sourceKind map[string]domain.SourceKind, w domain.Window) (
	padTouches, leaves []clock.Observation, sides []frameSide,
) {
	for _, o := range observations {
		if !windowOverlaps(o.Time, w) {
			continue
		}
		signal := o.Signal
		switch {
		case signal.Kind == domain.Touch && sourceKind[signal.Source] == domain.Pad:
			padTouches = append(padTouches, o)
		case signal.Kind == domain.Leave && sourceKind[signal.Source] == domain.Video:
			leaves = append(leaves, o)
		case sourceKind[signal.Source] == domain.Video:
			if role, ok := signal.FrameRole(); ok {
				sides = append(sides, frameSide{observation: o, role: role})
			} else if signal.Kind == domain.Touch {
				// Untyped video touch frame; frame order supplies the side.
				sides = append(sides, frameSide{observation: o})
			}
		}
	}
	return padTouches, leaves, sides
}

func pick(observations []clock.Observation, window *domain.Window) Pick {
	if len(observations) == 0 {
		return Pick{Status: "missing"}
	}
	p := Pick{Status: "ambiguous"}
	for _, o := range observations {
		p.Candidates = append(p.Candidates, o.Signal.ID)
	}
	if len(observations) == 1 {
		only := observations[0]
		if window == nil || (only.Time.Lo >= window.From && only.Time.Hi < window.To) {
			p.Status = "observed"
			p.Signal = only.Signal.ID
		}
	}
	return p
}
