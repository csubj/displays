package weather

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCurrent(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("current") != "weather_code,wind_speed_10m,is_day" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		if _, err := w.Write([]byte(`{"current":{"time":"2025-01-01T12:00","weather_code":63,"wind_speed_10m":12.5,"is_day":0}}`)); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	defer ts.Close()
	c := New(47.6, -122.3)
	c.BaseURL = ts.URL
	got, err := c.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.WMOCode != 63 || got.WindKPH != 12.5 || got.IsDay {
		t.Fatalf("got %+v", got)
	}
}
