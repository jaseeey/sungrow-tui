package forecast

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/config"
)

var zone = time.FixedZone("", 9*3600+1800)

func TestOutlookLearnsFromTheSunSoFar(t *testing.T) {
	midnight := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	noon := midnight.Add(12 * time.Hour)
	s := service(t)
	s.note(Reading{noon, 30, use(12)}, zone) // 6 hours at 500 W/m² is 3 kWh/m², so 10 kWh for each
	o := s.outlook(flatSky(midnight, 500, 100), noon)
	if !o.HasSolar || len(o.Days) != 2 {
		t.Fatalf("outlook = %+v, want solar and 2 days", o)
	}
	for i, want := range []float64{60, 12} {
		if got := o.Days[i].SolarKWh; math.Abs(got-want) > 1e-9 {
			t.Errorf("day %d = %v kWh, want %v", i, got, want)
		}
	}
	if o.TypicalUseKWh != 0 {
		t.Errorf("typical use = %v kWh at noon, want none until the evening", o.TypicalUseKWh)
	}
	s.note(Reading{midnight.Add(21 * time.Hour), 60, use(21)}, zone)
	if o = s.outlook(flatSky(midnight, 500, 100), noon); math.Abs(o.TypicalUseKWh-24) > 1e-9 {
		t.Errorf("typical use = %v kWh, want 24", o.TypicalUseKWh)
	}
}

func TestOutlookPoolsDays(t *testing.T) {
	first := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	s := service(t)
	s.note(Reading{first.Add(20 * time.Hour), 60, use(20)}, zone) // 6 kWh/m²
	s.note(Reading{first.Add(43 * time.Hour), 6, use(19)}, zone)  // 1.2 kWh/m² by 19:00
	s.note(Reading{first.Add(55 * time.Hour), 5, nil}, zone)      // 0.5 kWh/m² by 07:00
	o := s.outlook(flatSky(first, 500, 100, 500, 720), first.Add(55*time.Hour))
	if len(o.Days) != 2 {
		t.Fatalf("days = %+v, want today and tomorrow", o.Days)
	}
	if want := 71 / 7.7 * 8.64; math.Abs(o.Days[1].SolarKWh-want) > 1e-9 {
		t.Errorf("tomorrow = %v kWh, want %v", o.Days[1].SolarKWh, want)
	}
}

func TestOutlookBeforeAnythingIsLearned(t *testing.T) {
	midnight := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	s := service(t)
	s.note(Reading{midnight.Add(5 * time.Hour), 0, use(2)}, zone)
	if o := s.outlook(flatSky(midnight, 500), midnight.Add(5*time.Hour)); o.HasSolar || o.TypicalUseKWh != 0 || len(o.Days) != 1 {
		t.Errorf("outlook = %+v, want no solar, no typical use and 1 day", o)
	}
}

func TestNoteIgnoresMidnightAndOldDays(t *testing.T) {
	midnight := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	s := service(t)
	s.note(Reading{midnight.Add(22 * time.Hour), 40, use(20)}, zone)
	s.note(Reading{midnight.Add(22*time.Hour + 45*time.Minute), 0, use(0)}, zone)
	s.note(Reading{midnight.Add(24*time.Hour + time.Minute), 40, use(20)}, zone)
	if len(s.memory.Days) != 1 || s.memory.Days["2026-03-10"].SolarKWh != 40 {
		t.Errorf("days = %+v, want only 2026-03-10 with 40 kWh", s.memory.Days)
	}
	s.note(Reading{midnight.AddDate(0, 0, keptDays).Add(2 * time.Hour), 1, use(1)}, zone)
	if _, isKept := s.memory.Days["2026-03-10"]; isKept || len(s.memory.Days) != 1 {
		t.Errorf("old days are kept: %+v", s.memory.Days)
	}
}

func TestRefreshLooksUpTheTownOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forecast.json")
	for range 2 {
		s := New("Springfield, massachusetts", path)
		asked := fakeWeather(t, s)
		o, err := s.Refresh(nil)
		if err != nil || o.Place != "Springfield, Massachusetts, US" {
			t.Fatalf("outlook = %+v, %v, want Springfield, Massachusetts, US", o, err)
		}
		day, isKnown := o.On(time.Now())
		if !isKnown || day.Weather.String() != "Rain" {
			t.Errorf("today = %+v, want Rain", day)
		}
		if day.Sunrise.Format("15:04") != "06:10" || day.Sunset.Format("15:04") != "18:20" {
			t.Errorf("the sun is up from %v to %v, want 06:10 to 18:20", day.Sunrise, day.Sunset)
		}
		if len(day.Temperature) < 24 || day.Temperature[0].Value != 100 {
			t.Errorf("temperatures = %v, want at least 24 that start at 100", day.Temperature)
		}
		if o.Now == nil || o.Now.String() != "Clear" || o.Now.TemperatureC != 21.4 {
			t.Errorf("now = %+v, want Clear at 21.4 °C", o.Now)
		}
		last := (*asked)[len(*asked)-1]
		if last.Get("latitude") != "42.1" || last.Get("longitude") != "-72.6" {
			t.Errorf("sent %v, want a rounded location", last)
		}
		if last.Get("past_days") != "14" || last.Get("timezone") != "auto" {
			t.Errorf("asked for %v, want the past days in local time", last)
		}
		s.weather.placeURL = "http://127.0.0.1:0"
		if _, err := s.Refresh(nil); err != nil {
			t.Errorf("the town was looked up again: %v", err)
		}
	}
	s := New("Springfield, massachusetts", path)
	if s.memory.Place == nil {
		t.Error("the town is not remembered")
	}
	if New("Elsewhere", path).memory.Place != nil {
		t.Error("the old town is used for a new location")
	}
}

