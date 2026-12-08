package tui

import (
	"strings"
	"testing"

	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	tea "github.com/charmbracelet/bubbletea"
)

// markFixture streams root -> worker ×3 -> tail into the Flow pane. Display
// rows are: #1 root, #2 worker ×3 (history 1..3), #5 tail.
func markFixture(t *testing.T) *Model {
	t.Helper()
	m := newTestModel(t)
	m.width, m.height = 120, 40
	m.rightMode = ModeFlow
	enter := func(fn string, span, ts int64) tracer.Event {
		return tracer.Event{Name: fn, Ev: tracer.EvEnter, Ctx: "1", Span: span, TS: ts}
	}
	m.applyTraceEvent(enter("root", 1, 0))
	for i, span := range []int64{2, 3, 4} {
		ts := int64(1 + i*2)
		m.applyTraceEvent(enter("worker", span, ts))
		m.applyTraceEvent(tracer.Event{Ev: tracer.EvExit, Ctx: "1", Span: span, TS: ts + 1})
	}
	m.applyTraceEvent(enter("tail", 5, 20))
	return m
}

// flowLines renders the Flow pane row by row, ANSI stripped.
func flowLines(m *Model) []string {
	groups := m.flowGroups()
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, stripAnsi(m.renderFlowRow(g)))
	}
	return out
}

func countMarked(lines []string) int {
	n := 0
	for _, line := range lines {
		if strings.Contains(line, "⚑") {
			n++
		}
	}
	return n
}

func press(m *Model, r rune) {
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	if nm, ok := res.(Model); ok {
		*m = nm
	}
}

// m marks exactly the playhead's row; pressing it again unmarks.
func TestMarkTogglesPlayheadRow(t *testing.T) {
	m := markFixture(t)
	m.playhead = 4

	press(m, 'm')
	if !m.marks[4] || m.markCount() != 1 {
		t.Fatalf("marks = %v, want row 4 only", m.marks)
	}
	if n := countMarked(flowLines(m)); n != 1 {
		t.Fatalf("rendered %d flags, want 1:\n%s", n, strings.Join(flowLines(m), "\n"))
	}

	press(m, 'm')
	if m.markCount() != 0 {
		t.Fatalf("marks = %v, want empty", m.marks)
	}
	if n := countMarked(flowLines(m)); n != 0 {
		t.Fatalf("rendered %d flags after unmark, want 0", n)
	}
}

// A mark inside a collapsed ×N run flags the row the user can see, and only it.
func TestMarkInsideCollapsedRun(t *testing.T) {
	m := markFixture(t)
	m.playhead = 2 // a hidden member of the worker ×3 run
	press(m, 'm')

	lines := flowLines(m)
	if len(lines) != 3 {
		t.Fatalf("rows = %d, want 3", len(lines))
	}
	for i, line := range lines {
		want := i == 1
		if got := strings.Contains(line, "⚑"); got != want {
			t.Fatalf("row %d flag = %v, want %v: %q", i, got, want, line)
		}
	}
	if !strings.Contains(lines[1], "×3") {
		t.Fatalf("collapsed row lost its count: %q", lines[1])
	}
}

// A marked row that is also the playhead keeps the flag in its own style: the
// flag is rendered outside the focus glow, so its escape sequence survives.
func TestMarkSurvivesFocusGlow(t *testing.T) {
	m := markFixture(t)
	m.playhead = 0
	press(m, 'm')

	line := m.renderFlowRow(m.flowGroups()[0])
	if !strings.HasPrefix(line, markStyle.Render("⚑ ")) {
		t.Fatalf("flag should lead the row, un-glowed: %q", line)
	}
	if !strings.Contains(stripAnsi(line), "> #1 ") {
		t.Fatalf("marked playhead row = %q", stripAnsi(line))
	}
}

// A row that is both marked and errored shows both marks; the error style still
// wins over the focus glow.
func TestMarkAndErrorCoexist(t *testing.T) {
	m := markFixture(t)
	m.playhead = 4
	press(m, 'm')
	m.erroredRows[4] = true

	line := m.renderFlowRow(m.flowGroups()[2])
	plain := stripAnsi(line)
	if !strings.Contains(plain, "⚑") || !strings.Contains(plain, "✗") {
		t.Fatalf("marked+errored row = %q, want both ⚑ and ✗", plain)
	}
	if !strings.HasPrefix(line, markStyle.Render("⚑ ")) {
		t.Fatalf("flag lost its own style on an errored row: %q", line)
	}
}

