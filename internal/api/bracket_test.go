package api_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"relayclock/internal/domain"
	"relayclock/internal/exchange"
	"relayclock/internal/report"
)

const bracketURL = "/trials/bracket-practice"

func readBracketReview(t *testing.T, handler http.Handler) report.Review {
	t.Helper()
	var review report.Review
	raw := request(t, handler, http.MethodGet, bracketURL+"/replay", nil, 200)
	if err := json.Unmarshal(raw, &review); err != nil {
		t.Fatal(err)
	}
	return review
}

func TestVideoBracketFlowAndPadReconciliation(t *testing.T) {
	handler := reopen(t, t.TempDir())
	request(t, handler, http.MethodPost, "/trials", fixture(t, "bracket-practice.json"), 201)

	first := readBracketReview(t, handler)
	if first.Replay.Revision != 1 || len(first.Splits) != 4 || len(first.Replay.Boundaries) != 4 {
		t.Fatalf("unexpected bracket import: revision=%d splits=%d boundaries=%d",
			first.Replay.Revision, len(first.Splits), len(first.Replay.Boundaries))
	}
	l1Leg1 := first.Replay.Boundaries[0]
	if l1Leg1.Lane != "L1" || l1Leg1.Leg != 1 || l1Leg1.Touch.Status != exchange.PickInferred {
		t.Fatalf("L1 leg1 must be inferred: %#v", l1Leg1.Touch)
	}
	wantL1Range := domain.Bounds{Lo: 29950, Hi: 29975}
	if l1Leg1.Touch.Time == nil || *l1Leg1.Touch.Time != wantL1Range {
		t.Fatalf("L1 bracket range wrong: %#v", l1Leg1.Touch.Time)
	}
	bracket := l1Leg1.Touch.Brackets[0]
	if bracket.BeforeSignal != "l1-frame-before" || bracket.AfterSignal != "l1-frame-after" {
		t.Fatalf("both video frames must be retained: %#v", bracket)
	}
	if first.Splits[0].Exchange.Time == nil ||
		*first.Splits[0].Exchange.Time != (domain.Bounds{Lo: 175, Hi: 200}) {
		t.Fatalf("inferred exchange wrong: %#v", first.Splits[0].Exchange)
	}
	l2Leg1 := first.Replay.Boundaries[2]
	if l2Leg1.Touch.Status != exchange.PickInferred ||
		l2Leg1.Touch.Brackets[0].BeforeSignal != "l2-frame-before" ||
		l2Leg1.Touch.Brackets[0].AfterSignal != "l2-frame-after" {
		t.Fatalf("L2 leg1 bracket missing: %#v", l2Leg1.Touch)
	}

	csv1 := request(t, handler, http.MethodGet, bracketURL+"/splits.csv", nil, 200)
	if want := fixture(t, "bracket-r1.csv"); !bytes.Equal(csv1, want) {
		t.Fatalf("r1 CSV differs:\nwant:\n%s\ngot:\n%s", want, csv1)
	}

	// Backfill the real pad touches at revision 1.
	request(t, handler, http.MethodPost, bracketURL+"/signals", fixture(t, "pad-backfill.json"), 200)
	second := readBracketReview(t, handler)
	if second.Replay.Revision != 2 {
		t.Fatalf("backfill must advance revision to 2, got %d", second.Replay.Revision)
	}
	l1 := second.Replay.Boundaries[0].Touch
	if l1.Status != "observed" || l1.Signal != "l1-touch1-pad" || l1.Conflict != nil {
		t.Fatalf("pad inside bracket must become the touch evidence: %#v", l1)
	}
	if len(l1.Brackets) != 1 || l1.Brackets[0].BeforeSignal != "l1-frame-before" ||
		l1.Brackets[0].AfterSignal != "l1-frame-after" {
		t.Fatalf("compatible pad must keep both video bases visible: %#v", l1.Brackets)
	}
	if ex := second.Splits[0].Exchange; ex.Status != "bounded" || ex.Conflict != nil ||
		ex.Time == nil || *ex.Time != (domain.Bounds{Lo: 190, Hi: 190}) {
		t.Fatalf("L1 exchange should stay bounded on pad: %#v", ex)
	}
	l2 := second.Replay.Boundaries[2].Touch
	if l2.Status != "observed" || l2.Signal != "l2-touch1-pad" || l2.Conflict == nil ||
		l2.Conflict.Bracket.Range != (domain.Bounds{Lo: 30000, Hi: 30025}) {
		t.Fatalf("pad outside bracket must carry a conflict: %#v", l2.Conflict)
	}
	conflictExchange := second.Splits[2].Exchange
	if conflictExchange == nil || conflictExchange.Status != exchange.MeasurementEvidenceConflict ||
		conflictExchange.Conflict == nil || conflictExchange.Time == nil ||
		*conflictExchange.Time != (domain.Bounds{Lo: -200, Hi: -200}) {
		t.Fatalf("L2 handover must be marked evidence_conflict: %#v", conflictExchange)
	}
	if len(second.Conflicts) != 1 || second.Conflicts[0].PadSignal != "l2-touch1-pad" ||
		second.Conflicts[0].Lane != "L2" || second.Conflicts[0].Leg != 1 {
		t.Fatalf("review conflicts aggregate wrong: %#v", second.Conflicts)
	}

	csv2 := request(t, handler, http.MethodGet, bracketURL+"/splits.csv", nil, 200)
	if want := fixture(t, "bracket-r2.csv"); !bytes.Equal(csv2, want) {
		t.Fatalf("r2 CSV differs:\nwant:\n%s\ngot:\n%s", want, csv2)
	}

	// Stale revision is rejected before duplicate IDs are considered.
	request(t, handler, http.MethodPost, bracketURL+"/signals", fixture(t, "pad-backfill.json"), 409)

	// A phase tag on a pad signal is invalid and must not change the snapshot.
	bad := []byte(`{"revision":2,"signals":[{"id":"bad-pad-phase","source":"pad","lane":"L1","kind":"touch","raw":1,"touch_phase":"before"}]}`)
	request(t, handler, http.MethodPost, bracketURL+"/signals", bad, 400)
	current := request(t, handler, http.MethodGet, bracketURL, nil, 200)
	if !bytes.Contains(current, []byte(`"revision":2`)) {
		t.Fatalf("failed batch must leave revision 2 snapshot: %s", current)
	}
}

