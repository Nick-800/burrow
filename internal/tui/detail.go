package tui

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Nick-800/burrow/internal/inspect"
)

type tab int

const (
	tabRequest tab = iota
	tabResponse
)

type detailState struct {
	id     int
	ex     inspect.Exchange
	tab    tab
	scroll int
}

func headerLines(h http.Header) []string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		for _, v := range h[k] {
			out = append(out, styleKey.Render(k)+": "+sanitize(v))
		}
	}
	return out
}

// detailContent is the scrollable body of the detail view for the active tab.
func (m Model) detailContent() []string {
	ex, w := m.detail.ex, max(20, m.width-2)
	var lines []string
	if m.detail.tab == tabRequest {
		proto := ex.Proto
		if proto == "" {
			proto = "HTTP/1.1"
		}
		lines = append(lines, styleSelected.Render(fmt.Sprintf("%s %s %s", ex.Method, sanitize(ex.URL), proto)))
		if ex.Host != "" {
			lines = append(lines, styleKey.Render("Host")+": "+sanitize(ex.Host))
		}
		lines = append(lines, headerLines(ex.ReqHeader)...)
		lines = append(lines, "")
		lines = append(lines, strings.Split(renderBody(ex.ReqHeader, ex.ReqBody, ex.ReqTruncated, ex.ReqBodySize, w), "\n")...)
		return lines
	}
	if !ex.Done {
		return []string{styleDim.Render("waiting for the response…")}
	}
	summary := statusStyle(ex.Status).Render(fmt.Sprintf("%d %s", ex.Status, http.StatusText(ex.Status))) +
		styleDim.Render(fmt.Sprintf(" · %s · %s", fmtDuration(ex.Duration), fmtSize(ex.RespBodySize)))
	lines = append(lines, summary)
	if ex.Err != "" {
		lines = append(lines, styleBad.Render("burrow: "+ex.Err))
	}
	lines = append(lines, headerLines(ex.RespHeader)...)
	lines = append(lines, "")
	if ex.Upgraded {
		return append(lines, styleDim.Render("(switched protocols; frames aren't captured)"))
	}
	return append(lines, strings.Split(renderBody(ex.RespHeader, ex.RespBody, ex.RespTruncated, ex.RespBodySize, w), "\n")...)
}

func (m Model) detailHeight() int { return max(1, m.height-5) }

func (m Model) maxScroll() int {
	return max(0, len(m.detailContent())-m.detailHeight())
}

func (m Model) detailView() string {
	tabs := []string{" Request ", " Response "}
	for i := range tabs {
		if tab(i) == m.detail.tab {
			tabs[i] = styleBrand.Reverse(true).Render(tabs[i])
		} else {
			tabs[i] = styleDim.Render(tabs[i])
		}
	}
	lines := []string{m.header(), tabs[0] + " " + tabs[1] + styleDim.Render(fmt.Sprintf("   #%d", m.detail.id)), m.rule()}
	content := m.detailContent()
	n := m.detailHeight()
	start := min(m.detail.scroll, max(0, len(content)-n))
	for i := start; i < len(content) && i < start+n; i++ {
		lines = append(lines, " "+content[i])
	}
	for len(lines) < n+3 {
		lines = append(lines, "")
	}
	lines = append(lines, m.rule(), m.helpLine(detailHelp))
	return strings.Join(lines, "\n")
}

var detailHelp = [][2]string{
	{"tab", "request/response"},
	{"j/k", "scroll"},
	{"r", "replay"},
	{"e", "edit & resend"},
	{"c", "copy curl"},
	{"esc", "back"},
}
