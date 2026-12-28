package tui

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/abhinavdevarakonda/cadr/internal/diff"
	"github.com/abhinavdevarakonda/cadr/internal/frameworks"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Shell screens. The unified TUI hosts the existing main TUI, the API explorer
// and a plain server-log tail behind digit shortcuts so a single `cadr`
// process covers the whole edit → fire → verify loop.
const (
	ScreenMain = 1 // structure tree + impact/flow
	ScreenAPI  = 2 // endpoint list + call graph/response
	ScreenLogs = 3 // tail of .cadr/cache/server.log
)

// serverLogPath is where `cadr run` tees the traced app's stdout/stderr. The
// logs screen tails it; `cadr run` truncates it at the start of every run.
func serverLogPath(projectRoot string) string {
	return filepath.Join(projectRoot, ".cadr", "cache", "server.log")
}

// logTickMsg drives the log tail's follow loop.
type logTickMsg struct{}

func logTickCmd() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return logTickMsg{} })
}

const maxLogLines = 10000

// logScrollCols is the horizontal step for one key press or wheel notch.
const logScrollCols = 4

// logView is the deliberately plain screen 3: a top bar naming the project
// and the command that produced the log, a title rule over raw log text, and
// the same status rule/line chrome as the other screens.
type logView struct {
	path       string
	offset     int64 // bytes of the log already consumed
	lines      []string
	runCmd     string // "cadr run ..." header line of the current log
	follow     bool   // pinned to the bottom (default)
	scrollFrom int    // rows up from the bottom when not following
	scrollX    int    // columns hidden on the left
	missing    bool   // log file does not exist (no `cadr run` yet)
}

func (l *logView) init(projectRoot string) {
	l.path = serverLogPath(projectRoot)
	l.follow = true
	l.tail()
}

// tail consumes everything appended to the log file since the last call,
// stopping at the last complete line (a partial write is left for the next
// tick). A truncated file (a fresh `cadr run`) resets the view.
func (l *logView) tail() {
	if l.path == "" {
		return
	}
	f, err := os.Open(l.path)
	if err != nil {
		l.missing = true
		return
	}
	defer f.Close()
	l.missing = false

	fi, err := f.Stat()
	if err != nil {
		return
	}
	if fi.Size() < l.offset {
		l.offset = 0
		l.lines = nil
		l.runCmd = ""
		l.follow = true
		l.scrollFrom = 0
		l.scrollX = 0
	}
	if _, err := f.Seek(l.offset, io.SeekStart); err != nil {
		return
	}
	data, err := io.ReadAll(f)
	if err != nil && len(data) == 0 {
		return
	}
	if n := bytes.LastIndexByte(data, '\n'); n >= 0 {
		l.lines = append(l.lines, strings.Split(string(data[:n]), "\n")...)
		l.offset += int64(n + 1)
		if l.runCmd == "" && len(l.lines) > 0 && strings.HasPrefix(l.lines[0], "$ ") {
			l.runCmd = strings.TrimPrefix(l.lines[0], "$ ")
		}
	}
	if len(l.lines) > maxLogLines {
		l.lines = append([]string(nil), l.lines[len(l.lines)-maxLogLines:]...)
	}
}

// visibleRows is the number of log rows the [3]-Logs panel holds on a terminal
// of the given height: identity panel (3) + panel borders (2) + status row (1)
// are furniture.
func (l logView) visibleRows(height int) int {
	rows := height - 6
	if rows < 1 {
		rows = 1
	}
	return rows
}

// scroll handles the log view's own keys; reports whether the key was consumed.
// j moves down (toward the tail), k moves up (into history) — same as every
// other pane. scrollFrom is clamped here, on the model, so the value can never
// grow past the top of the log.
func (l *logView) scroll(key string, rows int) bool {
	switch key {
	case "k", "up":
		l.follow = false
		l.scrollFrom++
	case "j", "down":
		if l.scrollFrom > 0 {
			l.scrollFrom--
		}
		if l.scrollFrom == 0 {
			l.follow = true
		}
	case "G":
		l.follow = true
		l.scrollFrom = 0
	default:
		return false
	}
	l.clampScroll(rows)
	return true
}

