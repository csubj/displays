package hosted

import (
	"net/http"
	"strconv"
	"strings"
)

// Pattern is the route the handler expects to be mounted at; it reads the
// {device} and {file} path values.
const Pattern = "GET /hosted/{device}/{file}"

// Handler serves the store at Pattern. It is read-only and unauthenticated:
// the panel cannot send a token, and it only ever serves GIFs displayd
// encoded itself. A complete GET reports the fetch to the store, keyed by the
// "n" query value, which is how a play is confirmed; HEAD does not.
func Handler(s *Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		device := r.PathValue("device")
		key, ok := strings.CutSuffix(r.PathValue("file"), ".gif")
		data, found := s.Get(device, key)
		if !ok || !found {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "image/gif")
		h.Set("Content-Length", strconv.Itoa(len(data)))
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		if r.Method == http.MethodHead {
			return
		}
		if _, err := w.Write(data); err != nil {
			return // the panel did not get the whole file: not a delivery
		}
		s.Fetched(device, key, r.URL.Query().Get("n"))
	})
}
