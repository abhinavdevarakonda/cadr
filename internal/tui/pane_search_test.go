package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/abhinavdevarakonda/cadr/internal/frameworks"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	tea "github.com/charmbracelet/bubbletea"
)

func TestPaneBoxDimensions(t *testing.T) {
	content := []string{"alpha", "beta"}
	box := paneBox("Title", true, content, 20, 7)
	lines := strings.Split(box, "\n")
	if len(lines) != 7 {
		t.Fatalf("box height = %d rows, want 7:\n%s", len(lines), box)
	}
	for i, l := range lines {
		if w := lipglossWidth(l); w != 20 {
			t.Fatalf("row %d width = %d, want 20 (%q)", i, w, l)
		}
	}
	if !strings.HasPrefix(lines[0], "╭── ") || !strings.Contains(lines[0], "Title") {
		t.Fatalf("top border missing the title chip: %q", lines[0])
	}
	// full box: body rows have side borders, one breathing row under the chip
	for i := 1; i <= 4; i++ {
		if !strings.HasPrefix(lines[i], "│") || !strings.HasSuffix(lines[i], "│") {
			t.Fatalf("row %d missing side borders: %q", i, lines[i])
		}
	}
	if strings.TrimSpace(strings.Trim(lines[1], "│")) != "" {
		t.Fatalf("row under the chip should be a breathing row, got %q", lines[1])
	}
	if !strings.Contains(lines[2], "alpha") || !strings.Contains(lines[3], "beta") {
		t.Fatalf("content rows missing: %q / %q", lines[2], lines[3])
	}
	if !strings.HasPrefix(lines[6], "╰") {
		t.Fatalf("bottom border missing: %q", lines[6])
	}
}

func TestPaneBoxClipsLongLines(t *testing.T) {
	box := paneBox("T", false, []string{strings.Repeat("x", 100)}, 20, 4)
	for _, l := range strings.Split(box, "\n") {
		if w := lipglossWidth(l); w != 20 {
			t.Fatalf("row width = %d, want 20 (%q)", w, l)
		}
	}
}

func TestLogViewTopBarShowsProjectAndRunCommand(t *testing.T) {
	l := &logView{follow: true}
	l.runCmd = "cadr run python3 app.py"
	view := l.view("proj", 120, 20)
	if !strings.Contains(view, "project: proj") {
		t.Fatalf("top bar should name the project, got:\n%s", view)
	}
	if !strings.Contains(view, "cadr run python3 app.py") {
		t.Fatalf("top bar should show the run command, got:\n%s", view)
	}

	// the run command is picked up from the log's first line while tailing
	l2 := &logView{path: writeTempLog(t, "$ cadr run node server.js\nGET /x 200\n"), follow: true}
	l2.tail()
	if l2.runCmd != "cadr run node server.js" {
		t.Fatalf("tail should extract the run command, got %q", l2.runCmd)
	}
	view = l2.view("proj", 120, 20)
	if !strings.Contains(view, "cadr run node server.js") {
		t.Fatalf("top bar should show the extracted run command:\n%s", view)
	}
}

func TestLogViewLongLineDoesNotBreakBorder(t *testing.T) {
	l := &logView{follow: true, runCmd: "cadr run python3 app.py"}
	l.lines = []string{strings.Repeat("[GIN-debug] GET /api/v1/queue/status ", 8), "short line"}
	view := l.view("proj", 100, 20)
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
