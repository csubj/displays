package awtrix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/csubj/displays/internal/device"
)

type captured struct {
	method string
	path   string
	body   map[string]any
}

func newFakePanel(t *testing.T) (*httptest.Server, *[]captured) {
	t.Helper()
	var got []captured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := captured{method: r.Method, path: r.URL.Path}
		if r.Body != nil && r.ContentLength != 0 {
			if err := json.NewDecoder(r.Body).Decode(&c.body); err != nil {
				t.Errorf("fake panel: bad body: %v", err)
			}
		}
		got = append(got, c)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func newClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	c, err := New(device.Config{Name: "tc002-test", Kind: device.KindAwtrix, Address: strings.TrimPrefix(srv.URL, "http://")})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestSendText(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)

	if err := c.SendText(context.Background(), device.Text{
		Text:            "Dinner ready",
		Color:           "#FF0000",
		DurationSeconds: 20,
		Icon:            "61701",
		Speed:           150,
		Wakeup:          true,
	}); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	if len(*got) != 1 {
		t.Fatalf("requests = %d, want 1", len(*got))
	}
	req := (*got)[0]
	if req.method != http.MethodPost || req.path != "/api/v1/notifications" {
		t.Fatalf("request = %s %s, want POST /api/v1/notifications", req.method, req.path)
	}
	if s, _ := req.body["text"].(string); s != "Dinner ready" {
		t.Errorf("text = %q", s)
	}
	color, _ := req.body["textColor"].([]any)
	if len(color) != 3 {
		t.Fatalf("textColor = %v, want [255,0,0]", req.body["textColor"])
	}
	if r, _ := color[0].(float64); r != 255 {
		t.Errorf("textColor[0] = %v, want 255", r)
	}
	if d, _ := req.body["durationMs"].(float64); d != 20000 {
		t.Errorf("durationMs = %v, want 20000", d)
	}
	if i, _ := req.body["icon"].(string); i != "61701" {
		t.Errorf("icon = %q", i)
	}
	if tc, _ := req.body["textCase"].(string); tc != "asTyped" {
		t.Errorf("textCase = %q, want asTyped (show as sent)", tc)
	}
	if w, _ := req.body["wakeup"].(bool); !w {
		t.Errorf("wakeup = %v, want true", req.body["wakeup"])
	}
	scroll, _ := req.body["scroll"].(map[string]any)
	if s, _ := scroll["speed"].(float64); s != 150 {
		t.Errorf("scroll.speed = %v, want 150", scroll["speed"])
	}
	if _, ok := req.body["stack"]; !ok {
		t.Errorf("stack missing; Awtrix NG defaults to queueing and the service needs the explicit value")
	}
}

func TestSendTextReplacesByDefault(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)
	if err := c.SendText(context.Background(), device.Text{Text: "now"}); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	req := (*got)[0]
	if s, ok := req.body["stack"].(bool); !ok || s {
		t.Errorf("stack = %v, want false (replace the notification on screen)", req.body["stack"])
	}
	if _, ok := req.body["durationMs"]; ok {
		t.Errorf("durationMs sent without a duration; the panel default should apply")
	}
	if _, ok := req.body["scroll"]; ok {
		t.Errorf("scroll sent without a speed; the panel default should apply")
	}
}

func TestClearDismissesNotification(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)
	if err := c.Clear(context.Background()); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	req := (*got)[0]
	if req.method != http.MethodDelete || req.path != "/api/v1/notifications/active" {
		t.Errorf("request = %s %s, want DELETE /api/v1/notifications/active", req.method, req.path)
	}
	if len(req.body) != 0 {
		t.Errorf("body = %v, want none", req.body)
	}
}

func TestSetBrightness(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)
	if err := c.SetBrightness(context.Background(), 40); err != nil {
		t.Fatalf("SetBrightness: %v", err)
	}
	req := (*got)[0]
	if req.method != http.MethodPatch || req.path != "/api/v1/settings" {
		t.Fatalf("request = %s %s, want PATCH /api/v1/settings", req.method, req.path)
	}
	if bri, _ := req.body["brightness"].(float64); bri != 102 {
		t.Errorf("brightness = %v, want 102 (40%% of 255)", req.body["brightness"])
	}
}

func TestProbe(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if req := (*got)[0]; req.method != http.MethodGet || req.path != "/api/v1/device" {
		t.Errorf("request = %s %s, want GET /api/v1/device", req.method, req.path)
	}
}

func TestOfflinePanel(t *testing.T) {
	srv, _ := newFakePanel(t)
	c := newClient(t, srv)
	srv.Close()
	if err := c.Probe(context.Background()); err == nil || !strings.Contains(err.Error(), "panel did not respond") {
		t.Fatalf("err = %v, want ErrDeviceOffline", err)
	}
}
