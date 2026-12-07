// Package httpapi exposes the control API that other house services call to
// put something on a panel.
//
// Every route is namespaced under /v1 and addresses a device by the name in
// the config file, never by IP: the panel addresses are an implementation
// detail that changes when a DHCP reservation moves.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/csubj/displays/internal/bussession"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
	"github.com/csubj/displays/internal/idle"
	"github.com/csubj/displays/internal/panel"
	"github.com/csubj/displays/internal/qr"
	"github.com/csubj/displays/internal/transit"
)

const maxBodyBytes = 4 << 20 // 4 MiB: room for a few 64x64 RGB24 frames

type Server struct {
	devices map[string]device.Device
	token   string
	log     *slog.Logger

	// OnWrite, when set, is called with the device name and the hold the
	// caller asked for after every successful write (text, clear, frames, gif,
	// qr). The idle loop uses it to stay off a panel that something else is
	// using, for longer than its configured hold when a write asks for one
	// (a pinned QR code).
	OnWrite func(device string, hold time.Duration)

	// Idle maps a device name to its idle loop, for the /idle routes. Devices
	// without a loop answer 404 there.
	Idle map[string]IdleController

	// Panels maps a device name to its content arbiter. Writes to a device
	// with an arbiter go through it, so a bus session yields to them.
	Panels map[string]*panel.Arbiter

	// Bus maps a device name to its bus session manager, for the /bus routes.
	Bus map[string]BusController

	// Stops finds stops near a coordinate for GET /v1/bus/stops; nil when no
	// transit client is configured.
	Stops StopFinder

	// Hosted, when set, is served at GET /hosted/{device}/{key}.gif for the
	// panels to fetch, without the bearer token.
	Hosted *hosted.Store
}

// BusController is the part of bussession.Manager the API drives.
type BusController interface {
	Start(board string, d time.Duration) (time.Time, error)
	Stop() bool
	Status() bussession.Status
}

// StopFinder is the part of transit.Client the stop discovery route needs.
type StopFinder interface {
	StopsNear(ctx context.Context, lat, lon float64, radiusM int) ([]transit.Stop, error)
}

// transient runs a text, frames or gif write through the device's arbiter, if
// it has one: a bus session is suspended for d (the default when 0).
func (s *Server) transient(ctx context.Context, name string, d time.Duration, fn func(context.Context) error) error {
	if a, ok := s.Panels[name]; ok {
		return a.Transient(ctx, d, fn)
	}
	return fn(ctx)
}

// IdleController is the part of idle.Loop the API drives.
type IdleController interface {
	Status() idle.Status
	Trigger(ctx context.Context, condition string, d time.Duration) (string, time.Time, error)
	Cancel(ctx context.Context) (string, error)
}

func (s *Server) noteWrite(name string, hold time.Duration) {
	if s.OnWrite != nil {
		s.OnWrite(name, hold)
	}
}

// New builds the API handler. token may be empty to disable auth.
func New(devices map[string]device.Device, token string, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{devices: devices, token: token, log: log}
}

// Handler returns the routed http.Handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/devices", s.handleList)
	mux.HandleFunc("GET /v1/devices/{name}", s.handleProbe)
	mux.HandleFunc("POST /v1/devices/{name}/text", s.handleText)
	mux.HandleFunc("POST /v1/devices/{name}/clear", s.handleClear)
	mux.HandleFunc("POST /v1/devices/{name}/brightness", s.handleBrightness)
	mux.HandleFunc("POST /v1/devices/{name}/frames", s.handleFrames)
	mux.HandleFunc("POST /v1/devices/{name}/qr", s.handleQR)
	mux.HandleFunc("POST /v1/devices/{name}/gif", s.handleGIF)
	mux.HandleFunc("GET /v1/devices/{name}/idle", s.handleIdleStatus)
	mux.HandleFunc("POST /v1/devices/{name}/idle/special", s.handleIdleTrigger)
	mux.HandleFunc("DELETE /v1/devices/{name}/idle/special", s.handleIdleCancel)
	mux.HandleFunc("POST /v1/devices/{name}/bus", s.handleBusStart)
	mux.HandleFunc("GET /v1/devices/{name}/bus", s.handleBusStatus)
	mux.HandleFunc("DELETE /v1/devices/{name}/bus", s.handleBusStop)
	mux.HandleFunc("GET /v1/bus/stops", s.handleBusStops)
	if s.Hosted != nil {
		mux.Handle(hosted.Pattern, hosted.Handler(s.Hosted))
	}
	return s.withAuth(s.withLogging(mux))
}

