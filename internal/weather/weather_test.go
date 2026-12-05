package weather

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCurrent(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("daily") != "sunrise,sunset" || q.Get("timeformat") != "unixtime" || q.Get("timezone") != "auto" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		// 2026-12-03 Seattle: sunrise 07:42 PST (15:42Z), sunset 16:18 PST (00:18Z next day)
		_, _ = w.Write([]byte(`{"utc_offset_seconds":-28800,"timezone_abbreviation":"PST","current":{"time":1796342400,"weather_code":63,"wind_speed_10m":12.5,"is_day":0},
			"daily":{"time":[1796198400,1796284800,1796371200],
			"sunrise":[1796226060,1796312520,1796398980],"sunset":[1796256960,1796343480,1796429880]}}`))
	}))
	defer ts.Close()
	c := New(47.6, -122.3)
	c.BaseURL = ts.URL
	got, err := c.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.WMOCode != 63 || got.WindKPH != 12.5 || got.IsDay || len(got.Sun) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got.Zone == nil {
		t.Fatal("no zone from utc_offset_seconds")
	}
	if local := got.Time.In(got.Zone); local.Hour() != 16 || local.Day() != 3 {
		t.Fatalf("local time %v, want 2026-12-03 16:00 PST", local)
	}
	rise, set := got.Sun[1].Rise, got.Sun[1].Set
	cases := []struct {
		at      time.Time
		day, ok bool
		next    time.Time
	}{
		{rise.Add(-time.Minute), false, true, rise},
		{rise, true, true, set},
		{set.Add(-time.Second), true, true, set},
		{set, false, true, got.Sun[2].Rise},
		{got.Sun[0].Rise.Add(-time.Hour), false, false, got.Sun[0].Rise},
	}
	for _, tc := range cases {
		day, ok := got.DayAt(tc.at)
		next, _ := got.NextTransition(tc.at)
		if day != tc.day || ok != tc.ok || !next.Equal(tc.next) {
			t.Errorf("at %v: day=%v ok=%v next=%v; want %v %v %v", tc.at, day, ok, next, tc.day, tc.ok, tc.next)
		}
	}
}
