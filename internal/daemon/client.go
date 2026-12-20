package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const mostBytes = 16 << 20

// ErrPassword reports that the daemon has another password.
var ErrPassword = errors.New("the daemon does not accept this password")

// Client gets a dashboard's data from a daemon.
type Client struct {
	address  string
	password string
	http     *http.Client
	version  atomic.Pointer[string] // of the daemon, or nil until it has answered
}

// NewClient returns a client for the daemon at a host and port.
func NewClient(address, password string, timeout time.Duration) *Client {
	return &Client{address: address, password: password, http: &http.Client{Timeout: timeout}}
}

// Check reports whether the daemon answers and accepts the password.
func (c *Client) Check() error {
	return c.get("ping", nil, &struct{}{})
}

// ReadMetrics returns the daemon's latest reading.
func (c *Client) ReadMetrics() (sungrow.Metrics, error) {
	var got metricsReply
	if err := c.get("metrics", nil, &got); err != nil {
		return sungrow.Metrics{}, err
	}
	c.version.Store(&got.Version)
	metrics := sungrow.Metrics(got.Metrics)
	metrics.Valid = got.Valid
	metrics.Timestamp = metrics.Timestamp.Add(time.Since(got.Now)).Local()
	return metrics, nil
}

// DaemonVersion is the version that came with the last reading, if there was one. It is empty for daemons that are too
// old to send it.
func (c *Client) DaemonVersion() (version string, isKnown bool) {
	if v := c.version.Load(); v != nil {
		return *v, true
	}
	return "", false
}

// ReadBattery returns what the daemon knows about the battery.
func (c *Client) ReadBattery() (battery sungrow.Battery, err error) {
	return battery, c.get("battery", nil, &battery)
}

// Refresh returns the daemon's forecast. The daemon learns from its own readings, so it needs none.
func (c *Client) Refresh(*forecast.Reading) (outlook forecast.Outlook, err error) {
	return outlook, c.get("forecast", nil, &outlook)
}

// History returns what was recorded, oldest first, in the time of this computer's clock.
func (c *Client) History(span time.Duration) ([]recording.Sample, error) {
	var got historyReply
	if err := c.get("history", url.Values{"span": {span.String()}}, &got); err != nil {
		return nil, err
	}
	ahead := time.Since(got.Now)
	for i := range got.Samples {
		got.Samples[i].At = got.Samples[i].At.Add(ahead).Local()
	}
	return got.Samples, nil
}

func (c *Client) get(name string, query url.Values, out any) error {
	address := url.URL{Scheme: "http", Host: c.address, Path: "/v1/" + name, RawQuery: query.Encode()}
	request, err := http.NewRequest(http.MethodGet, address.String(), nil)
	if err != nil {
		return fmt.Errorf("%q is not an address of a daemon", c.address)
	}
	request.Header.Set("Authorization", "Bearer "+c.password)
	response, err := c.http.Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("cannot reach the daemon at %s: %w", c.address, err)
	}
	defer response.Body.Close()
	body := json.NewDecoder(io.LimitReader(response.Body, mostBytes))
	if response.StatusCode == http.StatusOK {
		if err := body.Decode(out); err != nil {
			return fmt.Errorf("cannot read the answer of %s, which may not be a daemon: %w", c.address, err)
		}
		return nil
	}
	if response.StatusCode == http.StatusUnauthorized {
		return ErrPassword
	}
	var problem errorReply
	if body.Decode(&problem) != nil || problem.Error == "" {
		return fmt.Errorf("%s answered %d, so it may not be a daemon", c.address, response.StatusCode)
	}
	switch {
	case name == "forecast" && response.StatusCode == http.StatusNotFound:
		return forecast.ErrOff
	case name == "forecast" && response.StatusCode == http.StatusUnprocessableEntity:
		return forecast.ErrLocation
	}
	return fmt.Errorf("daemon: %s", strings.Map(printable, problem.Error))
}

func printable(r rune) rune {
	if unicode.IsPrint(r) || r == '\n' {
		return r
	}
	return -1
}
