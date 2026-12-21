package tui

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// A sheet is a read-only dialog's text: lines, highlight marks over byte
// ranges, and regions colored as GraphQL or JSON by the editor's tokenizer.
// The profile's veloql_set_sheet shows it in a Neovim document, so find,
// selection and copy work as in any read-only pane.
type sheet struct {
	lines   []string
	marks   []sheetMark
	regions []sheetRegion
}

// sheetMark colors bytes [Col, End) of row Row with Group, one of the
// profile's VeloqlSheet groups.
type sheetMark struct {
	Row   int    `msgpack:"row"`
	Col   int    `msgpack:"col"`
	End   int    `msgpack:"end_col"`
	Group string `msgpack:"group"`
}

// sheetRegion colors rows [First, Last] as Language (graphql or json).
type sheetRegion struct {
	First    int    `msgpack:"first"`
	Last     int    `msgpack:"last"`
	Language string `msgpack:"language"`
}

// sheetSpan is a run of a line and its group ("" for plain text).
type sheetSpan struct{ text, group string }

const (
	sheetHeading = "VeloqlSheetHeading"
	sheetLabel   = "VeloqlSheetLabel"
	sheetGood    = "VeloqlSheetGood"
	sheetBad     = "VeloqlSheetBad"
	sheetWarn    = "VeloqlSheetWarn"
)

// add appends a line made of spans, marking each span with a group.
func (s *sheet) add(spans ...sheetSpan) {
	row, col := len(s.lines), 0
	var b strings.Builder
	for _, span := range spans {
		b.WriteString(span.text)
		if span.group != "" && span.text != "" {
			s.marks = append(s.marks, sheetMark{row, col, col + len(span.text), span.group})
		}
		col += len(span.text)
	}
	s.lines = append(s.lines, b.String())
}

func (s *sheet) blank() { s.lines = append(s.lines, "") }

// fields appends label/value rows with the values in one column, three
// cells after the longest label.
func (s *sheet) fields(pairs [][2]string) {
	width := 0
	for _, p := range pairs {
		width = max(width, lipgloss.Width(p[0]))
	}
	for _, p := range pairs {
		s.add(sheetSpan{p[0], sheetLabel}, sheetSpan{strings.Repeat(" ", width-lipgloss.Width(p[0])+3) + p[1], ""})
	}
}

func (s *sheet) text() string { return strings.Join(s.lines, "\n") }

// statusGroup colors an HTTP status by its class: success, client or server
// error, or plain for anything else.
func statusGroup(status string) string {
	switch {
	case strings.HasPrefix(status, "2"):
		return sheetGood
	case strings.HasPrefix(status, "4"), strings.HasPrefix(status, "5"), status == "Failed", status == "Timed out":
		return sheetBad
	}
	return ""
}

// sheetTime is a time as people read it, in local time: "Today 14:35:58",
// "Mon 30 Nov 14:35:58", or with the year when it is not this year's.
func sheetTime(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	switch {
	case t.Year() == now.Year() && t.YearDay() == now.YearDay():
		return "Today " + t.Format("15:04:05")
	case t.Year() == now.Year() && t.YearDay() == now.YearDay()-1:
		return "Yesterday " + t.Format("15:04:05")
	case t.Year() == now.Year():
		return t.Format("Mon 2 Jan 15:04:05")
	}
	return t.Format("2 Jan 2006 15:04:05")
}

// groupDigits writes n with thousands separators, as 7,110.
func groupDigits(n int64) string {
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}

