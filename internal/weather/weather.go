package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Current struct {
	Temp        int
	Unit        string // "°F" or "°C"
	Description string
	Icon        string
	High        int
	Low         int
	City        string
	UpdatedAt   time.Time
}

type GeoResult struct {
	Name      string
	Admin1    string
	Country   string
	Latitude  float64
	Longitude float64
	Timezone  string
}

type cacheEntry struct {
	data      *Current
	expiresAt time.Time
}

type Client struct {
	httpClient *http.Client
	mu         sync.RWMutex
	cache      map[string]cacheEntry
}

func NewClient() *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 6 * time.Second},
		cache:      make(map[string]cacheEntry),
	}
}

func (c *Client) GetCurrent(ctx context.Context, lat, lon float64, unit, city string) *Current {
	if lat == 0 && lon == 0 {
		return nil
	}
	if unit != "celsius" {
		unit = "fahrenheit"
	}
	key := fmt.Sprintf("%.3f,%.3f,%s", lat, lon, unit)

	c.mu.RLock()
	if entry, ok := c.cache[key]; ok && time.Now().Before(entry.expiresAt) {
		c.mu.RUnlock()
		return entry.data
	}
	c.mu.RUnlock()

	endpoint := fmt.Sprintf(
		"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=temperature_2m,weather_code&daily=temperature_2m_max,temperature_2m_min&temperature_unit=%s&forecast_days=1&timezone=auto",
		lat, lon, unit,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var payload struct {
		Current struct {
			Temp float64 `json:"temperature_2m"`
			Code int     `json:"weather_code"`
		} `json:"current"`
		Daily struct {
			Max []float64 `json:"temperature_2m_max"`
			Min []float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil
	}

	desc, icon := weatherCodeInfo(payload.Current.Code)
	unitSymbol := "°F"
	if unit == "celsius" {
		unitSymbol = "°C"
	}
	res := &Current{
		Temp:        int(math.Round(payload.Current.Temp)),
		Unit:        unitSymbol,
		Description: desc,
		Icon:        icon,
		City:        city,
		UpdatedAt:   time.Now(),
	}
	if len(payload.Daily.Max) > 0 {
		res.High = int(math.Round(payload.Daily.Max[0]))
	}
	if len(payload.Daily.Min) > 0 {
		res.Low = int(math.Round(payload.Daily.Min[0]))
	}

	c.mu.Lock()
	c.cache[key] = cacheEntry{data: res, expiresAt: time.Now().Add(15 * time.Minute)}
	c.mu.Unlock()
	return res
}

func (c *Client) GeocodeCity(ctx context.Context, query string) (*GeoResult, error) {
	u := "https://geocoding-api.open-meteo.com/v1/search?count=1&language=en&format=json&name=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var payload struct {
		Results []struct {
			Name      string  `json:"name"`
			Admin1    string  `json:"admin1"`
			Country   string  `json:"country"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
			Timezone  string  `json:"timezone"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload.Results) == 0 {
		return nil, fmt.Errorf("city %q not found", query)
	}
	r := payload.Results[0]
	return &GeoResult{
		Name:      r.Name,
		Admin1:    r.Admin1,
		Country:   r.Country,
		Latitude:  r.Latitude,
		Longitude: r.Longitude,
		Timezone:  r.Timezone,
	}, nil
}

func weatherCodeInfo(code int) (string, string) {
	switch code {
	case 0:
		return "Clear", "☀️"
	case 1, 2:
		return "Partly Cloudy", "⛅"
	case 3:
		return "Overcast", "☁️"
	case 45, 48:
		return "Foggy", "🌫️"
	case 51, 53, 55, 56, 57:
		return "Drizzle", "🌦️"
	case 61, 63, 65, 66, 67, 80, 81, 82:
		return "Rain", "🌧️"
	case 71, 73, 75, 77, 85, 86:
		return "Snow", "❄️"
	case 95, 96, 99:
		return "Thunderstorm", "⛈️"
	default:
		return "Fair", "🌤️"
	}
}
