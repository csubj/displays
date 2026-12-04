package render

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCanvasLayoutAndClipping(t *testing.T) {
	c := New(4, 4)
	c.Set(1, 2, RGB{1, 2, 3})
	c.Set(-1, 0, RGB{9, 9, 9})
	c.Set(4, 4, RGB{9, 9, 9})
	if i := (2*4 + 1) * 3; !bytes.Equal(c.Pix[i:i+3], []byte{1, 2, 3}) {
		t.Fatalf("pixel (1,2) at byte %d = %v", i, c.Pix[i:i+3])
	}
	c.Rect(-5, -5, 1, 0, RGB{7, 7, 7}) // clipped to (0,0)-(1,0)
	want := make([]byte, 48)
	copy(want[0:], []byte{7, 7, 7, 7, 7, 7})
	copy(want[(2*4+1)*3:], []byte{1, 2, 3})
	if !bytes.Equal(c.Pix, want) {
		t.Fatalf("pix %v\nwant %v", c.Pix, want)
	}
	if _, err := FromRGB24(4, 4, make([]byte, 47)); err == nil {
		t.Fatal("wrong-size frame accepted")
	}
}

func TestHex(t *testing.T) {
	c, err := Hex("#2E7D32")
	if err != nil || c != (RGB{0x2E, 0x7D, 0x32}) {
		t.Fatalf("%v %v", c, err)
	}
	if _, err := Hex("12345"); err == nil {
		t.Fatal("short colour accepted")
	}
}

// ascii renders a canvas region as # and . for golden comparison.
func ascii(c *Canvas, w, h int) string {
	var sb strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if c.At(x, y) != (RGB{}) {
				sb.WriteByte('#')
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestTextGolden(t *testing.T) {
	c := New(17, 7)
	w := c.Text(Font5x7, 0, 0, "21", RGB{255, 255, 255})
	if w != 11 {
		t.Fatalf("width %d, want 11", w)
	}
	want := "" +
		".###....#.........\n" +
		"#...#..##.........\n" +
		"....#...#.........\n" +
		"...#....#.........\n" +
		"..#.....#.........\n" +
		".#......#.........\n" +
		"#####..###........\n"
	if got := ascii(c, 18, 7); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// Exact bytes for one lit pixel: (1,0) of "2" is white.
	if i := (0*17 + 1) * 3; !bytes.Equal(c.Pix[i:i+3], []byte{255, 255, 255}) {
		t.Fatalf("pixel bytes %v", c.Pix[i:i+3])
	}

	s := New(15, 5)
	if w := s.Text(Font3x5, 0, 0, "Elm", RGB{1, 1, 1}); w != 11 {
		t.Fatalf("3x5 width %d", w)
	}
	want = "" +
		"###.#...#.#....\n" +
		"#...#...###....\n" +
		"##..#...###....\n" +
		"#...#...#.#....\n" +
		"###.###.#.#....\n"
	if got := ascii(s, 15, 5); got != want {
		t.Fatalf("3x5 got\n%s\nwant\n%s", got, want)
	}
}

func TestEveryGlyphAndPreview(t *testing.T) {
	all := " -0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, f := range []*Font{Font5x7, Font3x5} {
		for _, r := range all {
			if !f.Has(r) {
				t.Errorf("font %dx%d lacks %q", f.W, f.H, r)
			}
		}
	}
	c := New(64, 30)
	c.Text(Font5x7, 0, 0, "0123456789", RGB{255, 255, 255})
	c.Text(Font5x7, 0, 8, "ABCDEFGHIJ", RGB{255, 255, 255})
	c.Text(Font5x7, 0, 16, "KLMNOPQRST", RGB{255, 255, 255})
	c.Text(Font3x5, 0, 24, "UVWXYZ - 35TH", RGB{255, 200, 0})
	img, err := c.PNG(8)
	if err != nil {
		t.Fatal(err)
	}
	// Previews go to $RENDER_PREVIEW_DIR when set (for eyeballing), else a
	// temp dir.
	dir := os.Getenv("RENDER_PREVIEW_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.WriteFile(filepath.Join(dir, "glyphs.png"), img, 0o644); err != nil {
		t.Fatal(err)
	}
}