// scrollH handles the log view's horizontal keys; reports whether the key was
// consumed. Horizontal scrolling never changes the vertical follow state.
func (l *logView) scrollH(key string, width int) bool {
	switch key {
	case "h", "left":
		l.scrollX -= logScrollCols
	case "l", "right":
		l.scrollX += logScrollCols
	default:
		return false
	}
	l.clampScrollX(width)
	return true
}

// scrollXBy scrolls horizontally by delta columns (used by the mouse wheel).
func (l *logView) scrollXBy(delta, width int) {
	l.scrollX += delta
	l.clampScrollX(width)
}

// clampScrollX keeps the horizontal offset within the widest line at the
// current content width, so `→N` can never run past the end of the log.
func (l *logView) clampScrollX(width int) {
	if l.scrollX < 0 {
		l.scrollX = 0
	}
	maxX := 0
	for _, line := range l.lines {
		if w := ansi.StringWidth(line); w > maxX {
			maxX = w
		}
	}
	if max := maxX - width; l.scrollX > max {
		l.scrollX = max
	}
	if l.scrollX < 0 {
		l.scrollX = 0
	}
}

func (l *logView) clampScroll(rows int) {
	if rows < 1 {
		rows = 1
	}
	maxScroll := len(l.lines) - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if l.scrollFrom > maxScroll {
		l.scrollFrom = maxScroll
	}
}

func (m ShellModel) updateLogs(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		key := msg.String()
		switch key {
		case "q", "ctrl+c":
			return m, tea.Quit
		}
		if m.logs.scroll(key, m.logs.visibleRows(m.main.height)) {
			return m, nil
		}
		if m.logs.scrollH(key, panelContentWidth(m.main.width)) {
			return m, nil
		}
	case logTickMsg:
		m.logs.tail()
		return m, logTickCmd()
	}
	return m, nil
}

// bodyLines renders the visible slice of the log into the panel interior,
// clipped (never wrapped) to the width available.
func (l logView) bodyLines(width, rows int) []string {
	var body []string
	if l.missing {
		body = append(body, faintStyle.Render("no server logs yet — start your app with: cadr run <command>"))
		return body
	}
	l.clampScroll(rows)
	l.clampScrollX(width)
	total := len(l.lines)
	start := total - rows
	if !l.follow {
		start -= l.scrollFrom
	}
	if start < 0 {
		start = 0
	}
	for i := start; i < total; i++ {
		body = append(body, l.lines[i])
	}
	for i, line := range body {
		body[i] = cutColumns(line, l.scrollX, width)
	}
	return body
}

// cutColumns takes the [offset, offset+width) cell window of a line without
// breaking ANSI escape sequences or wide glyphs.
func cutColumns(line string, offset, width int) string {
	if width <= 0 {
		return ""
	}
	if offset < 0 {
		offset = 0
	}
	return ansi.Cut(line, offset, offset+width)
}

// view is the logs page in the same panel grammar as the workspace: identity
// panel, one full-width [3]-Logs panel (long lines need the width) and the
// status row. name is the project name the identity row leads with; live is the
// shared live signal (nil when there is none).
func (l logView) view(name string, live *bool, width, height int) string {
	info := identityInfo{Name: name, Extra: l.runCmd, Live: live}
	identity := panel("cadr", false,
		[]string{identityLine(info, panelContentWidth(width))}, width, identityRows)

	rows := l.visibleRows(height)
	contentW := panelContentWidth(width)
	l.clampScroll(rows)
	l.clampScrollX(contentW)
	logs := panel("[3]-Logs", true, l.bodyLines(contentW, rows), width, rows+2)

	var state string
	if l.follow {
		state = lipgloss.NewStyle().Foreground(lipgloss.Color("82")).Bold(true).Render("TAIL")
	} else {
		state = lipgloss.NewStyle().Foreground(lipgloss.Color("208")).Bold(true).
			Render(fmt.Sprintf("SCROLLED ↑%d", l.scrollFrom))
	}
	if l.scrollX > 0 {
		state += " " + lipgloss.NewStyle().Foreground(lipgloss.Color("208")).Bold(true).
			Render(fmt.Sprintf("→%d", l.scrollX))
	}
	keys := faintStyle.Render(clipHelp("j/k scroll | h/l sideways | G tail | "+digitHints(), width-2))

	return lipgloss.JoinVertical(lipgloss.Top,
		identity,
		logs,
		statusLine(keys, state, width))
}

