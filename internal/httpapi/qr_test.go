package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/panel"
	"github.com/csubj/displays/internal/render"
)

func TestQREndpointText(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/qr",
		`{"text":"https://example.com/guest","duration_seconds":3600,"brightness":70}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if len(pixoo.frames) != 1 {
		t.Fatalf("frames = %d, want one static frame", len(pixoo.frames))
	}
	f := pixoo.frames[0]
	if f.Width != 64 || f.Height != 64 || len(f.Pixels) != 64*64*3 {
		t.Fatalf("frame is %dx%d with %d bytes", f.Width, f.Height, len(f.Pixels))
	}
	if pixoo.bright != 70 {
		t.Fatalf("brightness = %d, want 70", pixoo.bright)
	}

	var out struct {
		Status  string `json:"status"`
		Payload string `json:"payload"`
		Modules int    `json:"modules"`
		Pixels  int    `json:"pixels"`
		ECC     string `json:"ecc"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Status != "displayed" || out.Payload != "https://example.com/guest" {
		t.Fatalf("response %+v", out)
	}
	if out.ECC != "M" || out.Modules == 0 || out.Pixels != out.Modules+8 {
		t.Fatalf("response %+v", out)
	}

	// The frame has to be the rendered symbol: a lit quiet zone around a dark
	// finder corner, not a blank or garbage buffer.
	cv := render.New(64, 64)
	copy(cv.RGB24(), f.Pixels)
	off := (64 - out.Pixels) / 2
	if got := cv.At(off, off); got != (render.RGB{R: 255, G: 255, B: 255}) {
		t.Fatalf("quiet zone = %v, want white", got)
	}
	if got := cv.At(off+4, off+4); got != (render.RGB{}) {
		t.Fatalf("finder corner = %v, want black", got)
	}
}

func TestQREndpointWifi(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/qr",
		`{"wifi":{"ssid":"HCF-Guest","password":"guestwifi2026"},"ecc":"q"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if len(pixoo.frames) != 1 {
		t.Fatalf("frames = %d", len(pixoo.frames))
	}
	var out struct {
		Payload string `json:"payload"`
		ECC     string `json:"ecc"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Payload != "WIFI:T:WPA;S:HCF-Guest;P:guestwifi2026;;" {
		t.Fatalf("payload = %q", out.Payload)
	}
	if out.ECC != "Q" {
		t.Fatalf("ecc = %q", out.ECC)
	}
}

