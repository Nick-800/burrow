package server

import "testing"

func TestSubdomainFromHost(t *testing.T) {
	const domain = "burrow.localhost"
	cases := []struct {
		host        string
		sub         string
		apex, valid bool
	}{
		{"myapp.burrow.localhost", "myapp", false, true},
		{"MyApp.burrow.localhost:8080", "myapp", false, true},
		{"myapp.burrow.localhost.", "myapp", false, true},
		{"burrow.localhost", "", true, true},
		{"burrow.localhost:8080", "", true, true},
		{"a.b.burrow.localhost", "", false, false},
		{"evil.com", "", false, false},
		{"xburrow.localhost", "", false, false},
		{"[::1]:8080", "", false, false},
	}
	for _, c := range cases {
		sub, apex, ok := subdomainFromHost(c.host, domain)
		if sub != c.sub || apex != c.apex || ok != c.valid {
			t.Errorf("subdomainFromHost(%q) = (%q, %v, %v), want (%q, %v, %v)",
				c.host, sub, apex, ok, c.sub, c.apex, c.valid)
		}
	}
}
