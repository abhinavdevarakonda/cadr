package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abhinavdevarakonda/cadr/internal/analyzer"
	"github.com/abhinavdevarakonda/cadr/internal/frameworks"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	tea "github.com/charmbracelet/bubbletea"
)

func wheelMsg(x, y int, button tea.MouseButton) tea.MouseMsg {
	return tea.MouseMsg{
		X: x, Y: y,
		Action: tea.MouseActionPress,
		Button: button,
	}
}

func leftClickMsg(x, y int) tea.MouseMsg {
	return wheelMsg(x, y, tea.MouseButtonLeft)
}

func TestWorkbenchTileOrigins(t *testing.T) {
	lay := workbench(120, 32, true)
	if lay.Identity.X != 0 || lay.Identity.Y != 0 {
		t.Fatalf("identity origin = (%d,%d), want (0,0)", lay.Identity.X, lay.Identity.Y)
	}
	if lay.Content.X != lay.Identity.W || lay.Content.Y != 0 {
		t.Fatalf("content origin = (%d,%d), want (%d,0)", lay.Content.X, lay.Content.Y, lay.Identity.W)
	}
	if lay.Left1.X != 0 || lay.Left1.Y != lay.Identity.H {
		t.Fatalf("left1 origin = (%d,%d), want (0,%d)", lay.Left1.X, lay.Left1.Y, lay.Identity.H)
	}
	if lay.Left2.X != 0 || lay.Left2.Y != lay.Left1.Y+lay.Left1.H {
		t.Fatalf("left2 origin = (%d,%d), want (0,%d)", lay.Left2.X, lay.Left2.Y, lay.Left1.Y+lay.Left1.H)
	}
}

func TestLogViewHorizontalScroll(t *testing.T) {
	l := logView{follow: true, lines: []string{"0123456789ABCDEFGHIJ", "short"}}
	const width = 10

	if !l.scrollH("l", width) {
		t.Fatal("l should be consumed")
	}
	if l.scrollX != logScrollCols {
		t.Fatalf("scrollX = %d, want %d", l.scrollX, logScrollCols)
	}
	body := l.bodyLines(width, 2)
	if got := stripAnsi(body[0]); got != "456789ABCD" {
		t.Fatalf("horizontally cut line = %q, want %q", got, "456789ABCD")
	}
	if l.follow != true || l.scrollFrom != 0 {
		t.Fatalf("horizontal scroll changed vertical state: follow=%v scrollFrom=%d", l.follow, l.scrollFrom)
	}

	for i := 0; i < 20; i++ {
		l.scrollH("l", width)
	}
	if l.scrollX != 10 {
		t.Fatalf("scrollX should clamp to 10, got %d", l.scrollX)
	}
	if got := stripAnsi(l.bodyLines(width, 2)[0]); got != "ABCDEFGHIJ" {
		t.Fatalf("clamped right line = %q, want %q", got, "ABCDEFGHIJ")
	}

	for i := 0; i < 20; i++ {
		l.scrollH("h", width)
	}
	if l.scrollX != 0 {
		t.Fatalf("scrollX should clamp to 0, got %d", l.scrollX)
	}
	l.scrollH("right", width)
	if l.scrollX != logScrollCols {
		t.Fatalf("right arrow should scroll right, got %d", l.scrollX)
	}
	l.scrollH("left", width)
	if l.scrollX != 0 {
		t.Fatalf("left arrow should scroll left, got %d", l.scrollX)
	}
}