// --- middleware ---

func (s *Server) withAuth(next http.Handler) http.Handler {
	if s.token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /hosted/ is fetched by the panel itself, which cannot send a token;
		// it is read-only and serves only displayd's own rendered GIFs.
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/hosted/") {
			next.ServeHTTP(w, r)
			return
		}
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			writeError(w, http.StatusUnauthorized, "missing or invalid bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"remote", r.RemoteAddr,
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// --- handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type deviceInfo struct {
	Name   string      `json:"name"`
	Kind   device.Kind `json:"kind"`
	Online bool        `json:"online"`
	Error  string      `json:"error,omitempty"`
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	probe := r.URL.Query().Get("probe") == "1"
	out := make([]deviceInfo, 0, len(s.devices))
	for name, d := range s.devices {
		info := deviceInfo{Name: name, Kind: d.Kind(), Online: true}
		if probe {
			if err := d.Probe(r.Context()); err != nil {
				info.Online = false
				info.Error = err.Error()
			}
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookup(w, r)
	if !ok {
		return
	}
	if err := d.Probe(r.Context()); err != nil {
		s.writeDeviceError(w, d.Name(), err)
		return
	}
	writeJSON(w, http.StatusOK, deviceInfo{Name: d.Name(), Kind: d.Kind(), Online: true})
}

type textRequest struct {
	Text            string       `json:"text"`
	Color           string       `json:"color"`
	Font            int          `json:"font"`
	Speed           int          `json:"speed"`
	Align           device.Align `json:"align"`
	Scroll          bool         `json:"scroll"`
	DurationSeconds int          `json:"duration_seconds"`
	Repeat          int          `json:"repeat"`
	Stack           bool         `json:"stack"`
	Wakeup          bool         `json:"wakeup"`
	Icon            string       `json:"icon"`
}

// maxTextRunes keeps a single message inside both panels' comfort zone; the
// Pixoo truncates around this length and Awtrix queues the rest as extra
// scroll cycles.
const maxTextRunes = 512

func (s *Server) handleText(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookup(w, r)
	if !ok {
		return
	}
	var req textRequest
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, "text is required (use /clear to blank the panel)")
		return
	}
	if len([]rune(req.Text)) > maxTextRunes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("text exceeds %d characters", maxTextRunes))
		return
	}
	if req.Speed < 0 || req.Speed > 200 {
		writeError(w, http.StatusBadRequest, "speed must be 0-200 (percent of the panel's default scroll speed)")
		return
	}
	switch req.Align {
	case "", device.AlignLeft, device.AlignCenter, device.AlignRight:
	default:
		writeError(w, http.StatusBadRequest, "align must be left, center or right")
		return
	}

	t := device.Text{
		Text:            req.Text,
		Color:           req.Color,
		Font:            req.Font,
		Speed:           req.Speed,
		Align:           req.Align,
		Scroll:          req.Scroll,
		DurationSeconds: req.DurationSeconds,
		Repeat:          req.Repeat,
		Stack:           req.Stack,
		Wakeup:          req.Wakeup,
		Icon:            req.Icon,
	}
	hold := time.Duration(req.DurationSeconds) * time.Second
	if err := s.transient(r.Context(), d.Name(), hold, func(ctx context.Context) error { return d.SendText(ctx, t) }); err != nil {
		s.writeDeviceError(w, d.Name(), err)
		return
	}
	s.noteWrite(d.Name(), hold)
	writeJSON(w, http.StatusOK, map[string]any{"device": d.Name(), "status": "displayed"})
}

