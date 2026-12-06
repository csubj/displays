package qr

import (
	"strings"
	"testing"

	"github.com/csubj/displays/internal/render"
)

func TestWifiPayload(t *testing.T) {
	got, err := Wifi{SSID: "HaltCatchFire", Password: "correct-horse"}.String()
	if err != nil {
		t.Fatal(err)
	}
	want := "WIFI:T:WPA;S:HaltCatchFire;P:correct-horse;;"
	if got != want {
		t.Fatalf("payload = %q, want %q", got, want)
	}
}

func TestWifiEscapesDelimiters(t *testing.T) {
	got, err := Wifi{SSID: `the;house`, Password: `p:a,s"s\s`, Auth: "WPA2"}.String()
	if err != nil {
		t.Fatal(err)
	}
	want := `WIFI:T:WPA;S:the\;house;P:p\:a\,s\"s\\s;;`
	if got != want {
		t.Fatalf("payload = %q, want %q", got, want)
	}
}

func TestWifiHiddenAndOpen(t *testing.T) {
	got, err := Wifi{SSID: "guest", Auth: "nopass", Hidden: true}.String()
	if err != nil {
		t.Fatal(err)
	}
	want := "WIFI:T:nopass;S:guest;P:;H:true;;"
	if got != want {
		t.Fatalf("payload = %q, want %q", got, want)
	}
}

func TestWifiRejectsUnjoinable(t *testing.T) {
	cases := []struct {
		name string
		w    Wifi
	}{
		{"no ssid", Wifi{Password: "x"}},
		{"blank ssid", Wifi{SSID: "   ", Password: "x"}},
		{"long ssid", Wifi{SSID: strings.Repeat("a", 33), Password: "x"}},
		{"no password", Wifi{SSID: "house"}},
		{"bad auth", Wifi{SSID: "house", Password: "x", Auth: "SAE"}},
	}
	for _, c := range cases {
		if _, err := c.w.String(); err == nil {
			t.Errorf("%s: expected an error", c.name)
		}
	}
}

