package busboard

import (
	"testing"
	"time"

	"github.com/csubj/displays/internal/transit"
)

type paint struct {
	start, land time.Time
	regular     bool
	board       Board
}

// simulate runs the planner on a 1-second tick for d, with uploads taking u.
// feedAt returns the data available at a moment (so predictions can move).
func simulate(start time.Time, d, u time.Duration, feedAt func(time.Time) []Feed) []paint {
	p := Planner{}
	var shown *Shown
	var pending *paint
	var paints []paint
	for now := start; now.Before(start.Add(d)); now = now.Add(time.Second) {
		if pending != nil {
			if now.Before(pending.land) {
				continue
			}
			capFrom := pending.start
			if !pending.regular && shown != nil {
				capFrom = shown.CapFrom
			}
			shown = &Shown{Board: pending.board, Start: pending.start, Land: pending.land, CapFrom: capFrom}
			paints = append(paints, *pending)
			pending = nil
		}
		dec := p.Decide(now, u, "T", feedAt(now), shown)
		if dec.Paint {
			pending = &paint{start: now, land: now.Add(u), regular: dec.Regular, board: dec.Board}
		}
	}
	return paints
}

// onScreen returns the board visible at s.
func onScreen(paints []paint, s time.Time) (Board, bool) {
	var b Board
	ok := false
	for _, p := range paints {
		if p.land.After(s) {
			break
		}
		b, ok = p.board, true
	}
	return b, ok
}

func trueValue(at, s time.Time) (int, bool) { return countdown(at, s) }

// check asserts the accuracy rules second by second. It returns how many
// seconds the soonest row on screen was not exact.
func check(t *testing.T, paints []paint, start time.Time, d time.Duration, feedAt func(time.Time) []Feed) (leadInexact int) {
	t.Helper()
	for s := start; s.Before(start.Add(d)); s = s.Add(time.Second) {
		b, ok := onScreen(paints, s)
		if !ok {
			continue
		}
		var lead *Time
		for _, r := range b.Rows {
			for i := range r.Times {
				tm := r.Times[i]
				if lead == nil || tm.At.Before(lead.At) {
					lead = &r.Times[i]
				}
				if tm.At.Before(s) {
					// A bus that has passed may stay up only until the
					// departure repaint lands.
					if s.Sub(tm.At) > 2*time.Second {
						t.Fatalf("%v: passed arrival %s still shown %v after it left", s.Sub(start), tm.Trip, s.Sub(tm.At))
					}
					continue
				}
				m, due := trueValue(tm.At, s)
				shownM := tm.Minutes
				if tm.Due {
					shownM = 0
				}
				if due {
					m = 0
				}
				if shownM > m {
					t.Fatalf("%v: %s shows %d but only %d minutes remain (overstated)", s.Sub(start), tm.Trip, shownM, m)
				}
			}
		}
		if lead != nil && !lead.At.Before(s) {
			m, due := trueValue(lead.At, s)
			if m != lead.Minutes || due != lead.Due {
				leadInexact++
			}
		}
	}
	return leadInexact
}

func checkGaps(t *testing.T, paints []paint) {
	t.Helper()
	var last *paint
	for i := range paints {
		p := &paints[i]
		if !p.regular {
			continue
		}
		if last != nil && p.start.Sub(last.start) < DefaultCap {
			t.Fatalf("regular paints %v apart at %v", p.start.Sub(last.start), p.start)
		}
		last = p
	}
}

func scheduleFeed(as []transit.Arrival) func(time.Time) []Feed {
	return func(now time.Time) []Feed {
		return []Feed{{Stop: Stop{Routes: []string{"21", "22"}}, Arrivals: as, LastSuccess: now}}
	}
}