func (s *Server) handleClear(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookup(w, r)
	if !ok {
		return
	}
	clear := d.Clear
	if a, ok := s.Panels[d.Name()]; ok {
		clear = func(ctx context.Context) error { return a.ClearWrite(ctx, d.Clear) }
	}
	if err := clear(r.Context()); err != nil {
		s.writeDeviceError(w, d.Name(), err)
		return
	}
	s.noteWrite(d.Name(), 0)
	writeJSON(w, http.StatusOK, map[string]any{"device": d.Name(), "status": "cleared"})
}

type brightnessRequest struct {
	Percent *int `json:"percent"`
}

func (s *Server) handleBrightness(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookup(w, r)
	if !ok {
		return
	}
	var req brightnessRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Percent == nil || *req.Percent < 0 || *req.Percent > 100 {
		writeError(w, http.StatusBadRequest, "percent is required and must be 0-100")
		return
	}
	if err := d.SetBrightness(r.Context(), *req.Percent); err != nil {
		s.writeDeviceError(w, d.Name(), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": d.Name(), "percent": *req.Percent})
}

type framesRequest struct {
	// Frames are base64 raw RGB24 pixel buffers, one per frame, each
	// Width*Height*3 bytes.
	Frames []string `json:"frames"`
	// FrameDelayMS is the per-frame delay; 0 means the driver default.
	FrameDelayMS int `json:"frame_delay_ms"`
}

func (s *Server) handleFrames(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookup(w, r)
	if !ok {
		return
	}
	framer, ok := d.(device.Framer)
	if !ok {
		writeError(w, http.StatusNotImplemented, fmt.Sprintf("device %q does not support frame upload", d.Name()))
		return
	}
	var req framesRequest
	if !decode(w, r, &req) {
		return
	}
	if len(req.Frames) == 0 {
		writeError(w, http.StatusBadRequest, "frames must not be empty")
		return
	}
	width, height := framer.Size()
	maxFrames := framer.MaxFrames()
	if len(req.Frames) > maxFrames {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d frames per request for this panel", maxFrames))
		return
	}
	frameBytes := width * height * 3

	frames := make([]device.Frame, 0, len(req.Frames))
	for i, b64 := range req.Frames {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("frame %d is not valid base64: %v", i, err))
			return
		}
		if len(raw) != frameBytes {
			writeError(w, http.StatusBadRequest, fmt.Sprintf(
				"frame %d has %d bytes, want %d (raw RGB24 for a %dx%d panel)",
				i, len(raw), frameBytes, width, height))
			return
		}
		frames = append(frames, device.Frame{Width: width, Height: height, Pixels: raw})
	}
	if err := s.transient(r.Context(), d.Name(), 0, func(ctx context.Context) error {
		return framer.SendFrames(ctx, frames, req.FrameDelayMS)
	}); err != nil {
		s.writeDeviceError(w, d.Name(), err)
		return
	}
	s.noteWrite(d.Name(), 0)
	writeJSON(w, http.StatusOK, map[string]any{"device": d.Name(), "frames": len(frames)})
}

type qrWifi struct {
	SSID     string `json:"ssid"`
	Password string `json:"password"`
	Auth     string `json:"auth"`
	Hidden   bool   `json:"hidden"`
}

type qrContact struct {
	Name    string `json:"name"`
	Org     string `json:"org"`
	Tel     string `json:"tel"`
	Email   string `json:"email"`
	URL     string `json:"url"`
	Address string `json:"address"`
}

type qrSMS struct {
	Number  string `json:"number"`
	Message string `json:"message"`
}

type qrEmail struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type qrGeo struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Label     string  `json:"label"`
}

