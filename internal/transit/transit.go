// Package transit reads live arrivals from the OneBusAway Puget Sound API
// (https://developer.onebusaway.org/api/where). OneBusAway joins every
// regional agency's real-time vehicle feed with its schedule, which makes it
// the most accurate public source for "when is the next bus".
//
// The client is built around three constraints:
//
//   - The API key travels in the query string, so no URL is ever formatted
//     into an error or a log line. net/http's *url.Error carries the full
//     URL; it is unwrapped before anything is reported.
//   - The rate budget is unpublished (the shared TEST key answers 429 after
//     a couple of calls), so responses are cached per stop for the caller's
//     poll interval, concurrent callers share one in-flight request, and a
//     429 pauses every request the client makes, not only the stop that got it.
//   - Countdowns are computed later, at paint time, from absolute times. The
//     client therefore returns absolute times plus the server's currentTime,
//     never "minutes away".
package transit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the OneBusAway Puget Sound API.
const DefaultBaseURL = "https://api.pugetsound.onebusaway.org"

// MaxBodyBytes caps a response. A busy stop's 60-minute window is ~20 KB.
const MaxBodyBytes = 1 << 20

// StopsCacheTTL is how long a stops-for-location answer is reused.
const StopsCacheTTL = 10 * time.Minute

// MaxCooldown bounds the backoff after a 429.
const MaxCooldown = 5 * time.Minute

// ErrCooldown is returned without contacting upstream while a 429 backoff is
// in force. Use errors.As with *CooldownError for the deadline.
var ErrCooldown = errors.New("transit: rate limited, cooling down")

// CooldownError reports when requests resume.
type CooldownError struct{ Until time.Time }

func (e *CooldownError) Error() string {
	return fmt.Sprintf("transit: rate limited, cooling down until %s", e.Until.Format(time.RFC3339))
}

// Unwrap lets errors.Is(err, ErrCooldown) match.
func (e *CooldownError) Unwrap() error { return ErrCooldown }

// Arrival is one trip's arrival at the stop.
type Arrival struct {
	TripID      string
	ServiceDate int64
	RouteID     string
	// Route is the route short name ("21", "C Line").
	Route    string
	Headsign string
	// RouteColor is the agency's route colour as "RRGGBB", or "".
	RouteColor string
	// Predicted is true when OneBusAway has real-time data for the trip.
	Predicted bool
	// PredictedTime is zero when there is no real-time prediction.
	PredictedTime time.Time
	ScheduledTime time.Time
	// LastUpdate is the vehicle's last real-time report, zero if never.
	LastUpdate time.Time
	Cancelled  bool
	VehicleID  string
}

// Time is the best estimate of when the trip reaches the stop.
func (a Arrival) Time() time.Time {
	if !a.PredictedTime.IsZero() {
		return a.PredictedTime
	}
	return a.ScheduledTime
}

// Arrivals is one stop's answer.
type Arrivals struct {
	StopID string
	// ServerTime is the response envelope's currentTime.
	ServerTime time.Time
	// FetchedAt is the local clock when the response arrived.
	FetchedAt time.Time
	List      []Arrival
}

// Stop is one stop from stops-for-location.
type Stop struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Direction string   `json:"direction"`
	Lat       float64  `json:"lat"`
	Lon       float64  `json:"lon"`
	Routes    []string `json:"routes"`
}

// Client talks to one OneBusAway deployment.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	// Timeout bounds each request. Default 10s.
	Timeout time.Duration
	// Now and Rand are injectable for tests.
	Now  func() time.Time
	Rand func() float64

	key string

	mu       sync.Mutex
	arrivals map[string]*entry[Arrivals]
	stops    map[string]*entry[[]Stop]
	cooldown time.Time
	strikes  int
}

type entry[T any] struct {
	done    chan struct{}
	val     T
	err     error
	expires time.Time
}

// New returns a client that authenticates with key.
func New(baseURL, key string, timeout time.Duration) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{
		BaseURL:  strings.TrimRight(baseURL, "/"),
		HTTP:     &http.Client{},
		Timeout:  timeout,
		key:      key,
		arrivals: map[string]*entry[Arrivals]{},
		stops:    map[string]*entry[[]Stop]{},
	}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) rand() float64 {
	if c.Rand != nil {
		return c.Rand()
	}
	return rand.Float64()
}

// CooldownUntil reports the end of the current 429 backoff, zero if none.
func (c *Client) CooldownUntil() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now().Before(c.cooldown) {
		return c.cooldown
	}
	return time.Time{}
}

// Arrivals returns arrivals at stopID within lookahead. A cached answer
// younger than ttl is returned without a request, and concurrent callers
// for the same stop share one request.
func (c *Client) Arrivals(ctx context.Context, stopID string, lookahead, ttl time.Duration) (Arrivals, error) {
	key := stopID + "|" + strconv.Itoa(int(lookahead/time.Minute))
	return cached(c, c.arrivals, key, ttl, func() (Arrivals, error) {
		return c.fetchArrivals(ctx, stopID, lookahead)
	})
}

