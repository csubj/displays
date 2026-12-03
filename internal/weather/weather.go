// Package weather reads current conditions from Open-Meteo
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

// Current is one reading of current conditions.
type Current struct {
	WMOCode int
	WindKPH float64
	IsDay   bool
	Time    string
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

// Current fetches the current weather code, wind speed and day/night flag.
func (c *Client) Current(ctx context.Context) (Current, error) {
	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(c.Latitude, 'f', 4, 64))
	q.Set("longitude", strconv.FormatFloat(c.Longitude, 'f', 4, 64))
	q.Set("current", "weather_code,wind_speed_10m,is_day")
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
		Current *struct {
			Time        string  `json:"time"`
			WeatherCode *int    `json:"weather_code"`
			WindSpeed   float64 `json:"wind_speed_10m"`
			IsDay       int     `json:"is_day"`
		} `json:"current"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Current{}, fmt.Errorf("weather: decode: %w", err)
	}
	if body.Current == nil || body.Current.WeatherCode == nil {
		return Current{}, fmt.Errorf("weather: response has no current weather_code")
	}
	return Current{WMOCode: *body.Current.WeatherCode, WindKPH: body.Current.WindSpeed,
		IsDay: body.Current.IsDay == 1, Time: body.Current.Time}, nil
}
