package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/abhinavdevarakonda/cadr/internal/frameworks"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	tea "github.com/charmbracelet/bubbletea"
)

func newTestShell(t *testing.T) ShellModel {
	t.Helper()
	g := graph.New()
	g.Nodes["fn.main"] = &graph.Node{ID: "fn.main", Type: graph.FunctionNode, Name: "main", Path: "/p/main.go", Line: 1}
	main := NewModel(g, t.TempDir())
	api := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
	}
	shell := ShellModel{active: ScreenMain, main: main, api: api}
	shell.logs.init(shell.main.projectRoot)
	return shell
}

func keyMsg(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func updateShell(t *testing.T, m ShellModel, msg tea.Msg) ShellModel {
	t.Helper()
	res, _ := m.Update(msg)
	next, ok := res.(ShellModel)
	if !ok {
		t.Fatalf("expected ShellModel from Update, got %T", res)
	}
	return next
}

// The digits are panel keys: 1 and 2 focus a section of the same workspace page
// (and reset that section to its left tile), 0 focuses that section's content
// tile, 3 opens the logs page.
func TestShellDigitsFocusPanels(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})
	if shell.active != ScreenMain {
		t.Fatalf("expected to land on the workspace, got %d", shell.active)
	}

	shell.main.focus = 1
	shell.api.focusRight = true

	shell = updateShell(t, shell, keyMsg('2'))
	if shell.active != ScreenAPI {
		t.Fatalf("pressing 2 should focus the endpoints section, got %d", shell.active)
	}
	if shell.api.focusRight {
		t.Fatal("pressing 2 should focus the left tile of the api section")
	}
	before := shell.main.focus

	shell = updateShell(t, shell, keyMsg('1'))
	if shell.active != ScreenMain {
		t.Fatalf("pressing 1 should focus the structure section, got %d", shell.active)
	}
	if shell.main.focus != 0 {
		t.Fatalf("pressing 1 should focus the structure tile, focus=%d", before)
	}

	shell = updateShell(t, shell, keyMsg('3'))
	if shell.active != ScreenLogs {
		t.Fatalf("pressing 3 should open the logs page, got %d", shell.active)
	}

	// 0 is a no-op on the logs page: there is no [0] content tile to focus.
	shell = updateShell(t, shell, keyMsg('0'))
	if shell.active != ScreenLogs {
		t.Fatalf("pressing 0 on the logs page should stay put, got %d", shell.active)
	}

	// 1 leaves the logs page and lands back on the workspace.
	shell = updateShell(t, shell, keyMsg('1'))
	if shell.active != ScreenMain {
		t.Fatalf("pressing 1 from logs should return to the workspace, got %d", shell.active)
	}

	// 0 focuses the content tile of whichever section is active.
	shell = updateShell(t, shell, keyMsg('0'))
	if shell.main.focus != 1 {
		t.Fatalf("pressing 0 should focus the workspace content tile, focus=%d", shell.main.focus)
	}

	shell = updateShell(t, shell, keyMsg('2'))
	shell = updateShell(t, shell, keyMsg('0'))
	if shell.active != ScreenAPI {
		t.Fatalf("pressing 0 should not leave the api section, got %d", shell.active)
	}
	if !shell.api.focusRight {
		t.Fatal("pressing 0 should focus the api content tile")
	}
}

// The workspace is one page of panels: identity + [1] + [2] + [0], with the
// three columns butt against each other and only the status row full width.
func TestShellWorkspaceRendersPanels(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})
	view := stripAnsi(shell.View())

	for _, want := range []string{"┌[1]-Structure", "┌[2]-Endpoints", "┌[0]-Preview", "┌cadr", "1 structure | 2 endpoints | 3 logs"} {
		if !strings.Contains(view, want) {
			t.Fatalf("workspace missing %q:\n%s", want, view)
		}
	}

	lines := strings.Split(view, "\n")
	if len(lines) != 32 {
		t.Fatalf("workspace has %d rows, want 32", len(lines))
	}
	for i, line := range lines {
		if w := lipglossWidth(line); w != 120 {
			t.Fatalf("row %d width = %d, want 120", i, w)
		}
		if i < len(lines)-1 {
			// No full-width rule above the status row: every furniture row is
			// a panel border pair.
			if strings.HasPrefix(line, "─") || (strings.Count(line, "─") == 120) {
				t.Fatalf("row %d is a full-width rule: %q", i, line)
			}
		}
	}
}

