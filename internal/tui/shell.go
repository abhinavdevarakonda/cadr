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

// logView is the deliberately plain screen 3: the same top/bottom bars as the
// other screens, and the body is just the server's log output.
type logView struct {
	path        string
	offset      int64  // bytes of the log already consumed
	lines       []string
	follow      bool   // pinned to the bottom (default)
	scrollFrom  int    // rows up from the bottom when not following
	missing     bool   // log file does not exist (no `cadr run` yet)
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
	}
	if len(l.lines) > maxLogLines {
		l.lines = append([]string(nil), l.lines[len(l.lines)-maxLogLines:]...)
	}
}

// scroll handles the log view's own keys; reports whether the key was consumed.
func (l *logView) scroll(key string) bool {
	switch key {
	case "j", "down":
		l.follow = false
		l.scrollFrom++
	case "k", "up":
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
	return true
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
		if m.logs.scroll(key) {
			return m, nil
		}
	case logTickMsg:
		m.logs.tail()
		return m, logTickCmd()
	}
	return m, nil
}

func (l logView) view(project string, width, height int) string {
	// Top bar: same shape as the main TUI's title bar, plus the run command.
	title := faintStyle.Render("cadr") + faintStyle.Render(" | ") +
		textStyle.Render(fitLine("project: "+project, width))
	topBar := lipgloss.NewStyle().
		Width(width).
		Border(lipgloss.NormalBorder(), false, false, true, false).
		BorderForeground(lipgloss.Color("240")).
		Render(title)

	// Bottom bar: project + mode on the left, follow state and the switch
	// hint on the right — mirroring the main TUI's status bar.
	var statusRight string
	if l.follow {
		statusRight = lipgloss.NewStyle().Foreground(lipgloss.Color("82")).Bold(true).Render("TAIL")
	} else {
		statusRight = lipgloss.NewStyle().Foreground(lipgloss.Color("208")).Bold(true).
			Render(fmt.Sprintf("SCROLLED ↑%d", l.scrollFrom))
	}
	if width >= 80 {
		statusRight += faintStyle.Render("  1 main · 2 api · 3 logs")
	}
	statusLeft := " " + textStyle.Render(project) + " · " +
		lipgloss.NewStyle().Foreground(brightYellow).Render("logs")
	gap := width - lipgloss.Width(statusLeft) - lipgloss.Width(statusRight) - 1
	if gap < 1 {
		gap = 1
	}
	bottomBar := lipgloss.NewStyle().
		Width(width).
		MaxWidth(width).
		Border(lipgloss.NormalBorder(), true, false, false, false).
		BorderForeground(lipgloss.Color("240")).
		Foreground(lipgloss.Color("252")).
		Render(statusLeft + strings.Repeat(" ", gap) + statusRight)

	bodyHeight := height - lipgloss.Height(topBar) - lipgloss.Height(bottomBar) - 3
	if bodyHeight < 1 {
		bodyHeight = 1
	}

	body := make([]string, 0, bodyHeight+2)
	body = append(body, headerStyle.Width(width).Render("> Server Logs"), "")

	if l.missing {
		body = append(body, "  "+faintStyle.Render("no server logs yet — start your app with: cadr run <command>"))
	} else {
		l.clampScroll(bodyHeight)
		total := len(l.lines)
		start := total - bodyHeight
		if !l.follow {
			start -= l.scrollFrom
		}
		if start < 0 {
			start = 0
		}
		for i := start; i < total; i++ {
			body = append(body, clipLogs(l.lines[i], width))
		}
	}

	content := lipgloss.JoinVertical(lipgloss.Left,
		topBar,
		strings.Join(body, "\n"),
		bottomBar,
	)
	return content
}

// clipLogs hard-wraps a log line to the terminal width so long lines never
// break the layout (the last row wins, like the other panes).
func clipLogs(line string, width int) string {
	if width < 4 {
		width = 4
	}
	if len(line) <= width-2 {
		return "  " + line
	}
	return "  " + line[len(line)-(width-2):]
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
}

func NewShell(g *graph.Graph, projectRoot string, endpoints []frameworks.Endpoint, config APIConfig, startScreen int) ShellModel {
	shell := ShellModel{
		active: startScreen,
		main:   NewModel(g, projectRoot),
		api:    newAPIModel(endpoints, config, g, false),
	}
	shell.api.inShell = true
	shell.logs.init(shell.main.projectRoot)
	if startScreen != ScreenMain && startScreen != ScreenAPI && startScreen != ScreenLogs {
		shell.active = ScreenMain
	}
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
	switch msg := msg.(type) {
	case tea.KeyMsg:
		// Digit shortcuts switch screens — but never while a text input owns
		// the keyboard, where "1"/"2"/"3" are just characters.
		if key := msg.String(); !m.capturesText() {
			switch key {
			case "1", "2", "3":
				n := int(key[0] - '0')
				if n != m.active {
					m.active = n
				}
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

func (m ShellModel) View() string {
	switch m.active {
	case ScreenAPI:
		return m.api.View()
	case ScreenLogs:
		return m.logs.view(m.main.projectPath, m.main.width, m.main.height)
	default:
		return m.main.View()
	}
}

// StartUnified runs all three screens in one program. It owns the passive
// trace listener, the crash-record listener and the diff watcher — the same
// background services the standalone main TUI starts — so both workflows stay
// live across screen switches and across editor round-trips.
func StartUnified(g *graph.Graph, projectRoot string, endpoints []frameworks.Endpoint, config APIConfig, startScreen int) error {
	shell := NewShell(g, projectRoot, endpoints, config, startScreen)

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

	for {
		prog = tea.NewProgram(&shell, tea.WithAltScreen())
		finalModel, err := prog.Run()
		if err != nil {
			return err
		}
		sm, ok := finalModel.(ShellModel)
		if !ok {
			return nil
		}
		shell = sm

		// Editor round-trips: either child may request one. After the editor
		// exits, restore state and re-run the program (both children keep
		// everything else: selections, scroll, history, caches).
		if shell.main.itemToOpen != nil {
			openEditor(shell.main.itemToOpen)
			shell.main.itemToOpen = nil
			if shell.main.diffMgr != nil {
				if diffs, err := shell.main.diffMgr.ScanAll(); err == nil {
					shell.main.diffMap = diffs
				}
			}
			shell.main.refreshTree()
			continue
		}
		if shell.api.itemToOpen != nil {
			openAPIEditor(shell.api.itemToOpen)
			shell.api.itemToOpen = nil
			continue
		}
		if shell.api.tempFileToOpen != "" {
			openAPIEditor(&LocationToOpen{Path: shell.api.tempFileToOpen})
			if shell.api.tempFileIsBody {
				if data, err := os.ReadFile(shell.api.tempFileToOpen); err == nil {
					shell.api.bodyInput.SetValue(string(data))
				}
			}
			_ = os.Remove(shell.api.tempFileToOpen)
			shell.api.tempFileToOpen = ""
			shell.api.tempFileIsBody = false
			continue
		}
		return nil
	}
}
