package forecast

import (
	"cmp"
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

	"github.com/jaseeey/sungrow-tui/internal/config"
)

const (
	timeFormat = "2006-01-02T15:04"
	rainyShare = 0.25 // of the daylight before a day counts as wet
)

// Weather is a WMO weather code, as used by Open-Meteo.
type Weather int

// Kind groups weather that looks alike.
type Kind int

// The kinds of weather, from best to worst.
const (
	Clear Kind = iota
	Cloudy
	Wet
	Stormy
)

// Kind returns the group that the weather belongs to.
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

// String describes the weather during the day.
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

// Current is the weather at the time of the forecast.
type Current struct {
	Weather      Weather
	TemperatureC float64
	IsNight      bool
}

// String describes the weather, without the sun at night.
func (c Current) String() string {
	switch {
	case c.IsNight && c.Weather == 0:
		return "Clear"
	case c.IsNight && c.Weather == 1:
		return "Mostly clear"
	}
	return c.Weather.String()
}

// sky is the forecast weather of each day and the sunlight of each hour, including the recent past.
type sky struct {
	zone  *time.Location
	now   *Current // nil when it is not known
	days  []Day
	hours []hour
	rated []Point // what the size of the panels should give, in W, or nothing when that is not known
}

type hour struct {
	end         time.Time
	sun         float64  // kWh/m² during the hour
	temperature *float64 // in °C at the end of it, or nil when it is not known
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

// curve is the power through a day at a given number of kWh for each kWh/m² of sunlight. An hour's average stands for
// the middle of it.
func (s sky) curve(midnight time.Time, yield float64) []Point {
	var points []Point
	for _, h := range s.hours {
		if at := h.end.Add(-30 * time.Minute); !at.Before(midnight) && at.Before(midnight.AddDate(0, 0, 1)) {
			points = append(points, Point{at, h.sun * yield * 1000})
		}
	}
	return points
}

// temperatures has a point for each hour of a day, leaving out those that are not known.
func (s sky) temperatures(midnight time.Time) []Point {
	var points []Point
	for _, h := range s.hours {
		if h.temperature != nil && !h.end.Before(midnight) && !h.end.After(midnight.AddDate(0, 0, 1)) {
			points = append(points, Point{h.end, *h.temperature})
		}
	}
	return points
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
		return []Place{newPlace(location, latitude, longitude)}, nil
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
			isPartOf := func(name string) bool { return strings.EqualFold(part, name) }
			return part != "" && !slices.ContainsFunc([]string{r.Country, r.CountryCode, r.State}, isPartOf)
		})
		if isElsewhere {
			continue
		}
		p := newPlace(fullName(r.Name, r.State, r.CountryCode), r.Latitude, r.Longitude)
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
	// Without a city it is the middle of the country.
	if reply.City == "" || latitudeErr != nil || longitudeErr != nil || !isOnEarth {
		return Place{}, errors.New("your internet connection does not say which town you are in")
	}
	return newPlace(fullName(reply.City, reply.Region, reply.CountryCode), latitude, longitude), nil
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

func newPlace(name string, latitude, longitude float64) Place {
	return Place{Name: name, Latitude: rounded(latitude), Longitude: rounded(longitude)}
}

// rounded keeps a coordinate to about 10 km, which is all a forecast needs.
func rounded(degrees float64) float64 {
	return math.Round(degrees*10) / 10
}

