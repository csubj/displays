// Package panel decides which content owns a panel at any moment.
//
// Three kinds of content compete for one panel:
//
//	transient write (text, frames, gif) during its suspension
//	  beats an active bus session
//	    beats the weather idle loop
//
// Every upload goes through Arbiter.Paint or Arbiter.Transient, which hold
// one paint lock per panel, so two owners' frames never interleave and an
// owner that lost the panel between deciding to paint and getting the lock
// does not paint over the winner.
//
// The weather idle loop keeps its own post-write hold; the arbiter only stops
// it from painting while a bus session owns the panel, and hands the panel
// back to it when the session ends.
package panel

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// DefaultSuspension is how long a transient write without a duration keeps a
// bus session off the panel.
const DefaultSuspension = 60 * time.Second

// ErrNotOwner is returned by Paint when the caller does not own the panel.
var ErrNotOwner = errors.New("panel: not the current owner")

// Owner is who may paint right now.
type Owner string

const (
	OwnerIdle      Owner = "idle"
	OwnerSession   Owner = "session"
	OwnerTransient Owner = "transient"
)

// Idle is the part of the weather idle loop the arbiter drives.
type Idle interface {
	// Repaint shows the idle content now, ignoring the loop's hold.
	Repaint(ctx context.Context) error
}

// SessionInfo describes the active bus session.
type SessionInfo struct {
	Board string    `json:"board"`
	Until time.Time `json:"until"`
}

// Status is the arbiter's view of a panel.
type Status struct {
	Owner          Owner        `json:"owner"`
	Session        *SessionInfo `json:"session,omitempty"`
	TransientUntil *time.Time   `json:"transient_until,omitempty"`
}

// Arbiter owns one panel.
type Arbiter struct {
	Device string
	// Idle, when set, gets the panel back when a session ends. Without it
	// the panel is cleared.
	Idle Idle
	// Clear blanks the panel (the driver's Clear).
	Clear func(ctx context.Context) error
	Log   *slog.Logger
	Now   func() time.Time

	paint sync.Mutex

	mu             sync.Mutex
	transientUntil time.Time
	session        *session
	idleCancel     context.CancelFunc
	idleSeq        int
	sessionSeq     int
}

type session struct {
	info SessionInfo
	stop func()
	seq  int
}

func (a *Arbiter) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *Arbiter) log() *slog.Logger {
	if a.Log != nil {
		return a.Log
	}
	return slog.Default()
}

// Owner reports who may paint now.
func (a *Arbiter) Owner() Owner {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ownerLocked()
}

func (a *Arbiter) ownerLocked() Owner {
	if a.now().Before(a.transientUntil) {
		return OwnerTransient
	}
	if a.session != nil {
		return OwnerSession
	}
	return OwnerIdle
}

// Status reports the owner, the session and the transient suspension.
func (a *Arbiter) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := Status{Owner: a.ownerLocked()}
	if a.session != nil {
		info := a.session.info
		st.Session = &info
	}
	if a.now().Before(a.transientUntil) {
		t := a.transientUntil
		st.TransientUntil = &t
	}
	return st
}

// Paint runs fn under the panel's paint lock if who owns the panel once the
// lock is held. The idle loop's paints are cancelled when a session starts.
func (a *Arbiter) Paint(ctx context.Context, who Owner, fn func(context.Context) error) error {
	a.paint.Lock()
	defer a.paint.Unlock()
	a.mu.Lock()
	owner := a.ownerLocked()
	allowed := owner == who
	// The idle loop keeps its own hold after transient writes, so the
	// arbiter blocks it only while a session is active.
	if who == OwnerIdle {
		allowed = a.session == nil
	}
	if !allowed {
		a.mu.Unlock()
		return ErrNotOwner
	}
	var seq int
	if who == OwnerIdle {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		a.idleSeq++
		seq = a.idleSeq
		a.idleCancel = cancel
	}
	a.mu.Unlock()
	err := fn(ctx)
	if who == OwnerIdle {
		a.mu.Lock()
		if a.idleSeq == seq {
			a.idleCancel = nil
		}
		a.mu.Unlock()
	}
	return err
}

// Transient runs a text, frames or gif write: it suspends any bus session for
// d (DefaultSuspension when d <= 0) and then runs fn under the paint lock.
// The suspension starts before the lock is taken, so a session paint that is
// already waiting does not land on top of the write.
func (a *Arbiter) Transient(ctx context.Context, d time.Duration, fn func(context.Context) error) error {
	if d <= 0 {
		d = DefaultSuspension
	}
	a.mu.Lock()
	if until := a.now().Add(d); until.After(a.transientUntil) {
		a.transientUntil = until
	}
	a.mu.Unlock()
	a.paint.Lock()
	defer a.paint.Unlock()
	return fn(ctx)
}

// ClearWrite runs a clear: it ends any bus session without handing the panel
// back, then runs fn under the paint lock.
func (a *Arbiter) ClearWrite(ctx context.Context, fn func(context.Context) error) error {
	a.EndSession(false)
	a.mu.Lock()
	a.transientUntil = time.Time{}
	a.mu.Unlock()
	a.paint.Lock()
	defer a.paint.Unlock()
	return fn(ctx)
}

// StartSession makes a bus session the owner. It replaces an active session,
// lifts a transient suspension (an explicit request is the newest write) and
// abandons an in-flight idle upload so the board does not wait behind it.
// stop is called when the session is ended from outside (replace, clear,
// special, EndSession). It returns a token for EndSessionIf.
func (a *Arbiter) StartSession(board string, until time.Time, stop func()) int {
	a.mu.Lock()
	prev := a.session
	a.sessionSeq++
	seq := a.sessionSeq
	a.session = &session{info: SessionInfo{Board: board, Until: until}, stop: stop, seq: seq}
	a.transientUntil = time.Time{}
	cancelIdle := a.idleCancel
	a.mu.Unlock()
	if prev != nil && prev.stop != nil {
		prev.stop()
	}
	if cancelIdle != nil {
		cancelIdle()
	}
	a.log().Info("panel: bus session owns the panel", "device", a.Device, "board", board, "until", until)
	return seq
}

// EndSession ends the active session, if any. With handBack the idle content
// is shown at once (or the panel cleared without an idle loop), unless a
// transient write still holds the panel. It reports whether a session ended.
func (a *Arbiter) EndSession(handBack bool) bool { return a.end(0, handBack) }

// EndSessionIf ends the session only if it is still the one token names, so
// an expiring session cannot end its replacement.
func (a *Arbiter) EndSessionIf(token int, handBack bool) bool { return a.end(token, handBack) }

// end ends the session (any session when token is 0).
func (a *Arbiter) end(token int, handBack bool) bool {
	a.mu.Lock()
	s := a.session
	if s == nil || (token != 0 && s.seq != token) {
		a.mu.Unlock()
		return false
	}
	a.session = nil
	transient := a.now().Before(a.transientUntil)
	a.mu.Unlock()
	if s.stop != nil {
		s.stop()
	}
	a.log().Info("panel: bus session ended", "device", a.Device, "board", s.info.Board, "hand_back", handBack)
	if handBack && !transient {
		go a.handBack()
	}
	return true
}

func (a *Arbiter) handBack() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var err error
	switch {
	case a.Idle != nil:
		err = a.Idle.Repaint(ctx)
	case a.Clear != nil:
		err = a.Paint(ctx, OwnerIdle, a.Clear)
	}
	if err != nil && !errors.Is(err, ErrNotOwner) {
		a.log().Warn("panel: hand back failed", "device", a.Device, "error", err)
	}
}