// StopsNear lists stops within radiusM metres of a coordinate.
func (c *Client) StopsNear(ctx context.Context, lat, lon float64, radiusM int) ([]Stop, error) {
	key := fmt.Sprintf("%.5f|%.5f|%d", lat, lon, radiusM)
	return cached(c, c.stops, key, StopsCacheTTL, func() ([]Stop, error) {
		return c.fetchStops(ctx, lat, lon, radiusM)
	})
}

func cached[T any](c *Client, m map[string]*entry[T], key string, ttl time.Duration, fetch func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := m[key]; ok {
		select {
		case <-e.done:
			if e.err == nil && c.now().Before(e.expires) {
				c.mu.Unlock()
				return e.val, nil
			}
		default:
			// In flight: wait for it.
			c.mu.Unlock()
			<-e.done
			return e.val, e.err
		}
	}
	if until := c.cooldown; c.now().Before(until) {
		c.mu.Unlock()
		var zero T
		return zero, &CooldownError{Until: until}
	}
	e := &entry[T]{done: make(chan struct{})}
	m[key] = e
	c.mu.Unlock()

	val, err := fetch()

	c.mu.Lock()
	e.val, e.err = val, err
	e.expires = c.now().Add(ttl)
	if err != nil {
		delete(m, key)
	}
	c.mu.Unlock()
	close(e.done)
	return val, err
}

// rateLimited starts or extends the client-wide cooldown. Callers hold no lock.
func (c *Client) rateLimited(retryAfter time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := retryAfter
	if d <= 0 {
		d = time.Minute << min(c.strikes, 3)
		d = min(d, MaxCooldown)
		// +-20 % jitter so several displayd instances (or restarts) spread out.
		d = time.Duration(float64(d) * (0.8 + 0.4*c.rand()))
	}
	c.strikes++
	until := c.now().Add(d)
	if until.After(c.cooldown) {
		c.cooldown = until
	}
	return c.cooldown
}

func (c *Client) succeeded() {
	c.mu.Lock()
	c.strikes = 0
	c.mu.Unlock()
}

// parseRetryAfter reads delta-seconds or an HTTP date.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

type envelope struct {
	Code        int             `json:"code"`
	CurrentTime int64           `json:"currentTime"`
	Text        string          `json:"text"`
	Data        json.RawMessage `json:"data"`
}

