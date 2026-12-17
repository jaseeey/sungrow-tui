package forecast

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Weather is a WMO weather code, as used by Open-Meteo.
type Weather int

// Kind groups weather that looks alike.
type Kind int

const (
	Clear Kind = iota
	Cloudy
	Wet
	Stormy
)

func (w Weather) Kind() Kind {
	switch {
	case w <= 1:
		return Clear
	case w <= 48:
		return Cloudy
	case w < 95:
		return Wet
	}
	return Stormy
}

func (w Weather) String() string {
	switch w {
	case 0:
		return "Sunny"
	case 1:
		return "Mostly sunny"
	case 2:
		return "Partly cloudy"
	case 3:
		return "Cloudy"
	case 45, 48:
		return "Fog"
	case 51, 53, 55:
		return "Drizzle"
	case 56, 57, 66, 67:
		return "Freezing rain"
	case 61:
		return "Light rain"
	case 63:
		return "Rain"
	case 65:
		return "Heavy rain"
	case 71, 73, 75, 77:
		return "Snow"
	case 80, 81:
		return "Showers"
	case 82:
		return "Heavy showers"
	case 85, 86:
		return "Snow showers"
	case 95, 96, 99:
		return "Thunderstorms"
	}
	return "Unknown"
}

// Place is somewhere to forecast the weather for, rounded to about 10 km.
type Place struct {
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Coordinates is the place as a location that can be configured.
func (p Place) Coordinates() string {
	return fmt.Sprintf("%.1f, %.1f", p.Latitude, p.Longitude)
}

// sky is the forecast weather of each day and the sunlight of each hour, including the recent past.
type sky struct {
	zone  *time.Location
	days  []Day
	hours []hour
}

type hour struct {
	end time.Time
	sun float64 // kWh/m² during the hour
}

func (s sky) sunBetween(from, to time.Time) float64 {
	var total float64
	for _, h := range s.hours {
		start, end := h.end.Add(-time.Hour), h.end
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if end.After(start) {
			total += h.sun * end.Sub(start).Hours()
		}
	}
	return total
}

// weatherClient talks to Open-Meteo, which is free for non-commercial use, and GeoJS. Neither needs an account.
type weatherClient struct {
	http                           *http.Client
	forecastURL, placeURL, hereURL string
}

func newWeatherClient() weatherClient {
	return weatherClient{
		http:        &http.Client{Timeout: 15 * time.Second},
		forecastURL: "https://api.open-meteo.com/v1/forecast",
		placeURL:    "https://geocoding-api.open-meteo.com/v1/search",
		hereURL:     "https://get.geojs.io/v1/ip/geo.json",
	}
}

// find looks up a town. A latitude and longitude are used as they are.
func (c weatherClient) find(location string) (Place, error) {
	places, err := c.search(location)
	if err != nil {
		return Place{}, err
	}
	return places[0], nil
}

// search lists the towns that a location may stand for, with the likeliest first.
func (c weatherClient) search(location string) ([]Place, error) {
	name, region, _ := strings.Cut(location, ",")
	name, region = strings.TrimSpace(name), strings.TrimSpace(region)
	latitude, latitudeErr := strconv.ParseFloat(name, 64)
	longitude, longitudeErr := strconv.ParseFloat(region, 64)
	if latitudeErr == nil && longitudeErr == nil {
		if !(math.Abs(latitude) <= 90 && math.Abs(longitude) <= 180) {
			return nil, ErrLocation
		}
		return []Place{{Name: location, Latitude: rounded(latitude), Longitude: rounded(longitude)}}, nil
	}
	var reply struct {
		Results []struct {
			Name        string  `json:"name"`
			Latitude    float64 `json:"latitude"`
			Longitude   float64 `json:"longitude"`
			Country     string  `json:"country"`
			CountryCode string  `json:"country_code"`
			State       string  `json:"admin1"`
		} `json:"results"`
	}
	if err := c.get(c.placeURL, url.Values{"name": {name}, "count": {"50"}}, &reply); err != nil {
		return nil, err
	}
	var places []Place
	for _, r := range reply.Results {
		isElsewhere := slices.ContainsFunc(strings.Split(region, ","), func(part string) bool {
			part = strings.TrimSpace(part)
			return part != "" && !strings.EqualFold(part, r.Country) && !strings.EqualFold(part, r.CountryCode) && !strings.EqualFold(part, r.State)
		})
		if isElsewhere {
			continue
		}
		p := Place{Name: fullName(r.Name, r.State, r.CountryCode), Latitude: rounded(r.Latitude), Longitude: rounded(r.Longitude)}
		if !slices.Contains(places, p) {
			places = append(places, p)
		}
	}
	if len(places) == 0 {
		return nil, ErrLocation
	}
	return places, nil
}

// here guesses the town from the internet address that the request comes from.
func (c weatherClient) here() (Place, error) {
	var reply struct {
		City        string `json:"city"`
		Region      string `json:"region"`
		CountryCode string `json:"country_code"`
		Latitude    string `json:"latitude"`
		Longitude   string `json:"longitude"`
	}
	if err := c.get(c.hereURL, nil, &reply); err != nil {
		return Place{}, err
	}
	latitude, latitudeErr := strconv.ParseFloat(reply.Latitude, 64)
	longitude, longitudeErr := strconv.ParseFloat(reply.Longitude, 64)
	isOnEarth := math.Abs(latitude) <= 90 && math.Abs(longitude) <= 180
	if reply.City == "" || latitudeErr != nil || longitudeErr != nil || !isOnEarth { // without a city it is the middle of the country
		return Place{}, errors.New("your internet connection does not say which town you are in")
	}
	return Place{Name: fullName(reply.City, reply.Region, reply.CountryCode), Latitude: rounded(latitude), Longitude: rounded(longitude)}, nil
}

func fullName(town, state, country string) string {
	full := town
	for _, part := range []string{state, country} {
		if part != "" && part != town {
			full += ", " + part
		}
	}
	return printable(full)
}

func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, text)
}

