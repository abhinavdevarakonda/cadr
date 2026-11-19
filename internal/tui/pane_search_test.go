package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/abhinavdevarakonda/cadr/internal/frameworks"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;]*[a-zA-Z]")

// stripAnsi removes SGR colour codes so tests can assert on the plain glyphs.
func stripAnsi(s string) string { return ansiEscape.ReplaceAllString(s, "") }

// stylesEmitColor reports whether lipgloss can emit colour in this
// environment (test runs have no TTY, where styles render as plain text).
func stylesEmitColor() bool { return panelTitleFocus.Render("x") != "x" }

func TestPanelTitleSitsInTheBorder(t *testing.T) {
	for _, focused := range []bool{true, false} {
		row := panelTitle("[1]-Structure", focused, 20)
		if w := lipglossWidth(row); w != 20 {
			t.Fatalf("focused=%v: title row width = %d, want 20 (%q)", focused, w, row)
		}
		want := "┌[1]-Structure─────┐"
		if plain := stripAnsi(row); plain != want {
			t.Fatalf("focused=%v: title row = %q, want %q", focused, plain, want)
		}
		// Focus is two cues: bold + accent, never colour alone.
		if stylesEmitColor() && focused != strings.Contains(row, panelTitleFocus.Render("[1]-Structure")) {
			t.Fatalf("focused=%v: title styling does not match focus (%q)", focused, row)
		}
	}
}

func TestPanelTitleDegradesWhenTitleDoesNotFit(t *testing.T) {
	row := panelTitle("[0]-A very long panel title that cannot fit", true, 12)
	if w := lipglossWidth(row); w != 12 {
		t.Fatalf("title row width = %d, want 12", w)
	}
	plain := stripAnsi(row)
	if strings.Trim(plain, "─┌┐") != "" {
		t.Fatalf("overlong title should degrade to a plain border, got %q", plain)
	}
	if empty := panelTitle("", false, 8); lipglossWidth(empty) != 8 {
		t.Fatalf("empty title should render a plain border, got %q", empty)
	}
}

func TestPanelIsASharpBoxOfExactSize(t *testing.T) {
	out := panel("Preview", true, []string{"line one", strings.Repeat("x", 200), "line three"}, 20, 6)
	rows := strings.Split(out, "\n")
	if len(rows) != 6 {
		t.Fatalf("panel rows = %d, want 6", len(rows))
	}
	for i, row := range rows {
		if w := lipglossWidth(row); w != 20 {
			t.Fatalf("row %d width = %d, want 20: %q", i, w, stripAnsi(row))
		}
	}
	plain := stripAnsi(out)
	for _, glyph := range []string{"╭", "╮", "╰", "╯"} {
		if strings.Contains(plain, glyph) {
			t.Fatalf("panel corners must be square, found %q:\n%s", glyph, plain)
		}
	}
	if !strings.HasPrefix(rows[0], "┌") || !strings.HasSuffix(rows[0], "┐") {
		t.Fatalf("top row is not a border: %q", stripAnsi(rows[0]))
	}
	if !strings.HasPrefix(rows[5], "└") || !strings.HasSuffix(rows[5], "┘") {
		t.Fatalf("bottom row is not a border: %q", stripAnsi(rows[5]))
	}
	for i := 1; i <= 4; i++ {
		line := stripAnsi(rows[i])
		if !strings.HasPrefix(line, "│ ") || !strings.HasSuffix(line, "│") {
			t.Fatalf("row %d is not padded inside the borders: %q", i, line)
		}
	}
	// Long content is clipped, never wrapped into extra rows.
	if strings.Contains(stripAnsi(rows[2]), "xxxxxxxxxxxxxxxxxxxxxxx") {
		t.Fatalf("long content escaped the panel: %q", stripAnsi(rows[2]))
	}
}

