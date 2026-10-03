package server

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTestRegistry() (*Registry, *fakeClock) {
	clk := &fakeClock{t: time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)}
	return NewRegistry(clk.Now, 60*time.Second, 5), clk
}

func tun(token, sub string) *Tunnel { return &Tunnel{Token: token, Subdomain: sub} }

func TestClaimFree(t *testing.T) {
	r, _ := newTestRegistry()
	a := tun("t1", "myapp")
	if old, err := r.Claim(a, ""); err != nil || old != nil {
		t.Fatalf("claim = %v, %v", old, err)
	}
	if a.ID == "" {
		t.Fatal("claim should assign an ID")
	}
	got, st := r.Lookup("myapp")
	if got != a || st != StateLive {
		t.Fatalf("lookup = %v, %v", got, st)
	}
}

func TestClaimTakenOtherToken(t *testing.T) {
	r, _ := newTestRegistry()
	_, _ = r.Claim(tun("t1", "myapp"), "")
	if _, err := r.Claim(tun("t2", "myapp"), ""); !errors.Is(err, ErrTaken) {
		t.Fatalf("err = %v, want ErrTaken", err)
	}
}

func TestClaimSameTokenReplacesLive(t *testing.T) {
	r, _ := newTestRegistry()
	a, b := tun("t1", "myapp"), tun("t1", "myapp")
	_, _ = r.Claim(a, "")
	old, err := r.Claim(b, "")
	if err != nil || old != a {
		t.Fatalf("claim = %v, %v; want old=a", old, err)
	}
	if got, _ := r.Lookup("myapp"); got != b {
		t.Fatal("lookup should return the new tunnel")
	}
}

func TestReleaseGraceThenExpire(t *testing.T) {
	r, clk := newTestRegistry()
	a := tun("t1", "myapp")
	_, _ = r.Claim(a, "")
	r.Release(a)
	clk.Add(59 * time.Second)
	if _, st := r.Lookup("myapp"); st != StateGrace {
		t.Fatalf("state at +59s = %v, want grace", st)
	}
	clk.Add(2 * time.Second)
	r.Sweep()
	if _, st := r.Lookup("myapp"); st != StateNone {
		t.Fatalf("state at +61s = %v, want none", st)
	}
}

func TestGraceBlocksOtherToken(t *testing.T) {
	r, _ := newTestRegistry()
	a := tun("t1", "myapp")
	_, _ = r.Claim(a, "")
	r.Release(a)
	if _, err := r.Claim(tun("t2", "myapp"), ""); !errors.Is(err, ErrTaken) {
		t.Fatalf("err = %v, want ErrTaken", err)
	}
}

func TestGraceSameTokenReclaims(t *testing.T) {
	r, _ := newTestRegistry()
	a, b := tun("t1", "myapp"), tun("t1", "myapp")
	_, _ = r.Claim(a, "")
	r.Release(a)
	old, err := r.Claim(b, "")
	if err != nil || old != nil {
		t.Fatalf("claim = %v, %v; grace holder is not live so nothing to replace", old, err)
	}
	if got, st := r.Lookup("myapp"); got != b || st != StateLive {
		t.Fatalf("lookup = %v, %v", got, st)
	}
}

func TestResumeByID(t *testing.T) {
	r, _ := newTestRegistry()
	a := tun("t1", "myapp")
	_, _ = r.Claim(a, "")
	r.Release(a)
	b := tun("t1", "myapp")
	if _, err := r.Claim(b, a.ID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if b.ID != a.ID {
		t.Fatalf("resumed ID = %q, want %q", b.ID, a.ID)
	}
}

func TestLimitPerToken(t *testing.T) {
	r, _ := newTestRegistry()
	for i := range 5 {
		if _, err := r.Claim(tun("t1", fmt.Sprintf("app-%d", i)), ""); err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
	}
	if _, err := r.Claim(tun("t1", "app-5"), ""); !errors.Is(err, ErrLimit) {
		t.Fatalf("6th claim err = %v, want ErrLimit", err)
	}
	if _, err := r.Claim(tun("t1", "app-0"), ""); err != nil {
		t.Fatalf("replacing own tunnel must not count twice: %v", err)
	}
	if _, err := r.Claim(tun("t2", "other"), ""); err != nil {
		t.Fatalf("other token unaffected: %v", err)
	}
}

func TestReleaseOfReplacedIsNoop(t *testing.T) {
	r, _ := newTestRegistry()
	a, b := tun("t1", "myapp"), tun("t1", "myapp")
	_, _ = r.Claim(a, "")
	_, _ = r.Claim(b, "")
	r.Release(a)
	if got, st := r.Lookup("myapp"); got != b || st != StateLive {
		t.Fatalf("lookup = %v, %v; releasing replaced tunnel must not affect b", got, st)
	}
}

func TestConcurrentClaims(t *testing.T) {
	r, _ := newTestRegistry()
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Claim(tun(fmt.Sprintf("t%d", i), "contested"), "")
			if err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("wins = %d, want exactly 1", wins)
	}
}
