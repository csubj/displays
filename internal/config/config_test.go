package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const devicesJSON = `"devices":[{"name":"pixoo-64","kind":"pixoo","address":"10.0.0.61","width":64,"height":64}]`

func load(t *testing.T, body string) (*File, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

const homeBoard = `{"name":"home","device":"pixoo-64",
  "stops":[{"id":"1_22630","label":"35th Elmgrove","routes":["21"]}]}`

func TestBusBoardLoadsWithDefaults(t *testing.T) {
	t.Setenv(TransitKeyEnv, "k")
	f, err := load(t, `{`+devicesJSON+`,"bus_boards":[`+homeBoard+`]}`)
	if err != nil {
		t.Fatal(err)
	}
	b, ok := f.BusBoard("home")
	if !ok || b.PollSeconds != 30 || b.LookaheadMinutes != 60 || b.Stops[0].ID != "1_22630" || b.Stops[0].Routes[0] != "21" {
		t.Fatalf("board %+v ok=%v", b, ok)
	}
	if f.TransitKey != "k" || f.Transit == nil || f.Transit.TimeoutSeconds != 10 || f.Transit.BaseURL != "" {
		t.Fatalf("transit %+v key=%q", f.Transit, f.TransitKey)
	}
}

func TestExampleConfigLoads(t *testing.T) {
	t.Setenv(TransitKeyEnv, "k")
	f, err := Load("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.BusBoard("home"); !ok {
		t.Fatal("config.example.json has no home board")
	}
}

func TestBusBoardValidation(t *testing.T) {
	cases := []struct {
		name, board string
		want        []string
	}{
		{"unknown device", `{"name":"home","device":"nope","stops":[{"id":"1","label":"x"}]}`, []string{`"home"`, `"nope"`, "device"}},
		{"no stops", `{"name":"home","device":"pixoo-64","stops":[]}`, []string{`"home"`, "stops"}},
		{"empty id", `{"name":"home","device":"pixoo-64","stops":[{"id":" ","label":"x"}]}`, []string{`"home"`, "stops[0].id"}},
		{"empty label", `{"name":"home","device":"pixoo-64","stops":[{"id":"1","label":""}]}`, []string{`"home"`, "stops[0].label"}},
		{"empty route", `{"name":"home","device":"pixoo-64","stops":[{"id":"1","label":"x","routes":[""]}]}`, []string{`"home"`, "routes[0]"}},
		{"poll too fast", `{"name":"home","device":"pixoo-64","poll_seconds":5,"stops":[{"id":"1","label":"x"}]}`, []string{`"home"`, "poll_seconds"}},
		{"poll too slow", `{"name":"home","device":"pixoo-64","poll_seconds":301,"stops":[{"id":"1","label":"x"}]}`, []string{`"home"`, "poll_seconds"}},
		{"lookahead short", `{"name":"home","device":"pixoo-64","lookahead_minutes":4,"stops":[{"id":"1","label":"x"}]}`, []string{`"home"`, "lookahead_minutes"}},
		{"lookahead long", `{"name":"home","device":"pixoo-64","lookahead_minutes":181,"stops":[{"id":"1","label":"x"}]}`, []string{`"home"`, "lookahead_minutes"}},
		{"no name", `{"device":"pixoo-64","stops":[{"id":"1","label":"x"}]}`, []string{"bus_boards[0].name"}},
		{"duplicate", homeBoard + `,` + homeBoard, []string{"duplicate", `"home"`}},
	}
	t.Setenv(TransitKeyEnv, "k")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := load(t, `{`+devicesJSON+`,"bus_boards":[`+tc.board+`]}`)
			if err == nil {
				t.Fatal("want error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

func TestTransitKeyRequired(t *testing.T) {
	t.Setenv(TransitKeyEnv, "")
	_, err := load(t, `{`+devicesJSON+`,"bus_boards":[`+homeBoard+`]}`)
	if err == nil || !strings.Contains(err.Error(), TransitKeyEnv) {
		t.Fatalf("err = %v, want it to name %s", err, TransitKeyEnv)
	}
	// Without boards the key is not needed.
	if _, err := load(t, `{`+devicesJSON+`}`); err != nil {
		t.Fatal(err)
	}
}

func TestTransitKeyNotInConfigFile(t *testing.T) {
	t.Setenv(TransitKeyEnv, "env-key")
	// The key is not a config field: a "transit_key" or "transit.key" in the
	// file is an unknown field.
	_, err := load(t, `{`+devicesJSON+`,"transit":{"key":"file-key"}}`)
	if err == nil {
		t.Fatal("a key in the config file must be rejected")
	}
	if strings.Contains(err.Error(), "env-key") {
		t.Fatalf("error leaks the env key: %v", err)
	}
}

func TestPublicBaseURL(t *testing.T) {
	cases := []struct {
		in, want, errHas string
	}{
		{in: "", want: ""},
		{in: "http://displays.hcf", want: "http://displays.hcf"},
		{in: "http://displays.hcf/", want: "http://displays.hcf"},
		{in: "http://10.0.0.200:8080/displays/", want: "http://10.0.0.200:8080/displays"},
		{in: "https://displays.hcf", errHas: "http"},
		{in: "http://displays.hcf/?a=1", errHas: "query"},
		{in: "http://displays.hcf/#x", errHas: "fragment"},
		{in: "http:///nohost", errHas: "host"},
		{in: "displays.hcf", errHas: "http"},
	}
	for _, c := range cases {
		f, err := load(t, `{`+devicesJSON+`,"public_base_url":"`+c.in+`"}`)
		if c.errHas != "" {
			if err == nil || !strings.Contains(err.Error(), "public_base_url") || !strings.Contains(err.Error(), c.errHas) {
				t.Errorf("%q: err = %v, want one naming public_base_url and %q", c.in, err, c.errHas)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if f.PublicBaseURL != c.want {
			t.Errorf("%q: got %q, want %q", c.in, f.PublicBaseURL, c.want)
		}
	}
}