func TestLogViewHorizontalIndicatorAndTruncationReset(t *testing.T) {
	long := strings.Repeat("x", 200)
	l := logView{follow: true, lines: []string{long}}
	width := 100
	if !strings.Contains(stripAnsi(l.view("proj", nil, width, 30)), "TAIL") {
		t.Fatal("fresh logs should show TAIL")
	}
	l.scrollH("l", panelContentWidth(width))
	view := stripAnsi(l.view("proj", nil, width, 30))
	if !strings.Contains(view, "→4") {
		t.Fatalf("view should show horizontal offset indicator:\n%s", view)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "server.log")
	if err := os.WriteFile(path, []byte(long+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tail := logView{path: path, follow: true}
	tail.tail()
	tail.scrollH("l", 20)
	tail.scroll("k", 4)
	if tail.scrollX == 0 || tail.follow {
		t.Fatalf("fixture should be scrolled: x=%d follow=%v", tail.scrollX, tail.follow)
	}
	// A fresh run truncates the file: both offsets and follow reset.
	if err := os.WriteFile(path, []byte("fresh\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tail.tail()
	if tail.scrollX != 0 || tail.scrollFrom != 0 || !tail.follow {
		t.Fatalf("truncation should reset scroll state: x=%d from=%d follow=%v", tail.scrollX, tail.scrollFrom, tail.follow)
	}
}

func TestCutColumnsPreservesAnsi(t *testing.T) {
	styled := "\x1b[31mABCDEFGHIJ\x1b[0m"
	got := cutColumns(styled, 2, 4)
	if stripAnsi(got) != "CDEF" {
		t.Fatalf("cut text = %q, want CDEF", stripAnsi(got))
	}
	if !strings.Contains(got, "\x1b[") {
		t.Fatalf("cut should preserve ANSI escape codes: %q", got)
	}
}

func TestLogMouseWheelVerticalAndHorizontal(t *testing.T) {
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 100, Height: 30})
	shell.active = ScreenLogs
	lines := make([]string, 120)
	for i := range lines {
		lines[i] = fmt.Sprintf("%03d %s", i, strings.Repeat("a", 400))
	}
	shell.logs = logView{follow: true, lines: lines}

	shell = updateShell(t, shell, wheelMsg(5, 5, tea.MouseButtonWheelRight))
	if shell.logs.scrollX != wheelScrollCols {
		t.Fatalf("wheel right should scroll %d cols, got %d", wheelScrollCols, shell.logs.scrollX)
	}
	shell = updateShell(t, shell, wheelMsg(5, 5, tea.MouseButtonWheelLeft))
	if shell.logs.scrollX != 0 {
		t.Fatalf("wheel left should return to 0, got %d", shell.logs.scrollX)
	}
	shiftDown := wheelMsg(5, 5, tea.MouseButtonWheelDown)
	shiftDown.Shift = true
	shell = updateShell(t, shell, shiftDown)
	if shell.logs.scrollX != wheelScrollCols {
		t.Fatalf("shift+wheel down should scroll right, got %d", shell.logs.scrollX)
	}

	shell = updateShell(t, shell, wheelMsg(5, 5, tea.MouseButtonWheelUp))
	if shell.logs.follow || shell.logs.scrollFrom != wheelScrollRows {
		t.Fatalf("wheel up should unpin by %d rows, got follow=%v from=%d", wheelScrollRows, shell.logs.follow, shell.logs.scrollFrom)
	}
	for i := 0; i < wheelScrollRows; i++ {
		shell = updateShell(t, shell, wheelMsg(5, 5, tea.MouseButtonWheelDown))
	}
	if !shell.logs.follow || shell.logs.scrollFrom != 0 {
		t.Fatalf("wheel down to tail should re-follow, got follow=%v from=%d", shell.logs.follow, shell.logs.scrollFrom)
	}
}

func mouseShell(t *testing.T) ShellModel {
	t.Helper()
	shell := newTestShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})
	items := make([]TreeItem, 30)
	for i := range items {
		items[i] = TreeItem{
			ID:    fmt.Sprintf("f%d", i),
			Name:  fmt.Sprintf("file%d.go", i),
			Path:  fmt.Sprintf("/p/file%d.go", i),
			Type:  graph.FileNode,
			Depth: 0,
		}
	}
	shell.main.items = items
	shell.main.selected = 0
	eps := make([]frameworks.Endpoint, 20)
	for i := range eps {
		eps[i] = frameworks.Endpoint{Method: "GET", Path: fmt.Sprintf("/r%02d", i), Framework: "gin"}
	}
	shell.api.endpoints = eps
	shell.api.filtered = eps
	shell.api.selectedIdx = 0
	return shell
}

