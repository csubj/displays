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
	}); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	if len(*got) != 1 {
		t.Fatalf("requests = %d, want 1", len(*got))
	}
	req := (*got)[0]
	if req.method != http.MethodPost || req.path != "/api/notify" {
		t.Fatalf("request = %s %s, want POST /api/notify", req.method, req.path)
	}
	if s, _ := req.body["text"].(string); s != "Dinner ready" {
		t.Errorf("text = %q", s)
	}
	color, _ := req.body["color"].([]any)
	if len(color) != 3 {
		t.Fatalf("color = %v, want [255,0,0]", req.body["color"])
	}
	if r, _ := color[0].(float64); r != 255 {
		t.Errorf("color[0] = %v, want 255", r)
	}
	if d, _ := req.body["duration"].(float64); d != 20 {
		t.Errorf("duration = %v, want 20", d)
	}
	if i, _ := req.body["icon"].(string); i != "61701" {
		t.Errorf("icon = %q", i)
	}
	if tc, _ := req.body["textCase"].(float64); tc != 2 {
		t.Errorf("textCase = %v, want 2 (show as sent)", tc)
	}
}

func TestSetBrightness(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)
	if err := c.SetBrightness(context.Background(), 40); err != nil {
		t.Fatalf("SetBrightness: %v", err)
	}
	req := (*got)[0]
	if req.path != "/api/settings" {
		t.Fatalf("path = %q, want /api/settings", req.path)
	}
	if bri, _ := req.body["BRI"].(float64); bri != 102 {
		t.Errorf("BRI = %v, want 102 (40%% of 255)", bri)
	}
}

func TestProbe(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if req := (*got)[0]; req.method != http.MethodGet || req.path != "/api/stats" {
		t.Errorf("request = %s %s, want GET /api/stats", req.method, req.path)
	}
}

func TestClear(t *testing.T) {
	srv, got := newFakePanel(t)
	c := newClient(t, srv)
	if err := c.Clear(context.Background()); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	req := (*got)[0]
	if s, ok := req.body["text"].(string); !ok || s != "" {
		t.Errorf("text = %v, want empty string", req.body["text"])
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
