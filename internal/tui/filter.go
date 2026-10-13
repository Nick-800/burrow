package tui

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/Nick-800/burrow/internal/inspect"
)

var (
	methods     = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}
	statusExact = regexp.MustCompile(`^[1-5][0-9][0-9]$`)
	statusClass = regexp.MustCompile(`^[1-5]xx$`)
)

// filter is a parsed filter query: every token must match.
type filter struct{ tokens []string }

func parseFilter(q string) filter {
	return filter{tokens: strings.Fields(q)}
}

func (f filter) match(ex inspect.Exchange) bool {
	for _, tok := range f.tokens {
		up, low := strings.ToUpper(tok), strings.ToLower(tok)
		switch {
		case methods[up]:
			if ex.Method != up {
				return false
			}
		case statusExact.MatchString(tok):
			if n, _ := strconv.Atoi(tok); !ex.Done || ex.Status != n {
				return false
			}
		case statusClass.MatchString(low):
			if !ex.Done || ex.Status/100 != int(low[0]-'0') {
				return false
			}
		default:
			if !strings.Contains(strings.ToLower(ex.URL), low) {
				return false
			}
		}
	}
	return true
}