func (c weatherClient) fetch(p Place) (sky, error) {
	var reply struct {
		Offset int `json:"utc_offset_seconds"`
		Now    struct {
			Weather     *Weather `json:"weather_code"`
			Temperature *float64 `json:"temperature_2m"`
			IsDay       *int     `json:"is_day"`
		} `json:"current"`
		Daily struct {
			Time    []string   `json:"time"`
			Weather []*Weather `json:"weather_code"`
			Sunrise []string   `json:"sunrise"`
			Sunset  []string   `json:"sunset"`
		} `json:"daily"`
		Hourly struct {
			Time        []string   `json:"time"`
			Weather     []*Weather `json:"weather_code"`
			Sun         []*float64 `json:"shortwave_radiation"` // W/m², averaged over the hour before
			Temperature []*float64 `json:"temperature_2m"`
		} `json:"hourly"`
	}
	query := url.Values{
		"latitude":      {strconv.FormatFloat(p.Latitude, 'f', 1, 64)},
		"longitude":     {strconv.FormatFloat(p.Longitude, 'f', 1, 64)},
		"current":       {"weather_code,temperature_2m,is_day"},
		"daily":         {"weather_code,sunrise,sunset"},
		"hourly":        {"shortwave_radiation,weather_code,temperature_2m"},
		"past_days":     {strconv.Itoa(keptDays)},
		"forecast_days": {"3"},
		"timezone":      {"auto"},
	}
	if err := c.get(c.forecastURL, query, &reply); err != nil {
		return sky{}, err
	}
	daily, hourly := reply.Daily, reply.Hourly
	hasDays := len(daily.Time) > 0 && len(daily.Time) == len(daily.Weather) && !slices.Contains(daily.Weather, nil)
	hasHours := len(hourly.Time) > 0 && len(hourly.Time) == len(hourly.Sun) && !slices.Contains(hourly.Sun, nil)
	if !hasDays || !hasHours {
		return sky{}, errors.New("the weather service sent an incomplete forecast")
	}
	s := sky{zone: time.FixedZone("", reply.Offset)}
	if now := reply.Now; now.Weather != nil && now.Temperature != nil && now.IsDay != nil {
		s.now = &Current{*now.Weather, *now.Temperature, *now.IsDay == 0}
	}
	for i, date := range daily.Time {
		if _, err := time.ParseInLocation(dateFormat, date, s.zone); err != nil {
			return sky{}, fmt.Errorf("the weather service sent an unknown date: %w", err)
		}
		day := Day{Date: date, Weather: *daily.Weather[i]}
		if i < len(daily.Sunrise) && i < len(daily.Sunset) { // which are not worth losing the forecast over
			day.Sunrise, _ = time.ParseInLocation(timeFormat, daily.Sunrise[i], s.zone)
			day.Sunset, _ = time.ParseInLocation(timeFormat, daily.Sunset[i], s.zone)
		}
		s.days = append(s.days, day)
	}
	for i, text := range hourly.Time {
		end, err := time.ParseInLocation(timeFormat, text, s.zone)
		if err != nil {
			return sky{}, fmt.Errorf("the weather service sent an unknown time: %w", err)
		}
		h := hour{end: end, sun: *hourly.Sun[i] / 1000}
		if i < len(hourly.Temperature) {
			h.temperature = hourly.Temperature[i]
		}
		s.hours = append(s.hours, h)
	}
	for i := range s.days {
		day := &s.days[i]
		codes := map[time.Time]Weather{}
		for n, h := range s.hours {
			isLight := h.end.After(day.Sunrise) && h.end.Before(day.Sunset)
			if isLight && n < len(hourly.Weather) && hourly.Weather[n] != nil {
				codes[h.end] = *hourly.Weather[n]
			}
		}
		if len(codes) > 0 { // the day's own code is that of its worst hour, even when that is at night
			day.Weather = day.mostly(codes)
		}
	}
	return s, nil
}

// rated adds up what each group of panels should give through the days, in W, from the sunlight that falls on it.
func (c weatherClient) rated(p Place, panels config.Panels) ([]Point, error) {
	var points []Point
	for _, group := range panels {
		var reply struct {
			Offset int `json:"utc_offset_seconds"`
			Hourly struct {
				Time []string   `json:"time"`
				Sun  []*float64 `json:"global_tilted_irradiance"` // W/m², averaged over the hour before
			} `json:"hourly"`
		}
		query := url.Values{
			"latitude":      {strconv.FormatFloat(p.Latitude, 'f', 1, 64)},
			"longitude":     {strconv.FormatFloat(p.Longitude, 'f', 1, 64)},
			"hourly":        {"global_tilted_irradiance"},
			"tilt":          {strconv.FormatFloat(group.Tilt, 'f', 0, 64)},
			"azimuth":       {strconv.FormatFloat(group.Direction-180, 'f', 0, 64)}, // which counts from south
			"forecast_days": {"3"},
			"timezone":      {"auto"},
		}
		if err := c.get(c.forecastURL, query, &reply); err != nil {
			return nil, err
		}
		hourly := reply.Hourly
		isFirst := points == nil
		isWhole := len(hourly.Time) > 0 && len(hourly.Time) == len(hourly.Sun) && !slices.Contains(hourly.Sun, nil)
		if !isWhole || !isFirst && len(hourly.Time) != len(points) {
			return nil, errors.New("the weather service sent incomplete sunlight for the panels")
		}
		for i, text := range hourly.Time {
			end, err := time.ParseInLocation(timeFormat, text, time.FixedZone("", reply.Offset))
			if err != nil {
				return nil, fmt.Errorf("the weather service sent an unknown time: %w", err)
			}
			if isFirst {
				points = append(points, Point{At: end.Add(-30 * time.Minute)})
			}
			points[i].Value += *hourly.Sun[i] * group.KW // as panels are rated at 1000 W/m²
		}
	}
	return points, nil
}

// mostly describes the daylight hours by their typical weather, where the hours around noon count the most. Rain is
// only mentioned when it takes up enough of the day.
func (d Day) mostly(codes map[time.Time]Weather) Weather {
	var wet, dry []time.Time
	var wetShare, dryShare float64
	for at, w := range codes {
		if w.Kind() >= Wet {
			wet = append(wet, at)
			wetShare += d.height(at)
		} else {
			dry = append(dry, at)
			dryShare += d.height(at)
		}
	}
	hours, left := dry, dryShare/2
	if wetShare >= rainyShare*(wetShare+dryShare) {
		hours, left = wet, wetShare/2
	}
	slices.SortFunc(hours, func(a, b time.Time) int { return cmp.Compare(codes[a], codes[b]) })
	for _, at := range hours {
		if left -= d.height(at); left <= 0 {
			return codes[at]
		}
	}
	return codes[hours[len(hours)-1]]
}

// height is roughly how high the sun stands, from 0 at sunrise and sunset to 1 at noon.
func (d Day) height(at time.Time) float64 {
	return math.Sin(math.Pi * float64(at.Sub(d.Sunrise)) / float64(d.Sunset.Sub(d.Sunrise)))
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
