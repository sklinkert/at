package igmarkets

import (
	"context"
	"math/rand"
	"time"
)

const (
	retryInitialInterval = 500 * time.Millisecond
	retryMaxInterval     = 10 * time.Second
	retryMultiplier      = 1.5
	retryJitter          = 0.5
)

// retryWithBackoff runs operation until it succeeds or ctx is done.
// notify is called with the error and the wait time before each retry.
func retryWithBackoff(ctx context.Context, operation func() error, notify func(error, time.Duration)) error {
	interval := retryInitialInterval
	for {
		err := operation()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		wait := time.Duration(float64(interval) * (1 - retryJitter + 2*retryJitter*rand.Float64()))
		interval = min(time.Duration(float64(interval)*retryMultiplier), retryMaxInterval)
		notify(err, wait)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