func TestBracketWorkshopBriefAndLaneSheet(t *testing.T) {
	handler := reopen(t, t.TempDir())
	request(t, handler, http.MethodPost, "/trials", fixture(t, "bracket-practice.json"), 201)
	desk := parseResponse[deskSnapshot](t, request(t, handler, http.MethodGet, bracketURL+"/workshop", nil, 200))
	l1 := desk.Brief.Lanes[0]
	if l1.Lane != "L1" || l1.Touches.Inferred != 1 || l1.Touches.Observed != 1 ||
		l1.ExchangeConflicts != 0 {
		t.Fatalf("L1 brief tally wrong: %+v", l1.Touches)
	}
	l2 := desk.Brief.Lanes[1]
	if l2.Lane != "L2" || l2.Touches.Inferred != 1 {
		t.Fatalf("L2 should show one inferred touch at r1: %+v", l2.Touches)
	}
	sheet := request(t, handler, http.MethodGet, bracketURL+"/workshop/lanes.csv?revision=1", nil, 200)
	rows, err := csv.NewReader(bytes.NewReader(sheet)).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("lane sheet must have header + two lanes: %v %d rows", err, len(rows))
	}
	header := rows[0]
	index := make(map[string]int, len(header))
	for i, name := range header {
		index[name] = i
	}
	if _, ok := index["touch_inferred"]; !ok {
		t.Fatalf("lane sheet missing touch_inferred column: %s", sheet)
	}
	byLane := map[string][]string{}
	for _, row := range rows[1:] {
		byLane[row[index["lane"]]] = row
	}
	wantL1 := map[string]string{
		"planned": "2", "touch_observed": "1", "touch_missing": "0", "touch_ambiguous": "0",
		"touch_inferred": "1", "touch_conflict": "0", "exchange_conflicts": "0",
		"leave_observed": "1", "native_signals": "4", "mapped_signals": "4",
	}
	for column, want := range wantL1 {
		if got := byLane["L1"][index[column]]; got != want {
			t.Errorf("L1 %s = %q want %q (row %v)", column, got, want, byLane["L1"])
		}
	}
	if !strings.Contains(string(sheet), "touch_inferred,touch_conflict,exchange_conflicts") {
		t.Fatalf("header order changed:\n%s", sheet)
	}
}
