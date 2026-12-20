package daemon

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/build"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const (
	longestSpan = 8 * 24 * time.Hour
	staleAfter  = 30 * time.Second // on top of a few missed readings
)

// metricsFields has the fields of sungrow.Metrics without its methods, which leave out what could not be read.
type metricsFields sungrow.Metrics

type metricsReply struct {
	Now     time.Time       `json:"now"` // the clocks of the two computers can differ
	Version string          `json:"version"`
	Metrics metricsFields   `json:"metrics"`
	Valid   map[string]bool `json:"valid"`
}

type historyReply struct {
	Now     time.Time          `json:"now"`
	Samples []recording.Sample `json:"samples"`
}

type errorReply struct {
	Error string `json:"error"`
}

// Handler answers dashboards that know the password.
func (d *Daemon) Handler(password string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/ping", func(w http.ResponseWriter, _ *http.Request) { reply(w, struct{}{}, nil) })
	mux.HandleFunc("GET /v1/metrics", func(w http.ResponseWriter, _ *http.Request) {
		d.mu.Lock()
		metrics, err, age := d.metrics, d.metricsErr, time.Since(d.metricsAt)
		d.mu.Unlock()
		if err == nil && age > 3*d.interval+staleAfter {
			err = errors.New("the inverter has stopped answering")
		}
		reply(w, metricsReply{time.Now(), build.Version(), metricsFields(metrics), metrics.Valid}, err)
	})
	mux.HandleFunc("GET /v1/battery", func(w http.ResponseWriter, _ *http.Request) {
		d.mu.Lock()
		battery, err := d.battery, d.batteryErr
		d.mu.Unlock()
		reply(w, battery, err)
	})
	mux.HandleFunc("GET /v1/forecast", func(w http.ResponseWriter, _ *http.Request) {
		d.mu.Lock()
		outlook, err := d.outlook, d.outlookErr
		if err == nil && time.Since(d.outlookAt) > weatherKeep {
			err = errors.New("the daemon's forecast is out of date")
		}
		d.mu.Unlock()
		reply(w, outlook, err)
	})
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		span, err := time.ParseDuration(r.URL.Query().Get("span"))
		if err != nil || span <= 0 || span > longestSpan {
			write(w, http.StatusBadRequest, errorReply{"the span has to be a duration of up to 8 days, such as 24h"})
			return
		}
		now := time.Now()
		reply(w, historyReply{now, d.store.Since(now.Add(-span))}, nil)
	})
	return withPassword(password, mux)
}

func withPassword(password string, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + password))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			write(w, http.StatusUnauthorized, errorReply{"the password is wrong"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, value any, err error) {
	switch {
	case errors.Is(err, forecast.ErrOff):
		write(w, http.StatusNotFound, errorReply{err.Error()})
	case errors.Is(err, forecast.ErrLocation):
		write(w, http.StatusUnprocessableEntity, errorReply{err.Error()})
	case err != nil:
		write(w, http.StatusServiceUnavailable, errorReply{err.Error()})
	default:
		write(w, http.StatusOK, value)
	}
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value) // the dashboard went away
}
