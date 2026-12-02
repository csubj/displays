package pixoo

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

func newFakePanel(t *testing.T, errCode int) (*httptest.Server, *[]captured) {
	t.Helper()
	var got []captured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := captured{method: r.Method, path: r.URL.Path}
		if err := json.NewDecoder(r.Body).Decode(&c.body); err != nil {
			t.Errorf("fake panel: bad body: %v", err)
		}
		got = append(got, c)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"error_code": errCode, "ReturnValue": 0})
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func newClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	c, err := New(device.Config{Name: "pixoo-test", Kind: device.KindPixoo, Address: strings.TrimPrefix(srv.URL, "http://")})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestSendTextSequence(t *testing.T) {
	srv, got := newFakePanel(t, 0)
	c := newClient(t, srv)

	if err := c.SendText(context.Background(), device.Text{
		Text:  "Front door open",
		Color: "#00FF00",
		Align: device.AlignCenter,
	}); err != nil {
		t.Fatalf("SendText: %v", err)
	}

	cmds := *got
	if len(cmds) != 3 {
		t.Fatalf("expected 3 requests (select channel, reset, text), got %d", len(cmds))
	}
	if cmd, _ := cmds[0].body["Command"].(string); cmd != "Channel/SelectIndex" {
		t.Errorf("first command = %q, want Channel/SelectIndex", cmd)
	}
	if idx, _ := cmds[0].body["SelectIndex"].(float64); idx != 0 {
		t.Errorf("SelectIndex = %v, want 0", idx)
	}
	if cmd, _ := cmds[1].body["Command"].(string); cmd != "Draw/ResetHttpGifId" {
		t.Errorf("second command = %q, want Draw/ResetHttpGifId", cmd)
	}
	text := cmds[2].body
	if cmd, _ := text["Command"].(string); cmd != "Draw/SendHttpText" {
		t.Fatalf("third command = %q, want Draw/SendHttpText", cmd)
	}
	if s, _ := text["TextString"].(string); s != "Front door open" {
		t.Errorf("TextString = %q", s)
	}
	if s, _ := text["Color"].(string); s != "#00FF00" {
		t.Errorf("Color = %q, want #00FF00", s)
	}
	if a, _ := text["Align"].(float64); a != 2 {
		t.Errorf("Align = %v, want 2 (center)", a)
	}
	if w, _ := text["TextWidth"].(float64); w != 64 {
		t.Errorf("TextWidth = %v, want 64", w)
	}
	if m, _ := text["Movement"].(float64); m != 0 {
		t.Errorf("Movement = %v, want 0 for static text", m)
	}
	for _, c := range cmds {
		if c.method != http.MethodPost || c.path != "/post" {
			t.Errorf("request was %s %s, want POST /post", c.method, c.path)
		}
	}
}

func TestSendTextScroll(t *testing.T) {
	srv, got := newFakePanel(t, 0)
	c := newClient(t, srv)
	if err := c.SendText(context.Background(), device.Text{Text: "hello", Scroll: true}); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	last := (*got)[len(*got)-1].body
	if m, _ := last["Movement"].(float64); m != 1 {
		t.Errorf("Movement = %v, want 1 for scrolling text", m)
	}
}

func TestSendTextDeviceError(t *testing.T) {
	srv, _ := newFakePanel(t, 7)
	c := newClient(t, srv)
	err := c.SendText(context.Background(), device.Text{Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "error_code 7") {
		t.Fatalf("err = %v, want error_code 7", err)
	}
}

func TestSendFrames(t *testing.T) {
	srv, got := newFakePanel(t, 0)
	c := newClient(t, srv)

	frames := make([]device.Frame, 2)
	for i := range frames {
		frames[i] = device.Frame{Width: 64, Height: 64, Pixels: make([]byte, 64*64*3)}
	}
	if err := c.SendFrames(context.Background(), frames, 250); err != nil {
		t.Fatalf("SendFrames: %v", err)
	}
	if len(*got) != 4 { // select, reset, frame 0, frame 1
		t.Fatalf("requests = %d, want 4", len(*got))
	}
	f0 := (*got)[2].body
	if cmd, _ := f0["Command"].(string); cmd != "Draw/SendHttpGif" {
		t.Fatalf("frame command = %q", cmd)
	}
	if n, _ := f0["PicNum"].(float64); n != 2 {
		t.Errorf("PicNum = %v, want 2", n)
	}
	if off, _ := f0["PicOffset"].(float64); off != 0 {
		t.Errorf("PicOffset = %v, want 0", off)
	}
	f1 := (*got)[3].body
	if off, _ := f1["PicOffset"].(float64); off != 1 {
		t.Errorf("PicOffset = %v, want 1", off)
	}
	if f0["PicID"] != f1["PicID"] {
		t.Errorf("frames of one animation must share PicID: %v vs %v", f0["PicID"], f1["PicID"])
	}
	if d, _ := f0["PicData"].(string); d == "" {
		t.Error("PicData is empty")
	}
}

func TestSendFramesRejectsWrongSize(t *testing.T) {
	srv, _ := newFakePanel(t, 0)
	c := newClient(t, srv)
	err := c.SendFrames(context.Background(), []device.Frame{{Width: 32, Height: 32, Pixels: make([]byte, 32*32*3)}}, 0)
	if err == nil || !strings.Contains(err.Error(), "32x32") {
		t.Fatalf("err = %v, want size mismatch", err)
	}
}
