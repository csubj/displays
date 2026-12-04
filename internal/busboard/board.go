// Package busboard turns OneBusAway arrivals into what a bus board shows and
// decides when the panel has to be repainted.
//
// Everything here is a pure function of its inputs and a clock value, so the
// accuracy rules can be tested second by second without hardware:
//
//   - Countdowns are computed from absolute arrival times for the moment a
//     frame lands on the panel, rounded down, and "due" below one minute.
//   - A row stays on screen until the next paint lands, so every countdown is
//     computed for the latest moment it can still be showing. The only
//     exception is the soonest arrival, which is computed for the moment the
//     frame lands so that it is exact; when the repaint cap would leave it up
//     past its next tick-down, it is computed for that tick-down instead. No
//     row is ever higher than the true number of minutes left.
//   - A prediction whose vehicle has gone quiet, or a stop whose data is too
//     old, is drawn as unconfirmed rather than as live.
package busboard

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/csubj/displays/internal/transit"
)

// StaleAfter is how old a vehicle report (or a stop's last successful poll)
// may be before its arrivals are drawn as unconfirmed.
const StaleAfter = 180 * time.Second

// DefaultRows and PerRoute shape the 64x64 board: four routes, two times each.
const (
	DefaultRows = 4
	PerRoute    = 2
)

// Stop is one configured stop.
type Stop struct {
	ID    string
	Label string
	// Routes filters by route short name; empty shows every route.
	Routes []string
}

// Feed is the latest data for one stop.
type Feed struct {
	Stop     Stop
	Arrivals []transit.Arrival
	// LastSuccess is the (corrected) time of the stop's last good poll; zero
	// if it never succeeded.
	LastSuccess time.Time
}

// Time is one countdown on the board.
type Time struct {
	// At is the arrival's absolute time; Trip identifies it. Neither is drawn.
	At   time.Time
	Trip string
	// Minutes is whole minutes left at the evaluation time (0 when Due).
	Minutes   int
	Due       bool
	Confirmed bool
}

func (t Time) text() string {
	if t.Due {
		return "DUE"
	}
	return fmt.Sprint(t.Minutes)
}

// Row is one route.
type Row struct {
	// Route is the upstream short name; Label is what the pill shows.
	Route string
	Label string
	// Color is the route colour, "RRGGBB".
	Color string
	Times []Time
}

// Board is what one paint shows.
type Board struct {
	Title string
	Rows  []Row
	// Lead is the soonest arrival evaluated exactly at the landing time. The
	// planner compares it with what is on screen; it is not drawn as such.
	Lead *Time
}

// Empty is the "no buses" state.
func (b Board) Empty() bool { return len(b.Rows) == 0 }

// Key identifies what the board looks like. Two boards with the same key
// render the same pixels.
func (b Board) Key() string {
	var sb strings.Builder
	sb.WriteString(b.Title)
	for _, r := range b.Rows {
		fmt.Fprintf(&sb, "|%s#%s", r.Label, r.Color)
		for _, t := range r.Times {
			fmt.Fprintf(&sb, ",%s/%t", t.text(), t.Confirmed)
		}
	}
	return sb.String()
}

// RouteLabel is the pill text: a trailing " Line" is dropped ("C Line" ->
// "C") and the rest is cut to three characters.
func RouteLabel(route string) string {
	s := strings.ToUpper(strings.TrimSpace(route))
	s = strings.TrimSpace(strings.TrimSuffix(s, " LINE"))
	if r := []rune(s); len(r) > 3 {
		s = string(r[:3])
	}
	return s
}

// DefaultRouteColor is used when the agency publishes none (King County Metro
// green).
const DefaultRouteColor = "2E7D32"

// countdown is whole minutes from at to the arrival, due below one minute.
func countdown(arr, at time.Time) (minutes int, due bool) {
	d := arr.Sub(at)
	if d < time.Minute {
		return 0, true
	}
	return int(d / time.Minute), false
}

// nextTick is the first moment after at when countdown(arr, ·) shows a
// different value. At an exact minute boundary the old value still holds, so
// the change is one nanosecond after it; once due, the change is the arrival
// passing.
func nextTick(arr, at time.Time) time.Time {
	d := arr.Sub(at)
	if d < time.Minute {
		return arr.Add(time.Nanosecond)
	}
	return at.Add(d%time.Minute + time.Nanosecond)
}

