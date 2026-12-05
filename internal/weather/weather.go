// Package weather reads current conditions and sun times from Open-Meteo
// (https://open-meteo.com). The forecast API is free, needs no key, and
// reports the WMO weather code the animation sets are keyed by.
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// DefaultBaseURL is the Open-Meteo forecast endpoint.
const DefaultBaseURL = "https://api.open-meteo.com/v1/forecast"

// Sun is one local day's sunrise and sunset.
type Sun struct {
	Rise, Set time.Time
}

// Current is one reading of current conditions.
type Current struct {
	WMOCode int
	WindKPH float64
	// IsDay is Open-Meteo's own day flag for the current 15-minute slot. Prefer
	// DayAt, which uses the exact sunrise and sunset.
	IsDay bool
	Time  time.Time
	// Sun holds sunrise/sunset for yesterday, today and tomorrow (local days at
	// the location), ascending.
	Sun []Sun
	// Zone is the location's local time zone (Open-Meteo utc_offset_seconds
	// and timezone_abbreviation with timezone=auto), for local calendar days.
	// Nil when the response did not carry it.
	Zone *time.Location
}

// DayAt reports whether t falls between a sunrise and the following sunset.
// ok is false when t is outside the days the reading covers.
func (c Current) DayAt(t time.Time) (day, ok bool) {
	if len(c.Sun) == 0 || t.Before(c.Sun[0].Rise) || !t.Before(c.Sun[len(c.Sun)-1].Set) {
		return false, false
	}
	for _, s := range c.Sun {
		if !t.Before(s.Rise) && t.Before(s.Set) {
			return true, true
		}
	}
	return false, true
}

// NextTransition is the first sunrise or sunset strictly after t.
func (c Current) NextTransition(t time.Time) (time.Time, bool) {
	for _, s := range c.Sun {
		if s.Rise.After(t) {
			return s.Rise, true
		}
		if s.Set.After(t) {
			return s.Set, true
		}
	}
	return time.Time{}, false
}

// Client fetches current conditions for one location.
type Client struct {
	BaseURL   string
	Latitude  float64
	Longitude float64
	HTTP      *http.Client
}

// New returns a client for a location with a 10s timeout.
func New(lat, lon float64) *Client {
	return &Client{BaseURL: DefaultBaseURL, Latitude: lat, Longitude: lon,
		HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// Current fetches the current weather code, wind speed and day flag, plus
// sunrise/sunset for yesterday, today and tomorrow. timezone=auto makes the
// daily rows local days at the location; unixtime makes them unambiguous.
func (c *Client) Current(ctx context.Context) (Current, error) {
	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(c.Latitude, 'f', 4, 64))
	q.Set("longitude", strconv.FormatFloat(c.Longitude, 'f', 4, 64))
	q.Set("current", "weather_code,wind_speed_10m,is_day")
	q.Set("daily", "sunrise,sunset")
	q.Set("timezone", "auto")
	q.Set("timeformat", "unixtime")
	q.Set("past_days", "1")
	q.Set("forecast_days", "2")
	q.Set("wind_speed_unit", "kmh")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"?"+q.Encode(), nil)
	if err != nil {
		return Current{}, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Current{}, fmt.Errorf("weather: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Current{}, fmt.Errorf("weather: open-meteo returned %s", resp.Status)
	}
	var body struct {
		UTCOffset *int   `json:"utc_offset_seconds"`
		ZoneAbbr  string `json:"timezone_abbreviation"`
		Current   *struct {
			Time        int64   `json:"time"`
			WeatherCode *int    `json:"weather_code"`
			WindSpeed   float64 `json:"wind_speed_10m"`
			IsDay       int     `json:"is_day"`
		} `json:"current"`
		Daily struct {
			Sunrise []int64 `json:"sunrise"`
			Sunset  []int64 `json:"sunset"`
		} `json:"daily"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Current{}, fmt.Errorf("weather: decode: %w", err)
	}
	if body.Current == nil || body.Current.WeatherCode == nil {
		return Current{}, fmt.Errorf("weather: response has no current weather_code")
	}
	out := Current{WMOCode: *body.Current.WeatherCode, WindKPH: body.Current.WindSpeed,
		IsDay: body.Current.IsDay == 1, Time: time.Unix(body.Current.Time, 0)}
	if body.UTCOffset != nil {
		out.Zone = time.FixedZone(body.ZoneAbbr, *body.UTCOffset)
	}
	// Polar day/night rows can be missing or equal; keep only real pairs.
	for i := 0; i < len(body.Daily.Sunrise) && i < len(body.Daily.Sunset); i++ {
		r, s := time.Unix(body.Daily.Sunrise[i], 0), time.Unix(body.Daily.Sunset[i], 0)
		if body.Daily.Sunrise[i] > 0 && s.After(r) {
			out.Sun = append(out.Sun, Sun{Rise: r, Set: s})
		}
	}
	return out, nil
}
