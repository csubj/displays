package hosted_test

import (
	"bytes"
	"testing"

	"github.com/csubj/displays/internal/hosted"
)

func blob(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }

func TestStorePutGetIdempotent(t *testing.T) {
	s := &hosted.Store{}
	k1 := s.Put("pixoo-64", blob(1, 100))
	k2 := s.Put("pixoo-64", blob(1, 100))
	if k1 != k2 || len(k1) != 16 {
		t.Fatalf("keys %q %q, want the same 16-hex key", k1, k2)
	}
	if s.Used() != 100 {
		t.Errorf("used %d after a repeated put, want 100", s.Used())
	}
	if got, ok := s.Get("pixoo-64", k1); !ok || !bytes.Equal(got, blob(1, 100)) {
		t.Error("get after put failed")
	}
	if _, ok := s.Get("tc002", k1); ok {
		t.Error("a key is visible under another device")
	}
}

func TestStoreEvictsOldestButPinsNewestPerDevice(t *testing.T) {
	s := &hosted.Store{Budget: 250}
	a := s.Put("p", blob(1, 100))
	other := s.Put("q", blob(9, 100)) // q's newest: pinned
	b := s.Put("p", blob(2, 100))     // 300 > 250: evict the oldest unpinned (a)
	if _, ok := s.Get("p", a); ok {
		t.Error("oldest entry survived past the budget")
	}
	if _, ok := s.Get("q", other); !ok {
		t.Error("another device's newest entry was evicted")
	}
	if _, ok := s.Get("p", b); !ok {
		t.Error("newest entry evicted")
	}
	if s.Used() > 250 {
		t.Errorf("used %d over budget 250", s.Used())
	}

	// A single newest entry bigger than the budget is still kept.
	huge := s.Put("p", blob(3, 1000))
	if _, ok := s.Get("p", huge); !ok {
		t.Error("newest entry over the budget was evicted")
	}
}

func TestStoreBoundedOverALongSession(t *testing.T) {
	s := &hosted.Store{Budget: 10 * 200}
	var last string
	for i := range 120 { // two hours of one-a-minute boards
		last = s.Put("pixoo-64", blob(byte(i), 200+i))
		if s.Used() > 10*200+400 {
			t.Fatalf("paint %d: used %d, bound exceeded", i, s.Used())
		}
	}
	if _, ok := s.Get("pixoo-64", last); !ok {
		t.Error("the board on the panel is no longer served")
	}
}

func fired(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestStoreExpectFetched(t *testing.T) {
	s := &hosted.Store{}
	k := s.Put("p", blob(1, 10))
	ch, cancel := s.Expect("p", k, "7")
	defer cancel()

	s.Fetched("q", k, "7")      // other device
	s.Fetched("p", k, "6")      // other play
	s.Fetched("p", "nope", "7") // other key
	if fired(ch) {
		t.Fatal("expectation fired for a different fetch")
	}
	s.Fetched("p", k, "7")
	if !fired(ch) {
		t.Fatal("expectation did not fire for its fetch")
	}
	s.Fetched("p", k, "7") // a second fetch must not panic on a closed channel
}

func TestStoreExpectCancel(t *testing.T) {
	s := &hosted.Store{}
	ch, cancel := s.Expect("p", "k", "1")
	cancel()
	s.Fetched("p", "k", "1")
	if fired(ch) {
		t.Error("a cancelled expectation fired")
	}
}