// The logs page keeps the panel grammar: identity + [3]-Logs + status.
func TestShellLogsPageRendersPanel(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 100, Height: 24})
	shell = updateShell(t, shell, keyMsg('3'))
	view := stripAnsi(shell.View())
	if !strings.Contains(view, "┌[3]-Logs") {
		t.Fatalf("logs page missing its panel title:\n%s", view)
	}
	if !strings.Contains(view, shell.main.projectName()) {
		t.Fatalf("logs page missing the project name in the identity panel:\n%s", view)
	}
	if strings.Contains(view, "project:") {
		t.Fatalf("the old `project:` prefix must be gone:\n%s", view)
	}
	if rows := strings.Split(view, "\n"); len(rows) != 24 {
		t.Fatalf("logs page has %d rows, want 24", len(rows))
	}
}

// Short or narrow terminals show the active section only, so panels never
// collapse to slivers — and the page still fills the terminal exactly.
func TestShellDegradesToOneLeftTile(t *testing.T) {
	cases := []struct{ w, h int }{
		{50, 20},  // too narrow for two left tiles
		{100, 12}, // too short for two left tiles
	}
	for _, c := range cases {
		shell := newTestShell(t)
		shell = updateShell(t, shell, tea.WindowSizeMsg{Width: c.w, Height: c.h})
		view := stripAnsi(shell.View())
		if strings.Contains(view, "[2]-Endpoints") {
			t.Fatalf("%dx%d: both left tiles should not fit:\n%s", c.w, c.h, view)
		}
		if !strings.Contains(view, "[1]-Structure") {
			t.Fatalf("%dx%d: the active section tile is missing:\n%s", c.w, c.h, view)
		}
		lines := strings.Split(view, "\n")
		if len(lines) != c.h {
			t.Fatalf("%dx%d: view has %d rows", c.w, c.h, len(lines))
		}
		for i, line := range lines {
			if w := lipglossWidth(line); w != c.w {
				t.Fatalf("%dx%d: row %d width = %d", c.w, c.h, i, w)
			}
		}
	}
}

// The api response scroll runs on the tile the shell injects, so holding j
// reaches the last line — the drift hazard the shared layout removes.
func TestShellAPIScrollReachesLastLine(t *testing.T) {
	var body []string
	for i := 1; i <= 80; i++ {
		body = append(body, "line-"+strconv.Itoa(i))
	}
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})
	shell.api.rightTab = TabResponse
	shell.api.statusCode = 200
	shell.api.latency = time.Millisecond
	shell.api.responseBody = strings.Join(body, "\n")
	shell = updateShell(t, shell, keyMsg('2'))
	shell = updateShell(t, shell, keyMsg('l')) // focus the api content tile

	if !shell.api.focusRight {
		t.Fatal("l should move focus into the api content tile")
	}
	for i := 0; i < 400; i++ {
		shell = updateShell(t, shell, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	}
	view := stripAnsi(shell.View())
	if !strings.Contains(view, "line-80") {
		t.Fatalf("j must reach the last response line in a shell tile:\n%s", view)
	}
}

func TestShellKeepsBothScreensSized(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 100, Height: 30})
	if shell.main.width != 100 || shell.main.height != 30 {
		t.Fatalf("main model not sized: %dx%d", shell.main.width, shell.main.height)
	}
	if shell.api.width != 100 || shell.api.height != 30 {
		t.Fatalf("api model not sized while hidden: %dx%d", shell.api.width, shell.api.height)
	}
}

func TestShellDigitsAreTypedDuringSearch(t *testing.T) {
	shell := newTestShell(t)
	shell.main.searching = true

	shell = updateShell(t, shell, keyMsg('2'))
	if shell.active != ScreenMain {
		t.Fatalf("search mode owns the digits: screen switched to %d", shell.active)
	}
	if shell.main.searchText != "2" {
		t.Fatalf("digit should land in the search text, got %q", shell.main.searchText)
	}
}

func TestShellDigitsAreTypedDuringFormEditing(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, keyMsg('2')) // land on the api screen first
	shell.api.screen = FormScreen
	shell.api.initForm()
	shell.api.formEditing = true

	shell = updateShell(t, shell, keyMsg('2'))
	if shell.active != ScreenAPI {
		t.Fatalf("form editing owns the digits: screen switched to %d", shell.active)
	}
}

func TestCapturesText(t *testing.T) {
	m := newTestShell(t)
	if m.main.capturesText() {
		t.Error("idle main model must not capture text")
	}
	if m.api.capturesText() {
		t.Error("idle api model must not capture text")
	}

	m.main.searching = true
	if !m.main.capturesText() {
		t.Error("searching main model must capture text")
	}

	api := APIModel{}
	api.searchActive = true
	if !api.capturesText() {
		t.Error("list search must capture text")
	}
	api.searchActive = false
	api.responseSearchActive = true
	if !api.capturesText() {
		t.Error("response search must capture text")
	}
	api.responseSearchActive = false
	api.screen = FormScreen
	api.formEditing = true
	if !api.capturesText() {
		t.Error("form editing must capture text")
	}
}