type qrRequest struct {
	// Text is any string to encode, including a URL. Exactly one of Text,
	// Wifi, Contact, Tel, SMS, Email or Geo must be set.
	Text    string     `json:"text"`
	Wifi    *qrWifi    `json:"wifi"`
	Contact *qrContact `json:"contact"`
	Tel     string     `json:"tel"`
	SMS     *qrSMS     `json:"sms"`
	Email   *qrEmail   `json:"email"`
	Geo     *qrGeo     `json:"geo"`
	// ECC is the error-correction level: L, M, Q or H. Default M. A lower
	// level fits a longer payload; a higher one survives more bloom.
	ECC string `json:"ecc"`
	// DurationSeconds holds the weather idle loop off the panel for this long.
	// 0 means the configured weather_idle hold.
	DurationSeconds int `json:"duration_seconds"`
	// Brightness sets the backlight before the symbol is drawn, 0-100.
	Brightness *int `json:"brightness"`
}

// handleQR draws a QR symbol through the frame path. There is no QR command on
// either panel: the symbol is rasterised here at one pixel per module and
// uploaded as a single frame, so the panel keeps showing it until something
// else writes.
func (s *Server) handleQR(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookup(w, r)
	if !ok {
		return
	}
	framer, ok := d.(device.Framer)
	if !ok {
		writeError(w, http.StatusNotImplemented, fmt.Sprintf(
			"device %q cannot upload frames, so it cannot show a QR code", d.Name()))
		return
	}
	var req qrRequest
	if !decode(w, r, &req) {
		return
	}
	level, err := qr.ParseLevel(req.ECC)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.DurationSeconds < 0 || req.DurationSeconds > 86400 {
		writeError(w, http.StatusBadRequest, "duration_seconds must be 0-86400")
		return
	}
	if req.Brightness != nil && (*req.Brightness < 0 || *req.Brightness > 100) {
		writeError(w, http.StatusBadRequest, "brightness must be 0-100")
		return
	}

	payload := qr.Payload{
		Text: req.Text,
		Tel:  req.Tel,
	}
	if req.Wifi != nil {
		payload.Wifi = &qr.Wifi{
			SSID:     req.Wifi.SSID,
			Password: req.Wifi.Password,
			Auth:     req.Wifi.Auth,
			Hidden:   req.Wifi.Hidden,
		}
	}
	if req.Contact != nil {
		payload.Contact = &qr.Contact{
			Name:    req.Contact.Name,
			Org:     req.Contact.Org,
			Tel:     req.Contact.Tel,
			Email:   req.Contact.Email,
			URL:     req.Contact.URL,
			Address: req.Contact.Address,
		}
	}
	if req.SMS != nil {
		payload.SMS = &qr.SMS{Number: req.SMS.Number, Body: req.SMS.Message}
	}
	if req.Email != nil {
		payload.Email = &qr.Email{To: req.Email.To, Subject: req.Email.Subject, Body: req.Email.Body}
	}
	if req.Geo != nil {
		payload.Geo = &qr.Geo{
			Latitude:  req.Geo.Latitude,
			Longitude: req.Geo.Longitude,
			Label:     req.Geo.Label,
		}
	}
	text, err := payload.String()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sym, err := qr.Encode(text, level)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	width, height := framer.Size()
	canvas, err := sym.Canvas(width, height)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// One frame: the panel plays it as a one-frame animation, which is what
	// makes a QR code stay put instead of scrolling or cycling.
	frames := []device.Frame{{Width: width, Height: height, Pixels: canvas.RGB24()}}
	hold := time.Duration(req.DurationSeconds) * time.Second
	if req.Brightness != nil {
		if err := d.SetBrightness(r.Context(), *req.Brightness); err != nil {
			s.writeDeviceError(w, d.Name(), err)
			return
		}
	}
	if err := s.transient(r.Context(), d.Name(), hold, func(ctx context.Context) error {
		return framer.SendFrames(ctx, frames, 0)
	}); err != nil {
		s.writeDeviceError(w, d.Name(), err)
		return
	}
	s.noteWrite(d.Name(), hold)
	writeJSON(w, http.StatusOK, map[string]any{
		"device":           d.Name(),
		"status":           "displayed",
		"payload":          text,
		"modules":          sym.Modules(),
		"pixels":           sym.Size(),
		"ecc":              string(level),
		"duration_seconds": req.DurationSeconds,
	})
}

