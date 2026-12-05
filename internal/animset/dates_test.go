package animset

import (
	"testing"
	"testing/fstest"
	"time"
)

func TestDateRules(t *testing.T) {
	day := func(s string) (int, time.Month, int) {
		d, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatal(err)
		}
		return d.Date()
	}
	cases := []struct {
		rule string
		yes  []string
		no   []string
	}{
		{"07-04", []string{"2026-07-04", "2031-07-04"}, []string{"2026-07-05", "2026-06-04"}},
		{"02-29", []string{"2028-02-29"}, []string{"2028-03-01"}},
		{"2026-02-17", []string{"2026-02-17"}, []string{"2027-02-17"}},
		{"06-last-sun", []string{"2026-06-28", "2027-06-27", "2030-06-30"}, []string{"2026-06-21", "2030-06-23"}},
		{"11-4-thu", []string{"2026-11-26", "2027-11-25"}, []string{"2026-11-19", "2026-11-27"}},
		{"05-1-MON", []string{"2026-05-04"}, []string{"2026-05-11"}},
	}
	for _, tc := range cases {
		r, err := parseDateRule(tc.rule)
		if err != nil {
			t.Fatalf("%s: %v", tc.rule, err)
		}
		for _, s := range tc.yes {
			if !r.matches(day(s)) {
				t.Errorf("%s should match %s", tc.rule, s)
			}
		}
		for _, s := range tc.no {
			if r.matches(day(s)) {
				t.Errorf("%s should not match %s", tc.rule, s)
			}
		}
	}
	for _, bad := range []string{"", "13-01", "02-30", "2027-02-29", "06-6-sun", "06-last-xyz", "6/28", "07-04-05-06"} {
		if _, err := parseDateRule(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestHolidayManifest(t *testing.T) {
	const gif = "GIF89a"
	fsys := fstest.MapFS{
		"s/a.gif": {Data: []byte(gif)},
	}
	mk := func(extra string) {
		fsys["s/manifest.json"] = &fstest.MapFile{Data: []byte(`{"default_condition":"cloudy","conditions":[
			{"name":"cloudy","wmo_codes":[3],"variants":{"day":"a.gif","night":"a.gif"}}` + extra + `]}`)}
	}
	mk(`,{"name":"xmas","dates":["12-24","12-25"],"variants":{"day":"a.gif","night":"a.gif"}},
		{"name":"eve","dates":["12-24"],"variants":{"day":"a.gif","night":"a.gif"}}`)
	s, err := Load(fsys, "s")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Holidays(); len(got) != 2 || got[0] != "xmas" {
		t.Fatalf("holidays %v", got)
	}
	if len(s.Manual()) != 0 {
		t.Fatal("a holiday counted as manual")
	}
	if h, ok := s.HolidayOn(time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC)); !ok || h != "xmas" {
		t.Fatalf("Dec 24 = %q %v (first in manifest order wins)", h, ok)
	}
	if h, ok := s.HolidayOn(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatalf("Dec 26 = %q", h)
	}
	// The calendar day is t's own: 23:00 PST on Dec 23 is Dec 24 in UTC.
	pst := time.FixedZone("PST", -8*3600)
	if h, ok := s.HolidayOn(time.Date(2026, 12, 23, 23, 0, 0, 0, pst)); ok {
		t.Fatalf("Dec 23 PST = %q", h)
	}

	for name, extra := range map[string]string{
		"bad date":  `,{"name":"x","dates":["12-32"],"variants":{"day":"a.gif","night":"a.gif"}}`,
		"wmo codes": `,{"name":"x","dates":["12-25"],"wmo_codes":[4],"variants":{"day":"a.gif","night":"a.gif"}}`,
		"manual":    `,{"name":"x","dates":["12-25"],"manual":true,"variants":{"day":"a.gif","night":"a.gif"}}`,
	} {
		mk(extra)
		if _, err := Load(fsys, "s"); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}
