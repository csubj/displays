package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/idle"
)

type fakeIdle struct {
	cond string
	d    time.Duration
}

func (f *fakeIdle) Status() idle.Status { return idle.Status{Device: "p", Special: f.cond} }
func (f *fakeIdle) Trigger(_ context.Context, c string, d time.Duration) (string, time.Time, error) {
	if c == "nope" {
		return "", time.Time{}, idle.ErrUnknownCondition
	}
	f.cond, f.d = c, d
	return c + "-day", time.Unix(0, 0), nil
}
func (f *fakeIdle) Cancel(context.Context) (string, error) { f.cond = ""; return "cloudy-day", nil }

type nopDevice struct{}

func (nopDevice) Name() string                                { return "p" }
func (nopDevice) Kind() device.Kind                           { return device.KindPixoo }
func (nopDevice) SendText(context.Context, device.Text) error { return nil }
func (nopDevice) Clear(context.Context) error                 { return nil }
func (nopDevice) SetBrightness(context.Context, int) error    { return errors.New("x") }
func (nopDevice) Probe(context.Context) error                 { return nil }

func TestIdleRoutes(t *testing.T) {
	fi := &fakeIdle{}
	s := New(map[string]device.Device{"p": nopDevice{}, "q": nopDevice{}}, "", nil)
	s.Idle = map[string]IdleController{"p": fi}
	h := s.Handler()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	if rec := do("POST", "/v1/devices/p/idle/special", `{"condition":"meteors","duration_minutes":10}`); rec.Code != 200 {
		t.Fatalf("trigger %d %s", rec.Code, rec.Body)
	}
	if fi.cond != "meteors" || fi.d != 10*time.Minute {
		t.Fatalf("trigger got %q %v", fi.cond, fi.d)
	}
	var st idle.Status
	rec := do("GET", "/v1/devices/p/idle", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Special != "meteors" {
		t.Fatalf("status %s", rec.Body)
	}
	if rec := do("POST", "/v1/devices/p/idle/special", `{"condition":"nope"}`); rec.Code != 400 {
		t.Fatalf("unknown condition: %d", rec.Code)
	}
	if rec := do("POST", "/v1/devices/p/idle/special", `{}`); rec.Code != 400 {
		t.Fatalf("missing condition: %d", rec.Code)
	}
	if rec := do("DELETE", "/v1/devices/p/idle/special", ""); rec.Code != 200 || fi.cond != "" {
		t.Fatalf("cancel %d", rec.Code)
	}
	if rec := do("GET", "/v1/devices/q/idle", ""); rec.Code != 404 {
		t.Fatalf("no loop: %d", rec.Code)
	}
}