type gifRequest struct {
	// URL is where the panel fetches the GIF. It must be absolute and on a host
	// the panel can reach: the panel does the download, not this service.
	URL string `json:"url"`
}

// handleGIF plays an animation by reference. The panel downloads and loops the
// file itself, so there is no frame ceiling and no upload latency — but the
// acknowledgement arrives before the download, so a 200 here does not prove
// the GIF is on screen. Serve the file from a host whose access log you can
// read if you need that proof.
func (s *Server) handleGIF(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookup(w, r)
	if !ok {
		return
	}
	player, ok := d.(device.GIFPlayer)
	if !ok {
		writeError(w, http.StatusNotImplemented, fmt.Sprintf("device %q cannot play a GIF by URL", d.Name()))
		return
	}
	var req gifRequest
	if !decode(w, r, &req) {
		return
	}
	raw := strings.TrimSpace(req.URL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "url is required and must be an absolute http(s) URL the panel can reach")
		return
	}
	if err := s.transient(r.Context(), d.Name(), 0, func(ctx context.Context) error {
		return player.PlayGIF(ctx, device.GIF{URL: raw})
	}); err != nil {
		s.writeDeviceError(w, d.Name(), err)
		return
	}
	s.noteWrite(d.Name(), 0)
	writeJSON(w, http.StatusOK, map[string]any{"device": d.Name(), "status": "playing", "url": raw})
}

// --- idle loop ---

func (s *Server) idleFor(w http.ResponseWriter, r *http.Request) (IdleController, bool) {
	name := r.PathValue("name")
	if _, ok := s.devices[name]; !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown device %q", name))
		return nil, false
	}
	l, ok := s.Idle[name]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("device %q has no idle loop (set weather_idle in the config)", name))
		return nil, false
	}
	return l, true
}

func (s *Server) handleIdleStatus(w http.ResponseWriter, r *http.Request) {
	l, ok := s.idleFor(w, r)
	if !ok {
		return
	}
	out := struct {
		idle.Status
		Session        *panel.SessionInfo `json:"session,omitempty"`
		TransientUntil *time.Time         `json:"transient_until,omitempty"`
	}{Status: l.Status()}
	if a, ok := s.Panels[r.PathValue("name")]; ok {
		ps := a.Status()
		out.Session, out.TransientUntil = ps.Session, ps.TransientUntil
	}
	writeJSON(w, http.StatusOK, out)
}

type idleTriggerRequest struct {
	// Condition is a condition of the animation set, normally a manual one
	// such as "ufo-attack" (see GET .../idle for the list).
	Condition string `json:"condition"`
	// DurationMinutes the special stays up; 0 means the default (30).
	DurationMinutes int `json:"duration_minutes"`
}

// handleIdleTrigger shows a special now and keeps it as the idle image until
// it expires. The day or night variant follows the forecast's is_day.
func (s *Server) handleIdleTrigger(w http.ResponseWriter, r *http.Request) {
	l, ok := s.idleFor(w, r)
	if !ok {
		return
	}
	var req idleTriggerRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Condition == "" || req.DurationMinutes < 0 {
		writeError(w, http.StatusBadRequest, "condition is required and duration_minutes must be >= 0")
		return
	}
	// A special is an explicit request: it ends a bus session on the panel.
	if a, ok := s.Panels[r.PathValue("name")]; ok {
		a.EndSession(false)
	}
	key, until, err := l.Trigger(r.Context(), req.Condition, time.Duration(req.DurationMinutes)*time.Minute)
	if errors.Is(err, idle.ErrUnknownCondition) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.writeDeviceError(w, r.PathValue("name"), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": r.PathValue("name"), "showing": key, "until": until})
}

func (s *Server) handleIdleCancel(w http.ResponseWriter, r *http.Request) {
	l, ok := s.idleFor(w, r)
	if !ok {
		return
	}
	key, err := l.Cancel(r.Context())
	if err != nil {
		s.writeDeviceError(w, r.PathValue("name"), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": r.PathValue("name"), "showing": key})
}

// --- bus board ---

func (s *Server) busFor(w http.ResponseWriter, r *http.Request) (BusController, bool) {
	name := r.PathValue("name")
	if _, ok := s.devices[name]; !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown device %q", name))
		return nil, false
	}
	b, ok := s.Bus[name]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("device %q has no bus boards (set bus_boards in the config)", name))
		return nil, false
	}
	return b, true
}

