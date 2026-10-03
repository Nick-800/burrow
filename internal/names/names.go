// Package names validates and generates tunnel subdomains.
package names

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
)

var (
	// ErrInvalid means the name doesn't match [a-z0-9-]{3,32} with no
	// leading or trailing hyphen.
	ErrInvalid = errors.New("subdomain must be 3-32 characters of a-z, 0-9 and '-', not starting or ending with '-'")
	// ErrReserved means the name is held back for the server itself.
	ErrReserved = errors.New("subdomain is reserved")
)

var valid = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$`)

var reserved = map[string]bool{
	"www": true, "api": true, "admin": true, "burrow": true, "app": true,
	"mail": true, "ftp": true, "ns1": true, "ns2": true, "status": true,
}

// Normalize lowercases and trims a user-supplied name.
func Normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// Validate reports whether s may be used as a tunnel subdomain. s must
// already be normalized.
func Validate(s string) error {
	if !valid.MatchString(s) {
		return ErrInvalid
	}
	if reserved[s] {
		return ErrReserved
	}
	return nil
}

var adjectives = []string{
	"amber", "bold", "brave", "brisk", "calm", "clever", "cosy", "crisp",
	"dusty", "eager", "fancy", "fuzzy", "gentle", "giddy", "golden", "happy",
	"hazy", "jolly", "keen", "lucky", "mellow", "misty", "nimble", "proud",
	"quiet", "rapid", "rusty", "shy", "silent", "sleepy", "snowy", "spry",
	"steady", "sunny", "swift", "tidy", "tiny", "velvet", "witty", "zesty",
}

var animals = []string{
	"badger", "beaver", "bison", "crane", "dingo", "eagle", "ferret", "finch",
	"fox", "gecko", "heron", "hare", "ibis", "jackal", "koala", "lemur",
	"lynx", "marten", "mole", "moose", "newt", "ocelot", "otter", "owl",
	"panda", "puffin", "quail", "rabbit", "raven", "seal", "shrew", "sloth",
	"stoat", "tapir", "toad", "vole", "walrus", "weasel", "wombat", "yak",
}

// Random returns a name like "quiet-otter-42".
func Random(r *rand.Rand) string {
	return fmt.Sprintf("%s-%s-%d",
		adjectives[r.IntN(len(adjectives))],
		animals[r.IntN(len(animals))],
		10+r.IntN(90))
}