func TestShellTraceEventsReachMainWhileOnAPIScreen(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, keyMsg('2'))

	batch := TraceBatchMsg([]tracer.Event{
		{Name: "main", Ev: tracer.EvEnter, Ctx: "1", Span: 1, TS: 0},
		{Name: "child", Ev: tracer.EvEnter, Ctx: "1", Span: 2, TS: 10},
	})
	shell = updateShell(t, shell, batch)

	if len(shell.main.history) != 2 {
		t.Fatalf("main model should have accumulated 2 flow rows while hidden, got %d", len(shell.main.history))
	}
	if shell.api.loading {
		t.Error("api model should be untouched by trace events")
	}
}

func TestShellResponseReachesAPIWhileOnMainScreen(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 100, Height: 30})
	shell = updateShell(t, shell, keyMsg('2')) // touch api so it is not the active screen below
	shell = updateShell(t, shell, keyMsg('1'))

	shell = updateShell(t, shell, responseMsg{statusCode: 200, latency: 5 * time.Millisecond, body: "hi"})
	if shell.api.statusCode != 200 {
		t.Fatalf("api model should have received the response while hidden, got status %d", shell.api.statusCode)
	}
}

func TestLogViewTail(t *testing.T) {
	dir := t.TempDir()
	l := &logView{path: filepath.Join(dir, ".cadr", "cache", "server.log"), follow: true}
	if err := os.MkdirAll(filepath.Dir(l.path), 0755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(l.path, []byte("$ cadr run python app.py\nGET /x 200\n"), 0644)

	l.tail()
	if len(l.lines) != 2 || l.lines[1] != "GET /x 200" {
		t.Fatalf("tail = %v, want run header + one log line", l.lines)
	}

	// A partial line (no newline yet) is left for the next tick.
	f, _ := os.OpenFile(l.path, os.O_APPEND|os.O_WRONLY, 0644)
	f.WriteString("POST /y ")
	f.Close()
	l.tail()
	if len(l.lines) != 2 {
		t.Fatalf("partial line must not be consumed, got %v", l.lines)
	}

	f, _ = os.OpenFile(l.path, os.O_APPEND|os.O_WRONLY, 0644)
	f.WriteString("201\n")
	f.Close()
	l.tail()
	if len(l.lines) != 3 || l.lines[2] != "POST /y 201" {
		t.Fatalf("continuation line missing, got %v", l.lines)
	}

	// A fresh `cadr run` truncates the file: the view resets.
	os.WriteFile(l.path, []byte("$ cadr run node server.js\n"), 0644)
	l.tail()
	if len(l.lines) != 1 || l.lines[0] != "$ cadr run node server.js" {
		t.Fatalf("truncated log should reset the view, got %v", l.lines)
	}
}

func TestLogViewScroll(t *testing.T) {
	l := &logView{follow: true}
	for i := 0; i < 10; i++ {
		l.lines = append(l.lines, "line")
	}
	const rows = 4

	// k scrolls up (into history), unpinning from the tail
	l.scroll("k", rows)
	if l.follow {
		t.Fatal("scrolling up should unpin from the bottom")
	}
	// j scrolls down (toward the tail); back at the bottom it re-follows
	l.scroll("j", rows)
	l.scroll("j", rows)
	if !l.follow || l.scrollFrom != 0 {
		t.Fatalf("scrolling back down should re-follow, got follow=%v scroll=%d", l.follow, l.scrollFrom)
	}

	// scrolling up is clamped to the start of the log — no runaway SCROLLED
	for i := 0; i < 50; i++ {
		l.scroll("k", rows)
	}
	if l.scrollFrom != len(l.lines)-rows {
		t.Fatalf("scrollFrom should clamp to %d, got %d", len(l.lines)-rows, l.scrollFrom)
	}

	l.scroll("G", rows)
	if !l.follow || l.scrollFrom != 0 {
		t.Fatalf("G should jump back to the tail, got follow=%v scroll=%d", l.follow, l.scrollFrom)
	}
}

func TestLogViewRendersRunCommandAndEmptyState(t *testing.T) {
	dir := t.TempDir()
	l := &logView{path: filepath.Join(dir, "missing.log"), follow: true}
	l.tail() // no file: missing state

	view := l.view("proj", nil, 100, 30)
	if !strings.Contains(view, "no server logs yet") || !strings.Contains(view, "cadr run") {
		t.Fatalf("missing log should show the hint, got:\n%s", view)
	}

	l.lines = []string{"$ cadr run python app.py", "GET /x 200"}
	l.missing = false
	view = l.view("proj", nil, 100, 30)
	if !strings.Contains(view, "$ cadr run python app.py") {
		t.Fatalf("log body should show the run command, got:\n%s", view)
	}
	if !strings.Contains(view, "GET /x 200") || !strings.Contains(view, "TAIL") {
		t.Fatalf("log body should show lines and tail state, got:\n%s", view)
	}
}

// The `?` card must describe the panel bindings, not the old screen switch.
func TestHelpOverlayDescribesPanelBindings(t *testing.T) {
	m := newTestModel(t)
	m.width, m.height = 120, 40
	m.showHelp = true
	view := stripAnsi(m.View())
	for _, want := range []string{"focus the content panel", "focus the structure panel", "focus the endpoints panel", "open the logs page"} {
		if !strings.Contains(view, want) {
			t.Fatalf("help overlay missing %q:\n%s", want, view)
		}
	}
	if rows := strings.Split(view, "\n"); len(rows) > m.height {
		t.Fatalf("help overlay overflows the terminal: %d rows, want <= %d", len(rows), m.height)
	}
}

// The tiles re-title themselves from the child's state: the request builder and
// the response search show up on the panel borders.
func TestShellPanelTitlesFollowChildState(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})

	shell.api.screen = FormScreen
	if view := stripAnsi(shell.View()); !strings.Contains(view, "[2]-Request Builder") {
		t.Fatalf("form screen should re-title the api panel:\n%s", view)
	}

	shell.active = ScreenAPI
	shell.api.responseSearchActive = true
	shell.api.responseSearchVal = "id"
	view := stripAnsi(shell.View())
	if !strings.Contains(view, "[0]-Response /id_") {
		t.Fatalf("response search should re-title the content panel:\n%s", view)
	}
}