type busStartRequest struct {
	// Board names a bus_boards preset bound to this device.
	Board string `json:"board"`
	// DurationMinutes the board stays up; 0 means 15, at most 120.
	DurationMinutes int `json:"duration_minutes"`
}

// handleBusStart shows a bus board preset for a while. The board takes the
// panel at once and hands it back to the idle content when it expires.
func (s *Server) handleBusStart(w http.ResponseWriter, r *http.Request) {
	b, ok := s.busFor(w, r)
	if !ok {
		return
	}
	var req busStartRequest
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Board) == "" || req.DurationMinutes < 0 {
		writeError(w, http.StatusBadRequest, "board is required and duration_minutes must be >= 0")
		return
	}
	until, err := b.Start(req.Board, time.Duration(req.DurationMinutes)*time.Minute)
	if errors.Is(err, bussession.ErrUnknownBoard) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.writeDeviceError(w, r.PathValue("name"), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": r.PathValue("name"), "board": req.Board, "until": until})
}

func (s *Server) handleBusStatus(w http.ResponseWriter, r *http.Request) {
	b, ok := s.busFor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, b.Status())
}

func (s *Server) handleBusStop(w http.ResponseWriter, r *http.Request) {
	b, ok := s.busFor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": r.PathValue("name"), "stopped": b.Stop()})
}

// handleBusStops lists stops near a coordinate, for finding the stop ids to
// put in bus_boards. It is an authoring aid and never runs during a session.
func (s *Server) handleBusStops(w http.ResponseWriter, r *http.Request) {
	if s.Stops == nil {
		writeError(w, http.StatusNotFound, "stop discovery needs a transit key (DISPLAYS_TRANSIT_KEY) and bus_boards")
		return
	}
	q := r.URL.Query()
	num := func(name string, lo, hi float64) (float64, bool) {
		v, err := strconv.ParseFloat(q.Get(name), 64)
		if q.Get(name) == "" || err != nil || v < lo || v > hi {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%s is required and must be between %v and %v", name, lo, hi))
			return 0, false
		}
		return v, true
	}
	lat, ok := num("lat", -90, 90)
	if !ok {
		return
	}
	lon, ok := num("lon", -180, 180)
	if !ok {
		return
	}
	radius := 250.0
	if q.Get("radius") != "" {
		if radius, ok = num("radius", 1, 2000); !ok {
			return
		}
	}
	stops, err := s.Stops.StopsNear(r.Context(), lat, lon, int(radius))
	if err != nil {
		s.log.Warn("bus stop discovery failed", "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stops": stops})
}

// --- helpers ---

func (s *Server) lookup(w http.ResponseWriter, r *http.Request) (device.Device, bool) {
	name := r.PathValue("name")
	d, ok := s.devices[name]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown device %q", name))
		return nil, false
	}
	return d, true
}

func (s *Server) writeDeviceError(w http.ResponseWriter, name string, err error) {
	switch {
	case errors.Is(err, device.ErrDeviceOffline):
		s.log.Warn("device offline", "device", name, "error", err)
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, device.ErrUnsupported):
		writeError(w, http.StatusNotImplemented, err.Error())
	default:
		s.log.Error("device write failed", "device", name, "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
