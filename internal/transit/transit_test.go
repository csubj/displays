package transit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const secret = "s3cr3t-key-value"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newTest(t *testing.T, h http.HandlerFunc) (*Client, *clock) {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	c := New(ts.URL, secret, 2*time.Second)
	clk := &clock{t: time.UnixMilli(1796353544359)}
	c.Now = clk.Now
	c.Rand = func() float64 { return 0.5 }
	return c, clk
}

func TestArrivalsFixture(t *testing.T) {
	body := fixture(t, "arrivals-1_22630-evening.json")
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/where/arrivals-and-departures-for-stop/1_22630.json" {
			t.Errorf("path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("key") != secret || q.Get("minutesBefore") != "0" || q.Get("minutesAfter") != "60" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		_, _ = w.Write(body)
	})
	got, err := c.Arrivals(context.Background(), "1_22630", time.Hour, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.ServerTime.UnixMilli() != 1796353544359 || len(got.List) != 4 {
		t.Fatalf("server time %v, %d arrivals", got.ServerTime, len(got.List))
	}
	a := got.List[0]
	if a.Route != "21" || a.TripID != "1_872074591" || !a.Predicted || a.Cancelled ||
		a.PredictedTime.UnixMilli() != 1796354206000 || a.ScheduledTime.UnixMilli() != 1796354206000 ||
		a.LastUpdate.UnixMilli() != 1796353502000 || a.Headsign != "Downtown Seattle Via 35th Ave SW" ||
		a.VehicleID != "1_8269" || a.ServiceDate != 1796284800000 {
		t.Fatalf("first arrival %+v", a)
	}
	// The fixture lists trip 1_872075511 twice (two vehicles); the client
	// reports both, and selection dedupes.
	if got.List[1].TripID != got.List[2].TripID || got.List[1].VehicleID == got.List[2].VehicleID {
		t.Fatalf("expected the duplicate trip to be preserved: %+v %+v", got.List[1], got.List[2])
	}
}