// Only the section that owns the keyboard paints a selection bar: the other
// keeps its cursor but is muted, so exactly one panel reads as focused.
func TestShellMutesInactiveSectionSelection(t *testing.T) {
	shell := newTestShell(t)
	shell.main.focus = 0
	shell.api.focusRight = false

	view := shell // what View renders from
	view.active = ScreenAPI
	view.muteSections()
	if !view.main.sectionMuted || view.api.sectionMuted {
		t.Fatalf("muting follows the active section: main=%v api=%v", view.main.sectionMuted, view.api.sectionMuted)
	}
	if shell.main.sectionMuted || shell.api.sectionMuted {
		t.Fatal("muting must stay on the rendered copy, not the persisted model")
	}
	if view.main.cursorFocused() {
		t.Fatal("the muted structure section must not paint its selection bar")
	}
	if !(Model{focus: 0}).cursorFocused() {
		t.Fatal("a standalone structure cursor always paints its selection bar")
	}
}

// The identity row follows the focused section: same project name and live dot
// everywhere, the section's own state in between, and the panel title stays
// `cadr`.
func TestShellIdentityFollowsSection(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 140, Height: 40})
	live := true
	shell.liveProbe = func() bool { return live }
	shell.main.languages = "go, js"
	shell.main.funcCount = 210
	shell.api.apiConfig = APIConfig{GinURL: "http://localhost:8080"}
	name := shell.main.projectName()

	identityRow := func(shell ShellModel) string {
		rows := strings.Split(stripAnsi(shell.View()), "\n")
		return rows[1]
	}

	// Section 1: structure state.
	row := identityRow(shell)
	for _, want := range []string{name, "210 fn", "● live", "go, js"} {
		if !strings.Contains(row, want) {
			t.Fatalf("structure identity row missing %q: %q", want, row)
		}
	}
	if !strings.Contains(stripAnsi(shell.View()), "┌cadr") {
		t.Fatal("the identity panel title must stay `cadr`")
	}

	// Section 2: endpoint count + resolved target URL, same name and dot.
	shell = updateShell(t, shell, keyMsg('2'))
	row = identityRow(shell)
	for _, want := range []string{name, "1 ep", "● live", "http://localhost:8080"} {
		if !strings.Contains(row, want) {
			t.Fatalf("endpoints identity row missing %q: %q", want, row)
		}
	}
	if strings.Contains(row, "210 fn") {
		t.Fatalf("the endpoints row must drop the function count: %q", row)
	}

	// Logs page: name + run command + the same dot.
	shell.logs.runCmd = "cadr run \"go run .\""
	shell = updateShell(t, shell, keyMsg('3'))
	row = identityRow(shell)
	for _, want := range []string{name, "cadr run \"go run .\"", "● live"} {
		if !strings.Contains(row, want) {
			t.Fatalf("logs identity row missing %q: %q", want, row)
		}
	}

	// The dot goes offline when nothing is connected.
	live = false
	row = identityRow(shell)
	if !strings.Contains(row, "○ offline") {
		t.Fatalf("a closed app must read offline: %q", row)
	}
}