func TestStatusLinePadsToWidth(t *testing.T) {
	line := statusLine("left", "LIVE", 40)
	if w := lipglossWidth(line); w != 40 {
		t.Fatalf("status line width = %d, want 40 (%q)", w, line)
	}
	plain := stripAnsi(line)
	if !strings.HasPrefix(plain, " left") {
		t.Fatalf("left content should be flush left with one cell of padding: %q", plain)
	}
	if !strings.HasSuffix(plain, "LIVE ") {
		t.Fatalf("right content should be flush right: %q", plain)
	}
	// Too narrow for both halves: the left half survives, clipped to width.
	tight := statusLine(strings.Repeat("a", 40), "LIVE", 20)
	if w := lipglossWidth(tight); w > 20 {
		t.Fatalf("narrow status line overflowed: %d (%q)", w, tight)
	}
}

func TestLogViewFillsTerminalHeight(t *testing.T) {
	l := &logView{follow: true}
	view := l.view("proj", nil, 90, 24)
	lines := strings.Split(view, "\n")
	if len(lines) != 24 {
		t.Fatalf("log view height = %d, want 24", len(lines))
	}
	for i, row := range lines {
		if w := lipglossWidth(row); w != 90 {
			t.Fatalf("row %d width = %d, want 90 (%q)", i, w, stripAnsi(row))
		}
	}
	if l.visibleRows(24) != 18 {
		t.Fatalf("visibleRows(24) = %d, want 18", l.visibleRows(24))
	}
}

func TestLogViewTopBarShowsProjectAndRunCommand(t *testing.T) {
	l := &logView{follow: true}
	l.runCmd = "cadr run python3 app.py"
	live := true
	view := stripAnsi(l.view("proj", &live, 120, 20))
	first := strings.Split(view, "\n")[1]
	if !strings.HasPrefix(strings.TrimPrefix(first, "│ "), "proj") {
		t.Fatalf("the identity row should lead with the project name: %q", first)
	}
	if !strings.Contains(first, "cadr run python3 app.py") {
		t.Fatalf("the identity row should show the run command: %q", first)
	}
	if !strings.Contains(first, "● live") {
		t.Fatalf("the identity row should carry the live dot when a probe exists: %q", first)
	}
	if strings.Contains(view, "project:") {
		t.Fatalf("the old `project:` prefix must be gone:\n%s", view)
	}

	// the run command is picked up from the log's first line while tailing
	l2 := &logView{path: writeTempLog(t, "$ cadr run node server.js\nGET /x 200\n"), follow: true}
	l2.tail()
	if l2.runCmd != "cadr run node server.js" {
		t.Fatalf("tail should extract the run command, got %q", l2.runCmd)
	}
	view = l2.view("proj", nil, 120, 20)
	if !strings.Contains(view, "cadr run node server.js") {
		t.Fatalf("top bar should show the extracted run command:\n%s", view)
	}
}

// The identity row is name · counts · live · extra, in that order. Counts and
// the live dot are the state: they survive every width, while the name clips
// and the extra segment (languages or the api URL) goes first.
func TestIdentityLineSegmentOrder(t *testing.T) {
	live := true
	got := stripAnsi(identityLine(identityInfo{
		Name:   "proj",
		Counts: "210 fn",
		Live:   &live,
		Extra:  "go, js, py",
	}, 80))
	if want := "proj · 210 fn · ● live · go, js, py"; got != want {
		t.Fatalf("identity line = %q, want %q", got, want)
	}
}

func TestIdentityLineKeepsStateAndClipsFlexibleSegments(t *testing.T) {
	live := true
	info := identityInfo{
		Name:   "library-management-system",
		Counts: "210 fn",
		Live:   &live,
		Extra:  "go, js, py, ts, rb, rs, java",
	}
	got := stripAnsi(identityLine(info, 40))
	if w := lipglossWidth(got); w > 40 {
		t.Fatalf("identity line is %d cells, want <= 40: %q", w, got)
	}
	for _, want := range []string{"210 fn", "● live", "…"} {
		if !strings.Contains(got, want) {
			t.Fatalf("identity line missing %q: %q", want, got)
		}
	}
	if strings.Contains(got, "java") {
		t.Fatalf("the languages must clip before the name and the state: %q", got)
	}
	if !strings.HasPrefix(got, "library-man") {
		t.Fatalf("the identity row must lead with the project name: %q", got)
	}
}