func TestFind(t *testing.T) {
	s := service(t)
	asked := fakeWeather(t, s)
	p, err := s.weather.find("-12.3456, 65.4321")
	if err != nil || p.Latitude != -12.3 || p.Longitude != 65.4 || len(*asked) != 0 {
		t.Errorf("coordinates = %+v, %v after %d requests, want -12.3, 65.4 after none", p, err, len(*asked))
	}
	for _, bad := range []string{"95, 10", "NaN, NaN", "Springfield, Atlantis"} {
		if _, err := s.weather.find(bad); err == nil {
			t.Errorf("%q should not be found", bad)
		}
	}
}

func TestErrorsDoNotShowTheLocation(t *testing.T) {
	s := service(t)
	s.weather.forecastURL = "http://127.0.0.1:1/forecast"
	s.memory.Place = &Place{Latitude: 12.3, Longitude: 45.6}
	if _, err := s.Refresh(nil); err == nil || strings.Contains(err.Error(), "12.3") {
		t.Errorf("error = %v, want one without the location", err)
	}
}

func TestIncompleteForecastsAreRejected(t *testing.T) {
	s := service(t)
	for _, body := range []string{
		`{}`,
		`oops`,
		`{"daily":{"time":["2026-03-10"],"weather_code":[]}}`,
		`{"daily":{"time":["2026-03-10"],"weather_code":[null]},"hourly":{"time":["2026-03-10T00:00"],"shortwave_radiation":[0]}}`,
		`{"daily":{"time":["2026-03-10"],"weather_code":[0]},"hourly":{"time":["2026-03-10T00:00"],"shortwave_radiation":[null]}}`,
		`{"daily":{"time":["today"],"weather_code":[0]},"hourly":{"time":["2026-03-10T00:00"],"shortwave_radiation":[0]}}`,
	} {
		server := answer(body)
		s.weather.forecastURL = server.URL
		if _, err := s.Refresh(nil); err == nil {
			t.Errorf("%s should be rejected", body)
		}
		server.Close()
	}
}

func TestOutlookPoolsDullDays(t *testing.T) {
	first := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	s := service(t)
	for d := range 3 {
		s.note(Reading{first.AddDate(0, 0, d).Add(20 * time.Hour), 4, nil}, zone)
	}
	if o := s.outlook(flatSky(first, 40, 40, 40, 40), first.Add(68*time.Hour)); !o.HasSolar || math.Abs(o.Days[1].SolarKWh-4) > 1e-9 {
		t.Errorf("outlook = %+v, want solar and 4 kWh tomorrow", o)
	}
}

func TestReadingsKeepTheirDayWhenClocksChange(t *testing.T) {
	first := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	s := service(t)
	s.note(Reading{first.Add(22*time.Hour + 30*time.Minute), 60, use(22.5)}, zone)
	sky := flatSky(first, 500, 500)
	sky.zone = time.FixedZone("", 12*3600)
	if o := s.outlook(sky, first.Add(23*time.Hour)); !o.HasSolar || math.Abs(o.TypicalUseKWh-24) > 1e-9 {
		t.Errorf("outlook = %+v, want solar and a typical use of 24 kWh", o)
	}
}

// flatSky has the same sunlight from 06:00 to 18:00 on each day, in W/m².
func flatSky(first time.Time, watts ...float64) sky {
	s := sky{zone: zone}
	for d, w := range watts {
		midnight := first.AddDate(0, 0, d)
		s.days = append(s.days, Day{Date: midnight.Format(dateFormat)})
		for h := range 24 {
			sun := 0.0
			if h > 6 && h <= 18 {
				sun = w / 1000
			}
			s.hours = append(s.hours, hour{end: midnight.Add(time.Duration(h) * time.Hour), sun: sun})
		}
	}
	return s
}