func TestShellMouseClicksFocusPanelsAndSelectRows(t *testing.T) {
	shell := mouseShell(t)
	lay := shell.layout()
	rects := lay.workbenchRects

	// Structure row: click the 6th interior row.
	y := rects.Left1.Y + 1 + 5
	shell = updateShell(t, shell, leftClickMsg(2, y))
	if shell.active != ScreenMain || shell.main.focus != 0 {
		t.Fatalf("structure click should focus structure: active=%d focus=%d", shell.active, shell.main.focus)
	}
	if shell.main.selected != 5 {
		t.Fatalf("structure click selected %d, want 5", shell.main.selected)
	}

	// Endpoint row: row 0 is the header, row 1 is the first endpoint.
	shell.api.selectedIdx = 2
	y = rects.Left2.Y + 1 + 1
	shell = updateShell(t, shell, leftClickMsg(2, y))
	if shell.active != ScreenAPI || shell.api.focusRight {
		t.Fatalf("endpoints click should focus left api tile: active=%d focusRight=%v", shell.active, shell.api.focusRight)
	}
	if shell.api.selectedIdx != 0 {
		t.Fatalf("endpoint click selected %d, want 0", shell.api.selectedIdx)
	}

	// Content tile click focuses the active section's content panel.
	shell = updateShell(t, shell, leftClickMsg(rects.Content.X+2, 2))
	if !shell.api.focusRight {
		t.Fatal("content click should focus the api content tile")
	}

	// Clicking structure while the API section is active switches section.
	shell = updateShell(t, shell, leftClickMsg(2, rects.Left1.Y+1+1))
	if shell.active != ScreenMain || shell.main.focus != 0 {
		t.Fatalf("structure click should switch to main: active=%d focus=%d", shell.active, shell.main.focus)
	}
}

func TestShellMouseClicksIgnoredDuringTextCapture(t *testing.T) {
	shell := mouseShell(t)
	shell.main.searching = true
	rects := shell.layout().workbenchRects
	shell = updateShell(t, shell, leftClickMsg(2, rects.Left1.Y+1+5))
	if shell.main.selected != 0 {
		t.Fatalf("click during search should be ignored, selected=%d", shell.main.selected)
	}
}

func TestShellMouseWheelRouting(t *testing.T) {
	shell := mouseShell(t)
	rects := shell.layout().workbenchRects

	// Wheel over structure scrolls the window without changing selection.
	shell = updateShell(t, shell, wheelMsg(2, rects.Left1.Y+2, tea.MouseButtonWheelDown))
	if shell.main.selected != 0 {
		t.Fatalf("wheel over structure should keep selection 0, got %d", shell.main.selected)
	}
	if shell.main.treeScroll != wheelScrollRows {
		t.Fatalf("tree scroll = %d, want %d", shell.main.treeScroll, wheelScrollRows)
	}

	// Wheel over endpoints scrolls the list window without moving the cursor.
	shell = updateShell(t, shell, wheelMsg(2, rects.Left2.Y+2, tea.MouseButtonWheelDown))
	if shell.api.selectedIdx != 0 {
		t.Fatalf("wheel over endpoints should keep selection 0, got %d", shell.api.selectedIdx)
	}
	if shell.api.endpointScroll != wheelScrollRows {
		t.Fatalf("endpoint scroll = %d, want %d", shell.api.endpointScroll, wheelScrollRows)
	}
	if shell.active != ScreenMain {
		t.Fatalf("wheel should not change active section, got %d", shell.active)
	}

	// Wheel over content scrolls the preview pane.
	shell.main.rightMode = ModePreview
	shell.main.previewScroll = 0
	shell = updateShell(t, shell, wheelMsg(rects.Content.X+2, 3, tea.MouseButtonWheelDown))
	if shell.main.previewScroll != wheelScrollRows {
		t.Fatalf("preview wheel scroll = %d, want %d", shell.main.previewScroll, wheelScrollRows)
	}
	shell = updateShell(t, shell, wheelMsg(rects.Content.X+2, 3, tea.MouseButtonWheelUp))
	if shell.main.previewScroll != 0 {
		t.Fatalf("preview wheel up should clamp to 0, got %d", shell.main.previewScroll)
	}
}