func TestPlannerThirtyMinutesStable(t *testing.T) {
	start := t0.Add(17 * time.Second) // arbitrary phase
	var as []transit.Arrival
	for i := range 6 {
		at := start.Add(time.Duration(3*60+20+i*7*60+i*13) * time.Second)
		as = append(as, arr("21-"+string(rune('a'+i)), "21", at))
		as = append(as, arr("22-"+string(rune('a'+i)), "22", at.Add(4*time.Minute+41*time.Second)))
	}
	for _, a := range as {
		a.LastUpdate = start
	}
	feedAt := func(now time.Time) []Feed {
		list := make([]transit.Arrival, len(as))
		for i, a := range as {
			a.LastUpdate = now
			list[i] = a
		}
		return []Feed{{Stop: Stop{Routes: []string{"21", "22"}}, Arrivals: list, LastSuccess: now}}
	}
	const d = 30 * time.Minute
	u := 4600 * time.Millisecond
	paints := simulate(start, d, u, feedAt)
	checkGaps(t, paints)
	inexact := check(t, paints, start, d, feedAt)

	regular := 0
	for _, p := range paints {
		if p.regular {
			regular++
		}
	}
	if regular < 25 || regular > 32 || len(paints) > 45 {
		t.Fatalf("%d paints (%d regular) in 30 min", len(paints), regular)
	}
	// The soonest row is exact except for a second or two at each tick-down,
	// and for up to a minute after the lead bus changes (the new lead is
	// shown one minute low until paints are back in step with it). check
	// already failed the test if any row was ever overstated.
	leads := 0
	for _, a := range as {
		if a.Time().Before(start.Add(d)) {
			leads++
		}
	}
	t.Logf("30 min: %d paints (%d regular), soonest inexact %d s, %d lead buses", len(paints), regular, inexact, leads)
	if limit := 61*leads + 2*regular; inexact > limit {
		t.Fatalf("soonest row inexact for %d s of %d (limit %d)", inexact, int(d/time.Second), limit)
	}
}

func TestPlannerSoonestExactInSteadyState(t *testing.T) {
	start := t0.Add(41 * time.Second)
	lead := arr("lead", "21", start.Add(25*time.Minute+7*time.Second))
	f := scheduleFeed([]transit.Arrival{lead})
	feedAt := func(now time.Time) []Feed { x := f(now); x[0].Arrivals[0].LastUpdate = now; return x }
	u := 4600 * time.Millisecond
	paints := simulate(start, 10*time.Minute, u, feedAt)
	checkGaps(t, paints)
	// After the second paint (the first realigns), the lead may be off only
	// in the window between its tick-down and the next frame landing.
	steady := paints[1].land
	bad := 0
	for s := steady; s.Before(start.Add(10 * time.Minute)); s = s.Add(time.Second) {
		b, _ := onScreen(paints, s)
		m, _ := countdown(lead.Time(), s)
		if b.Rows[0].Times[0].Minutes != m {
			bad++
		}
	}
	t.Logf("steady state: soonest inexact %d s over %d paints", bad, len(paints))
	if bad > 2*9 {
		t.Fatalf("soonest row inexact for %d s in steady state", bad)
	}
}

func TestPlannerJitteryPredictionsNeverOverstate(t *testing.T) {
	start := t0.Add(3 * time.Second)
	base := []time.Duration{4*time.Minute + 10*time.Second, 11 * time.Minute, 19*time.Minute + 30*time.Second, 27 * time.Minute}
	feedAt := func(now time.Time) []Feed {
		// Each 30 s poll moves every prediction by up to +-25 s.
		poll := int(now.Sub(start) / (30 * time.Second))
		var list []transit.Arrival
		for i, b := range base {
			j := time.Duration(((poll*7+i*13)%11)-5) * 5 * time.Second
			list = append(list, arr("t"+string(rune('a'+i)), "21", start.Add(b+j)))
			list[i].LastUpdate = now
		}
		return []Feed{{Stop: Stop{}, Arrivals: list, LastSuccess: now}}
	}
	// Compare what is on screen with the data available at each second.
	// The soonest row may only be overstated while the repaint that fixes it
	// is uploading; other rows may lag a prediction that moved earlier by at
	// most one minute, until the next paint.
	const d = 25 * time.Minute
	u := 4600 * time.Millisecond
	paints := simulate(start, d, u, feedAt)
	checkGaps(t, paints)
	leadOver, otherOver := 0, 0
	for s := start; s.Before(start.Add(d)); s = s.Add(time.Second) {
		b, ok := onScreen(paints, s)
		if !ok || b.Empty() {
			continue
		}
		now := map[string]time.Time{}
		for _, a := range feedAt(s)[0].Arrivals {
			now[tripKey(a)] = a.Time()
		}
		first := true
		for _, r := range b.Rows {
			for _, tm := range r.Times {
				at, ok := now[tm.Trip]
				if !ok || at.Before(s) {
					continue
				}
				m, due := countdown(at, s)
				if due {
					m = 0
				}
				if over := value(tm) - m; over > 0 {
					if over > 1 {
						t.Fatalf("+%v: %s shows %d with %d left", s.Sub(start), tm.Trip, value(tm), m)
					}
					if first {
						leadOver++
					} else {
						otherOver++
					}
				}
				first = false
			}
		}
	}
	paintsCount := len(paints)
	t.Logf("25 min jittery: %d paints, soonest overstated %d s, others %d s", paintsCount, leadOver, otherOver)
	if leadOver > paintsCount*int(u/time.Second+2) {
		t.Fatalf("soonest row overstated for %d s", leadOver)
	}
	if otherOver > int(d/time.Second)/10 {
		t.Fatalf("other rows overstated for %d s of %d", otherOver, int(d/time.Second))
	}
}

