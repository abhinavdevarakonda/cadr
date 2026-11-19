package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	"github.com/charmbracelet/lipgloss"
)

// errModel is a model with everything the bars render, plus a long error.
func errModel(t *testing.T, width, height int) *Model {
	t.Helper()
	m := newTestModel(t)
	m.width, m.height = width, height
	m.rightMode = ModeFlow
	m.languages = "go, js, py"
	m.funcCount = 486
	m.projectPath = "library-management-system-with-a-long-name"
	m.errText = "NameError: name 'x' is not defined · helpers/read_db.py:5"
	m.applyTraceEvent(tracer.Event{Name: "main", File: "/p/main.go", Line: 1, Ev: tracer.EvEnter, Ctx: "1", Span: 1, TS: 0})
	return m
}

// No rendered line may exceed the terminal width. Overflowing the bottom bar used to
// force the layout wider and clip the title bar.
func TestViewFitsWidth(t *testing.T) {
	for _, w := range []int{40, 60, 80, 100, 160} {
		m := errModel(t, w, 40)
		for i, line := range strings.Split(m.View(), "\n") {
			if got := lipgloss.Width(line); got > w {
				t.Fatalf("width %d: line %d is %d cells: %q", w, i, got, line)
			}
		}
	}
}

// Identity lives inside a panel, and it survives a narrow terminal and an
// error being present. The title keeps the tool name; the row leads with the
// project name and carries the function count plus the live dot.
func TestIdentityPanelVisibleWhenErrored(t *testing.T) {
	m := errModel(t, 60, 30)
	lines := strings.Split(stripAnsi(m.View()), "\n")
	first := lines[0]
	if !strings.Contains(first, "cadr") {
		t.Fatalf("identity panel title missing: %q", first)
	}
	second := lines[1]
	if !strings.HasPrefix(strings.TrimPrefix(second, "│ "), "library-man") {
		t.Fatalf("identity row must lead with the project name: %q", second)
	}
	if !strings.Contains(second, "486 fn") {
		t.Fatalf("identity row must carry the function count: %q", second)
	}
	if strings.Contains(second, "project:") {
		t.Fatalf("the old `project:` prefix must be gone: %q", second)
	}
}

// Languages are the file extensions in play, sorted, with no "Unknown"
// fallback: an empty string just means no Extra segment.
func TestLanguagesAreFileExtensions(t *testing.T) {
	g := graph.New()
	for i, name := range []string{"main.go", "app.js", "jobs.py", "types.ts", "README.md"} {
		id := fmt.Sprintf("f%d", i)
		g.Nodes[id] = &graph.Node{ID: id, Type: graph.FileNode, Name: name, Path: "/p/" + name}
	}
	m := NewModel(g, t.TempDir())
	if m.languages != "go, js, py, ts" {
		t.Fatalf("languages = %q, want %q", m.languages, "go, js, py, ts")
	}

	empty := NewModel(graph.New(), t.TempDir())
	if empty.languages != "" {
		t.Fatalf("no code files should leave languages empty, got %q", empty.languages)
	}
}

// The identity row is name · counts · live; the live dot comes from the probe
// sampled at render time.
func TestIdentityRowUsesLiveProbe(t *testing.T) {
	m := newTestModel(t)
	m.width, m.height = 100, 24
	m.funcCount = 210
	m.languages = "go, js"
	live := true
	m.liveProbe = func() bool { return live }

	row := strings.Split(stripAnsi(m.View()), "\n")[1]
	for _, want := range []string{m.projectName(), "210 fn", "● live", "go, js"} {
		if !strings.Contains(row, want) {
			t.Fatalf("identity row missing %q: %q", want, row)
		}
	}

	live = false
	row = strings.Split(stripAnsi(m.View()), "\n")[1]
	if !strings.Contains(row, "○ offline") {
		t.Fatalf("a closed app must read offline: %q", row)
	}
}

// The error belongs in the right pane, not the status bar.
func TestErrorInRightPaneNotStatusBar(t *testing.T) {
	m := errModel(t, 120, 40)
	lines := strings.Split(m.View(), "\n")

	found := -1
	for i, l := range lines {
		if strings.Contains(l, "NameError") {
			if found >= 0 {
				t.Fatalf("error rendered twice: lines %d and %d", found, i)
			}
			found = i
		}
	}
	if found < 0 {
		t.Fatal("error line not rendered at all")
	}
	// the last non-empty line is the status bar
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			last = lines[i]
			break
		}
	}
	if strings.Contains(last, "NameError") {
		t.Fatalf("status bar still carries the error: %q", last)
	}
}

// Reserving the footer row must not make the layout taller.
func TestErrorFooterKeepsLayoutHeight(t *testing.T) {
	plain := errModel(t, 100, 40)
	plain.errText = ""
	withErr := errModel(t, 100, 40)

	if a, b := len(strings.Split(plain.View(), "\n")), len(strings.Split(withErr.View(), "\n")); a != b {
		t.Fatalf("view height changed with the error footer: %d vs %d", a, b)
	}
}

// The workbench spends one row on furniture: the status row. Everything else
// is panel interior.
func TestViewFillsTerminalHeight(t *testing.T) {
	for _, h := range []int{12, 24, 40} {
		m := errModel(t, 100, h)
		if got := len(strings.Split(m.View(), "\n")); got != h {
			t.Fatalf("height %d: view has %d rows", h, got)
		}
		m.errText = ""
		if got := len(strings.Split(m.View(), "\n")); got != h {
			t.Fatalf("height %d (no error): view has %d rows", h, got)
		}
	}
}

// The standalone view speaks the same panel grammar as the shell: numbered
// titles are the shell's job, so standalone tiles are titled plainly.
func TestStandaloneViewRendersPanels(t *testing.T) {
	m := errModel(t, 100, 30)
	view := stripAnsi(m.View())
	for _, want := range []string{"┌cadr", "┌Structure", "┌Flow", "│", "┘"} {
		if !strings.Contains(view, want) {
			t.Fatalf("standalone view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "[1]-") || strings.Contains(view, "[0]-") {
		t.Fatalf("standalone view must not carry panel numbers:\n%s", view)
	}
	// One status row, and no full-width rule anywhere.
	lines := strings.Split(view, "\n")
	for i, line := range lines {
		if strings.Contains(line, "╭") || strings.Contains(line, "╮") ||
			strings.Contains(line, "╰") || strings.Contains(line, "╯") {
			t.Fatalf("rounded corner on row %d: %q", i, line)
		}
	}
}
