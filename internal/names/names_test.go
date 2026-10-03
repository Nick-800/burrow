package names

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	cases := []struct {
		in   string
		want error
	}{
		{"ab", ErrInvalid},
		{"abc", nil},
		{strings.Repeat("a", 32), nil},
		{strings.Repeat("a", 33), ErrInvalid},
		{"-abc", ErrInvalid},
		{"abc-", ErrInvalid},
		{"my-app-2", nil},
		{"my_app", ErrInvalid},
		{"MyApp", ErrInvalid}, // callers Normalize first
		{"www", ErrReserved},
		{Normalize(" API "), ErrReserved},
	}
	for _, c := range cases {
		if err := Validate(c.in); !errors.Is(err, c.want) {
			t.Errorf("Validate(%q) = %v, want %v", c.in, err, c.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	if got := Normalize("  MyApp "); got != "myapp" {
		t.Fatalf("Normalize = %q", got)
	}
}

func TestRandomIsValid(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	seen := map[string]bool{}
	for range 1000 {
		n := Random(r)
		if err := Validate(n); err != nil {
			t.Fatalf("Random() = %q invalid: %v", n, err)
		}
		if strings.Count(n, "-") != 2 {
			t.Fatalf("Random() = %q, want adjective-animal-NN", n)
		}
		seen[n] = true
	}
	if len(seen) < 900 {
		t.Fatalf("only %d distinct names in 1000", len(seen))
	}
}