func TestDashboardsShareWhatTheyLearn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forecast.json")
	one, two := New("1, 2", path), New("1, 2", path)
	fakeWeather(t, one)
	fakeWeather(t, two)
	midday := startOfDay(time.Now().UTC()).Add(-12 * time.Hour)
	if _, err := one.Refresh(&Reading{midday, 30, use(10)}); err != nil {
		t.Fatal(err)
	}
	if _, err := two.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if days := New("1, 2", path).memory.Days; len(days) != 1 {
		t.Errorf("days = %+v, want 1 of them", days)
	}
}

func use(kwh float64) *float64 { return &kwh }

func TestUnknownLocationsAreAskedForOnce(t *testing.T) {
	s := New("Springfield, Atlantis", filepath.Join(t.TempDir(), "forecast.json"))
	asked := fakeWeather(t, s)
	for range 3 {
		if _, err := s.Refresh(nil); !errors.Is(err, ErrLocation) || strings.Contains(err.Error(), "Atlantis") {
			t.Errorf("error = %v, want %v without the town", err, ErrLocation)
		}
	}
	if len(*asked) != 1 {
		t.Errorf("asked %d times, want once", len(*asked))
	}
}

func TestFetchReadsSunlightInKilowattHours(t *testing.T) {
	s := service(t)
	fakeWeather(t, s)
	sky, err := s.weather.fetch(Place{})
	if err != nil || math.Abs(sky.hours[12].sun-0.1) > 1e-9 {
		t.Errorf("100 W/m² for an hour = %+v, %v, want 0.1 kWh/m² at 12:00", sky.hours, err)
	}
}

func TestPanelsAreRatedForTheirSunlight(t *testing.T) {
	s := service(t)
	s.panels = config.Panels{{KW: 10, Tilt: 22.5, Direction: 0}, {KW: 5, Tilt: 10, Direction: 270}}
	asked := fakeWeather(t, s)
	o, err := s.Refresh(nil)
	if err != nil || o.PanelsKW != 15 || len(o.Days) != 2 {
		t.Fatalf("outlook = %+v, %v, want 15 kW and 2 days", o, err)
	}
	first, second := (*asked)[1], (*asked)[2]
	if first.Get("azimuth") != "-180" || second.Get("azimuth") != "90" || second.Get("tilt") != "10" {
		t.Errorf("asked for %v and %v, want north and west", first, second)
	}
	midnight := startOfDay(time.Now().UTC())
	at := midnight.Add(12 * time.Hour)
	if got := o.Days[0].RatedAt(at); math.Abs(got-12000) > 1e-6 { // 15 kW at 800 W/m²
		t.Errorf("rated = %v W at noon, want 12000", got)
	}
	if got := o.Days[0].RatedBefore(at.Add(-9 * time.Hour)); math.Abs(got-36) > 1e-6 {
		t.Errorf("rated = %v kWh by 03:00, want 36", got)
	}
}

func TestForecastWorksWithoutThePanels(t *testing.T) {
	s := service(t)
	s.panels = config.Panels{{KW: 10}}
	fakeWeather(t, s)
	weather := s.weather.forecastURL
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("tilt") {
			fmt.Fprint(w, `{"hourly":{"time":["2026-03-10T00:00"],"global_tilted_irradiance":[null]}}`)
			return
		}
		http.Redirect(w, r, weather+"?"+r.URL.RawQuery, http.StatusFound)
	}))
	defer server.Close()
	s.weather.forecastURL = server.URL
	if o, err := s.Refresh(nil); err == nil || len(o.Days) != 2 || len(o.Days[0].Rated) != 0 {
		t.Errorf("outlook = %+v, %v, want 2 days, nothing rated and an error", o, err)
	}
}

func TestSearchListsEachTown(t *testing.T) {
	s := service(t)
	fakeWeather(t, s)
	places, err := s.weather.search("Springfield")
	if err != nil || len(places) != 2 || places[0].Name != "Springfield, Illinois, US" || places[1].Coordinates() != "42.1, -72.6" {
		t.Fatalf("places = %+v, %v, want Springfield in Illinois and then in Massachusetts", places, err)
	}
	again, err := s.weather.search(places[1].Coordinates())
	if err != nil || again[0].Coordinates() != places[1].Coordinates() {
		t.Errorf("its coordinates stand for %+v, %v, want %+v", again, err, places[1])
	}
	if full, err := s.weather.search(places[1].Name); err != nil || len(full) != 1 || full[0] != places[1] {
		t.Errorf("its full name stands for %+v, %v, want only %+v", full, err, places[1])
	}
	if got := printable("A\nhost: x\x1b[2J"); got != "Ahost: x[2J" {
		t.Errorf("printable = %q, want it without control characters", got)
	}
}

func service(t *testing.T) *Service {
	t.Helper()
	s := New("Somewhere", filepath.Join(t.TempDir(), "sub", "forecast.json"))
	s.memory.Place = &Place{Name: "Somewhere"}
	return s
}

