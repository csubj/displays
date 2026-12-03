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

// fakePanel emulates the Divoom /post endpoint. picID is what
// Draw/GetHttpGifId reports; omitPicID models firmware that acknowledges the
// command without returning a PicId.
type fakePanel struct {
	errCode   any
	picID     int
	omitPicID bool
}

func (p *fakePanel) reply(cmd string) map[string]any {
	out := map[string]any{"error_code": p.errCode, "ReturnValue": 0}
	if cmd == "Draw/GetHttpGifId" && !p.omitPicID {
		out["PicId"] = p.picID
	}
	return out
}

func newFakePanelWith(t *testing.T, p *fakePanel) (*httptest.Server, *[]captured) {
	t.Helper()
	var got []captured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := captured{method: r.Method, path: r.URL.Path}
		if err := json.NewDecoder(r.Body).Decode(&c.body); err != nil {
			t.Errorf("fake panel: bad body: %v", err)
		}
		got = append(got, c)
		cmd, _ := c.body["Command"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.reply(cmd))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func newFakePanel(t *testing.T, errCode int) (*httptest.Server, *[]captured) {
	t.Helper()
	return newFakePanelWith(t, &fakePanel{errCode: errCode, picID: 7})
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
	if cmd, _ := cmds[0].body["Command"].(string); cmd != "Channel/SetIndex" {
		t.Errorf("first command = %q, want Channel/SetIndex", cmd)
	}
	if idx, _ := cmds[0].body["SelectIndex"].(float64); idx != customChannel {
		t.Errorf("SelectIndex = %v, want %d (custom)", idx, customChannel)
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
	if s, _ := text["color"].(string); s != "#00FF00" {
		t.Errorf("Color = %q, want #00FF00", s)
	}
	if a, _ := text["align"].(float64); a != 2 {
		t.Errorf("Align = %v, want 2 (center)", a)
	}
	if w, _ := text["TextWidth"].(float64); w != 64 {
		t.Errorf("TextWidth = %v, want 64", w)
	}
	if d, _ := text["dir"].(float64); d != 0 {
		t.Errorf("dir = %v, want 0 (scroll left)", d)
	}
	if f, _ := text["font"].(float64); f != 2 {
		t.Errorf("font = %v, want 2 (medium)", f)
	}
	if sp, _ := text["speed"].(float64); sp != 50 {
		t.Errorf("speed = %v, want 50 ms for the default 100%%", sp)
	}
	for _, c := range cmds {
		if c.method != http.MethodPost || c.path != "/post" {
			t.Errorf("request was %s %s, want POST /post", c.method, c.path)
		}
	}
}

func TestScrollSpeedMapping(t *testing.T) {
	srv, got := newFakePanel(t, 0)
	c := newClient(t, srv)
	// 200% of default speed must halve the millisecond delay.
	if err := c.SendText(context.Background(), device.Text{Text: "hello", Speed: 200}); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	last := (*got)[len(*got)-1].body
	if sp, _ := last["speed"].(float64); sp != 25 {
		t.Errorf("speed = %v, want 25 ms at 200%%", sp)
	}
}

func TestClearSequence(t *testing.T) {
	srv, got := newFakePanel(t, 0)
	c := newClient(t, srv)
	if err := c.Clear(context.Background()); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	cmds := []string{}
	for _, req := range *got {
		cmd, _ := req.body["Command"].(string)
		cmds = append(cmds, cmd)
	}
	want := []string{"Channel/SetIndex", "Draw/ClearHttpText", "Draw/ResetHttpGifId"}
	if strings.Join(cmds, ",") != strings.Join(want, ",") {
		t.Errorf("commands = %v, want %v", cmds, want)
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
	if len(*got) != 5 { // select, reset, get id, frame 0, frame 1
		t.Fatalf("requests = %d, want 5", len(*got))
	}
	if cmd, _ := (*got)[2].body["Command"].(string); cmd != "Draw/GetHttpGifId" {
		t.Fatalf("third command = %q, want Draw/GetHttpGifId before any frame", cmd)
	}
	f0 := (*got)[3].body
	if cmd, _ := f0["Command"].(string); cmd != "Draw/SendHttpGif" {
		t.Fatalf("frame command = %q", cmd)
	}
	if n, _ := f0["PicNum"].(float64); n != 2 {
		t.Errorf("PicNum = %v, want 2", n)
	}
	if off, _ := f0["PicOffset"].(float64); off != 0 {
		t.Errorf("PicOffset = %v, want 0", off)
	}
	// The id must be the one the panel reported, not a client-side guess: an
	// upload under a stale id is accepted but leaves a frozen frame.
	if id, _ := f0["PicID"].(float64); id != 7 {
		t.Errorf("PicID = %v, want the panel's id 7", id)
	}
	f1 := (*got)[4].body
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

func TestSendFramesWithoutReportedID(t *testing.T) {
	srv, got := newFakePanelWith(t, &fakePanel{errCode: 0, omitPicID: true})
	c := newClient(t, srv)

	frames := []device.Frame{
		{Width: 64, Height: 64, Pixels: make([]byte, 64*64*3)},
		{Width: 64, Height: 64, Pixels: make([]byte, 64*64*3)},
	}
	if err := c.SendFrames(context.Background(), frames, 100); err != nil {
		t.Fatalf("SendFrames: %v", err)
	}
	last := (*got)[len(*got)-1].body
	id, _ := last["PicID"].(float64)
	if id == 0 {
		t.Fatal("PicID = 0: a firmware without PicId still needs a non-zero upload id")
	}
}

func TestPlayGIF(t *testing.T) {
	srv, got := newFakePanel(t, 0)
	c := newClient(t, srv)

	if err := c.PlayGIF(context.Background(), device.GIF{URL: "http://192.168.1.13:8000/a.gif"}); err != nil {
		t.Fatalf("PlayGIF: %v", err)
	}
	cmds := *got
	if len(cmds) != 2 {
		t.Fatalf("requests = %d, want 2 (select channel, play)", len(cmds))
	}
	if cmd, _ := cmds[0].body["Command"].(string); cmd != "Channel/SetIndex" {
		t.Errorf("first command = %q, want Channel/SetIndex", cmd)
	}
	play := cmds[1].body
	if cmd, _ := play["Command"].(string); cmd != "Device/PlayTFGif" {
		t.Fatalf("command = %q, want Device/PlayTFGif", cmd)
	}
	if ft, _ := play["FileType"].(float64); ft != 2 {
		t.Errorf("FileType = %v, want 2 (URL)", ft)
	}
	if fn, _ := play["FileName"].(string); fn != "http://192.168.1.13:8000/a.gif" {
		t.Errorf("FileName = %q", fn)
	}
}

func TestPlayGIFRejectsRelativeURL(t *testing.T) {
	srv, got := newFakePanel(t, 0)
	c := newClient(t, srv)
	for _, u := range []string{"", "/a.gif", "a.gif", "ftp://host/a.gif"} {
		if err := c.PlayGIF(context.Background(), device.GIF{URL: u}); err == nil {
			t.Errorf("PlayGIF(%q) = nil, want an error", u)
		}
	}
	if len(*got) != 0 {
		t.Errorf("sent %d requests for an invalid url, want 0", len(*got))
	}
}

func TestStringErrorCode(t *testing.T) {
	// The firmware answers malformed commands with a string error_code; that
	// must surface as an error, not a decode failure.
	srv, _ := newFakePanelWith(t, &fakePanel{errCode: "Request data illegal json", picID: 1})
	c := newClient(t, srv)
	err := c.SendText(context.Background(), device.Text{Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "Request data illegal json") {
		t.Fatalf("err = %v, want the panel's reason", err)
	}
}

func TestSendFramesRejectsTooMany(t *testing.T) {
	srv, _ := newFakePanel(t, 0)
	c := newClient(t, srv)
	frames := make([]device.Frame, maxFrames+1)
	for i := range frames {
		frames[i] = device.Frame{Width: 64, Height: 64, Pixels: make([]byte, 64*64*3)}
	}
	err := c.SendFrames(context.Background(), frames, 0)
	if err == nil || !strings.Contains(err.Error(), "firmware limit") {
		t.Fatalf("err = %v, want frame-count rejection", err)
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
