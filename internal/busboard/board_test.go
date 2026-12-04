package busboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/csubj/displays/internal/transit"
)

var t0 = time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC)

func arr(trip, route string, at time.Time) transit.Arrival {
	return transit.Arrival{TripID: trip, ServiceDate: 1, Route: route, Predicted: true,
		PredictedTime: at, ScheduledTime: at, LastUpdate: t0}
}

func feed(routes []string, as ...transit.Arrival) []Feed {
	return []Feed{{Stop: Stop{ID: "1_22630", Label: "35th Elmgrove", Routes: routes}, Arrivals: as, LastSuccess: t0}}
}

// build evaluates every row at land (nextLand == land disables the
// look-ahead), which is what the selection tests want.
func build(f []Feed, land time.Time) Board { return Build("T", f, land, land, 0, DefaultRows) }

func TestRouteFilter(t *testing.T) {
	b := build(feed([]string{"44", "31"},
		arr("a", "44", t0.Add(3*time.Minute)), arr("b", "62", t0.Add(4*time.Minute)), arr("c", "31", t0.Add(5*time.Minute))), t0)
	if len(b.Rows) != 2 || b.Rows[0].Route != "44" || b.Rows[1].Route != "31" {
		t.Fatalf("rows %+v", b.Rows)
	}
	// "C Line" in the filter matches upstream "C Line" and a filter of "C".
	b = build(feed([]string{"C"}, arr("a", "C Line", t0.Add(3*time.Minute))), t0)
	if len(b.Rows) != 1 || b.Rows[0].Label != "C" {
		t.Fatalf("C Line rows %+v", b.Rows)
	}
}

func TestCancelledAndPassedExcluded(t *testing.T) {
	c := arr("x", "21", t0.Add(2*time.Minute))
	c.Cancelled = true
	b := build(feed(nil, c, arr("old", "21", t0.Add(-time.Second)), arr("y", "21", t0.Add(9*time.Minute))), t0)
	if len(b.Rows) != 1 || len(b.Rows[0].Times) != 1 || b.Rows[0].Times[0].Minutes != 9 {
		t.Fatalf("rows %+v", b.Rows)
	}
}

func TestDuplicateTripKeepsNewest(t *testing.T) {
	stale := arr("t", "21", t0.Add(20*time.Minute))
	stale.LastUpdate = t0.Add(-270 * time.Second)
	fresh := arr("t", "21", t0.Add(19*time.Minute))
	fresh.LastUpdate = t0.Add(-22 * time.Second)
	b := build(feed(nil, stale, fresh), t0)
	if n := len(b.Rows[0].Times); n != 1 {
		t.Fatalf("duplicate trip shown %d times", n)
	}
	if got := b.Rows[0].Times[0]; got.Minutes != 19 || !got.Confirmed {
		t.Fatalf("kept %+v, want the fresh report", got)
	}
}