// responseDetailsSheet is Response details: the outcome first, as the
// status bar shows it with the full status, then when it completed, the
// body, and the stored response headers. A failed or cancelled attempt
// comes first, with its message, above the last complete response.
func (r *requestLayout) responseDetailsSheet() *sheet {
	s := &sheet{}
	snapshot := r.responseSnapshot
	if !r.responseAvailable {
		snapshot = nil
	}
	summary := r.responseSummary()
	if snapshot == nil || summary != r.responseStatus {
		group := ""
		if r.responsePhase == attemptFailed || r.responsePhase == attemptCancelled {
			group = sheetBad
		}
		s.add(sheetSpan{summary, group})
		for _, message := range []string{r.responseErr, r.responseLoadErr} {
			if message != "" && (message != r.responseLoadErr || r.responseLoadErr != r.responseErr) {
				s.blank()
				for _, line := range strings.Split(message, "\n") {
					s.add(sheetSpan{line, ""})
				}
			}
		}
		if r.responseLoadErr != "" || strings.HasPrefix(r.responseErr, responseLoadErrorPrefix) {
			s.blank()
			s.add(sheetSpan{"Switch JSON/HTTP or reopen this tab to retry loading the committed response.", sheetLabel})
		}
		if snapshot == nil {
			if summary == "Not sent" {
				s.blank()
				s.add(sheetSpan{"Send a request to see its status, timing and headers here.", sheetLabel})
			}
			return s
		}
		s.blank()
		s.add(sheetSpan{"Last complete response", sheetHeading})
	}
	errors := sheetSpan{"No GraphQL errors", sheetLabel}
	switch {
	case snapshot.GraphQLErrorCount == 1:
		errors = sheetSpan{"1 GraphQL error", sheetWarn}
	case snapshot.GraphQLErrorCount > 1:
		errors = sheetSpan{strconv.Itoa(snapshot.GraphQLErrorCount) + " GraphQL errors", sheetWarn}
	case snapshot.GraphQLErrors:
		errors = sheetSpan{"GraphQL errors", sheetWarn}
	}
	s.add(sheetSpan{snapshot.Status, statusGroup(snapshot.Status)}, sheetSpan{" · " + formatElapsed(snapshot.Duration) + " · " + formatBytes(snapshot.BodyBytes) + " · ", ""}, errors)
	s.blank()
	body := groupDigits(snapshot.BodyBytes) + " bytes, JSON"
	if snapshot.Raw {
		body = groupDigits(snapshot.BodyBytes) + " bytes, as received (not JSON)"
	}
	s.fields([][2]string{{"Completed", sheetTime(snapshot.Completed, time.Now())}, {"Body", body}})
	var headers [][2]string
	for _, line := range snapshot.Head {
		if name, value, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, "HTTP/") {
			headers = append(headers, [2]string{strings.TrimSpace(name), strings.TrimSpace(value)})
		}
	}
	if len(headers) > 0 {
		s.blank()
		s.add(sheetSpan{"Response headers", sheetHeading})
		s.fields(headers)
	}
	return s
}

// resolvedRequestSheet is Resolved request, in the request's own order:
// method and URL, headers by name, the variables as indented JSON and the
// query as GraphQL, both colored as code.
func resolvedRequestSheet(method, endpoint, operation, query, variables string, headers map[string]string) *sheet {
	s := &sheet{}
	s.add(sheetSpan{method, sheetHeading}, sheetSpan{"   " + endpoint, ""})
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := make([][2]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, [2]string{name, headers[name]})
	}
	if len(pairs) > 0 {
		s.blank()
		s.add(sheetSpan{"Headers", sheetHeading})
		s.fields(pairs)
	}
	var indented bytes.Buffer
	if json.Indent(&indented, []byte(variables), "", "  ") != nil {
		indented.Reset()
		indented.WriteString(variables)
	}
	if text := strings.TrimSpace(indented.String()); text != "" {
		s.blank()
		s.add(sheetSpan{"Variables", sheetHeading})
		s.code("json", text)
	}
	s.blank()
	if operation != "" {
		s.add(sheetSpan{"Query", sheetHeading}, sheetSpan{" · " + operation, sheetLabel})
	} else {
		s.add(sheetSpan{"Query", sheetHeading})
	}
	s.code("graphql", strings.TrimRight(query, "\n"))
	return s
}

// code appends text as a region the editor's tokenizer colors.
func (s *sheet) code(language, text string) {
	first := len(s.lines)
	s.lines = append(s.lines, strings.Split(text, "\n")...)
	s.regions = append(s.regions, sheetRegion{first, len(s.lines) - 1, language})
}

// table appends rows of cells in columns three cells apart, each as wide as
// its widest cell; the last column is not padded.
func (s *sheet) table(rows [][]sheetSpan) {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], lipgloss.Width(cell.text))
		}
	}
	for _, row := range rows {
		var spans []sheetSpan
		for i, cell := range row {
			spans = append(spans, cell)
			if i < len(row)-1 {
				spans = append(spans, sheetSpan{strings.Repeat(" ", widths[i]-lipgloss.Width(cell.text)+3), ""})
			}
		}
		s.add(spans...)
	}
}