// rounded keeps a coordinate to about 10 km, which is all a forecast needs.
func rounded(degrees float64) float64 {
	return math.Round(degrees*10) / 10
}

func (c weatherClient) fetch(p Place) (sky, error) {
	var reply struct {
		Offset int `json:"utc_offset_seconds"`
		Daily  struct {
			Time    []string   `json:"time"`
			Weather []*Weather `json:"weather_code"`
		} `json:"daily"`
		Hourly struct {
			Time []string   `json:"time"`
			Sun  []*float64 `json:"shortwave_radiation"` // W/m², averaged over the hour before
		} `json:"hourly"`
	}
	query := url.Values{
		"latitude":      {strconv.FormatFloat(p.Latitude, 'f', 1, 64)},
		"longitude":     {strconv.FormatFloat(p.Longitude, 'f', 1, 64)},
		"daily":         {"weather_code"},
		"hourly":        {"shortwave_radiation"},
		"past_days":     {strconv.Itoa(keptDays)},
		"forecast_days": {"3"},
		"timezone":      {"auto"},
	}
	if err := c.get(c.forecastURL, query, &reply); err != nil {
		return sky{}, err
	}
	daily, hourly := reply.Daily, reply.Hourly
	if len(daily.Time) == 0 || len(daily.Time) != len(daily.Weather) || len(hourly.Time) == 0 || len(hourly.Time) != len(hourly.Sun) ||
		slices.Contains(daily.Weather, nil) || slices.Contains(hourly.Sun, nil) {
		return sky{}, errors.New("the weather service sent an incomplete forecast")
	}
	s := sky{zone: time.FixedZone("", reply.Offset)}
	for i, date := range daily.Time {
		s.days = append(s.days, Day{Date: date, Weather: *daily.Weather[i]})
	}
	for i, text := range hourly.Time {
		end, err := time.ParseInLocation("2006-01-02T15:04", text, s.zone)
		if err != nil {
			return sky{}, fmt.Errorf("the weather service sent an unknown time: %w", err)
		}
		s.hours = append(s.hours, hour{end, *hourly.Sun[i] / 1000})
	}
	return s, nil
}

func (c weatherClient) get(address string, query url.Values, reply any) error {
	resp, err := c.http.Get(address + "?" + query.Encode())
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err // without the address, which holds the location
		}
		return fmt.Errorf("cannot reach the location or weather service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the location or weather service answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(reply); err != nil {
		return fmt.Errorf("cannot read the location or weather service's answer: %w", err)
	}
	return nil
}