func TestIdentityLineKeepsLiveAndCountsAtTwentyCells(t *testing.T) {
	live := true
	got := stripAnsi(identityLine(identityInfo{Name: "proj", Counts: "210 fn", Live: &live, Extra: "go"}, 20))
	for _, want := range []string{"210 fn", "● live"} {
		if !strings.Contains(got, want) {
			t.Fatalf("20 cells must keep %q: %q", want, got)
		}
	}
	if w := lipglossWidth(got); w != 20 {
		t.Fatalf("identity line should fill exactly 20 cells, got %d: %q", w, got)
	}
}

func TestIdentityLineLiveStatesAndNoSignal(t *testing.T) {
	for _, c := range []struct {
		live bool
		want string
	}{
		{true, "● live"},
		{false, "○ offline"},
	} {
		live := c.live
		got := stripAnsi(identityLine(identityInfo{Name: "proj", Live: &live}, 60))
		if !strings.Contains(got, c.want) {
			t.Fatalf("live=%v: want %q in %q", c.live, c.want, got)
		}
	}
	got := stripAnsi(identityLine(identityInfo{Name: "proj", Counts: "9 ep"}, 60))
	if got != "proj · 9 ep" {
		t.Fatalf("no probe should mean no dot and no word: %q", got)
	}
}

func TestIdentityLineDropsExtraBeforeClippingState(t *testing.T) {
	live := false
	// 6 + 3 + 9 = 18 cells of state; 6 cells of room left for the extra is the
	// floor, so a shorter remainder drops the segment instead of truncating it
	// down to a stub.
	got := stripAnsi(identityLine(identityInfo{Name: "proj", Counts: "9 ep", Live: &live, Extra: "http://localhost:8080"}, 24))
	if strings.Contains(got, "http") {
		t.Fatalf("a stub URL is noise; drop the extra instead: %q", got)
	}
	if !strings.Contains(got, "proj") || !strings.Contains(got, "○ offline") {
		t.Fatalf("name and state must survive: %q", got)
	}
}

func TestLogViewLongLineDoesNotBreakBorder(t *testing.T) {
	l := &logView{follow: true, runCmd: "cadr run python3 app.py"}
	l.lines = []string{strings.Repeat("[GIN-debug] GET /api/v1/queue/status ", 8), "short line"}
	view := l.view("proj", nil, 100, 20)
	for i, row := range strings.Split(view, "\n") {
		if w := lipglossWidth(row); w != 100 {
			t.Fatalf("long log line broke the border: row %d width = %d, want 100:\n%q", i, w, row)
		}
	}
}

func writeTempLog(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "server.log")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func lipglossWidth(s string) int {
	return lipgloss.Width(s)
}

func TestAPIListSearchEscapeRestoresFullList(t *testing.T) {
	m := APIModel{
		endpoints: []frameworks.Endpoint{
			{Method: "GET", Path: "/api/v1/users", Framework: "gin"},
			{Method: "POST", Path: "/api/v1/orders", Framework: "gin"},
			{Method: "GET", Path: "/api/v1/users/:id", Framework: "gin"},
		},
		filtered:  nil,
		apiConfig: APIConfig{GinURL: "http://localhost:8080"},
	}
	m.filtered = m.endpoints

	type step struct {
		key rune
	}
	steps := []step{{key: '/'}, {key: 'o'}, {key: 'r'}}
	for _, s := range steps {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{s.key}}
		res, _ := m.Update(msg)
		m = res.(APIModel)
	}
	if !m.searchActive {
		t.Fatal("search should be active after / + typing")
	}
	if len(m.filtered) != 1 || m.filtered[0].Path != "/api/v1/orders" {
		t.Fatalf("typing 'or' should live-filter to orders, got %+v", m.filtered)
	}

	// esc returns to the full list, keeping the highlight on the match
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = res.(APIModel)
	if m.searchActive {
		t.Fatal("esc should leave search mode")
	}
	if len(m.filtered) != 3 {
		t.Fatalf("esc should restore the full list, got %d endpoints", len(m.filtered))
	}
	if m.selectedIdx != 1 || m.filtered[m.selectedIdx].Path != "/api/v1/orders" {
		t.Fatalf("esc should keep the highlight on the found endpoint, got idx %d", m.selectedIdx)
	}
}