// digitHints documents the digit bindings in the status row: the numbers focus
// panels, so the chrome carries its own key map.
func digitHints() string {
	return "0 content | 1 structure | 2 endpoints | 3 logs"
}

// ShellModel hosts the main TUI, the API explorer and the server-log screen in
// one bubbletea program. Key presses go to the active screen; async messages
// (trace events, diff updates, responses) are routed to their owning screen
// always, so both workflows stay live no matter which screen is visible.
type ShellModel struct {
	active int // ScreenMain / ScreenAPI / ScreenLogs
	main   Model
	api    APIModel
	logs   logView

	// liveProbe samples whether a traced app is connected to the listener the
	// shell owns. Sampled at render, so the dot is always current. Nil means no
	// live signal (no dot, no word).
	liveProbe func() bool
}

func NewShell(g *graph.Graph, projectRoot string, endpoints []frameworks.Endpoint, config APIConfig, startScreen int, flow bool) ShellModel {
	shell := ShellModel{
		active: startScreen,
		main:   NewModel(g, projectRoot),
		api:    newAPIModel(endpoints, config, g, false),
	}
	// Both sections name the same project.
	shell.api.projectName = shell.main.projectName()
	if flow {
		shell.main.isMonitoring = true
		shell.main.rightMode = ModeFlow
	}
	shell.logs.init(shell.main.projectRoot)
	if startScreen != ScreenMain && startScreen != ScreenAPI && startScreen != ScreenLogs {
		shell.active = ScreenMain
	}
	shell.syncAPITiles(shell.layout())
	return shell
}

// capturesText reports whether the active screen is in a text-entry mode that
// must own the digit keys (search fields, form inputs).
func (m ShellModel) capturesText() bool {
	switch m.active {
	case ScreenMain:
		return m.main.capturesText()
	case ScreenAPI:
		return m.api.capturesText()
	default:
		return false
	}
}

func (m ShellModel) Init() tea.Cmd {
	return logTickCmd()
}

func (m ShellModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// The api model renders into the tiles this shell lays out, so its scroll
	// budget always matches the panel actually drawn.
	m.syncAPITiles(m.layout())

	switch msg := msg.(type) {
	case tea.MouseMsg:
		return m.handleMouse(msg), nil
	case tea.KeyMsg:
		// The digits focus a section of the workspace page (1 structure,
		// 2 endpoints) or open the logs page (3) — but never while a text
		// input owns the keyboard, where they are just characters.
		if key := msg.String(); !m.capturesText() {
			switch key {
			case "0":
				// 0 focuses the [0] content tile of whichever section is
				// active. The logs page has no content tile, so it stays put.
				switch m.active {
				case ScreenMain:
					m.main.focus = 1
					m.main.rightSelected = 0
				case ScreenAPI:
					m.api.focusRight = true
				}
				return m, nil
			case "1", "2":
				n := int(key[0] - '0')
				m.active = n
				if n == ScreenMain {
					m.main.focus = 0
				} else {
					m.api.focusRight = false
				}
				return m, nil
			case "3":
				m.active = ScreenLogs
				return m, nil
			}
		}
		switch m.active {
		case ScreenMain:
			res, cmd := m.main.Update(msg)
			if nm, ok := res.(Model); ok {
				m.main = nm
			}
			return m, cmd
		case ScreenAPI:
			res, cmd := m.api.Update(msg)
			if nm, ok := res.(APIModel); ok {
				m.api = nm
			}
			return m, cmd
		case ScreenLogs:
			return m.updateLogs(msg)
		}

	// Trace/diff messages always reach the main model: flow and heatmap keep
	// accumulating while the user is on the API screen.
	case TraceEventMsg:
		return m.forwardMain(msg)
	case TraceBatchMsg:
		return m.forwardMain(msg)
	case TraceErrorsMsg:
		return m.forwardMain(msg)
	case DiffUpdatedMsg:
		return m.forwardMain(msg)

	// A finished request always reaches the API model, even if the user has
	// switched back to the structure screen while waiting.
	case responseMsg:
		res, cmd := m.api.Update(msg)
		if nm, ok := res.(APIModel); ok {
			m.api = nm
		}
		return m, cmd

	case logTickMsg:
		m.logs.tail()
		return m, logTickCmd()

	case tea.WindowSizeMsg:
		// Size both children so the hidden screen is correct on first switch.
		res1, _ := m.main.Update(msg)
		if nm, ok := res1.(Model); ok {
			m.main = nm
		}
		res2, _ := m.api.Update(msg)
		if nm, ok := res2.(APIModel); ok {
			m.api = nm
		}
		return m, nil
	}
	return m, nil
}

