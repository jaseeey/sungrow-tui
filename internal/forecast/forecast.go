// Package forecast estimates how much solar energy to expect from the weather forecast.
//
// It learns how much the panels make for the sunlight there was, so it needs to know nothing about them. When it does
// know their size, it also says what that should give, to compare with what they make. The location is rounded before
// it is sent anywhere.
package forecast

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/config"
)

// MidnightSlop is how far from midnight the inverter's counters may reset, as its clock may ignore daylight saving.
const MidnightSlop = 70 * time.Minute

const (
	keptDays    = 14
	minSun      = 1.0  // kWh/m² in all before the panels are judged by it
	minUseHours = 20.0 // of the day before it stands for a whole day, as most homes use more in the evening
	dateFormat  = time.DateOnly
)

// ErrOff reports that no location is set, so there is no forecast.
var ErrOff = errors.New("no location is set for the forecast")

// ErrLocation reports that the location is not a known place. Errors leave out the location itself.
var ErrLocation = errors.New("cannot find the forecast location: " +
	"use a town with its full state or country, or a latitude and longitude")

// Reading is what the inverter has counted since midnight. The home's use is nil when it is not known.
type Reading struct {
	At       time.Time `json:"at"`
	SolarKWh float64   `json:"solar_kwh"`
	HomeKWh  *float64  `json:"home_kwh"`
}

// Day is what to expect of one day.
type Day struct {
	Date        string // in the location's time zone, as YYYY-MM-DD
	Weather     Weather
	SolarKWh    float64
	Sunrise     time.Time
	Sunset      time.Time
	Sunlight    []Point // in W/m²
	Temperature []Point // in °C
	Curve       []Point // what the panels should make through the day, or empty when that is not known yet
	Rated       []Point // what the size of the panels should give, in W, or empty when that is not known
	Use         []Point // what the home should use through the day, or empty when only TypicalUseKWh is known
	UseKWh      float64
}

// Outlook is the forecast for the next few days, starting with today.
type Outlook struct {
	Place         string
	Zone          *time.Location
	Now           *Current // nil when it is not known
	Days          []Day
	HasSolar      bool    // false until the app has seen what the panels make
	PanelsKW      float64 // the size of the panels, or zero when it is not set
	TypicalUseKWh float64 // what the home uses in a day, or zero when it is not known yet
}

// outlookFields has the fields of an Outlook without its methods.
type outlookFields Outlook

type outlookJSON struct {
	outlookFields
	Zone int // seconds east of UTC
}