// ] and [ walk between marked display rows, clamp at the ends and stop live
// tracking so the next event cannot drag the playhead back.
func TestJumpBetweenMarks(t *testing.T) {
	m := markFixture(t)
	m.marks[0] = true
	m.marks[4] = true
	m.playhead = 0
	m.isLive = true

	press(m, ']')
	if m.playhead != 4 {
		t.Fatalf("] from row 0: playhead = %d, want 4", m.playhead)
	}
	if m.isLive {
		t.Fatal("jumping should stop live tracking")
	}

	press(m, ']') // no mark after 4: clamp, no wrap
	if m.playhead != 4 {
		t.Fatalf("] at the last mark: playhead = %d, want 4", m.playhead)
	}

	press(m, '[')
	if m.playhead != 0 {
		t.Fatalf("[ from row 4: playhead = %d, want 0", m.playhead)
	}

	press(m, '[') // no mark before 0: clamp, no wrap
	if m.playhead != 0 {
		t.Fatalf("[ at the first mark: playhead = %d, want 0", m.playhead)
	}

	// No marks at all is a no-op.
	empty := markFixture(t)
	empty.playhead = 4
	press(empty, '[')
	if empty.playhead != 4 {
		t.Fatalf("jump without marks moved the playhead to %d", empty.playhead)
	}
}

// M clears every mark and drops the status-row count.
func TestClearAllMarks(t *testing.T) {
	m := markFixture(t)
	m.marks[0] = true
	m.marks[4] = true
	if !strings.Contains(stripAnsi(m.traceState()), "⚑ 2") {
		t.Fatalf("traceState = %q, want the mark count", stripAnsi(m.traceState()))
	}

	press(m, 'M')
	if m.markCount() != 0 {
		t.Fatalf("marks = %v, want empty", m.marks)
	}
	if strings.Contains(stripAnsi(m.traceState()), "⚑") {
		t.Fatalf("traceState still shows marks: %q", stripAnsi(m.traceState()))
	}
}

// Marking exists in the Flow pane only: Preview and Impact ignore m.
func TestMarkOnlyInFlow(t *testing.T) {
	for _, mode := range []Mode{ModePreview, ModeImpact} {
		m := markFixture(t)
		m.rightMode = mode
		m.playhead = 4
		press(m, 'm')
		if m.markCount() != 0 {
			t.Fatalf("mode %s: marks = %v, want none", mode, m.marks)
		}
	}
}

// The status row keeps Hit x/y unchanged and adds the count only when marks
// exist.
func TestTraceStateShowsMarkCount(t *testing.T) {
	m := markFixture(t)
	m.playhead = 0

	state := stripAnsi(m.traceState())
	if !strings.Contains(state, "Hit 1/5") {
		t.Fatalf("traceState = %q, want Hit 1/5", state)
	}
	if strings.Contains(state, "⚑") {
		t.Fatalf("traceState shows a count with no marks: %q", state)
	}

	m.marks[0] = true
	m.marks[3] = true
	state = stripAnsi(m.traceState())
	if !strings.Contains(state, "Hit 1/5") || !strings.Contains(state, "⚑ 2") {
		t.Fatalf("traceState = %q, want Hit 1/5 and ⚑ 2", state)
	}
}

// The shell forwards m to the main model; marking is not a digit shortcut.
func TestShellForwardsMarkKey(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})

	fixture := markFixture(t)
	shell.main.history = fixture.history
	shell.main.depths = fixture.depths
	shell.main.ctxs = fixture.ctxs
	shell.main.ctxRoots = fixture.ctxRoots
	shell.main.parentIdx = fixture.parentIdx
	shell.main.rightMode = ModeFlow
	shell.main.playhead = 0

	shell = updateShell(t, shell, keyMsg('m'))
	if shell.main.markCount() != 1 || !shell.main.marks[0] {
		t.Fatalf("shell dropped the mark key: marks = %v", shell.main.marks)
	}
}