func (m ShellModel) forwardMain(msg tea.Msg) (tea.Model, tea.Cmd) {
	res, cmd := m.main.Update(msg)
	if nm, ok := res.(Model); ok {
		m.main = nm
	}
	return m, cmd
}

// shellLayout is the workbench budget plus the logs page, all derived from one
// function so both pages and the api child share the same numbers.
type shellLayout struct {
	workbenchRects
	Width  int
	Height int
	Logs   tile // the [3]-Logs panel
}

// layout derives every rect this shell draws: the two workspace columns, the
// section tiles, the logs page and the status row.
func (m ShellModel) layout() shellLayout {
	w, h := m.main.width, m.main.height
	lay := shellLayout{workbenchRects: workbench(w, h, true), Width: w, Height: h}
	lay.Logs = tile{X: 0, Y: identityRows, W: w, H: h - identityRows - 1}
	if lay.Logs.H < 3 {
		lay.Logs.H = 3
	}
	return lay
}

// syncAPITiles injects the rects the api model is rendered into, so the
// explorer's response scroll and body width come from the same layout the
// panel is drawn with.
func (m *ShellModel) syncAPITiles(lay shellLayout) {
	left := lay.Left1
	if lay.twoTiles() {
		left = lay.Left2
	}
	m.main.treeRows = innerRows(lay.Left1.H)
	m.api.tileLeftW, m.api.tileLeftH = left.W, left.H
	m.api.tileContentW, m.api.tileContentH = lay.Content.W, lay.Content.H
}

// muteSections quiets the selection bars of every section except the one that
// owns the keyboard, so exactly one panel reads as focused.
func (m *ShellModel) muteSections() {
	m.main.sectionMuted = m.active != ScreenMain
	m.api.sectionMuted = m.active != ScreenAPI
}

// workspaceKeys is the left half of the workspace status row: the focused
// section's keys plus the digit map.
func (m ShellModel) workspaceKeys() string {
	keys := m.main.keysLine()
	if m.active == ScreenAPI {
		keys = m.api.keysLine()
	}
	return keys + " | " + digitHints()
}

// identityTitle is the identity panel's title. The row is built separately by
// identityInfo: the title carries the tool name, the row the project and state.
func (m ShellModel) identityTitle() string {
	if m.active == ScreenAPI {
		return "cadr api"
	}
	return "cadr"
}

// identityInfo builds the one content row from the focused section: the same
// project name and live dot in every section, the section's own state in
// between.
func (m ShellModel) identityInfo() identityInfo {
	live := liveState(m.liveProbe)
	switch m.active {
	case ScreenAPI:
		info := m.api.identityInfo()
		info.Name = m.main.projectName()
		info.Live = live
		return info
	case ScreenLogs:
		return identityInfo{Name: m.main.projectName(), Extra: m.logs.runCmd, Live: live}
	default:
		info := identityInfo{Name: m.main.projectName(), Extra: m.main.languages, Live: live}
		if m.main.funcCount > 0 {
			info.Counts = fmt.Sprintf("%d fn", m.main.funcCount)
		}
		return info
	}
}

// contentPanel is the [0] tile: the focused section's content (preview, flow,
// impact, response or call graph).
func (m ShellModel) contentPanel(rect tile) string {
	if m.active == ScreenAPI {
		return panel("[0]-"+m.api.contentPanelTitle(), m.api.focusRight,
			strings.Split(m.api.contentPanelView(innerRows(rect.H), panelContentWidth(rect.W)), "\n"),
			rect.W, rect.H)
	}
	return panel("[0]-"+rightPaneTitle(m.main.rightMode, m.main.impactCallees), m.main.focus == 1,
		m.main.contentLines(panelContentWidth(rect.W), innerRows(rect.H)), rect.W, rect.H)
}

