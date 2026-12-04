package busboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/render"
	"github.com/csubj/displays/internal/weather"
)

func loadBG(t *testing.T) *Backgrounds {
	t.Helper()
	bg, err := LoadBackgrounds(assets.Animations, map[Livery]string{
		Metro: assets.BusBoard, RapidRide: assets.BusBoardRapidRide,
	})
	if err != nil {
		t.Fatal(err)
	}
	return bg
}

func TestEveryWeatherCodeHasABackground(t *testing.T) {
	bg := loadBG(t)
	ferry, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range ferry.WMOCodes() {
		if _, ok := bg.sets[Metro].ConditionForWMO(code); !ok {
			t.Errorf("WMO code %d has no bus board background", code)
		}
	}
}

func TestPick(t *testing.T) {
	bg := loadBG(t)
	noon := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	sun := []weather.Sun{{Rise: noon.Add(-4 * time.Hour), Set: noon.Add(4 * time.Hour)}}
	cases := []struct {
		r    *weather.Current
		at   time.Time
		cond string
		tod  animset.TimeOfDay
	}{
		{&weather.Current{WMOCode: 63, Sun: sun}, noon, "rain", animset.Day},
		{&weather.Current{WMOCode: 63, Sun: sun}, noon.Add(5 * time.Hour), "rain", animset.Night},
		{&weather.Current{WMOCode: 2, Sun: sun}, noon, "clear", animset.Day},
		{&weather.Current{WMOCode: 95, Sun: sun}, noon, "rain", animset.Day},
		{&weather.Current{WMOCode: 73, Sun: sun}, noon, "snow", animset.Day},
		{&weather.Current{WMOCode: 45, Sun: sun}, noon, "fog", animset.Day},
		{&weather.Current{WMOCode: 3, IsDay: true}, noon.Add(48 * time.Hour), "cloudy", animset.Day},
		{nil, noon, "cloudy", animset.Day},
		{nil, noon.Add(9 * time.Hour), "cloudy", animset.Night},
	}
	for i, c := range cases {
		cond, tod := bg.Pick(c.r, c.at)
		if cond != c.cond || tod != c.tod {
			t.Errorf("case %d: got %s/%s, want %s/%s", i, cond, tod, c.cond, c.tod)
		}
	}
}

func TestLiveryFor(t *testing.T) {
	for route, want := range map[string]Livery{"21": Metro, "H Line": RapidRide, "C Line": RapidRide,
		"1 Line": Metro, "545": Metro, "": Metro} {
		b := Board{}
		if route != "" {
			b.Rows = []Row{{Route: route}}
		}
		if got := LiveryFor(b); got != want {
			t.Errorf("%q: %s, want %s", route, got, want)
		}
	}
	bg := loadBG(t)
	g, _, _ := bg.Frames(Metro, "clear", animset.Day)
	r, _, _ := bg.Frames(RapidRide, "clear", animset.Day)
	if string(g[0].Pixels) == string(r[0].Pixels) {
		t.Fatal("the two liveries render the same strip")
	}
}

func board(rows ...Row) Board { return Board{Title: "35th Elmgrove", Rows: rows} }

func tm(m int, due, ok bool) Time { return Time{Minutes: m, Due: due, Confirmed: ok} }

// overlayOnly reports whether every overlay pixel is at or below BoardTop
// and identical across frames, and returns the bounding box of drawn pixels.
func checkFrames(t *testing.T, bg, out []device.Frame) {
	t.Helper()
	if len(out) != len(bg) || len(out) > 40 {
		t.Fatalf("%d frames composed from %d (panel limit 40)", len(out), len(bg))
	}
	for i := range out {
		for y := 0; y < BoardTop; y++ {
			a := out[i].Pixels[y*192 : (y+1)*192]
			b := bg[i].Pixels[y*192 : (y+1)*192]
			if string(a) != string(b) {
				t.Fatalf("frame %d: overlay drew into strip row %d", i, y)
			}
		}
		if string(out[i].Pixels[BoardTop*192:]) != string(out[0].Pixels[BoardTop*192:]) {
			t.Fatalf("frame %d: board area differs from frame 0", i)
		}
	}
}

