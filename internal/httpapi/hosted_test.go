package httpapi

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
)

func newHostedServer(t *testing.T) (*httptest.Server, *hosted.Store, string) {
	t.Helper()
	store := &hosted.Store{}
	key := store.Put("pixoo-64", []byte("GIF89a-test"))
	s := New(map[string]device.Device{
		"pixoo-64": &fakeDevice{name: "pixoo-64", kind: device.KindPixoo},
	}, "secret", nil)
	s.Hosted = store
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	// Do not follow redirects: a cleaned path must never be served directly.
	srv.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return srv, store, key
}

func TestHostedServedWithoutToken(t *testing.T) {
	srv, store, key := newHostedServer(t)
	fetched, cancel := store.Expect("pixoo-64", key, "3")
	defer cancel()

	resp := do(t, srv, http.MethodGet, "/hosted/pixoo-64/"+key+".gif?n=3", "", nil)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, []byte("GIF89a-test")) {
		t.Fatalf("status %d body %q", resp.StatusCode, body)
	}
	for h, want := range map[string]string{
		"Content-Type":   "image/gif",
		"Content-Length": "11",
		"Cache-Control":  "public, max-age=31536000, immutable",
	} {
		if got := resp.Header.Get(h); got != want {
			t.Errorf("%s = %q, want %q", h, got, want)
		}
	}
	select {
	case <-fetched:
	case <-time.After(time.Second):
		t.Fatal("a complete GET did not report the fetch")
	}
}

func TestHostedHeadDoesNotConfirm(t *testing.T) {
	srv, store, key := newHostedServer(t)
	fetched, cancel := store.Expect("pixoo-64", key, "1")
	defer cancel()
	resp := do(t, srv, http.MethodHead, "/hosted/pixoo-64/"+key+".gif?n=1", "", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/gif" {
		t.Fatalf("HEAD status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	select {
	case <-fetched:
		t.Fatal("HEAD confirmed a delivery")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestHostedUnknownAndTokenStillRequired(t *testing.T) {
	srv, _, key := newHostedServer(t)
	for _, path := range []string{
		"/hosted/pixoo-64/0000000000000000.gif", // unknown key
		"/hosted/tc002/" + key + ".gif",         // key of another device
		"/hosted/pixoo-64/" + key,               // no .gif
		"/hosted/pixoo-64/" + key + ".png",
	} {
		if resp := do(t, srv, http.MethodGet, path, "", nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, resp.StatusCode)
		}
	}
	if resp := do(t, srv, http.MethodGet, "/v1/devices", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("/v1/devices without a token: status %d, want 401", resp.StatusCode)
	}
	// The auth exemption is by prefix; a path that climbs out of /hosted/ is
	// cleaned by the mux into a redirect, never served.
	if resp := do(t, srv, http.MethodGet, "/hosted/../v1/devices", "", nil); resp.StatusCode == http.StatusOK {
		t.Errorf("/hosted/../v1/devices served without a token")
	}
}

func TestHostedWriteMethodsRefused(t *testing.T) {
	srv, store, key := newHostedServer(t)
	for _, m := range []string{http.MethodPost, http.MethodDelete, http.MethodPut} {
		if resp := do(t, srv, m, "/hosted/pixoo-64/"+key+".gif", "", nil); resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d, want 405", m, resp.StatusCode)
		}
	}
	if _, ok := store.Get("pixoo-64", key); !ok {
		t.Error("a write method changed the store")
	}
}

func TestHostedRouteAbsentWithoutStore(t *testing.T) {
	srv, _ := newTestServer(t, "")
	if resp := do(t, srv, http.MethodGet, "/hosted/pixoo/0000000000000000.gif", "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("status %d, want 404 when hosting is off", resp.StatusCode)
	}
}