func TestParseLevel(t *testing.T) {
	for in, want := range map[string]Level{"": LevelMedium, "l": LevelLow, "M": LevelMedium, "q": LevelQuartile, "H": LevelHigh} {
		got, err := ParseLevel(in)
		if err != nil || got != want {
			t.Fatalf("ParseLevel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseLevel("X"); err == nil {
		t.Fatal("ParseLevel(\"X\") should fail")
	}
}

// TestCanvasGeometry checks the rendering rules the hardware forces: one pixel
// per module, the spec's light quiet zone, dark modules off, and the symbol
// centred on the panel.
func TestCanvasGeometry(t *testing.T) {
	sym, err := Encode("WIFI:T:WPA;S:HouseNet;P:letmein123;;", LevelMedium)
	if err != nil {
		t.Fatal(err)
	}
	c, err := sym.Canvas(64, 64)
	if err != nil {
		t.Fatal(err)
	}
	off := (64 - sym.Size()) / 2
	if off < 0 {
		t.Fatalf("symbol %d does not fit", sym.Size())
	}
	// Outside the symbol is dark.
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if x >= off && x < off+sym.Size() && y >= off && y < off+sym.Size() {
				continue
			}
			if got := c.At(x, y); got != dark {
				t.Fatalf("margin (%d,%d) = %v, want dark", x, y, got)
			}
		}
	}
	// The quiet zone is light and the first module of the symbol is dark (the
	// finder pattern's outer ring), so a transposed or inverted symbol fails.
	for i := 0; i < QuietZone; i++ {
		if got := c.At(off+i, off); got != light {
			t.Fatalf("quiet zone (%d,0) = %v, want light", i, got)
		}
	}
	if got := c.At(off+QuietZone, off+QuietZone); got != dark {
		t.Fatalf("finder corner = %v, want dark", got)
	}
	// Every module pixel follows the symbol.
	for y := 0; y < sym.Size(); y++ {
		for x := 0; x < sym.Size(); x++ {
			want := light
			if sym.At(x, y) {
				want = dark
			}
			if got := c.At(off+x, off+y); got != want {
				t.Fatalf("module (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
}

// TestCanvasFinderPattern checks the top-left finder pattern is where a reader
// expects it: a 7x7 dark ring around a light ring around a 3x3 dark centre.
func TestCanvasFinderPattern(t *testing.T) {
	sym, err := Encode("WIFI:T:WPA;S:HouseNet;P:letmein123;;", LevelMedium)
	if err != nil {
		t.Fatal(err)
	}
	at := func(x, y int) bool { return sym.At(QuietZone+x, QuietZone+y) }
	for y := 0; y < 7; y++ {
		for x := 0; x < 7; x++ {
			ring := x == 0 || y == 0 || x == 6 || y == 6
			core := x >= 2 && x <= 4 && y >= 2 && y <= 4
			if want := ring || core; at(x, y) != want {
				t.Fatalf("finder module (%d,%d) = %v, want %v", x, y, at(x, y), want)
			}
		}
	}
}

func TestCanvasRejectsOversizePayload(t *testing.T) {
	sym, err := Encode(strings.Repeat("x", 400), LevelLow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sym.Canvas(64, 64); err == nil {
		t.Fatalf("symbol %d modules should not fit a 64x64 panel", sym.Size())
	}
}

// TestCapacity documents the geometry limit: version 9 (53 modules) plus the
// quiet zone is the largest symbol a 64x64 panel holds, which caps a byte-mode
// payload at 230 bytes with ECC L.
func TestCapacity(t *testing.T) {
	fit := func(n int, level Level) bool {
		sym, err := Encode(strings.Repeat("a", n), level)
		if err != nil {
			return false
		}
		_, err = sym.Canvas(64, 64)
		return err == nil
	}
	for _, c := range []struct {
		level Level
		max   int
	}{
		{LevelLow, 230},
		{LevelMedium, 180},
		{LevelQuartile, 130},
		{LevelHigh, 98},
	} {
		if !fit(c.max, c.level) {
			t.Errorf("%d bytes should fit at ECC %s", c.max, c.level)
		}
		if fit(c.max+1, c.level) {
			t.Errorf("%d bytes should not fit at ECC %s", c.max+1, c.level)
		}
	}
}

func TestCanvasPreviewIsReadable(t *testing.T) {
	sym, err := Encode("WIFI:T:WPA;S:HouseNet;P:letmein123;;", LevelMedium)
	if err != nil {
		t.Fatal(err)
	}
	c, err := sym.Canvas(64, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PNG(4); err != nil {
		t.Fatalf("preview: %v", err)
	}
}

var _ = render.RGB{}

func TestPayloadText(t *testing.T) {
	for _, want := range []string{
		"https://example.com/guest",
		"Bin night",
		"HTTPS://EXAMPLE.COM",
	} {
		got, err := Payload{Text: want}.String()
		if err != nil || got != want {
			t.Fatalf("Payload{Text:%q} = %q, %v", want, got, err)
		}
	}
}

func TestPayloadContact(t *testing.T) {
	got, err := Payload{Contact: &Contact{
		Name:  "Doe,John",
		Org:   "Acme; Inc",
		Tel:   "+1 (555) 010-9999",
		Email: "john@example.com",
	}}.String()
	if err != nil {
		t.Fatal(err)
	}
	want := `MECARD:N:Doe\,John;ORG:Acme\; Inc;TEL:+1 (555) 010-9999;EMAIL:john@example.com;;`
	if got != want {
		t.Fatalf("payload = %q, want %q", got, want)
	}
}

func TestPayloadTel(t *testing.T) {
	got, err := Payload{Tel: "+1 (555) 010-9999"}.String()
	if err != nil || got != "tel:+15550109999" {
		t.Fatalf("tel payload = %q, %v", got, err)
	}
}

func TestPayloadSMS(t *testing.T) {
	got, err := Payload{SMS: &SMS{Number: "555 010 9999", Body: "on my way"}}.String()
	if err != nil || got != "SMSTO:5550109999:on my way" {
		t.Fatalf("sms payload = %q, %v", got, err)
	}
}

func TestPayloadEmail(t *testing.T) {
	got, err := Payload{Email: &Email{To: "john@example.com", Subject: "Hi there", Body: "a&b"}}.String()
	if err != nil {
		t.Fatal(err)
	}
	want := "mailto:john@example.com?subject=Hi+there&body=a%26b"
	if got != want {
		t.Fatalf("payload = %q, want %q", got, want)
	}
	if got, err := (Payload{Email: &Email{To: "john@example.com"}}).String(); err != nil || got != "mailto:john@example.com" {
		t.Fatalf("bare mailto = %q, %v", got, err)
	}
}

func TestPayloadGeo(t *testing.T) {
	got, err := Payload{Geo: &Geo{Latitude: 47.6205, Longitude: -122.3493, Label: "Space Needle"}}.String()
	if err != nil {
		t.Fatal(err)
	}
	want := "geo:47.6205,-122.3493?q=47.6205,-122.3493(Space Needle)"
	if got != want {
		t.Fatalf("payload = %q, want %q", got, want)
	}
	if got, err := (Payload{Geo: &Geo{Latitude: 47, Longitude: -122}}).String(); err != nil || got != "geo:47,-122" {
		t.Fatalf("bare geo = %q, %v", got, err)
	}
}

func TestPayloadRejectsBadInput(t *testing.T) {
	cases := []struct {
		name string
		p    Payload
	}{
		{"nothing set", Payload{}},
		{"two payloads", Payload{Text: "x", Tel: "555"}},
		{"contact with no fields", Payload{Contact: &Contact{}}},
		{"phone with letters", Payload{Tel: "555-CALL"}},
		{"phone with no digits", Payload{Tel: "+"}},
		{"email without @", Payload{Email: &Email{To: "john"}}},
		{"latitude out of range", Payload{Geo: &Geo{Latitude: 91}}},
		{"longitude out of range", Payload{Geo: &Geo{Longitude: -181}}},
	}
	for _, c := range cases {
		if _, err := c.p.String(); err == nil {
			t.Errorf("%s: expected an error", c.name)
		}
	}
}

// TestPayloadFitsPanel checks every payload type this package builds fits a
// 64x64 panel at the default error correction.
func TestPayloadFitsPanel(t *testing.T) {
	payloads := []Payload{
		{Text: "https://example.com/guest-wifi"},
		{Wifi: &Wifi{SSID: "HCF-Guest", Password: "guestwifi2026"}},
		{Contact: &Contact{Name: "Doe,John", Org: "Acme", Tel: "+15550109999", Email: "john@example.com"}},
		{Tel: "+15550109999"},
		{SMS: &SMS{Number: "+15550109999", Body: "on my way"}},
		{Email: &Email{To: "john@example.com", Subject: "Hi", Body: "hello"}},
		{Geo: &Geo{Latitude: 47.6205, Longitude: -122.3493, Label: "Space Needle"}},
	}
	for _, p := range payloads {
		text, err := p.String()
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		sym, err := Encode(text, LevelMedium)
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if _, err := sym.Canvas(64, 64); err != nil {
			t.Fatalf("%q does not fit: %v", text, err)
		}
	}
}