func TestModelTreeClickWithScrolledWindow(t *testing.T) {
	m := newTestModel(t)
	items := make([]TreeItem, 40)
	for i := range items {
		items[i] = TreeItem{ID: fmt.Sprintf("i%d", i), Name: fmt.Sprintf("item%d", i), Type: graph.FileNode}
	}
	m.items = items
	m.treeScroll = 25
	m.selected = 0
	// The window starts at 25, so interior row 2 is item 27. Clicking it must
	// not move the window.
	if !m.clickTreeRow(2, 10) {
		t.Fatal("tree click should be handled")
	}
	if m.selected != 27 {
		t.Fatalf("clicked tree row selected %d, want 27", m.selected)
	}
	if m.treeScroll != 25 {
		t.Fatalf("clicking should not move the tree window, scroll=%d", m.treeScroll)
	}

	// Clicking the bottom visible row selects it in place (no centering).
	m.treeScroll = 0
	m.selected = 0
	if !m.clickTreeRow(9, 10) {
		t.Fatal("bottom-row click should be handled")
	}
	if m.selected != 9 || m.treeScroll != 0 {
		t.Fatalf("bottom click selected=%d scroll=%d, want 9/0", m.selected, m.treeScroll)
	}
}

func TestTreeAndEndpointClickAtBottomKeepWindow(t *testing.T) {
	shell := mouseShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})
	rects := shell.layout().workbenchRects

	// Structure: click the bottom interior row; window must stay at top.
	treeRows := innerRows(rects.Left1.H)
	y := rects.Left1.Y + 1 + treeRows - 1
	shell = updateShell(t, shell, leftClickMsg(2, y))
	if shell.main.selected != treeRows-1 || shell.main.treeScroll != 0 {
		t.Fatalf("structure bottom click selected=%d scroll=%d, want %d/0", shell.main.selected, shell.main.treeScroll, treeRows-1)
	}

	// Endpoints: click the last visible endpoint row; window must stay put.
	epRows := innerRows(rects.Left2.H)
	y = rects.Left2.Y + 1 + epRows - 1
	shell = updateShell(t, shell, leftClickMsg(2, y))
	if shell.api.endpointScroll != 0 {
		t.Fatalf("endpoint click should not move window, scroll=%d", shell.api.endpointScroll)
	}
	if shell.api.selectedIdx == 0 {
		t.Fatal("endpoint click should select the clicked visible row")
	}
}