// fakeWeather answers like Open-Meteo and records what it was asked.
func fakeWeather(t *testing.T, s *Service) *[]url.Values {
	t.Helper()
	var asked []url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query())
		fmt.Fprint(w, `{"results":[
			{"name":"Springfield","latitude":39.80172,"longitude":-89.64371,
				"country_code":"US","country":"United States","admin1":"Illinois"},
			{"name":"Springfield","latitude":42.10148,"longitude":-72.58981,
				"country_code":"US","country":"United States","admin1":"Massachusetts"}]}`)
	})
	mux.HandleFunc("/forecast", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query())
		today := time.Now().UTC()
		var dates, times []string
		var codes []int
		var sun, tilted []float64
		for d := range 2 {
			day := today.AddDate(0, 0, d).Format(dateFormat)
			dates, codes = append(dates, day), append(codes, 63)
			for h := range 24 {
				times, sun = append(times, fmt.Sprintf("%sT%02d:00", day, h)), append(sun, 100)
				tilted = append(tilted, 800)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"utc_offset_seconds": 0,
			"current":            map[string]any{"weather_code": 0, "temperature_2m": 21.4, "is_day": 0},
			"daily": map[string]any{
				"time":         dates,
				"weather_code": codes,
				"sunrise":      []string{dates[0] + "T06:10", dates[1] + "T06:11"},
				"sunset":       []string{dates[0] + "T18:20", "unknown"},
			},
			"hourly": map[string]any{
				"time": times, "shortwave_radiation": sun, "temperature_2m": sun, "global_tilted_irradiance": tilted,
			},
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	s.weather.forecastURL, s.weather.placeURL = server.URL+"/forecast", server.URL+"/search"
	return &asked
}

func TestHereNeedsATown(t *testing.T) {
	for body, want := range map[string]string{
		`{"city":"Springfield","region":"Illinois","country_code":"US","latitude":"39.8017","longitude":"-89.6437"}`: "Springfield, Illinois, US",
		`{"country_code":"US","latitude":"37.751","longitude":"-97.822"}`:                                            "",
		`{"city":"Springfield","latitude":"nil","longitude":"nil"}`:                                                  "",
		`{"city":"Springfield","latitude":"NaN","longitude":"0"}`:                                                    "",
	} {
		server := answer(body)
		c := newWeatherClient()
		c.hereURL = server.URL
		p, err := c.here()
		if p.Name != want || (err == nil) != (want != "") || want != "" && p.Coordinates() != "39.8, -89.6" {
			t.Errorf("%s gave %+v, %v, want %q", body, p, err, want)
		}
		server.Close()
	}
}

func TestDaysAreDescribedByTheirDaylight(t *testing.T) {
	for name, c := range map[string]struct {
		codes string // from midnight, one for each hour
		want  string
	}{
		"cloud before sunrise":  {"3,3,3,3,3,3,3,1,0,1,0,0,0,0,0,0,0,0,0,0,0,0,0,0", "Sunny"},
		"storm at night":        {"95,95,95,95,0,0,1,1,1,1,1,1,1,1,1,1,1,1,1,0,95,95,95,95", "Mostly sunny"},
		"cloudy":                {"0,0,0,0,0,0,0,0,3,3,3,3,3,3,3,3,0,0,0,0,0,0,0,0", "Cloudy"},
		"one shower":            {"0,0,0,0,0,0,0,0,2,2,2,2,2,2,80,2,2,2,2,0,0,0,0,0", "Partly cloudy"},
		"rain in the afternoon": {"0,0,0,0,0,0,0,0,2,2,2,2,2,63,63,63,61,2,2,0,0,0,0,0", "Rain"},
		"rain all day":          {strings.Repeat("65,", 23) + "65", "Heavy rain"},
		"hours are missing":     {strings.Repeat("null,", 23) + "null", "Thunderstorms"},
	} {
		var times []string
		for h := range 24 {
			times = append(times, fmt.Sprintf(`"2026-03-10T%02d:00"`, h))
		}
		body := fmt.Sprintf(`{
			"daily":{"time":["2026-03-10"],"weather_code":[95],
				"sunrise":["2026-03-10T06:00"],"sunset":["2026-03-10T18:30"]},
			"hourly":{"time":[%s],"weather_code":[%s],"shortwave_radiation":[%s0]}}`,
			strings.Join(times, ","), c.codes, strings.Repeat("0,", 23))
		server := answer(body)
		client := newWeatherClient()
		client.forecastURL = server.URL
		sky, err := client.fetch(Place{})
		server.Close()
		if err != nil || sky.days[0].Weather.String() != c.want {
			t.Errorf("%s: %+v, %v, want %s", name, sky.days, err, c.want)
		}
	}
}

// answer starts a server that gives every request the same answer.
func answer(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, body)
	}))
}