func TestArrivalsDecodesEdgeFields(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"currentTime":1000,"text":"OK","data":{"entry":{"arrivalsAndDepartures":[
		 {"tripId":"t1","routeId":"r1","routeShortName":"","arrivalEnabled":false,"predicted":true,
		  "predictedArrivalTime":0,"predictedDepartureTime":5000,"scheduledArrivalTime":0,"scheduledDepartureTime":4000,
		  "lastUpdateTime":0,"status":"default","tripStatus":{"lastUpdateTime":900,"status":"CANCELED","vehicleId":"v"}},
		 {"tripId":"t2","routeId":"r1","routeShortName":"C Line","predicted":false,"predictedArrivalTime":0,
		  "scheduledArrivalTime":7000,"status":"default"}]},
		 "references":{"routes":[{"id":"r1","shortName":"C Line","color":"#FF0000"}]}}}`))
	})
	got, err := c.Arrivals(context.Background(), "x", time.Hour, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	a, b := got.List[0], got.List[1]
	if a.Route != "C Line" || a.PredictedTime.UnixMilli() != 5000 || a.ScheduledTime.UnixMilli() != 4000 ||
		a.LastUpdate.UnixMilli() != 900 || !a.Cancelled || a.RouteColor != "FF0000" || a.VehicleID != "v" {
		t.Fatalf("departure-only arrival %+v", a)
	}
	if b.Predicted || !b.PredictedTime.IsZero() || b.Time().UnixMilli() != 7000 || b.Cancelled {
		t.Fatalf("scheduled-only arrival %+v", b)
	}
}

func TestArrivalsCacheAndInFlight(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	body := fixture(t, "arrivals-1_22630-evening.json")
	c, clk := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-release
		_, _ = w.Write(body)
	})
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Arrivals(context.Background(), "1_22630", time.Hour, 30*time.Second); err != nil {
				t.Error(err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("concurrent callers made %d requests, want 1", n)
	}
	clk.Add(29 * time.Second)
	if _, err := c.Arrivals(context.Background(), "1_22630", time.Hour, 30*time.Second); err != nil || calls.Load() != 1 {
		t.Fatalf("within TTL: err=%v calls=%d", err, calls.Load())
	}
	clk.Add(2 * time.Second)
	if _, err := c.Arrivals(context.Background(), "1_22630", time.Hour, 30*time.Second); err != nil || calls.Load() != 2 {
		t.Fatalf("after TTL: err=%v calls=%d", err, calls.Load())
	}
}

func TestCooldown(t *testing.T) {
	var calls atomic.Int32
	status := atomic.Int32{}
	status.Store(429)
	retryAfter := atomic.Value{}
	retryAfter.Store("")
	body := fixture(t, "arrivals-1_22630-evening.json")
	c, clk := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if s := status.Load(); s != 200 {
			if v := retryAfter.Load().(string); v != "" {
				w.Header().Set("Retry-After", v)
			}
			w.WriteHeader(int(s))
			return
		}
		_, _ = w.Write(body)
	})
	ctx := context.Background()
	start := clk.Now()

	_, err := c.Arrivals(ctx, "a", time.Hour, time.Second)
	var ce *CooldownError
	if !errors.As(err, &ce) || !errors.Is(err, ErrCooldown) {
		t.Fatalf("429 error = %v", err)
	}
	// strike 0: 1 min, Rand 0.5 -> no jitter offset.
	if want := start.Add(time.Minute); !ce.Until.Equal(want) {
		t.Fatalf("cooldown until %v, want %v", ce.Until, want)
	}
	// A different stop is refused without a request.
	if _, err := c.Arrivals(ctx, "b", time.Hour, time.Second); !errors.Is(err, ErrCooldown) || calls.Load() != 1 {
		t.Fatalf("during cooldown: err=%v calls=%d", err, calls.Load())
	}
	// Exponential: second strike is 2 min.
	clk.Add(time.Minute)
	_, err = c.Arrivals(ctx, "b", time.Hour, time.Second)
	if !errors.As(err, &ce) || !ce.Until.Equal(clk.Now().Add(2*time.Minute)) {
		t.Fatalf("second strike %v", err)
	}
	// Retry-After wins over the computed backoff.
	clk.Add(2 * time.Minute)
	retryAfter.Store("17")
	_, err = c.Arrivals(ctx, "b", time.Hour, time.Second)
	if !errors.As(err, &ce) || !ce.Until.Equal(clk.Now().Add(17*time.Second)) {
		t.Fatalf("retry-after %v", err)
	}
	// Recovery resets the strikes.
	clk.Add(17 * time.Second)
	status.Store(200)
	if _, err := c.Arrivals(ctx, "b", time.Hour, time.Second); err != nil {
		t.Fatal(err)
	}
	status.Store(429)
	retryAfter.Store("")
	_, err = c.Arrivals(ctx, "c", time.Hour, time.Second)
	if !errors.As(err, &ce) || !ce.Until.Equal(clk.Now().Add(time.Minute)) {
		t.Fatalf("after recovery %v", err)
	}
	// The cap holds after many strikes.
	for range 6 {
		clk.Add(10 * time.Minute)
		_, err = c.Arrivals(ctx, "c", time.Hour, time.Second)
	}
	if !errors.As(err, &ce) || ce.Until.Sub(clk.Now()) > MaxCooldown {
		t.Fatalf("cap: %v", err)
	}
}

func TestJitterBounds(t *testing.T) {
	c := New("http://x", secret, time.Second)
	now := time.Unix(0, 0)
	c.Now = func() time.Time { return now }
	for _, r := range []float64{0, 0.999} {
		c.cooldown, c.strikes = time.Time{}, 0
		c.Rand = func() float64 { return r }
		d := c.rateLimited(0).Sub(now)
		if d < 48*time.Second || d > 72*time.Second {
			t.Fatalf("rand %v: %v outside +-20%% of 1m", r, d)
		}
	}
}

func TestErrorsNeverContainKey(t *testing.T) {
	big := strings.Repeat("x", MaxBodyBytes+10)
	cases := map[string]http.HandlerFunc{
		"envelope code": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":404,"text":"resource not found","data":null}`))
		},
		"http status": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) },
		"oversized":   func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(big)) },
		"bad json":    func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{`)) },
		"timeout": func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		},
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			c, _ := newTest(t, h)
			c.Timeout = 100 * time.Millisecond
			_, err := c.Arrivals(context.Background(), "1_22630", time.Hour, time.Second)
			if err == nil {
				t.Fatal("want error")
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "key=") {
				t.Fatalf("error leaks the key: %v", err)
			}
			if !strings.Contains(err.Error(), "1_22630") {
				t.Fatalf("error does not name the stop: %v", err)
			}
		})
	}
	// Connection refused goes through *url.Error, which carries the URL.
	c := New("http://127.0.0.1:1", secret, time.Second)
	_, err := c.Arrivals(context.Background(), "1_22630", time.Hour, time.Second)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("dial error leaks the key: %v", err)
	}
}

func TestStopsNear(t *testing.T) {
	var calls atomic.Int32
	body := fixture(t, "stops-for-location-35th-elmgrove.json")
	c, clk := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if r.URL.Path != "/api/where/stops-for-location.json" || q.Get("radius") != "150" || q.Get("lat") != "47.530200" {
			t.Errorf("request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		_, _ = w.Write(body)
	})
	got, err := c.StopsNear(context.Background(), 47.5302, -122.3767, 150)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d stops", len(got))
	}
	byID := map[string]Stop{}
	for _, s := range got {
		byID[s.ID] = s
	}
	n := byID["1_22630"]
	if n.Name != "35th Ave SW & SW Elmgrove St" || n.Direction != "N" || len(n.Routes) != 1 || n.Routes[0] != "21" {
		t.Fatalf("northbound stop %+v", n)
	}
	if byID["1_23020"].Direction != "S" {
		t.Fatalf("southbound stop %+v", byID["1_23020"])
	}
	clk.Add(StopsCacheTTL - time.Second)
	if _, err := c.StopsNear(context.Background(), 47.5302, -122.3767, 150); err != nil || calls.Load() != 1 {
		t.Fatalf("cache: err=%v calls=%d", err, calls.Load())
	}
}
