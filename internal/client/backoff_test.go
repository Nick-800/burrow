package client

import (
	"math/rand/v2"
	"testing"
	"time"
)

func TestBackoffSequence(t *testing.T) {
	b := newBackoff(500*time.Millisecond, 30*time.Second, rand.New(rand.NewPCG(1, 2)))
	want := []float64{0.5, 1, 2, 4, 8, 16, 30, 30, 30}
	for i, w := range want {
		got := b.Next().Seconds()
		if got < w*0.8-1e-9 || got > w*1.2+1e-9 {
			t.Fatalf("step %d: %.3fs not within ±20%% of %.1fs", i, got, w)
		}
	}
	b.Reset()
	if got := b.Next().Seconds(); got < 0.4 || got > 0.6 {
		t.Fatalf("after Reset: %.3fs, want ~0.5s", got)
	}
}