// MarshalJSON writes the time zone as its current offset.
func (o Outlook) MarshalJSON() ([]byte, error) {
	out := outlookJSON{outlookFields: outlookFields(o)}
	if o.Zone != nil {
		_, out.Zone = time.Now().In(o.Zone).Zone()
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads what MarshalJSON writes.
func (o *Outlook) UnmarshalJSON(b []byte) error {
	var in outlookJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	*o = Outlook(in.outlookFields)
	o.Zone = time.FixedZone("", in.Zone)
	return nil
}

// On returns the forecast for the day that a moment falls on.
func (o Outlook) On(at time.Time) (Day, bool) {
	if o.Zone == nil {
		return Day{}, false
	}
	date := at.In(o.Zone).Format(dateFormat)
	for _, day := range o.Days {
		if day.Date == date {
			return day, true
		}
	}
	return Day{}, false
}

// UseOn is what the home should use in a day, or zero when that is not known yet.
func (o Outlook) UseOn(day Day) float64 {
	if day.UseKWh > 0 {
		return day.UseKWh
	}
	return o.TypicalUseKWh
}

// memory is what is kept between runs.
type memory struct {
	Query string             `json:"query"` // the location that Place was found for
	Place *Place             `json:"place,omitempty"`
	Days  map[string]Reading `json:"days"` // the last reading of each day, by date
}

// Service fetches forecasts for one location and remembers what one inverter made.
type Service struct {
	location string
	path     string
	panels   config.Panels
	weather  weatherClient

	mu        sync.Mutex
	memory    memory
	isUnknown bool // the location was not found, so it is not asked for again
}

// New returns a service that keeps what it learns at path. The panels may be left out.
func New(location, path string, panels ...config.PanelGroup) *Service {
	s := &Service{location: location, path: path, panels: panels, weather: newWeatherClient()}
	s.memory = memory{Query: location, Days: map[string]Reading{}}
	s.recall()
	return s
}

// MemoryPath is where what is learned about one inverter is kept.
func MemoryPath(host string, port int, unitID uint8) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("forecast-%s-%d-%d.json", url.PathEscape(host), port, unitID)
	return filepath.Join(dir, "sungrow-tui", name), nil
}

// Places lists the towns that a location may stand for, with the likeliest first.
func Places(location string) ([]Place, error) {
	return newWeatherClient().search(location)
}

// Here guesses the town from this computer's internet address, which GeoJS gets to see. It can be well off.
func Here() (Place, error) {
	return newWeatherClient().here()
}

// Refresh takes note of a reading, if there is one, and fetches the forecast.
func (s *Service) Refresh(reading *Reading) (Outlook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isUnknown {
		return Outlook{}, ErrLocation
	}
	s.recall()
	if s.memory.Place == nil {
		found, err := s.weather.find(s.location)
		if err != nil {
			s.isUnknown = errors.Is(err, ErrLocation)
			return Outlook{}, err
		}
		s.memory.Place = &found
	}
	sky, err := s.weather.fetch(*s.memory.Place)
	if err != nil {
		return Outlook{}, errors.Join(err, s.save())
	}
	if reading != nil {
		s.note(*reading, sky.zone)
	}
	sky.rated, err = s.weather.rated(*s.memory.Place, s.panels)
	return s.outlook(sky, time.Now()), errors.Join(err, s.save())
}

// recall adds what is saved, which another dashboard may have added to. It is learned again when it cannot be read.
func (s *Service) recall() {
	var saved memory
	b, err := os.ReadFile(s.path)
	if err != nil || json.Unmarshal(b, &saved) != nil {
		return
	}
	if s.memory.Place == nil && saved.Query == s.location {
		s.memory.Place = saved.Place
	}
	for date, r := range saved.Days {
		if r.At.After(s.memory.Days[date].At) {
			s.memory.Days[date] = r
		}
	}
}

func (s *Service) note(r Reading, zone *time.Location) {
	r.At = r.At.In(zone)
	sinceMidnight := r.At.Sub(startOfDay(r.At))
	if sinceMidnight < MidnightSlop || sinceMidnight > 24*time.Hour-MidnightSlop {
		return
	}
	date := r.At.Format(dateFormat)
	if r.SolarKWh < s.memory.Days[date].SolarKWh {
		return // the counter was reset early
	}
	s.memory.Days[date] = r
	oldest := r.At.AddDate(0, 0, -keptDays).Format(dateFormat)
	for date := range s.memory.Days {
		if date <= oldest {
			delete(s.memory.Days, date)
		}
	}
}

// outlook scales the sunlight of each day by what the panels have made of it so far.
func (s *Service) outlook(sky sky, now time.Time) Outlook {
	var solar, sun, used, hours float64
	for _, r := range s.memory.Days {
		midnight := startOfDay(r.At) // in the offset it was noted with, which daylight saving may have changed since
		solar += r.SolarKWh
		sun += sky.sunBetween(midnight, r.At)
		if h := r.At.Sub(midnight).Hours(); h >= minUseHours && r.HomeKWh != nil {
			used += *r.HomeKWh
			hours += h
		}
	}
	o := Outlook{Place: s.memory.Place.Name, Zone: sky.zone, Now: sky.now, HasSolar: sun >= minSun, PanelsKW: s.panels.KW()}
	if hours > 0 {
		o.TypicalUseKWh = used / hours * 24
	}
	today := now.In(sky.zone).Format(dateFormat)
	for _, day := range sky.days {
		if day.Date < today {
			continue
		}
		midnight, _ := time.ParseInLocation(dateFormat, day.Date, sky.zone) // fetch has checked the date
		from, made := midnight, 0.0
		if r, isKnown := s.memory.Days[day.Date]; isKnown {
			from, made = r.At, r.SolarKWh
		}
		day.Sunlight, day.Temperature = sky.curve(midnight, 1), sky.temperatures(midnight)
		for _, p := range sky.rated {
			if !p.At.Before(midnight) && p.At.Before(midnight.AddDate(0, 0, 1)) {
				day.Rated = append(day.Rated, p)
			}
		}
		if o.HasSolar {
			day.SolarKWh = made + solar/sun*sky.sunBetween(from, midnight.AddDate(0, 0, 1))
			day.Curve = sky.curve(midnight, solar/sun)
		}
		o.Days = append(o.Days, day)
	}
	return o
}

func startOfDay(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, at.Location())
}

func (s *Service) save() error {
	b, err := json.Marshal(s.memory)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	draft := s.path + ".new"
	if err := os.WriteFile(draft, b, 0o600); err != nil {
		return err
	}
	return os.Rename(draft, s.path)
}