// get performs one API call. what names the call in errors ("stop 1_22630");
// the URL never appears.
func (c *Client) get(ctx context.Context, what, path string, q url.Values) (envelope, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	q.Set("key", c.key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return envelope{}, fmt.Errorf("transit: %s: build request failed", what)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return envelope{}, fmt.Errorf("transit: %s: request failed: %w", what, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests {
		until := c.rateLimited(parseRetryAfter(resp.Header.Get("Retry-After"), c.now()))
		return envelope{}, fmt.Errorf("transit: %s: HTTP 429: %w", what, &CooldownError{Until: until})
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		return envelope{}, fmt.Errorf("transit: %s: read body: %w", what, err)
	}
	if len(raw) > MaxBodyBytes {
		return envelope{}, fmt.Errorf("transit: %s: response larger than %d bytes", what, MaxBodyBytes)
	}
	if resp.StatusCode != http.StatusOK {
		return envelope{}, fmt.Errorf("transit: %s: HTTP %d", what, resp.StatusCode)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return envelope{}, fmt.Errorf("transit: %s: decode envelope: %v", what, err)
	}
	if env.Code == http.StatusTooManyRequests {
		until := c.rateLimited(0)
		return envelope{}, fmt.Errorf("transit: %s: code 429: %w", what, &CooldownError{Until: until})
	}
	if env.Code != http.StatusOK {
		return envelope{}, fmt.Errorf("transit: %s: code %d %q", what, env.Code, env.Text)
	}
	c.succeeded()
	return env, nil
}

func ms(v int64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(v)
}

type routeRef struct {
	ID        string `json:"id"`
	ShortName string `json:"shortName"`
	LongName  string `json:"longName"`
	Color     string `json:"color"`
}

func (r routeRef) name() string {
	if r.ShortName != "" {
		return r.ShortName
	}
	return r.LongName
}

func (c *Client) fetchArrivals(ctx context.Context, stopID string, lookahead time.Duration) (Arrivals, error) {
	what := "stop " + stopID
	q := url.Values{}
	q.Set("minutesBefore", "0")
	q.Set("minutesAfter", strconv.Itoa(max(1, int(lookahead/time.Minute))))
	env, err := c.get(ctx, what, "/api/where/arrivals-and-departures-for-stop/"+url.PathEscape(stopID)+".json", q)
	if err != nil {
		return Arrivals{}, err
	}
	var data struct {
		Entry struct {
			List []struct {
				TripID                 string `json:"tripId"`
				ServiceDate            int64  `json:"serviceDate"`
				RouteID                string `json:"routeId"`
				RouteShortName         string `json:"routeShortName"`
				RouteLongName          string `json:"routeLongName"`
				TripHeadsign           string `json:"tripHeadsign"`
				ArrivalEnabled         *bool  `json:"arrivalEnabled"`
				Predicted              bool   `json:"predicted"`
				PredictedArrivalTime   int64  `json:"predictedArrivalTime"`
				PredictedDepartureTime int64  `json:"predictedDepartureTime"`
				ScheduledArrivalTime   int64  `json:"scheduledArrivalTime"`
				ScheduledDepartureTime int64  `json:"scheduledDepartureTime"`
				LastUpdateTime         int64  `json:"lastUpdateTime"`
				Status                 string `json:"status"`
				VehicleID              string `json:"vehicleId"`
				TripStatus             *struct {
					LastUpdateTime int64  `json:"lastUpdateTime"`
					Status         string `json:"status"`
					VehicleID      string `json:"vehicleId"`
				} `json:"tripStatus"`
			} `json:"arrivalsAndDepartures"`
		} `json:"entry"`
		References struct {
			Routes []routeRef `json:"routes"`
		} `json:"references"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return Arrivals{}, fmt.Errorf("transit: %s: decode arrivals: %v", what, err)
	}
	routes := make(map[string]routeRef, len(data.References.Routes))
	for _, r := range data.References.Routes {
		routes[r.ID] = r
	}
	out := Arrivals{StopID: stopID, ServerTime: ms(env.CurrentTime), FetchedAt: c.now()}
	for _, a := range data.Entry.List {
		// The first stop of a trip has no arrival; use its departure.
		arrival := a.ArrivalEnabled == nil || *a.ArrivalEnabled
		pred, sched := a.PredictedArrivalTime, a.ScheduledArrivalTime
		if !arrival {
			pred, sched = a.PredictedDepartureTime, a.ScheduledDepartureTime
		}
		last, status, vehicle := a.LastUpdateTime, "", a.VehicleID
		if ts := a.TripStatus; ts != nil {
			if last == 0 {
				last = ts.LastUpdateTime
			}
			status = ts.Status
			if vehicle == "" {
				vehicle = ts.VehicleID
			}
		}
		ref := routes[a.RouteID]
		name := a.RouteShortName
		if name == "" {
			name = a.RouteLongName
		}
		if name == "" {
			name = ref.name()
		}
		arr := Arrival{
			TripID:        a.TripID,
			ServiceDate:   a.ServiceDate,
			RouteID:       a.RouteID,
			Route:         name,
			Headsign:      a.TripHeadsign,
			RouteColor:    strings.TrimPrefix(ref.Color, "#"),
			Predicted:     a.Predicted && pred > 0,
			ScheduledTime: ms(sched),
			LastUpdate:    ms(last),
			Cancelled:     isCancelled(a.Status) || isCancelled(status),
			VehicleID:     vehicle,
		}
		if arr.Predicted {
			arr.PredictedTime = ms(pred)
		}
		out.List = append(out.List, arr)
	}
	return out, nil
}

// isCancelled matches OneBusAway's rendering of a GTFS-RT CANCELED trip.
func isCancelled(s string) bool {
	return strings.EqualFold(s, "CANCELED") || strings.EqualFold(s, "CANCELLED")
}

func (c *Client) fetchStops(ctx context.Context, lat, lon float64, radiusM int) ([]Stop, error) {
	q := url.Values{}
	q.Set("lat", strconv.FormatFloat(lat, 'f', 6, 64))
	q.Set("lon", strconv.FormatFloat(lon, 'f', 6, 64))
	q.Set("radius", strconv.Itoa(radiusM))
	env, err := c.get(ctx, "stops-for-location", "/api/where/stops-for-location.json", q)
	if err != nil {
		return nil, err
	}
	var data struct {
		List []struct {
			ID        string   `json:"id"`
			Name      string   `json:"name"`
			Direction string   `json:"direction"`
			Lat       float64  `json:"lat"`
			Lon       float64  `json:"lon"`
			RouteIDs  []string `json:"routeIds"`
		} `json:"list"`
		References struct {
			Routes []routeRef `json:"routes"`
		} `json:"references"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, fmt.Errorf("transit: stops-for-location: decode: %v", err)
	}
	routes := make(map[string]string, len(data.References.Routes))
	for _, r := range data.References.Routes {
		routes[r.ID] = r.name()
	}
	out := make([]Stop, 0, len(data.List))
	for _, s := range data.List {
		st := Stop{ID: s.ID, Name: s.Name, Direction: s.Direction, Lat: s.Lat, Lon: s.Lon, Routes: []string{}}
		for _, id := range s.RouteIDs {
			if n := routes[id]; n != "" {
				st.Routes = append(st.Routes, n)
			} else {
				st.Routes = append(st.Routes, id)
			}
		}
		out = append(out, st)
	}
	return out, nil
}