func TestQREndpointPayloadTypes(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	cases := []struct {
		name string
		body string
		want string
	}{
		{"contact", `{"contact":{"name":"Doe,John","tel":"+1 555 010 9999"}}`,
			`MECARD:N:Doe\,John;TEL:+1 555 010 9999;;`},
		{"tel", `{"tel":"+1 (555) 010-9999"}`, "tel:+15550109999"},
		{"sms", `{"sms":{"number":"+15550109999","message":"on my way"}}`,
			"SMSTO:+15550109999:on my way"},
		{"email", `{"email":{"to":"john@example.com","subject":"Hi"}}`,
			"mailto:john@example.com?subject=Hi"},
		{"geo", `{"geo":{"latitude":47.6205,"longitude":-122.3493,"label":"Space Needle"}}`,
			"geo:47.6205,-122.3493?q=47.6205,-122.3493(Space Needle)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := do(t, srv, http.MethodPost, "/v1/devices/pixoo/qr", c.body, nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			var out struct {
				Payload string `json:"payload"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				t.Fatal(err)
			}
			if out.Payload != c.want {
				t.Fatalf("payload = %q, want %q", out.Payload, c.want)
			}
			if len(pixoo.frames) != 1 {
				t.Fatalf("frames = %d", len(pixoo.frames))
			}
		})
	}
}

func TestQREndpointValidation(t *testing.T) {
	srv, pixoo := newTestServer(t, "")
	cases := []struct {
		name string
		path string
		body string
		want int
	}{
		{"unknown device", "/v1/devices/nope/qr", `{"text":"hi"}`, http.StatusNotFound},
		{"no payload", "/v1/devices/pixoo/qr", `{}`, http.StatusBadRequest},
		{"two payloads", "/v1/devices/pixoo/qr", `{"text":"hi","tel":"5550109999"}`, http.StatusBadRequest},
		{"blank text", "/v1/devices/pixoo/qr", `{"text":"   "}`, http.StatusBadRequest},
		{"bad ecc", "/v1/devices/pixoo/qr", `{"text":"hi","ecc":"X"}`, http.StatusBadRequest},
		{"bad duration", "/v1/devices/pixoo/qr", `{"text":"hi","duration_seconds":-1}`, http.StatusBadRequest},
		{"bad brightness", "/v1/devices/pixoo/qr", `{"text":"hi","brightness":101}`, http.StatusBadRequest},
		{"unknown field", "/v1/devices/pixoo/qr", `{"text":"hi","nope":1}`, http.StatusBadRequest},
		{"bad json", "/v1/devices/pixoo/qr", `{"text":`, http.StatusBadRequest},
		{"wifi without ssid", "/v1/devices/pixoo/qr", `{"wifi":{"password":"x"}}`, http.StatusBadRequest},
		{"wifi without password", "/v1/devices/pixoo/qr", `{"wifi":{"ssid":"house"}}`, http.StatusBadRequest},
		{"too long", "/v1/devices/pixoo/qr", `{"text":"` + strings.Repeat("x", 300) + `"}`, http.StatusBadRequest},
		{"unsupported panel", "/v1/devices/tc002/qr", `{"text":"hi"}`, http.StatusNotImplemented},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := do(t, srv, http.MethodPost, c.path, c.body, nil)
			if resp.StatusCode != c.want {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, c.want, body)
			}
		})
	}
	if len(pixoo.frames) != 0 {
		t.Fatalf("a rejected request still drew %d frames", len(pixoo.frames))
	}
}

// TestQREndpointHold checks the idle loop is told how long the symbol should
// stay, which is what keeps the weather animation off a pinned QR code.
func TestQREndpointHold(t *testing.T) {
	pixoo := &fakeDevice{name: "pixoo", kind: device.KindPixoo}
	s := New(map[string]device.Device{"pixoo": &fakeFramer{fakeDevice: pixoo}}, "", nil)
	var gotDevice string
	var gotHold time.Duration
	s.OnWrite = func(name string, hold time.Duration) {
		gotDevice, gotHold = name, hold
	}
	h := s.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/devices/pixoo/qr",
		strings.NewReader(`{"text":"https://example.com/guest","duration_seconds":3600}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if gotDevice != "pixoo" || gotHold != time.Hour {
		t.Fatalf("OnWrite(%q, %v), want (pixoo, 1h)", gotDevice, gotHold)
	}

	// A write without a duration reports the configured hold, not a pin.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/devices/pixoo/clear",
		strings.NewReader("")))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if gotHold != 0 {
		t.Fatalf("clear reported hold %v, want 0", gotHold)
	}
}

// TestQREndpointSuspendsBusSession checks a QR takes the panel from a running
// transit board for as long as the request asks.
func TestQREndpointSuspendsBusSession(t *testing.T) {
	pixoo := &fakeDevice{name: "pixoo", kind: device.KindPixoo}
	framer := &fakeFramer{fakeDevice: pixoo}
	s := New(map[string]device.Device{"pixoo": framer}, "", nil)
	arb := &panel.Arbiter{Device: "pixoo"}
	arb.StartSession("home", time.Now().Add(time.Hour), nil)
	s.Panels = map[string]*panel.Arbiter{"pixoo": arb}
	h := s.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/devices/pixoo/qr",
		strings.NewReader(`{"text":"https://example.com/guest","duration_seconds":600}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if until := arb.Status().TransientUntil; until == nil || time.Until(*until) < 9*time.Minute {
		t.Fatalf("transient until %v, want ~10 minutes", until)
	}
}