func TestTreeAndEndpointWheelKeepSelection(t *testing.T) {
	shell := mouseShell(t)
	shell = updateShell(t, shell, tea.WindowSizeMsg{Width: 120, Height: 32})
	rects := shell.layout().workbenchRects
	shell.main.selected = 2
	shell.main.treeScroll = 0

	shell = updateShell(t, shell, wheelMsg(2, rects.Left1.Y+2, tea.MouseButtonWheelDown))
	if shell.main.selected != 2 || shell.main.treeScroll != wheelScrollRows {
		t.Fatalf("tree wheel changed selection/scroll: selected=%d scroll=%d", shell.main.selected, shell.main.treeScroll)
	}
	shell = updateShell(t, shell, wheelMsg(2, rects.Left1.Y+2, tea.MouseButtonWheelUp))
	if shell.main.selected != 2 || shell.main.treeScroll != 0 {
		t.Fatalf("tree wheel up changed selection/scroll: selected=%d scroll=%d", shell.main.selected, shell.main.treeScroll)
	}

	// Endpoint list scrolls by rows and keeps selection; clicking a visible
	// row after scrolling selects the drawn entry in place.
	shell.api.selectedIdx = 1
	shell.api.endpointScroll = 0
	shell = updateShell(t, shell, wheelMsg(2, rects.Left2.Y+2, tea.MouseButtonWheelDown))
	if shell.api.selectedIdx != 1 || shell.api.endpointScroll != wheelScrollRows {
		t.Fatalf("endpoint wheel changed selection/scroll: selected=%d scroll=%d", shell.api.selectedIdx, shell.api.endpointScroll)
	}
	shell = updateShell(t, shell, leftClickMsg(2, rects.Left2.Y+1+1))
	if shell.api.selectedIdx != wheelScrollRows || shell.api.endpointScroll != wheelScrollRows {
		t.Fatalf("post-scroll endpoint click selected=%d scroll=%d, want %d/%d", shell.api.selectedIdx, shell.api.endpointScroll, wheelScrollRows, wheelScrollRows)
	}
}

func TestFlowAndImpactClickMapping(t *testing.T) {
	m := markFixture(t)
	// Flow rows: root(row 0), worker×3(row 1, history 1..3), tail(row 2).
	if !m.clickContentRow(1, 100, 10) {
		t.Fatal("flow row click should be handled")
	}
	if m.playhead != 1 || m.isLive {
		t.Fatalf("flow click playhead=%d isLive=%v, want 1/false", m.playhead, m.isLive)
	}

	impact := newTestModel(t)
	impact.rightMode = ModeImpact
	impact.rightItems = []analyzer.ImpactResult{{ID: "fn.main"}, {ID: "fn.child"}}
	impact.rightSelected = 0
	if !impact.clickContentRow(3, 20, 10) {
		t.Fatal("impact row click should be handled")
	}
	if impact.rightSelected != 1 {
		t.Fatalf("impact click selected %d, want 1", impact.rightSelected)
	}
	if !impact.clickContentRow(1, 20, 10) {
		t.Fatal("impact second click should be handled")
	}
	if impact.rightSelected != 0 {
		t.Fatalf("impact click selected %d, want 0", impact.rightSelected)
	}
}

func TestModelStandaloneMouse(t *testing.T) {
	m := *newTestModel(t)
	m.width, m.height = 120, 32
	m.items = make([]TreeItem, 40)
	for i := range m.items {
		m.items[i] = TreeItem{ID: fmt.Sprintf("i%d", i), Name: "x", Type: graph.FileNode}
	}
	rects := workbench(m.width, m.height, false)
	res, _ := m.Update(leftClickMsg(2, rects.Left1.Y+1+3))
	nm, ok := res.(Model)
	if !ok {
		t.Fatalf("expected Model, got %T", res)
	}
	m = nm
	if m.selected != 3 {
		t.Fatalf("standalone tree click selected %d, want 3", m.selected)
	}
	res, _ = m.Update(wheelMsg(2, rects.Left1.Y+2, tea.MouseButtonWheelDown))
	m = res.(Model)
	if m.selected != 3 || m.treeScroll != wheelScrollRows {
		t.Fatalf("standalone tree wheel changed selection/scroll: selected=%d scroll=%d", m.selected, m.treeScroll)
	}

	m.rightMode = ModePreview
	m.previewScroll = 0
	res, _ = m.Update(wheelMsg(rects.Content.X+2, 3, tea.MouseButtonWheelDown))
	m = res.(Model)
	if m.previewScroll != wheelScrollRows {
		t.Fatalf("standalone preview wheel = %d, want %d", m.previewScroll, wheelScrollRows)
	}
}