func (m ShellModel) View() string {
	if m.main.width == 0 || m.main.height == 0 {
		return "Initializing..."
	}
	lay := m.layout()
	// Render from a copy so the api child sees the tiles even on the first
	// frame, before Update has run. Only the section that owns the keyboard
	// paints its selection bars; the other keeps its cursor but stays quiet, so
	// exactly one panel reads as focused.
	m.syncAPITiles(lay)
	m.muteSections()

	if m.active == ScreenLogs {
		return m.logs.view(m.main.projectName(), liveState(m.liveProbe), lay.Width, lay.Height)
	}

	rects := lay.workbenchRects
	identity := panel(m.identityTitle(), false,
		[]string{identityLine(m.identityInfo(), panelContentWidth(rects.Identity.W))},
		rects.Identity.W, rects.Identity.H)

	tree := panel("[1]-Structure", m.active == ScreenMain && m.main.focus == 0,
		m.main.treeLines(panelContentWidth(rects.Left1.W), innerRows(rects.Left1.H)),
		rects.Left1.W, rects.Left1.H)

	leftTile := rects.Left1
	if rects.twoTiles() {
		leftTile = rects.Left2
	}
	apiLeft := panel("[2]-"+m.api.leftPanelTitle(), m.active == ScreenAPI && !m.api.focusRight,
		strings.Split(m.api.leftPanelView(innerRows(leftTile.H), panelContentWidth(leftTile.W)), "\n"),
		leftTile.W, leftTile.H)

	var leftCols []string
	leftCols = append(leftCols, identity)
	switch {
	case rects.twoTiles():
		leftCols = append(leftCols, tree, apiLeft)
	case m.active == ScreenAPI:
		leftCols = append(leftCols, apiLeft)
	default:
		leftCols = append(leftCols, tree)
	}

	body := lipgloss.JoinHorizontal(lipgloss.Top,
		lipgloss.JoinVertical(lipgloss.Top, leftCols...),
		m.contentPanel(rects.Content))

	keys := faintStyle.Render(clipHelp(m.workspaceKeys(), lay.Width-2))
	return lipgloss.JoinVertical(lipgloss.Top,
		body,
		statusLine(keys, m.main.traceState(), lay.Width))
}

// ShellOptions configures StartUnified.
type ShellOptions struct {
	// StartScreen is the screen the shell lands on (ScreenMain/ScreenAPI/ScreenLogs).
	StartScreen int
	// Flow presets the main TUI to live flow monitoring (`cadr run --tui`):
	// the right pane starts in Flow mode tracking events as they arrive.
	Flow bool
}

// StartUnified runs all three screens in one program. It owns the passive
// trace listener, the crash-record listener and the diff watcher — the same
// background services the standalone main TUI starts — so both workflows stay
// live across screen switches and across editor round-trips.
func StartUnified(g *graph.Graph, projectRoot string, endpoints []frameworks.Endpoint, config APIConfig, opts ShellOptions) error {
	shell := NewShell(g, projectRoot, endpoints, config, opts.StartScreen, opts.Flow)

	var prog *tea.Program
	eventChan := startEventDispatcher(func() *tea.Program { return prog })
	errChan := startErrorDispatcher(func() *tea.Program { return prog })
	listener, _ := tracer.StartListenerWithRootDiag(projectRoot, func(e tracer.Event) {
		eventChan <- e
	}, func(errs []tracer.TraceError) {
		select {
		case errChan <- errs:
		default:
		}
	})
	if listener != nil {
		defer listener.Close()
		shell.liveProbe = func() bool { return listener.Active() > 0 }
	}

	// Live filesystem watcher for instant diff updates from external editors
	// and AI agents.
	fileWatcher, _ := diff.StartWatcher(shell.main.projectRoot, func() {
		if prog != nil {
			prog.Send(DiffUpdatedMsg{})
		}
	})
	if fileWatcher != nil {
		defer fileWatcher.Close()
	}

	// Editor round-trips run inside the program via tea.ExecProcess, so a
	// single run serves the whole session — no quit/restart flash.
	prog = tea.NewProgram(&shell, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err := prog.Run()
	return err
}
