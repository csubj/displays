package hosted_test

import (
	"bytes"
	"errors"
	"image/gif"
	"testing"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/busboard"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
)

// roundTrip encodes frames, decodes them the same way the push path does, and
// checks the result is pixel-identical and shaped for the panel.
func roundTrip(t *testing.T, name string, frames []device.Frame, delay int) []byte {
	t.Helper()
	raw, err := hosted.Encode(frames, delay)
	if err != nil {
		t.Fatalf("%s: encode: %v", name, err)
	}
	got, gotDelay, err := animset.DecodeGIF(raw)
	if err != nil {
		t.Fatalf("%s: decode: %v", name, err)
	}
	if len(got) != len(frames) {
		t.Fatalf("%s: %d frames back, sent %d", name, len(got), len(frames))
	}
	for i := range frames {
		if !bytes.Equal(got[i].Pixels, frames[i].Pixels) {
			t.Fatalf("%s: frame %d differs after the round trip", name, i)
		}
	}
	if gotDelay != delay {
		t.Errorf("%s: delay %d ms back, sent %d", name, gotDelay, delay)
	}

	g, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if g.LoopCount != 0 {
		t.Errorf("%s: LoopCount %d, want 0 (forever)", name, g.LoopCount)
	}
	for i, d := range g.Disposal {
		if d != gif.DisposalNone {
			t.Errorf("%s: frame %d disposal %d, want none", name, i, d)
		}
	}
	for i, d := range g.Delay {
		if d != g.Delay[0] {
			t.Errorf("%s: frame %d delay %d cs, frame 0 has %d", name, i, d, g.Delay[0])
		}
	}
	for i, img := range g.Image {
		for _, c := range img.Palette {
			if _, _, _, a := c.RGBA(); a != 0xFFFF {
				t.Fatalf("%s: frame %d palette has a transparent colour", name, i)
			}
		}
	}
	if b := g.Image[0].Bounds(); b.Dx() != frames[0].Width || b.Dy() != frames[0].Height {
		t.Errorf("%s: first frame is %v, want full canvas", name, b)
	}
	return raw
}

func TestEncodeRoundTripsEmbeddedSets(t *testing.T) {
	for _, dir := range []string{assets.SeattleFerry, assets.BusBoard, assets.BusBoardRapidRide} {
		s, err := animset.Load(assets.Animations, dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range s.Conditions() {
			for _, tod := range []animset.TimeOfDay{animset.Day, animset.Night} {
				frames, delay, err := s.Frames(c, tod)
				if err != nil {
					t.Fatal(err)
				}
				roundTrip(t, dir+"/"+c+"-"+string(tod), frames, delay)
			}
		}
	}
}

func backgrounds(t *testing.T) *busboard.Backgrounds {
	t.Helper()
	bg, err := busboard.LoadBackgrounds(assets.Animations, map[busboard.Livery]string{
		busboard.Metro: assets.BusBoard, busboard.RapidRide: assets.BusBoardRapidRide})
	if err != nil {
		t.Fatal(err)
	}
	return bg
}

var busyBoard = busboard.Board{Title: "35th Elmgrove", Rows: []busboard.Row{
	{Route: "21", Label: "21", Color: "2E7D32", Times: []busboard.Time{{Minutes: 3, Confirmed: true}, {Minutes: 14}}},
	{Route: "C Line", Label: "C", Color: "C62828", Times: []busboard.Time{{Due: true, Confirmed: true}}},
	{Route: "125", Label: "125", Color: "FFD54F", Times: []busboard.Time{{Minutes: 12}, {Due: true}}},
}}

// Every composed board encodes. Boards over 256 colours are reduced by
// merging near-identical colours: every pixel stays close to its source, and
// the white pill text stays exactly white.
func TestEncodeComposedBoards(t *testing.T) {
	bg := backgrounds(t)
	s, err := animset.Load(assets.Animations, assets.BusBoard)
	if err != nil {
		t.Fatal(err)
	}
	snappedBoards := 0
	for _, c := range s.Conditions() {
		for _, tod := range []animset.TimeOfDay{animset.Day, animset.Night} {
			name := c + "-" + string(tod)
			base, delay, err := bg.Frames(busboard.Metro, c, tod)
			if err != nil {
				t.Fatal(err)
			}
			out, err := busboard.Compose(base, busyBoard)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := hosted.Encode(out, delay)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got, gotDelay, err := animset.DecodeGIF(raw)
			if err != nil || len(got) != len(out) || gotDelay != delay {
				t.Fatalf("%s: decode %v, %d frames, delay %d", name, err, len(got), gotDelay)
			}
			shifted := map[string]bool{}
			for i := range out {
				for p := 0; p < len(out[i].Pixels); p += 3 {
					want, have := out[i].Pixels[p:p+3], got[i].Pixels[p:p+3]
					if bytes.Equal(want, have) {
						continue
					}
					if d := dist(want, have); d > hosted.MaxMergeDistance*hosted.MaxMergeDistance {
						t.Fatalf("%s: colour %v merged into far-away %v", name, want, have)
					}
					if bytes.Equal(want, []byte{255, 255, 255}) {
						t.Fatalf("%s: white text merged into %v", name, have)
					}
					shifted[string(want)] = true
				}
			}
			if len(shifted) > 0 {
				snappedBoards++
				t.Logf("%s: %d colours merged", name, len(shifted))
			}
		}
	}
	if snappedBoards == 0 {
		t.Error("no board needed merging; the >256 path is untested")
	}
}

func dist(a, b []byte) int {
	d := 0
	for i := range 3 {
		x := int(a[i]) - int(b[i])
		d += x * x
	}
	return d
}

// A board under 256 colours is exact, and because the overlay is the same in
// every frame, the later frames stay above the board area.
func TestEncodeBoardDeltaStaysInStrip(t *testing.T) {
	bg := backgrounds(t)
	base, delay, _ := bg.Frames(busboard.Metro, "clear", animset.Day)
	out, _ := busboard.Compose(base, busyBoard)
	raw := roundTrip(t, "clear-day board", out, delay)
	g, _ := gif.DecodeAll(bytes.NewReader(raw))
	for i, img := range g.Image[1:] {
		if img.Bounds().Max.Y > busboard.BoardTop {
			t.Errorf("frame %d delta %v reaches into the static board area", i+1, img.Bounds())
		}
	}
}

func frame(fill func(x, y int) (r, g, b byte)) device.Frame {
	px := make([]byte, 0, 64*64*3)
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			r, g, b := fill(x, y)
			px = append(px, r, g, b)
		}
	}
	return device.Frame{Width: 64, Height: 64, Pixels: px}
}