func preview(t *testing.T, name string, f device.Frame) {
	t.Helper()
	c, _ := render.FromRGB24(f.Width, f.Height, f.Pixels)
	img, err := c.PNG(8)
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("RENDER_PREVIEW_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.WriteFile(filepath.Join(dir, name+".png"), img, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestComposeBoards(t *testing.T) {
	bg := loadBG(t)
	frames, _, err := bg.Frames(Metro, "rain", animset.Night)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]Board{
		"four-routes": board(
			Row{Route: "21", Label: "21", Color: "2E7D32", Times: []Time{tm(3, false, true), tm(14, false, true)}},
			Row{Route: "C Line", Label: "C", Color: "C62828", Times: []Time{tm(0, true, true), tm(9, false, true)}},
			Row{Route: "125", Label: "125", Color: "FFD54F", Times: []Time{tm(12, false, false), tm(99, false, true)}},
			Row{Route: "1 Line", Label: "1", Color: "", Times: []Time{tm(120, false, true), tm(0, true, false)}},
		),
		"empty": board(),
	}
	for name, b := range cases {
		out, err := Compose(frames, b)
		if err != nil {
			t.Fatal(err)
		}
		checkFrames(t, frames, out)
		preview(t, "board-"+name, out[0])
	}
}

// glyphs renders the board area as text: '#' where the overlay changed a
// pixel. It is the golden for the layout.
func glyphs(bg, out device.Frame, y0, y1 int) string {
	var sb strings.Builder
	for y := y0; y <= y1; y++ {
		for x := 0; x < 64; x++ {
			i := (y*64 + x) * 3
			if string(out.Pixels[i:i+3]) != string(bg.Pixels[i:i+3]) {
				sb.WriteByte('#')
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestComposeGoldenRow(t *testing.T) {
	bg := loadBG(t)
	frames, _, _ := bg.Frames(Metro, "clear", animset.Day)
	b := Board{Rows: []Row{{Route: "21", Label: "21", Color: "2E7D32", Times: []Time{tm(3, false, true), tm(0, true, true)}}}}
	out, _ := Compose(frames[:1], b)
	got := glyphs(frames[0], out[0], rowTop-1, rowTop+6)
	// The pill is solid (its "21" ink differs from the background too), the
	// "3" is right-aligned to x=42 and "DUE" to x=62.
	want := "" +
		".###################............................................\n" +
		".###################..................#####...###...#...#.#####.\n" +
		".###################.....................#....#..#..#...#.#.....\n" +
		".###################....................#.....#...#.#...#.#.....\n" +
		".###################.....................#....#...#.#...#.####..\n" +
		".###################......................#...#...#.#...#.#.....\n" +
		".###################..................#...#...#..#..#...#.#.....\n" +
		".###################...................###....###....###..#####.\n"
	if got != want {
		t.Fatalf("row layout\n%s\nwant\n%s", got, want)
	}
}

func TestComposeColours(t *testing.T) {
	c := render.New(64, 64)
	DrawOverlay(c, Board{Rows: []Row{{Label: "21", Color: "2E7D32", Times: []Time{tm(5, false, false), tm(0, true, true)}}}})
	has := func(col render.RGB) bool {
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				if c.At(x, y) == col {
					return true
				}
			}
		}
		return false
	}
	if !has(colUnconfirm) || has(colConfirmed) {
		t.Error("an unconfirmed countdown must use the dim colour only")
	}
	if !has(colDue) {
		t.Error("a confirmed due arrival must be amber")
	}
	if !has(render.RGB{R: 0x2E, G: 0x7D, B: 0x32}) {
		t.Error("route pill colour missing")
	}
}

func TestLabelText(t *testing.T) {
	if got := labelText("35th Ave SW & SW Elmgrove St"); got != "35TH AVE SW  SW" {
		t.Fatalf("label %q", got)
	}
	if got := labelText("35th Elmgrove"); got != "35TH ELMGROVE" {
		t.Fatalf("label %q", got)
	}
}
