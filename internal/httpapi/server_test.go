package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/csubj/displays/internal/device"
)

type fakeDevice struct {
	name      string
	kind      device.Kind
	text      *device.Text
	bright    int
	cleared   bool
	frames    []device.Frame
	frameWait int
	err       error
}

func (f *fakeDevice) Name() string      { return f.name }
func (f *fakeDevice) Kind() device.Kind { return f.kind }
func (f *fakeDevice) SendText(_ context.Context, t device.Text) error {
	if f.err != nil {
		return f.err
	}
	f.text = &t
	return nil
}
func (f *fakeDevice) Clear(context.Context) error { f.cleared = true; return f.err }
func (f *fakeDevice) SetBrightness(_ context.Context, p int) error {
	if f.err != nil {
		return f.err
	}
	f.bright = p
	return nil
}
func (f *fakeDevice) Probe(context.Context) error { return f.err }

type fakeFramer struct {
	*fakeDevice
}

func (f *fakeFramer) SendFrames(_ context.Context, frames []device.Frame, wait int) error {
	if f.err != nil {
		return f.err
	}
	f.frames = frames
	f.frameWait = wait
	return nil
}

func newTestServer(t *testing.T, token string) (*httptest.Server, *fakeDevice) {
	t.Helper()
	pixoo := &fakeDevice{name: "pixoo", kind: device.KindPixoo}
	awtrix := &fakeDevice{name: "tc002", kind: device.KindAwtrix}
	handler := New(map[string]device.Device{
		"pixoo": &fakeFramer{fakeDevice: pixoo},
		"tc002": awtrix,
	}, token, nil).Handler()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, pixoo
}

func do(t *testing.T, srv *httptest.Server, method, path, body string, hdr map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func TestTextEndpoint(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/text",
		`{"text":"Bin night","color":"#00FF00","align":"center"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if pixoo.text == nil || pixoo.text.Text != "Bin night" || pixoo.text.Align != device.AlignCenter {
		t.Fatalf("device did not receive the text: %+v", pixoo.text)
	}
}

func TestTextEndpointValidation(t *testing.T) {
	srv, _ := newTestServer(t, "")
	cases := []struct {
		name string
		path string
		body string
		want int
	}{
		{"unknown device", "/v1/devices/nope/text", `{"text":"hi"}`, http.StatusNotFound},
		{"empty text", "/v1/devices/pixoo/text", `{"text":"  "}`, http.StatusBadRequest},
		{"bad align", "/v1/devices/pixoo/text", `{"text":"hi","align":"middle"}`, http.StatusBadRequest},
		{"unknown field", "/v1/devices/pixoo/text", `{"text":"hi","nope":1}`, http.StatusBadRequest},
		{"bad json", "/v1/devices/pixoo/text", `{"text":`, http.StatusBadRequest},
		{"long text", "/v1/devices/pixoo/text", `{"text":"` + strings.Repeat("x", 513) + `"}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := do(t, srv, http.MethodPost, c.path, c.body, nil)
			if resp.StatusCode != c.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, c.want)
			}
		})
	}
}

func TestBrightnessEndpoint(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/brightness", `{"percent":25}`, nil)
	if resp.StatusCode != http.StatusOK || pixoo.bright != 25 {
		t.Fatalf("status = %d brightness = %d", resp.StatusCode, pixoo.bright)
	}
	resp = do(t, srv, http.MethodPost, "/v1/devices/pixoo/brightness", `{"percent":140}`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	resp = do(t, srv, http.MethodPost, "/v1/devices/pixoo/brightness", `{}`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for missing percent", resp.StatusCode)
	}
}

func TestFramesEndpoint(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	// two frames of 2x2 RGB24, base64 encoded
	body := `{"frames":["AAAAAA==","AQIDBA=="],"frame_delay_ms":500}`
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/frames", body, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if len(pixoo.frames) != 2 || pixoo.frameWait != 500 {
		t.Fatalf("frames = %d wait = %d", len(pixoo.frames), pixoo.frameWait)
	}

	// The Awtrix panel has no frame upload yet.
	resp = do(t, srv, http.MethodPost, "/v1/devices/tc002/frames", `{"frames":["AAAAAA=="]}`, nil)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501 for non-framer device", resp.StatusCode)
	}
}

func TestAuth(t *testing.T) {
	srv, _ := newTestServer(t, "s3cret")
	if resp := do(t, srv, http.MethodGet, "/healthz", "", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200 without auth", resp.StatusCode)
	}
	if resp := do(t, srv, http.MethodGet, "/v1/devices", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if resp := do(t, srv, http.MethodGet, "/v1/devices", "", map[string]string{"Authorization": "Bearer s3cret"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 with token", resp.StatusCode)
	}
}

func TestDeviceErrorMapping(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	pixoo.err = device.ErrDeviceOffline
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/text", `{"text":"hi"}`, nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}

	pixoo.err = context.DeadlineExceeded
	resp = do(t, srv, http.MethodPost, "/v1/devices/pixoo/text", `{"text":"hi"}`, nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
}

func TestListEndpoint(t *testing.T) {
	srv, _ := newTestServer(t, "")
	resp := do(t, srv, http.MethodGet, "/v1/devices", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var out struct {
		Devices []deviceInfo `json:"devices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Devices) != 2 {
		t.Fatalf("devices = %d, want 2", len(out.Devices))
	}
}