func TestDuplicateFromFixture(t *testing.T) {
	body, err := os.ReadFile("../transit/testdata/arrivals-1_22630-evening.json")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
	defer ts.Close()
	c := transit.New(ts.URL, "k", time.Second)
	got, err := c.Arrivals(context.Background(), "1_22630", time.Hour, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	now := got.ServerTime
	b := Build("35th Elmgrove", []Feed{{Stop: Stop{Routes: []string{"21"}}, Arrivals: got.List, LastSuccess: now}}, now, now, 0, 4)
	// Four entries, one duplicated trip: route 21 shows its two soonest
	// distinct trips, 11 min 2 s and 31 min 2 s away. The board stays up
	// until the lead ticks down (2 s later), so the second shows 30.
	if len(b.Rows) != 1 || len(b.Rows[0].Times) != 2 {
		t.Fatalf("rows %+v", b.Rows)
	}
	if a, z := b.Rows[0].Times[0], b.Rows[0].Times[1]; a.Minutes != 11 || z.Minutes != 30 || a.Trip == z.Trip {
		t.Fatalf("times %+v %+v", a, z)
	}
}

// offset puts the lead 30 s past a minute and every other arrival 45 s past
// one, so evaluating the other rows when the lead next ticks down (30 s on)
// does not change their whole minutes.
func offset(i, k int) time.Duration {
	if i == 0 && k == 0 {
		return 30 * time.Second
	}
	return 45 * time.Second
}

func TestGroupingAndLimits(t *testing.T) {
	var as []transit.Arrival
	for i, r := range []string{"1", "2", "3", "4", "5"} {
		for k := range 3 {
			as = append(as, arr(r+string(rune('a'+k)), r, t0.Add(time.Duration(i+1+10*k)*time.Minute+offset(i, k))))
		}
	}
	b := build(feed(nil, as...), t0)
	if len(b.Rows) != DefaultRows {
		t.Fatalf("%d rows, want %d", len(b.Rows), DefaultRows)
	}
	for i, r := range b.Rows {
		if r.Route != []string{"1", "2", "3", "4"}[i] || len(r.Times) != PerRoute {
			t.Fatalf("row %d = %+v", i, r)
		}
		if r.Times[0].Minutes != i+1 || r.Times[1].Minutes != i+11 {
			t.Fatalf("row %d times %+v", i, r.Times)
		}
	}
}

func TestEmpty(t *testing.T) {
	b := build(feed([]string{"21"}, arr("a", "44", t0.Add(3*time.Minute))), t0)
	if !b.Empty() || b.Lead != nil {
		t.Fatalf("want the no-buses state, got %+v", b)
	}
}

func TestConfidence(t *testing.T) {
	sched := arr("s", "21", t0.Add(5*time.Minute))
	sched.Predicted, sched.PredictedTime = false, time.Time{}
	sched.ScheduledTime = t0.Add(6*time.Minute + 30*time.Second)
	quiet := arr("q", "22", t0.Add(7*time.Minute+45*time.Second))
	quiet.LastUpdate = t0.Add(-StaleAfter - time.Second)
	fresh := arr("f", "23", t0.Add(8*time.Minute+45*time.Second))
	fresh.LastUpdate = t0.Add(-10 * time.Second)

	b := build(feed(nil, sched, quiet, fresh), t0)
	got := map[string]Time{}
	for _, r := range b.Rows {
		got[r.Route] = r.Times[0]
	}
	if s := got["21"]; s.Confirmed || s.Minutes != 6 {
		t.Errorf("scheduled-only %+v: want unconfirmed at the scheduled time", s)
	}
	if q := got["22"]; q.Confirmed || q.Minutes != 7 {
		t.Errorf("quiet vehicle %+v: want unconfirmed, last predicted time", q)
	}
	if f := got["23"]; !f.Confirmed {
		t.Errorf("fresh %+v: want confirmed", f)
	}

	// Prolonged outage: the stop's data is older than StaleAfter.
	f := feed(nil, fresh)
	f[0].LastSuccess = t0.Add(-StaleAfter - time.Second)
	if b := build(f, t0); b.Rows[0].Times[0].Confirmed {
		t.Error("outage: want every row unconfirmed")
	}
}

func TestCountdownRounding(t *testing.T) {
	cases := []struct {
		d       time.Duration
		minutes int
		due     bool
	}{
		{4*time.Minute + 50*time.Second, 4, false},
		{60 * time.Second, 1, false},
		{59 * time.Second, 0, true},
		{0, 0, true},
	}
	for _, c := range cases {
		m, due := countdown(t0.Add(c.d), t0)
		if m != c.minutes || due != c.due {
			t.Errorf("%v: got %d due=%v", c.d, m, due)
		}
	}
	// Ageing between fetch and paint: data fetched at t0, painted 25s later.
	b := build(feed(nil, arr("a", "21", t0.Add(5*time.Minute+10*time.Second))), t0.Add(25*time.Second))
	if m := b.Rows[0].Times[0].Minutes; m != 4 {
		t.Fatalf("countdown at paint time = %d, want 4 (fetch-time value would be 5)", m)
	}
}

func TestLaterRowsEvaluatedForTheirLastSecond(t *testing.T) {
	land := t0.Add(5 * time.Second)
	nextLand := land.Add(60 * time.Second)
	b := Build("T", feed(nil,
		arr("lead", "21", land.Add(3*time.Minute+59*time.Second)),
		arr("next", "21", land.Add(10*time.Minute+30*time.Second))), land, nextLand, 2*time.Second, 4)
	ts := b.Rows[0].Times
	if ts[0].Minutes != 3 {
		t.Fatalf("lead %+v, want exact 3", ts[0])
	}
	// Up until about nextLand+slack the second bus is 9.4 min away: show 9.
	if ts[1].Minutes != 9 {
		t.Fatalf("second %+v, want 9", ts[1])
	}
}

func TestLeadUnderstatedWhenCapBlocksItsTick(t *testing.T) {
	land := t0
	// The lead ticks from 3 to 2 at land+20s, but the next paint cannot land
	// before land+60s: show 2 already.
	b := Build("T", feed(nil, arr("lead", "21", land.Add(3*time.Minute+20*time.Second))), land, land.Add(60*time.Second), 2*time.Second, 4)
	if got := b.Rows[0].Times[0].Minutes; got != 2 {
		t.Fatalf("lead = %d, want 2", got)
	}
	if b.Lead.Minutes != 3 {
		t.Fatalf("Lead (exact at land) = %d, want 3", b.Lead.Minutes)
	}
}

func TestRouteLabel(t *testing.T) {
	for in, want := range map[string]string{"21": "21", "C Line": "C", "1 Line": "1", "RapidRide H": "RAP", "545": "545", "e line": "E"} {
		if got := RouteLabel(in); got != want {
			t.Errorf("RouteLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClockOffset(t *testing.T) {
	var c ClockOffset
	if !c.Observe(t0.Add(3*time.Second), t0) || c.Get() != 3*time.Second {
		t.Fatalf("first sample: %v", c.Get())
	}
	c.Observe(t0.Add(13*time.Second), t0) // smoothed 30 % toward 13s
	if got := c.Get(); got != 6*time.Second {
		t.Fatalf("smoothed = %v, want 6s", got)
	}
	if c.Observe(t0.Add(MaxClockOffset+time.Second), t0) || c.Get() != 6*time.Second {
		t.Fatalf("out-of-range sample must be ignored, got %v", c.Get())
	}
	if c.Observe(time.Time{}, t0) {
		t.Fatal("zero server time must be ignored")
	}
}
