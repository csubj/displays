package busboard

import (
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/render"
	"github.com/csubj/displays/internal/weather"
)

// Board layout on a 64x64 panel. Rows 0..BoardTop-1 are the animated strip of
// the background; everything the overlay draws lies at or below BoardTop,
// where the background is identical in every frame.
//
//	y=0   +-----------------------------------------+
//	      | animated strip: bus, street, weather     |
//	y=18  +-----------------------------------------+
//	y=20  | 35TH ELMGROVE           (3x5 label)      |
//	y=27  | [21]     3     14                        |  pill + two countdowns
//	y=36  | [ C]   DUE      9                        |  (5x7 font, 9 px pitch)
//	y=45  | [44]     5     22                        |
//	y=54  | [ 1]    11     19                        |
//	y=63  +-----------------------------------------+
const (
	BoardTop   = 18
	labelY     = 20
	rowTop     = 27
	rowPitch   = 9
	pillX0     = 1
	pillX1     = 19 // 19 px: three 5x7 glyphs plus 1 px each side
	col1Right  = 42
	col2Right  = 62
	panelW     = 64
	panelH     = 64
	maxLabelPx = panelW - 4
)

// Overlay colours.
var (
	colLabel      = render.RGB{R: 150, G: 160, B: 172}
	colConfirmed  = render.RGB{R: 240, G: 240, B: 232}
	colUnconfirm  = render.RGB{R: 110, G: 114, B: 122}
	colDue        = render.RGB{R: 255, G: 176, B: 0}
	colDueUnconf  = render.RGB{R: 128, G: 90, B: 20}
	colEmpty      = render.RGB{R: 140, G: 146, B: 156}
	colPillLight  = render.RGB{R: 255, G: 255, B: 255}
	colPillDark   = render.RGB{R: 10, G: 10, B: 10}
	fallbackRoute = render.RGB{R: 0x2E, G: 0x7D, B: 0x32}
)

// Livery is the coach painted in the strip.
type Livery string

const (
	// Metro is the green King County Metro coach (the default).
	Metro Livery = "metro"
	// RapidRide is the red RapidRide coach.
	RapidRide Livery = "rapidride"
)

// LiveryFor picks the coach for a board: red when the soonest route is a
// RapidRide line ("A Line" .. "H Line"; a single letter before " Line"),
// green otherwise. Numbered lines ("1 Line") are Link light rail, not buses.
func LiveryFor(b Board) Livery {
	if len(b.Rows) == 0 {
		return Metro
	}
	r := strings.ToUpper(strings.TrimSpace(b.Rows[0].Route))
	if name, ok := strings.CutSuffix(r, " LINE"); ok && len(name) == 1 && name[0] >= 'A' && name[0] <= 'Z' {
		return RapidRide
	}
	return Metro
}

// Backgrounds is the loaded bus board background sets, one per livery.
type Backgrounds struct {
	sets map[Livery]*animset.Set

	mu    sync.Mutex
	cache map[string][]device.Frame
	delay int
}

// LoadBackgrounds loads one set per livery (dirs maps a livery to its set
// directory; Metro is required) and checks that every variant keeps rows
// BoardTop..63 identical across its frames.
func LoadBackgrounds(fsys fs.FS, dirs map[Livery]string) (*Backgrounds, error) {
	if _, ok := dirs[Metro]; !ok {
		return nil, fmt.Errorf("busboard: no %s background set", Metro)
	}
	b := &Backgrounds{sets: map[Livery]*animset.Set{}, cache: map[string][]device.Frame{}}
	for lv, dir := range dirs {
		set, err := animset.Load(fsys, dir)
		if err != nil {
			return nil, err
		}
		b.sets[lv] = set
		for _, c := range set.Conditions() {
			for _, tod := range []animset.TimeOfDay{animset.Day, animset.Night} {
				frames, _, err := b.Frames(lv, c, tod)
				if err != nil {
					return nil, err
				}
				if err := checkStatic(frames); err != nil {
					return nil, fmt.Errorf("busboard: %s %s %s: %w", lv, c, tod, err)
				}
			}
		}
	}
	return b, nil
}

func (b *Backgrounds) set(lv Livery) (Livery, *animset.Set) {
	if s, ok := b.sets[lv]; ok {
		return lv, s
	}
	return Metro, b.sets[Metro]
}

