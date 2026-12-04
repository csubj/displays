package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/csubj/displays/internal/bussession"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/panel"
	"github.com/csubj/displays/internal/transit"
)

const secretKey = "s3cr3t-transit-key"

type fakeBus struct {
	board   string
	d       time.Duration
	stopped bool
	arb     *panel.Arbiter
}

func (f *fakeBus) Start(board string, d time.Duration) (time.Time, error) {
	if board != "home" {
		return time.Time{}, fmt.Errorf("%w %q for device %q", bussession.ErrUnknownBoard, board, "pixoo")
	}
	f.board, f.d = board, d
	until := time.Unix(1_800_000_000, 0).Add(d)
	f.arb.StartSession(board, until, nil)
	return until, nil
}
func (f *fakeBus) Stop() bool { f.stopped = true; return f.arb.EndSession(true) }
func (f *fakeBus) Status() bussession.Status {
	st := bussession.Status{Device: "pixoo", Overlay: "composite", Boards: []string{"home"}}
	if s := f.arb.Status().Session; s != nil {
		st.Active, st.Board, st.Until = true, s.Board, &s.Until
		st.LastError = "transit: stop 1_22630: HTTP 500"
	}
	return st
}

type fakeStops struct{ got string }

func (f *fakeStops) StopsNear(_ context.Context, lat, lon float64, r int) ([]transit.Stop, error) {
	f.got = fmt.Sprintf("%.4f,%.4f,%d", lat, lon, r)
	return []transit.Stop{{ID: "1_22630", Name: "35th Ave SW & SW Elmgrove St", Direction: "N", Routes: []string{"21"}}}, nil
}

type busFixture struct {
	dev  *fakeFramer
	arb  *panel.Arbiter
	bus  *fakeBus
	idle *fakeIdle
	now  time.Time
	do   func(method, path, body string) *httptest.ResponseRecorder
}

func newBusFixture(t *testing.T) *busFixture {
	t.Helper()
	f := &busFixture{dev: &fakeFramer{fakeDevice: &fakeDevice{name: "pixoo", kind: device.KindPixoo}},
		now: time.Unix(1_800_000_000, 0), idle: &fakeIdle{}}
	f.arb = &panel.Arbiter{Device: "pixoo", Now: func() time.Time { return f.now }}
	f.bus = &fakeBus{arb: f.arb}
	s := New(map[string]device.Device{"pixoo": f.dev, "tc002": &fakeDevice{name: "tc002", kind: device.KindAwtrix}}, "", nil)
	s.Panels = map[string]*panel.Arbiter{"pixoo": f.arb}
	s.Bus = map[string]BusController{"pixoo": f.bus}
	s.Idle = map[string]IdleController{"pixoo": f.idle}
	s.Stops = &fakeStops{}
	h := s.Handler()
	f.do = func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	return f
}

func TestBusRoutes(t *testing.T) {
	f := newBusFixture(t)
	rec := f.do("POST", "/v1/devices/pixoo/bus", `{"board":"home","duration_minutes":20}`)
	if rec.Code != 200 || f.bus.d != 20*time.Minute || !strings.Contains(rec.Body.String(), `"until"`) {
		t.Fatalf("start %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("POST", "/v1/devices/pixoo/bus", `{"board":"work"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), `work`) {
		t.Fatalf("unknown board %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("POST", "/v1/devices/pixoo/bus", `{}`); rec.Code != 400 {
		t.Fatalf("missing board %d", rec.Code)
	}
	if rec := f.do("POST", "/v1/devices/pixoo/bus", `{"board":"home","stops":["x"]}`); rec.Code != 400 {
		t.Fatalf("ad-hoc stops must be rejected: %d", rec.Code)
	}
	if rec := f.do("POST", "/v1/devices/tc002/bus", `{"board":"home"}`); rec.Code != 404 {
		t.Fatalf("device without boards %d", rec.Code)
	}
	rec = f.do("GET", "/v1/devices/pixoo/bus", "")
	var st bussession.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || !st.Active || st.Board != "home" {
		t.Fatalf("status %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), secretKey) {
		t.Fatal("status leaks the key")
	}
	// The idle status reports the session too.
	if rec := f.do("GET", "/v1/devices/pixoo/idle", ""); !strings.Contains(rec.Body.String(), `"session":{"board":"home"`) {
		t.Fatalf("idle status %s", rec.Body)
	}
	if rec := f.do("DELETE", "/v1/devices/pixoo/bus", ""); rec.Code != 200 || !f.bus.stopped || f.arb.Status().Session != nil {
		t.Fatalf("stop %d %s", rec.Code, rec.Body)
	}
}

func TestTransientWritesSuspend(t *testing.T) {
	cases := []struct {
		path, body string
		hold       time.Duration
	}{
		{"/v1/devices/pixoo/text", `{"text":"DOORBELL","duration_seconds":20}`, 20 * time.Second},
		{"/v1/devices/pixoo/text", `{"text":"DOORBELL"}`, panel.DefaultSuspension},
		{"/v1/devices/pixoo/gif", `{"url":"http://10.0.0.5/x.gif"}`, panel.DefaultSuspension},
	}
	for _, c := range cases {
		g := newBusFixture(t)
		if rec := g.do("POST", "/v1/devices/pixoo/bus", `{"board":"home"}`); rec.Code != 200 {
			t.Fatal(rec.Body)
		}
		if rec := g.do("POST", c.path, c.body); rec.Code != 200 {
			t.Fatalf("%s: %d %s", c.path, rec.Code, rec.Body)
		}
		st := g.arb.Status()
		if st.Owner != panel.OwnerTransient || st.TransientUntil == nil || !st.TransientUntil.Equal(g.now.Add(c.hold)) {
			t.Fatalf("%s %s: status %+v, want suspension %v", c.path, c.body, st, c.hold)
		}
		if st.Session == nil {
			t.Fatalf("%s: a transient write must suspend, not end, the session", c.path)
		}
	}
}

func TestClearEndsSession(t *testing.T) {
	f := newBusFixture(t)
	f.do("POST", "/v1/devices/pixoo/bus", `{"board":"home"}`)
	if rec := f.do("POST", "/v1/devices/pixoo/clear", ""); rec.Code != 200 || !f.dev.cleared {
		t.Fatalf("clear %d", rec.Code)
	}
	if f.arb.Status().Session != nil {
		t.Fatal("clear must end the session")
	}
}

func TestSpecialEndsSession(t *testing.T) {
	f := newBusFixture(t)
	f.do("POST", "/v1/devices/pixoo/bus", `{"board":"home"}`)
	if rec := f.do("POST", "/v1/devices/pixoo/idle/special", `{"condition":"meteors"}`); rec.Code != 200 {
		t.Fatalf("trigger %d %s", rec.Code, rec.Body)
	}
	if f.arb.Status().Session != nil {
		t.Fatal("a special must end the session")
	}
}

func TestBusStops(t *testing.T) {
	f := newBusFixture(t)
	rec := f.do("GET", "/v1/bus/stops?lat=47.5302&lon=-122.3767&radius=150", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"1_22630"`) || !strings.Contains(rec.Body.String(), `"routes":["21"]`) {
		t.Fatalf("stops %d %s", rec.Code, rec.Body)
	}
	for q, param := range map[string]string{"lon=-122": "lat", "lat=95&lon=0": "lat", "lat=47": "lon", "lat=47&lon=-122&radius=0": "radius"} {
		rec := f.do("GET", "/v1/bus/stops?"+q, "")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), param) {
			t.Errorf("%s: %d %s (want 400 naming %s)", q, rec.Code, rec.Body, param)
		}
	}
}
