package hosted

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// DefaultBudget is the store's total byte budget: 30+ boards at ~100-250 KiB.
const DefaultBudget = 8 << 20

// Store holds the GIFs displayd hosts, per device, in memory. Keys are the
// first 16 hex digits of the SHA-256 of the bytes, so the content of a key
// never changes. It evicts the least recently put entries once the byte budget
// is exceeded, but never the newest entry of a device: that one may be on the
// panel, and the panel may fetch it again.
type Store struct {
	// Budget is the total byte budget; <= 0 means DefaultBudget.
	Budget int

	mu      sync.Mutex
	used    int
	order   *list.List // of *entry, least recently put first
	entries map[ref]*list.Element
	latest  map[string]string // device -> key of its newest entry
	waiters map[play][]chan struct{}
}

type ref struct{ device, key string }

type play struct{ device, key, n string }

type entry struct {
	ref
	data []byte
}

// Key is the content key of a GIF.
func Key(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func (s *Store) initLocked() {
	if s.entries == nil {
		s.order = list.New()
		s.entries = map[ref]*list.Element{}
		s.latest = map[string]string{}
		s.waiters = map[play][]chan struct{}{}
	}
}

func (s *Store) budget() int {
	if s.Budget > 0 {
		return s.Budget
	}
	return DefaultBudget
}

// Put stores data for device and returns its key. Putting the same bytes again
// only refreshes the entry.
func (s *Store) Put(device string, data []byte) string {
	key := Key(data)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	r := ref{device, key}
	if el, ok := s.entries[r]; ok {
		s.order.MoveToBack(el)
	} else {
		s.entries[r] = s.order.PushBack(&entry{ref: r, data: data})
		s.used += len(data)
	}
	s.latest[device] = key
	s.evictLocked()
	return key
}

func (s *Store) evictLocked() {
	for el := s.order.Front(); el != nil && s.used > s.budget(); {
		next := el.Next()
		e := el.Value.(*entry)
		if s.latest[e.device] != e.key {
			s.order.Remove(el)
			delete(s.entries, e.ref)
			s.used -= len(e.data)
		}
		el = next
	}
}

// Get returns the GIF stored under key for device.
func (s *Store) Get(device, key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	el, ok := s.entries[ref{device, key}]
	if !ok {
		return nil, false
	}
	return el.Value.(*entry).data, true
}

// Used reports the bytes currently held.
func (s *Store) Used() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used
}

// Expect returns a channel that is closed when Fetched reports the play
// (device, key, n), and a cancel func that drops the wait. Call cancel when
// done waiting, fetched or not.
func (s *Store) Expect(device, key, n string) (<-chan struct{}, func()) {
	ch := make(chan struct{})
	p := play{device, key, n}
	s.mu.Lock()
	s.initLocked()
	s.waiters[p] = append(s.waiters[p], ch)
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		ws := s.waiters[p]
		for i, w := range ws {
			if w == ch {
				ws = append(ws[:i:i], ws[i+1:]...)
				break
			}
		}
		if len(ws) == 0 {
			delete(s.waiters, p)
		} else {
			s.waiters[p] = ws
		}
	}
}

// Fetched reports that the panel downloaded (device, key) in full for play n.
// Every matching Expect channel is closed.
func (s *Store) Fetched(device, key, n string) {
	p := play{device, key, n}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ch := range s.waiters[p] {
		close(ch)
	}
	delete(s.waiters, p)
}