func checkStatic(frames []device.Frame) error {
	if len(frames) == 0 {
		return fmt.Errorf("no frames")
	}
	f0 := frames[0]
	if f0.Width != panelW || f0.Height != panelH {
		return fmt.Errorf("frames are %dx%d, want %dx%d", f0.Width, f0.Height, panelW, panelH)
	}
	start := BoardTop * panelW * 3
	for i, f := range frames[1:] {
		if string(f.Pixels[start:]) != string(f0.Pixels[start:]) {
			return fmt.Errorf("frame %d changes rows %d..63", i+1, BoardTop)
		}
	}
	return nil
}

// Pick chooses the background for a weather reading at a moment. Without a
// reading it uses the set's default condition and the local clock
// (07:00-19:00 is day), as the weather idle loop does.
func (b *Backgrounds) Pick(r *weather.Current, at time.Time) (string, animset.TimeOfDay) {
	if r == nil {
		tod := animset.Night
		if h := at.Hour(); h >= 7 && h < 19 {
			tod = animset.Day
		}
		return b.sets[Metro].Manifest().DefaultCondition, tod
	}
	day, ok := r.DayAt(at)
	if !ok {
		day = r.IsDay
	}
	tod := animset.Night
	if day {
		tod = animset.Day
	}
	return b.sets[Metro].Choose(r.WMOCode, r.WindKPH), tod
}

// Frames returns the decoded RGB24 frames of a variant (cached) and its
// frame delay. An unknown livery falls back to Metro.
func (b *Backgrounds) Frames(lv Livery, cond string, tod animset.TimeOfDay) ([]device.Frame, int, error) {
	lv, set := b.set(lv)
	key := string(lv) + "/" + cond + "-" + string(tod)
	b.mu.Lock()
	if f, ok := b.cache[key]; ok {
		d := b.delay
		b.mu.Unlock()
		return f, d, nil
	}
	b.mu.Unlock()
	frames, delay, err := set.Frames(cond, tod)
	if err != nil {
		return nil, 0, err
	}
	b.mu.Lock()
	b.cache[key] = frames
	b.delay = delay
	b.mu.Unlock()
	return frames, delay, nil
}

// FrameCount is the number of frames in every variant.
func (b *Backgrounds) FrameCount() int { return b.sets[Metro].Manifest().Frames }

// Compose draws the board over every background frame. The overlay is the
// same in every frame; only the strip above BoardTop animates.
func Compose(bg []device.Frame, b Board) ([]device.Frame, error) {
	out := make([]device.Frame, 0, len(bg))
	for _, f := range bg {
		c, err := render.FromRGB24(f.Width, f.Height, f.Pixels)
		if err != nil {
			return nil, err
		}
		DrawOverlay(c, b)
		out = append(out, device.Frame{Width: f.Width, Height: f.Height, Pixels: c.RGB24()})
	}
	return out, nil
}

// labelText upper-cases the label, drops characters the font lacks and cuts
// it to the panel width.
func labelText(s string) string {
	var out []rune
	for _, r := range strings.ToUpper(s) {
		if render.Font3x5.Has(r) {
			out = append(out, r)
		}
	}
	for len(out) > 0 && render.Font3x5.Width(string(out)) > maxLabelPx {
		out = out[:len(out)-1]
	}
	return string(out)
}

// DrawOverlay paints the label and arrival rows onto c.
func DrawOverlay(c *render.Canvas, b Board) {
	if b.Title != "" {
		c.Text(render.Font3x5, 2, labelY, labelText(b.Title), colLabel)
	}
	if b.Empty() {
		const msg = "NO BUSES"
		w := render.Font5x7.Width(msg)
		c.Text(render.Font5x7, (panelW-w)/2, rowTop+rowPitch, msg, colEmpty)
		return
	}
	for i, r := range b.Rows {
		if i >= DefaultRows {
			break
		}
		top := rowTop + i*rowPitch
		pill, err := render.Hex(r.Color)
		if err != nil {
			pill = fallbackRoute
		}
		c.Rect(pillX0, top-1, pillX1, top+render.Font5x7.H-1, pill)
		ink := colPillLight
		if pill.Luma() > 150 {
			ink = colPillDark
		}
		w := render.Font5x7.Width(r.Label)
		c.Text(render.Font5x7, pillX0+(pillX1-pillX0+1-w)/2, top, r.Label, ink)
		for j, t := range r.Times {
			right := col1Right
			if j == 1 {
				right = col2Right
			} else if j > 1 {
				break
			}
			s, col := t.text(), timeColour(t)
			c.Text(render.Font5x7, right-render.Font5x7.Width(s)+1, top, s, col)
		}
	}
}

func timeColour(t Time) render.RGB {
	switch {
	case t.Due && t.Confirmed:
		return colDue
	case t.Due:
		return colDueUnconf
	case t.Confirmed:
		return colConfirmed
	default:
		return colUnconfirm
	}
}
