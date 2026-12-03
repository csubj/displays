package httpapi

import (
	"context"
	"encoding/base64"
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
	gif       *device.GIF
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

func (f *fakeFramer) Size() (int, int) { return 64, 64 }
func (f *fakeFramer) MaxFrames() int   { return 40 }
func (f *fakeFramer) SendFrames(_ context.Context, frames []device.Frame, wait int) error {
	if f.err != nil {
		return f.err
	}
	f.frames = frames
	f.frameWait = wait
	return nil
}

func (f *fakeFramer) PlayGIF(_ context.Context, g device.GIF) error {
	if f.err != nil {
		return f.err
	}
	f.gif = &g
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
	frame := base64.StdEncoding.EncodeToString(make([]byte, 64*64*3))
	body := `{"frames":["` + frame + `","` + frame + `"],"frame_delay_ms":500}`
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/frames", body, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if len(pixoo.frames) != 2 || pixoo.frameWait != 500 {
		t.Fatalf("frames = %d wait = %d", len(pixoo.frames), pixoo.frameWait)
	}
	// The handler has to stamp the panel's geometry on each frame: the Pixoo
	// driver rejects a frame whose size does not match the panel.
	for i, f := range pixoo.frames {
		if f.Width != 64 || f.Height != 64 {
			t.Errorf("frame %d is %dx%d, want 64x64", i, f.Width, f.Height)
		}
	}

	// A frame of the wrong length is a client error, not a device error.
	short := base64.StdEncoding.EncodeToString(make([]byte, 64*64*2))
	resp = do(t, srv, http.MethodPost, "/v1/devices/pixoo/frames", `{"frames":["`+short+`"]}`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a short frame", resp.StatusCode)
	}

	// The panel's own frame ceiling is enforced before anything is sent.
	quoted := make([]string, 41)
	for i := range quoted {
		quoted[i] = `"` + frame + `"`
	}
	resp = do(t, srv, http.MethodPost, "/v1/devices/pixoo/frames", `{"frames":[`+strings.Join(quoted, ",")+`]}`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 above the frame ceiling", resp.StatusCode)
	}

	// The Awtrix panel has no frame upload yet.
	resp = do(t, srv, http.MethodPost, "/v1/devices/tc002/frames", `{"frames":["`+frame+`"]}`, nil)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501 for non-framer device", resp.StatusCode)
	}
}

func TestGIFEndpoint(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	const gifURL = "http://192.168.1.13:8000/pixoo-test.gif"
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/gif", `{"url":"`+gifURL+`"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if pixoo.gif == nil || pixoo.gif.URL != gifURL {
		t.Fatalf("device did not receive the url: %+v", pixoo.gif)
	}

	for _, body := range []string{`{"url":"/a.gif"}`, `{"url":"a.gif"}`, `{"url":"ftp://h/a.gif"}`, `{}`} {
		resp = do(t, srv, http.MethodPost, "/v1/devices/pixoo/gif", body, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("body %s: status = %d, want 400", body, resp.StatusCode)
		}
	}

	// The Awtrix driver cannot play a GIF by URL yet.
	resp = do(t, srv, http.MethodPost, "/v1/devices/tc002/gif", `{"url":"`+gifURL+`"}`, nil)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501", resp.StatusCode)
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