func TestPlannerExemptEvents(t *testing.T) {
	p := Planner{}
	u := 4 * time.Second
	now := t0
	// Lands at +4 s showing 1 (118 s away); ticks to due at +62 s.
	lead := arr("lead", "21", now.Add(122*time.Second))
	next := arr("next", "21", now.Add(8*time.Minute+30*time.Second))
	feeds := []Feed{{Arrivals: []transit.Arrival{lead, next}, LastSuccess: now}}
	first := p.Decide(now, u, "T", feeds, nil)
	if !first.Paint || !first.Regular || first.Board.Rows[0].Times[0].Minutes != 1 {
		t.Fatalf("first paint: %+v", first)
	}
	shown := &Shown{Board: first.Board, Start: now, Land: now.Add(u), CapFrom: now}

	// 20 s later nothing exempt has happened: capped.
	if d := p.Decide(now.Add(20*time.Second), u, "T", feeds, shown); d.Paint {
		t.Fatal("non-exempt paint inside the cap")
	}
	// At +59 s the frame would land at +63 s, after the lead became due.
	d := p.Decide(now.Add(59*time.Second), u, "T", feeds, shown)
	if !d.Paint || d.Regular || !d.Board.Rows[0].Times[0].Due {
		t.Fatalf("becoming due must paint as exempt: %+v", d)
	}
	shown = &Shown{Board: d.Board, Start: now.Add(59 * time.Second), CapFrom: now}
	// Lead departs at +122 s: paint once its arrival time is passed at land.
	if d := p.Decide(now.Add(119*time.Second), u, "T", feeds, shown); !d.Paint {
		t.Fatal("departure must repaint")
	}
	// No buses -> exempt switch.
	empty := []Feed{{LastSuccess: now}}
	if d := p.Decide(now.Add(40*time.Second), u, "T", empty, shown); !d.Paint || !d.Board.Empty() {
		t.Fatal("switch to no buses must repaint")
	}
	// Fresh data moves the lead earlier inside the cap: repaint now.
	shown = &Shown{Board: first.Board, Start: now, Land: now.Add(u), CapFrom: now}
	earlier := arr("lead", "21", now.Add(70*time.Second))
	moved := []Feed{{Arrivals: []transit.Arrival{earlier, next}, LastSuccess: now}}
	if d := p.Decide(now.Add(30*time.Second), u, "T", moved, shown); !d.Paint {
		t.Fatal("an overstated soonest arrival must repaint inside the cap")
	}
	// Unchanged content: nothing to upload.
	sameAt := now.Add(65 * time.Second)
	b := p.Decide(sameAt, u, "T", feeds, nil).Board
	if d := p.Decide(sameAt, u, "T", feeds, &Shown{Board: b, Start: now, CapFrom: now}); d.Paint {
		t.Fatal("identical board must not be uploaded")
	}
}

func TestUploadEstimateShiftsPaints(t *testing.T) {
	e := NewUploadEstimate(20)
	if e.Get() != 23*PixooCommandGap {
		t.Fatalf("seed %v", e.Get())
	}
	e.Observe(9 * time.Second)
	if e.Get() != (4600*time.Millisecond+9*time.Second)/2 {
		t.Fatalf("after one sample %v", e.Get())
	}
	// A longer upload makes the planner start the aligned paint earlier.
	start := t0
	lead := arr("lead", "21", start.Add(10*time.Minute+30*time.Second))
	feedAt := func(now time.Time) []Feed { return []Feed{{Arrivals: []transit.Arrival{lead}, LastSuccess: now}} }
	fast := simulate(start, 4*time.Minute, 2*time.Second, feedAt)
	slow := simulate(start, 4*time.Minute, 9*time.Second, feedAt)
	if len(fast) < 3 || len(slow) < 3 {
		t.Fatalf("paints fast=%d slow=%d", len(fast), len(slow))
	}
	if !slow[2].start.Before(fast[2].start) || slow[2].land.Sub(fast[2].land).Abs() > 2*time.Second {
		t.Fatalf("fast %v->%v, slow %v->%v: want earlier start, same landing", fast[2].start, fast[2].land, slow[2].start, slow[2].land)
	}
}