type candidate struct {
	a         transit.Arrival
	at        time.Time
	confirmed bool
}

func routeAllowed(filter []string, route string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, f := range filter {
		f = strings.TrimSpace(f)
		if strings.EqualFold(f, route) || strings.EqualFold(RouteLabel(f), RouteLabel(route)) {
			return true
		}
	}
	return false
}

// candidates applies the filter, drops cancelled and passed trips, dedupes
// repeated trips (OneBusAway can list one trip under two vehicles; the newest
// report wins) and marks confidence, all as of land.
func candidates(feeds []Feed, land time.Time) []candidate {
	var out []candidate
	for _, f := range feeds {
		dataFresh := !f.LastSuccess.IsZero() && land.Sub(f.LastSuccess) <= StaleAfter
		best := map[string]int{}
		var list []candidate
		for _, a := range f.Arrivals {
			if a.Cancelled || !routeAllowed(f.Stop.Routes, a.Route) {
				continue
			}
			at := a.Time()
			if at.IsZero() || at.Before(land) {
				continue
			}
			confirmed := dataFresh && a.Predicted && !a.LastUpdate.IsZero() && land.Sub(a.LastUpdate) <= StaleAfter
			c := candidate{a: a, at: at, confirmed: confirmed}
			key := fmt.Sprintf("%s|%d", a.TripID, a.ServiceDate)
			if a.TripID == "" {
				list = append(list, c)
				continue
			}
			if i, ok := best[key]; ok {
				if a.LastUpdate.After(list[i].a.LastUpdate) {
					list[i] = c
				}
				continue
			}
			best[key] = len(list)
			list = append(list, c)
		}
		out = append(out, list...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

// Build selects and evaluates the board for a paint that lands at land.
// nextLand is the earliest moment the following paint can land (the paint
// start plus the repaint cap plus the upload time); slack covers tick and
// upload-time variance.
func Build(title string, feeds []Feed, land, nextLand time.Time, slack time.Duration, rows int) Board {
	if rows <= 0 {
		rows = DefaultRows
	}
	cands := candidates(feeds, land)
	b := Board{Title: title}
	if len(cands) == 0 {
		return b
	}

	lead := cands[0]
	m, due := countdown(lead.at, land)
	b.Lead = &Time{At: lead.at, Trip: tripKey(lead.a), Minutes: m, Due: due, Confirmed: lead.confirmed}

	// When the soonest row would tick down before the next paint can land,
	// show it as of that tick-down: one minute low for a moment, never high.
	leadEval := land
	if tick := nextTick(lead.at, land); tick.Add(slack).Before(nextLand) {
		leadEval = tick
	}
	// Every other countdown stays up until the next paint lands: not before
	// nextLand (the cap), and not before the soonest row's displayed value
	// goes stale, which is what triggers that paint.
	othersEval := nextLand
	if stale := nextTick(lead.at, leadEval); stale.After(othersEval) {
		othersEval = stale
	}
	othersEval = othersEval.Add(slack)

	type group struct{ row Row }
	var groups []*group
	idx := map[string]*group{}
	for i, c := range cands {
		key := strings.ToUpper(c.a.Route)
		g, ok := idx[key]
		if !ok {
			if len(groups) == rows {
				continue
			}
			color := strings.ToUpper(c.a.RouteColor)
			if len(color) != 6 {
				color = DefaultRouteColor
			}
			g = &group{row: Row{Route: c.a.Route, Label: RouteLabel(c.a.Route), Color: color}}
			idx[key] = g
			groups = append(groups, g)
		}
		if len(g.row.Times) == PerRoute {
			continue
		}
		eval := othersEval
		if i == 0 {
			eval = leadEval
		}
		m, due := countdown(c.at, eval)
		g.row.Times = append(g.row.Times, Time{At: c.at, Trip: tripKey(c.a), Minutes: m, Due: due, Confirmed: c.confirmed})
	}
	for _, g := range groups {
		b.Rows = append(b.Rows, g.row)
	}
	return b
}

func tripKey(a transit.Arrival) string {
	return fmt.Sprintf("%s|%d|%s", a.TripID, a.ServiceDate, a.Route)
}

// times lists every countdown on the board.
func (b Board) times() []Time {
	var out []Time
	for _, r := range b.Rows {
		out = append(out, r.Times...)
	}
	return out
}
