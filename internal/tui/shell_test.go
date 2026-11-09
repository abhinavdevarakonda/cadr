package tui

import (
	"os"
	"path/filepath"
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

func TestShellDigitSwitching(t *testing.T) {
	shell := newTestShell(t)
	if shell.active != ScreenMain {
		t.Fatalf("expected to land on the main screen, got %d", shell.active)
	}

	shell = updateShell(t, shell, keyMsg('2'))
	if shell.active != ScreenAPI {
		t.Fatalf("pressing 2 should open the api screen, got %d", shell.active)
	}

	shell = updateShell(t, shell, keyMsg('3'))
	if shell.active != ScreenLogs {
		t.Fatalf("pressing 3 should open the logs screen, got %d", shell.active)
	}

	shell = updateShell(t, shell, keyMsg('1'))
	if shell.active != ScreenMain {
		t.Fatalf("pressing 1 should return to the main screen, got %d", shell.active)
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

	view := l.view("proj", 100, 30)
	if !strings.Contains(view, "no server logs yet") || !strings.Contains(view, "cadr run") {
		t.Fatalf("missing log should show the hint, got:\n%s", view)
	}

	l.lines = []string{"$ cadr run python app.py", "GET /x 200"}
	l.missing = false
	view = l.view("proj", 100, 30)
	if !strings.Contains(view, "$ cadr run python app.py") {
		t.Fatalf("log body should show the run command, got:\n%s", view)
	}
	if !strings.Contains(view, "GET /x 200") || !strings.Contains(view, "TAIL") {
		t.Fatalf("log body should show lines and tail state, got:\n%s", view)
	}
}
