package client

import (
	"math/rand/v2"
	"time"
)

// backoff doubles from min up to max, with ±20% jitter.
type backoff struct {
	min, max time.Duration
	cur      time.Duration
	r        *rand.Rand
}

func newBackoff(minD, maxD time.Duration, r *rand.Rand) *backoff {
	return &backoff{min: minD, max: maxD, r: r}
}

// Next returns the next delay.
func (b *backoff) Next() time.Duration {
	if b.cur == 0 {
		b.cur = b.min
	} else {
		b.cur = min(b.cur*2, b.max)
	}
	jitter := 0.8 + 0.4*b.r.Float64()
	return time.Duration(float64(b.cur) * jitter)
}

// Reset starts the sequence again from min.
func (b *backoff) Reset() { b.cur = 0 }