func TestEncodeDeltaAndIdenticalFrames(t *testing.T) {
	a := frame(func(x, y int) (byte, byte, byte) { return 0, 0, 40 })
	b := frame(func(x, y int) (byte, byte, byte) {
		if x >= 10 && x < 13 && y >= 20 && y < 22 {
			return 255, 200, 0
		}
		return 0, 0, 40
	})
	raw := roundTrip(t, "delta", []device.Frame{a, b, b, a}, 150)
	g, _ := gif.DecodeAll(bytes.NewReader(raw))
	if got := g.Image[1].Bounds().String(); got != "(10,20)-(13,22)" {
		t.Errorf("frame 1 bounds %s, want the changed 3x2 box", got)
	}
	if got := g.Image[2].Bounds().String(); got != "(0,0)-(1,1)" {
		t.Errorf("identical frame bounds %s, want a 1x1 patch", got)
	}
	if g.Delay[0] != 15 {
		t.Errorf("delay %d cs, want 15", g.Delay[0])
	}
}

func TestEncodeTooManyColours(t *testing.T) {
	// 343 colours on a 40-step grid: every pair is at least 40 apart, so no
	// merge is allowed.
	f := frame(func(x, y int) (byte, byte, byte) {
		i := (y*64 + x) % 343
		return byte(i % 7 * 40), byte(i / 7 % 7 * 40), byte(i / 49 * 40)
	})
	if _, err := hosted.Encode([]device.Frame{f}, 100); !errors.Is(err, hosted.ErrTooManyColors) {
		t.Fatalf("err = %v, want ErrTooManyColors", err)
	}
	// Far more colours than a few merges can fix are refused outright.
	g := frame(func(x, y int) (byte, byte, byte) { return byte(x), byte(y), 0 })
	if _, err := hosted.Encode([]device.Frame{g}, 100); !errors.Is(err, hosted.ErrTooManyColors) {
		t.Fatalf("4096 colours: err = %v, want ErrTooManyColors", err)
	}
	// 300 colours one step apart merge to 256.
	n := frame(func(x, y int) (byte, byte, byte) { i := (y*64 + x) % 300; return byte(i % 150), byte(i / 150), 7 })
	if _, err := hosted.Encode([]device.Frame{n}, 100); err != nil {
		t.Fatalf("300 near colours: %v", err)
	}
}

func TestEncodeRejectsBadFrames(t *testing.T) {
	ok := frame(func(x, y int) (byte, byte, byte) { return 1, 2, 3 })
	for name, frames := range map[string][]device.Frame{
		"none":       nil,
		"mixed size": {ok, {Width: 32, Height: 32, Pixels: make([]byte, 32*32*3)}},
		"short":      {{Width: 64, Height: 64, Pixels: make([]byte, 10)}},
	} {
		if _, err := hosted.Encode(frames, 100); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