func TestAPINextSearchMatchWraps(t *testing.T) {
	users := frameworks.Endpoint{Method: "GET", Path: "/users", Framework: "gin"}
	orders := frameworks.Endpoint{Method: "GET", Path: "/orders", Framework: "gin"}
	m := APIModel{
		endpoints: []frameworks.Endpoint{users, orders, {Method: "GET", Path: "/users/:id", Framework: "gin"}},
		filtered:  nil,
	}
	m.filtered = m.endpoints
	m.searchVal = "users"

	// from idx 0 → next users match is idx 2, then wraps to 0
	m.nextSearchMatch()
	if m.selectedIdx != 2 {
		t.Fatalf("first n should land on /users/:id (idx 2), got %d", m.selectedIdx)
	}
	m.nextSearchMatch()
	if m.selectedIdx != 0 {
		t.Fatalf("second n should wrap to idx 0, got %d", m.selectedIdx)
	}

	// the external section has its own cursor
	m.activeSection = 1
	m.externalEndpoints = []frameworks.Endpoint{{Method: "GET", Path: "http://x/users/all"}}
	m.filteredExternal = m.externalEndpoints
	m.selectedExternalIdx = 0
	m.nextSearchMatch()
	if m.selectedExternalIdx != 0 {
		t.Fatalf("external n should stay on the only match, got %d", m.selectedExternalIdx)
	}
}

func TestMainNextMatchTree(t *testing.T) {
	m := newTestModel(t)
	m.items = []TreeItem{
		{ID: "fn.main", Name: "main", Type: graph.FunctionNode},
		{ID: "fn.helper", Name: "helper", Type: graph.FunctionNode},
		{ID: "fn.collectIDs", Name: "collectIDs", Type: graph.FunctionNode},
		{ID: "fn.other", Name: "other", Type: graph.FunctionNode},
	}
	m.selected = 0
	m.searchText = "collectIDs"

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	got := res.(Model)
	if got.selected != 2 {
		t.Fatalf("n should jump to collectIDs (idx 2), got %d", got.selected)
	}

	// wrap around: from the last item back to the first match
	got.selected = 3
	got.searchText = "main"
	res, _ = got.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	got = res.(Model)
	if got.selected != 0 {
		t.Fatalf("n should wrap to main (idx 0), got %d", got.selected)
	}

	// no query: no-op
	got.searchText = ""
	before := got.selected
	res, _ = got.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	got = res.(Model)
	if got.selected != before {
		t.Fatal("n without a query must not move the selection")
	}
}

func TestMainNextMatchFlow(t *testing.T) {
	m := newTestModel(t)
	m.rightMode = ModeFlow
	m.focus = 1
	m.history = []tracer.Event{
		{Name: "ReapGames", Ev: tracer.EvEnter, Ctx: "1", Span: 1, TS: 0},
		{Name: "collectIDs", Ev: tracer.EvEnter, Ctx: "1", Span: 2, TS: 1},
		{Name: "other", Ev: tracer.EvEnter, Ctx: "1", Span: 3, TS: 2},
		{Name: "collectIDs", Ev: tracer.EvEnter, Ctx: "1", Span: 4, TS: 3},
	}
	m.searchText = "collectIDs"

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	got := res.(Model)
	if got.playhead != 1 {
		t.Fatalf("n should move the playhead to the first collectIDs (1), got %d", got.playhead)
	}
	if got.isLive {
		t.Fatal("searching flow history should pause live follow")
	}

	res, _ = got.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	got = res.(Model)
	if got.playhead != 3 {
		t.Fatalf("second n should reach the second collectIDs (3), got %d", got.playhead)
	}
}
