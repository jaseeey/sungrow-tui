package poller

import (
	"math/rand"
	"time"
)

type ReadFunc[T any] func() (T, error)

type OnResult[T any] func(T)

type OnError func(error)

// Run polls readFn at interval with ±10% jitter until stop channel is closed.
func Run[T any](stop <-chan struct{}, interval time.Duration, readFn ReadFunc[T], onResult OnResult[T], onError OnError) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			v, err := readFn()
			if err != nil {
				if onError != nil {
					onError(err)
				}
				// Backoff lightly by jittering next tick
				j := 1 + (0.1 * (rand.Float64()*2 - 1))
				next := time.Duration(float64(interval) * j)
				ticker.Reset(next)
				continue
			}
			if onResult != nil {
				onResult(v)
			}
			// Normal jittered schedule
			j := 1 + (0.1 * (rand.Float64()*2 - 1))
			next := time.Duration(float64(interval) * j)
			ticker.Reset(next)
		}
	}
}