func TestAPIClickEndpointMixedRows(t *testing.T) {
	eps := []frameworks.Endpoint{
		{Method: "GET", Path: "/a", Framework: "gin"},
		{Method: "GET", Path: "/b", Framework: "gin"},
		{Method: "GET", Path: "/c", Framework: "gin"},
	}
	api := APIModel{
		screen:    ListScreen,
		endpoints: eps,
		filtered:  eps,
		cache: APICache{
			endpointKey("GET", "/a"): {HitCount: 2},
		},
	}
	// Rows: header 0; /a 1; /a stats 2; /b 3; /c 4.
	api.selectedIdx = 0
	if !api.clickEndpointRow(2, 10) || api.selectedIdx != 0 {
		t.Fatalf("stats row should select /a, idx=%d", api.selectedIdx)
	}
	if !api.clickEndpointRow(3, 10) || api.selectedIdx != 1 {
		t.Fatalf("row after stats should select /b, idx=%d", api.selectedIdx)
	}
	if api.clickEndpointRow(0, 10) {
		t.Fatal("header row must not select an endpoint")
	}
}

func apiCallGraphFixture(t *testing.T) APIModel {
	t.Helper()
	g := graph.New()
	add := func(id string, line int) {
		g.Nodes[id] = &graph.Node{ID: id, Type: graph.FunctionNode, Name: id, Path: "/p/" + id + ".go", Line: line}
	}
	add("handler", 1)
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("c%d", i)
		add(id, i+2)
		g.Edges = append(g.Edges, &graph.Edge{From: "handler", To: id, Type: graph.CallsEdge})
	}
	g.BuildIndex()
	ep := frameworks.Endpoint{Method: "GET", Path: "/x", HandlerFunc: "handler", Framework: "gin"}
	api := APIModel{
		screen:    ListScreen,
		endpoints: []frameworks.Endpoint{ep},
		filtered:  []frameworks.Endpoint{ep},
		graph:     g,
		rightTab:  TabCallGraph,
	}
	api.width, api.height = 120, 32
	return api
}

func TestAPICallGraphClickMapping(t *testing.T) {
	api := apiCallGraphFixture(t)
	// 11 nodes; height 4 -> 2 visible nodes per page. Selected 8 centers at
	// start 7, so rows 0/1 are node 7 and rows 2/3 are node 8.
	api.selectedCallGraphIdx = 8
	if !api.clickCallGraphRow(3, 4) {
		t.Fatal("second line of node should click")
	}
	if api.selectedCallGraphIdx != 8 {
		t.Fatalf("call graph click selected %d, want 8", api.selectedCallGraphIdx)
	}
	if !api.clickCallGraphRow(0, 4) || api.selectedCallGraphIdx != 7 {
		t.Fatalf("first line of first visible node should select 7, got %d", api.selectedCallGraphIdx)
	}
}

func TestAPIStandaloneMouseAndResponseWheel(t *testing.T) {
	api := apiCallGraphFixture(t)
	api.rightTab = TabResponse
	api.statusCode = 200
	var body []string
	for i := 1; i <= 80; i++ {
		body = append(body, fmt.Sprintf("line-%d", i))
	}
	api.responseBody = strings.Join(body, "\n")
	api.selectedIdx = 0

	leftW, _, _, _ := api.apiLayout()
	res, _ := api.Update(wheelMsg(leftW+2, 3, tea.MouseButtonWheelDown))
	api = res.(APIModel)
	if api.responseScrollY != wheelScrollRows {
		t.Fatalf("response wheel = %d, want %d", api.responseScrollY, wheelScrollRows)
	}

	// Click the left endpoint row (interior row 1; row 0 is the header).
	res, _ = api.Update(leftClickMsg(2, identityRows+1+1))
	api = res.(APIModel)
	if api.focusRight {
		t.Fatal("left click should focus the left pane")
	}
}
