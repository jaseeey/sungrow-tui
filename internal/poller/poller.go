// Package poller repeats a read at a steady pace.
package poller

import (
	"math/rand"
	"time"
)

const jitter = 0.1 // of the interval, either way, so that several programs do not keep reading at the same moment

// Run calls read about every interval and passes on what it returns. It never ends.
func Run[T any](interval time.Duration, read func() (T, error), onResult func(T), onError func(error)) {
	ticker := time.NewTicker(interval)
	for range ticker.C {
		if v, err := read(); err != nil {
			onError(err)
		} else {
			onResult(v)
		}
		ticker.Reset(time.Duration(float64(interval) * (1 + jitter*(rand.Float64()*2-1))))
	}
}
