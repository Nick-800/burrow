package inspect

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

var curlSkip = map[string]bool{
	"Content-Length": true, "Host": true, "Accept-Encoding": true,
	"Connection": true, "Keep-Alive": true, "Proxy-Connection": true, "Te": true,
	"Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
}

// Curl renders ex's request as a curl command against publicBase (the
// tunnel's public URL), one option per line.
func Curl(ex Exchange, publicBase string) string {
	parts := []string{"curl"}
	if ex.Method != "GET" {
		parts[0] += " -X " + quoteMethod(ex.Method)
	}
	parts[0] += " " + shellQuote(strings.TrimSuffix(publicBase, "/")+ex.URL)

	keys := make([]string, 0, len(ex.ReqHeader))
	for k := range ex.ReqHeader {
		if !curlSkip[k] && !strings.HasPrefix(k, "X-Forwarded-") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range ex.ReqHeader[k] {
			parts = append(parts, "-H "+shellQuote(k+": "+v))
		}
	}

	var comment string
	switch {
	case ex.ReqBodySize == 0:
	case ex.ReqTruncated:
		comment = fmt.Sprintf("# body truncated when captured (%d bytes) omitted", ex.ReqBodySize)
	case bytes.IndexByte(ex.ReqBody, 0) >= 0 || !utf8.Valid(ex.ReqBody):
		comment = fmt.Sprintf("# binary body (%d bytes) omitted", ex.ReqBodySize)
	default:
		parts = append(parts, "--data-binary "+ansiCQuote(ex.ReqBody))
	}
	out := strings.Join(parts, " \\\n  ")
	if comment != "" {
		out += "\n" + comment
	}
	return out
}

// shellQuote single-quotes s for POSIX shells.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ansiCQuote quotes b as a bash $'...' string so newlines and control
// characters survive a paste.
func ansiCQuote(b []byte) string {
	var sb strings.Builder
	sb.WriteString("$'")
	for _, r := range string(b) {
		switch {
		case r == '\\':
			sb.WriteString(`\\`)
		case r == '\'':
			sb.WriteString(`\'`)
		case r == '\n':
			sb.WriteString(`\n`)
		case r == '\r':
			sb.WriteString(`\r`)
		case r == '\t':
			sb.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&sb, `\x%02x`, r)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteString("'")
	return sb.String()
}

// quoteMethod leaves ordinary methods (letters only) bare and shell-quotes
// anything else: visitors choose the method, and HTTP allows ` $ | & in it.
func quoteMethod(m string) string {
	for _, r := range m {
		if (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') {
			return shellQuote(m)
		}
	}
	return m
}
