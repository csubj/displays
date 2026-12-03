package animset_test

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/animset"
)

func ferry(t *testing.T) *animset.Set {
	t.Helper()
	s, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Every embedded variant must decode to a loop the Pixoo accepts: at most 40
// frames of exactly 64x64 RGB24.
func TestEmbeddedFerrySetDecodes(t *testing.T) {
	s := ferry(t)
	m := s.Manifest()
	if len(s.Conditions()) == 0 {
		t.Fatal("no conditions in the ferry set")
	}
	for _, name := range s.Conditions() {
		for _, tod := range []animset.TimeOfDay{animset.Day, animset.Night} {
			frames, delay, err := s.Frames(name, tod)
			if err != nil {
				t.Fatalf("%s/%s: %v", name, tod, err)
			}
			if len(frames) != m.Frames || len(frames) > 40 {
				t.Errorf("%s/%s: %d frames, manifest says %d (max 40)", name, tod, len(frames), m.Frames)
			}
			if delay != m.FrameDelayMS {
				t.Errorf("%s/%s: delay %d ms, manifest says %d", name, tod, delay, m.FrameDelayMS)
			}
			for i, f := range frames {
				if f.Width != 64 || f.Height != 64 || len(f.Pixels) != 64*64*3 {
					t.Fatalf("%s/%s frame %d: %dx%d with %d bytes", name, tod, i, f.Width, f.Height, len(f.Pixels))
				}
			}
		}
	}
}

func TestChoose(t *testing.T) {
	s := ferry(t)
	cases := []struct {
		code int
		wind float64
		want string
	}{
		{0, 5, "clear"},
		{2, 5, "partly-cloudy"},
		{3, 10, "cloudy"},
		{45, 10, "fog"},
		{53, 10, "drizzle"},
		{63, 10, "rain"},
		{81, 10, "rain"},
		{95, 10, "thunderstorm"},
		{73, 10, "snow"},
		{0, 45, "windy"},     // calm sky, strong wind
		{63, 60, "rain"},     // wind never hides rain
		{12345, 0, "cloudy"}, // unknown code: default
	}
	for _, tc := range cases {
		if got := s.Choose(tc.code, tc.wind); got != tc.want {
			t.Errorf("Choose(%d, %v) = %q, want %q", tc.code, tc.wind, got, tc.want)
		}
	}
}

func TestFileAndErrors(t *testing.T) {
	s := ferry(t)
	p, err := s.File("rain", animset.Night)
	if err != nil || p != "animations/seattle-ferry/rain-night.gif" {
		t.Fatalf("File(rain, night) = %q, %v", p, err)
	}
	if _, err := s.File("hail", animset.Day); !errors.Is(err, animset.ErrUnknownCondition) {
		t.Errorf("unknown condition: got %v", err)
	}
	if _, err := s.File("rain", "dusk"); err == nil {
		t.Error("bad time of day accepted")
	}
}

func TestLoadRejectsMissingVariant(t *testing.T) {
	fsys := fstest.MapFS{
		"set/manifest.json": {Data: []byte(`{"default_condition":"clear","conditions":[
			{"name":"clear","variants":{"day":"clear-day.gif","night":"clear-night.gif"}}]}`)},
		"set/clear-day.gif": {Data: []byte("x")},
	}
	if _, err := animset.Load(fsys, "set"); err == nil {
		t.Fatal("manifest naming a missing file was accepted")
	}
}
