package tui

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavdevarakonda/cadr/internal/analyzer"
	"github.com/abhinavdevarakonda/cadr/internal/diff"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// brightYellow is the highlight colour shared by the active-function marker and
// the diff/language accents.
const brightYellow = lipgloss.Color("3")

var (
	textStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	selectedStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(lipgloss.Color("252"))
	headerStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Bold(true).Border(lipgloss.NormalBorder(), false, false, true, false).BorderForeground(lipgloss.Color("240"))
	faintStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	diffBadgeStyle = lipgloss.NewStyle().Foreground(brightYellow)
	paneStyle      = lipgloss.NewStyle().Padding(1, 2)
	dirIconStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#A1A578")) // sage white folder icons
	fileIconStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#AFB3A7")) // light file icons

	/* palette: jellybeans
	dirStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("103"))            // blue
	funcStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("107"))            // green
	glowStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("222")).Bold(true) // yellow
	*/

	// adaptive (follows your terminal theme exactly)
	dirStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))     // blue
	funcStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))     // green
	glowStyle = lipgloss.NewStyle().Foreground(brightYellow).Bold(true) // yellow

	// heatmap styles
	heatLow     = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))  // Soft Green
	heatMed     = lipgloss.NewStyle().Foreground(lipgloss.Color("214")) // Warm Orange
	heatHigh    = lipgloss.NewStyle().Foreground(lipgloss.Color("196")) // Vivid Red
	heatBlazing = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true).Underline(true)

	// errStyle marks a function where the traced run crashed.
	errStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)

	// markStyle is the Flow pane's bookmark flag. Orange so it never reads as
	// the yellow playhead or the red error badge.
	markStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("208")).Bold(true)

	// icon config
	useNerdIcons = true

	iconOpen   = "[-] "
	iconClosed = "[+] "
	iconFile   = ". "
	iconFunc   = "f "

	nerdOpen   = "\uf07c "
	nerdClosed = "\uf07b "
	nerdFile   = "\uf15b "
	nerdFunc   = "ƒ "
)

type Mode string

const (
	ModePreview Mode = "preview"
	ModeImpact  Mode = "impact"
	ModeFlow    Mode = "flow"
)

type TraceEventMsg tracer.Event

// TraceErrorsMsg carries crash records parsed from the run's stderr.
type TraceErrorsMsg struct{ Errors []tracer.TraceError }
type TraceBatchMsg []tracer.Event
type DiffUpdatedMsg struct{}

type Model struct {
	graph         *graph.Graph
	items         []TreeItem
	expanded      map[string]bool
	selected      int
	treeScroll    int // top visible tree item; decoupled from selection
	treeRows      int // interior rows of the tree tile when hosted by the shell
	width         int
	height        int
	rightMode     Mode
	impactCallees bool // false: callers, true: callees
	previewScroll int
	focus         int // 0: left, 1: right
	rightItems    []analyzer.ImpactResult
	rightSelected int

	// Flow & Heatmap fields
	history      []tracer.Event
	playhead     int
	isLive       bool
	isMonitoring bool
	hitCounts    map[string]int  // ID -> count (enter events only)
	errored      map[string]bool // ID -> the function's latest invocation failed
	erroredRows  map[int]bool    // history index -> that invocation failed
	seenErrs     map[string]bool // crash record already applied
	errText      string          // most recent crash message, right-pane footer
	rightScroll  int

	// marks bookmarks history rows in the Flow pane (`m` / `[` / `]` / `M`).
	// Keyed by history index because history is append-only today; if history
	// eviction ever lands, groupMarked/markCount/toggleMark/jumpMark are the only
	// places that need re-keying (a monotonic row id or (ctx, span)).
	marks map[int]bool

	// Tree view bookkeeping (parallel to history, enter events only).
	depths      []int
	ctxs        []string
	ctxRoots    []bool
	parentIdx   []int // parent enter index, -1 for a context root
	lastChild   []bool
	lastAtDepth map[string]map[int]int // ctx -> depth -> history index (preorder)
	spanIndex   map[int64]int
	spanCtx     map[int64]string
	parentSpan  map[int64]int64
	childDur    map[int64]int64
	durNs       map[int64]int64
	selfNs      map[int64]int64
	ctxStack    map[string][]int

	// sectionMuted is set by the unified shell when another section owns the
	// keyboard: the cursor stays put but its loud selection bar is quieted, so
	// exactly one panel reads as focused.
	sectionMuted bool

	// Search & QoL
	searching   bool
	searchText  string
	followLive  bool
	pendingG    bool
	oldExpanded map[string]bool // Backups for "c" toggle
	showHelp    bool

	// Status bar info (computed once)
	languages   string // file extensions in play ("go, js, py"); empty when none
	funcCount   int
	projectPath string

	// liveProbe samples whether a traced app is connected to the listener this
	// TUI owns. Nil means "no live signal" (no dot, no word).
	liveProbe func() bool

	// Diff tracking
	projectRoot string
	diffMgr     *diff.Manager
	diffMap     map[string]*diff.FileDiff
}

type TreeItem struct {
	ID        string // node ID
	Name      string
	Path      string
	Line      int
	Depth     int
	Type      graph.NodeType
	HasC      bool   // has children
	HasDiff   bool   // has unacknowledged diff
	DiffAge   string // e.g. "5m ago"
	ShowBadge bool   // true if badge should be shown on this tree row (suppressed when expanded)
}

func NewModel(g *graph.Graph, projectRoot string) Model {
	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		absRoot = projectRoot
	}

	m := Model{
		graph:         g,
		projectRoot:   absRoot,
		expanded:      make(map[string]bool),
		rightMode:     ModePreview,
		impactCallees: false,
		isLive:        true,
		followLive:    true,
		hitCounts:     make(map[string]int),
		errored:       make(map[string]bool),
		erroredRows:   make(map[int]bool),
		seenErrs:      make(map[string]bool),
		marks:         make(map[int]bool),
		lastAtDepth:   make(map[string]map[int]int),
		spanIndex:     make(map[int64]int),
		spanCtx:       make(map[int64]string),
		parentSpan:    make(map[int64]int64),
		childDur:      make(map[int64]int64),
		durNs:         make(map[int64]int64),
		selfNs:        make(map[int64]int64),
		ctxStack:      make(map[string][]int),
		diffMgr:       diff.NewManager(absRoot),
		diffMap:       make(map[string]*diff.FileDiff),
	}

	if diffs, err := m.diffMgr.ScanAll(); err == nil {
		m.diffMap = diffs
	}

	// Resolve the project name from the given root path
	if projectRoot == "." || projectRoot == "" {
		if wd, err := os.Getwd(); err == nil {
			m.projectPath = filepath.Base(wd)
		} else {
			m.projectPath = "."
		}
	} else {
		absPath, err := filepath.Abs(projectRoot)
		if err == nil {
			m.projectPath = filepath.Base(absPath)
		} else {
			m.projectPath = filepath.Base(projectRoot)
		}
	}

	// Compute stats for the identity row. Languages are shown as the file
	// extensions themselves so the row stays short and tells you exactly which
	// file kinds the project has.
	langSet := make(map[string]bool)
	for _, n := range g.Nodes {
		if n.Type == graph.FunctionNode {
			m.funcCount++
		}
		if n.Type == graph.FileNode {
			switch ext := filepath.Ext(n.Name); ext {
			case ".go", ".py", ".js", ".ts", ".rb", ".rs", ".java", ".cs":
				langSet[strings.TrimPrefix(ext, ".")] = true
			}
		}
	}
	langs := make([]string, 0, len(langSet))
	for l := range langSet {
		langs = append(langs, l)
	}
	sort.Strings(langs)
	m.languages = strings.Join(langs, ", ")

	// Expand root directory by default (often ".")
	m.expanded["."] = true
	// Expand only the root by default for better clarity
	m.expanded["."] = true
	m.expanded["/"] = true
	// Also expand the first level children of root if they are common dirs
	for id, n := range g.Nodes {
		if n.Type == graph.DirectoryNode && (n.Name == "cmd" || n.Name == "internal" || n.Name == "pkg") {
			m.expanded[id] = true
		}
	}

	m.refreshTree()
	return m
}

func (m *Model) refreshTree() {
	var items []TreeItem

	// Build a tree from contains edges
	children := make(map[string][]*graph.Node)
	roots := make(map[string]*graph.Node)
	hasParent := make(map[string]bool)

	for _, e := range m.graph.Edges {
		if e.Type == graph.ContainsEdge {
			fromNode := m.graph.Nodes[e.From]
			toNode := m.graph.Nodes[e.To]
			if fromNode != nil && toNode != nil {
				children[e.From] = append(children[e.From], toNode)
				hasParent[e.To] = true
			}
		}
	}

	for id, n := range m.graph.Nodes {
		if !hasParent[id] && (n.Type == graph.DirectoryNode || n.Type == graph.FileNode) {
			roots[id] = n
		}
	}

	var rootList []*graph.Node
	for _, n := range roots {
		rootList = append(rootList, n)
	}
	sortNodes(rootList)

	var walk func(n *graph.Node, depth int)
	walk = func(n *graph.Node, depth int) {
		c := children[n.ID]
		sortNodes(c)

		hasC := len(c) > 0

		name := n.Name
		if n.Type == graph.DirectoryNode {
			name += string(filepath.Separator)
		}

		hasDiff := false
		showBadge := false
		diffAge := ""
		relPath := filepath.Clean(n.Path)

		if m.diffMap != nil {
			switch n.Type {
			case graph.FileNode:
				if fd := m.diffMap[relPath]; fd != nil {
					hasDiff = true
					diffAge = diff.FormatRelativeTime(fd.ModTime)
					if !m.expanded[n.ID] || !hasC {
						showBadge = true
					}
				}
			case graph.FunctionNode:
				if fd := m.diffMap[relPath]; fd != nil {
					if fd.FunctionHasDiff(n.Line, n.EndLine) {
						hasDiff = true
						showBadge = true
						diffAge = diff.FormatRelativeTime(fd.ModTime)
					}
				}
			case graph.DirectoryNode:
				prefix := relPath
				if prefix == "." {
					prefix = ""
				} else if !strings.HasSuffix(prefix, "/") {
					prefix += "/"
				}
				var latest time.Time
				for dRel, fd := range m.diffMap {
					if fd == nil {
						continue
					}
					if prefix == "" || strings.HasPrefix(dRel, prefix) {
						hasDiff = true
						if fd.ModTime.After(latest) {
							latest = fd.ModTime
						}
					}
				}
				if hasDiff {
					diffAge = diff.FormatRelativeTime(latest)
					if !m.expanded[n.ID] {
						showBadge = true
					}
				}
			}
		}

		items = append(items, TreeItem{
			ID:        n.ID,
			Name:      name,
			Path:      n.Path,
			Line:      n.Line,
			Depth:     depth,
			Type:      n.Type,
			HasC:      hasC,
			HasDiff:   hasDiff,
			DiffAge:   diffAge,
			ShowBadge: showBadge,
		})

		if m.expanded[n.ID] {
			for _, child := range c {
				walk(child, depth+1)
			}
		}
	}

	for _, rt := range rootList {
		walk(rt, 0)
	}

	m.items = items
	// ensure bounds
	if m.selected >= len(m.items) {
		m.selected = len(m.items) - 1
	}
	if m.selected < 0 {
		m.selected = 0
	}
}

func sortNodes(nodes []*graph.Node) {
	sort.Slice(nodes, func(i, j int) bool {
		// Dirs first, then files, then functions
		if nodes[i].Type != nodes[j].Type {
			weight := func(t graph.NodeType) int {
				switch t {
				case graph.DirectoryNode:
					return 1
				case graph.FileNode:
					return 2
				case graph.FunctionNode:
					return 3
				}
				return 4
			}
			return weight(nodes[i].Type) < weight(nodes[j].Type)
		}
		// same type, sort by line if function, else by name
		if nodes[i].Type == graph.FunctionNode {
			return nodes[i].Line < nodes[j].Line
		}
		return nodes[i].Name < nodes[j].Name
	})
}

func (m *Model) syncToHistory() {
	if len(m.history) == 0 || m.playhead >= len(m.history) {
		return
	}
	msg := m.history[m.playhead]

	// 1. Find the node ID in the graph
	var targetNodeID string
	for id, n := range m.graph.Nodes {
		if n.Type == graph.FunctionNode && (n.Name == msg.Name || strings.HasSuffix(msg.Name, "."+n.Name)) && strings.HasSuffix(msg.File, n.Path) {
			targetNodeID = id
			break
		}
	}

	if targetNodeID != "" {
		// 2. Auto-Expand all parents
		curr := targetNodeID
		for {
			parentID := ""
			for _, e := range m.graph.Edges {
				if e.To == curr && e.Type == graph.ContainsEdge {
					parentID = e.From
					break
				}
			}
			if parentID == "" {
				break
			}
			m.expanded[parentID] = true
			curr = parentID
		}

		m.refreshTree()

		// 3. Select the item
		for i, item := range m.items {
			if item.ID == targetNodeID {
				m.selected = i
				break
			}
		}
	}
}

func getSignature(path string, line int) string {
	if path == "" || line <= 0 {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	currentLine := 1
	for scanner.Scan() {
		if currentLine == line {
			return strings.TrimSpace(scanner.Text())
		}
		currentLine++
	}
	return ""
}

// applyTraceEvent consumes one raw event. Enter events become rows; exit events
// annotate the matching enter node with duration/self-time. This keeps
// m.history, the hit heatmap and the 'Hit N/M' counter enter-only, so existing
// semantics are unchanged even though the wire now carries both halves.
// applyTraceErrors localizes each crash to a graph node and turns that function red
// in the tree. The newest useful message is kept for the status bar.
//
// One failed import can print several tracebacks (uvicorn re-raises), so marks are
// taken from every record and the *innermost resolvable* frame, while the status
// text prefers a record that both resolves and carries a message.
func (m *Model) applyTraceErrors(errs []tracer.TraceError) {
	if len(errs) == 0 {
		return
	}
	funcs := m.staticFuncs()

	type pick struct {
		e    tracer.TraceError
		id   string
		file string
		line int
	}
	score := func(p pick) int {
		s := 0
		if p.id != "" {
			s += 2
		}
		if p.e.Message != "" {
			s++
		}
		return s
	}
	var best *pick
	for _, e := range errs {
		p := pick{e: e, file: e.File, line: e.Line}
		for _, f := range framesInnermostFirst(e) {
			if !m.inProject(f.File) {
				continue // library/runtime frame: not ours to mark
			}
			// The innermost frame in project code is the answer, whether or not it
			// resolves: never slide outward to a caller.
			if id, ok := tracer.LookupContaining(funcs, f.File, f.Line); ok {
				p.id, p.file, p.line = id, f.File, f.Line
			}
			break
		}
		// Only a complete record is authoritative: while a traceback is still arriving,
		// the innermost frame received so far is a caller, and marking it would red a
		// function that never failed. The message line lands last for Python and with
		// the header for Go.
		if p.id != "" && e.Message != "" {
			// The same record arrives again on every later batch (cadr run re-sends the
			// whole stderr ring), so an already-applied record must not re-mark a
			// function that has since recovered.
			if sig := errorSignature(e); !m.seenErrs[sig] {
				m.seenErrs[sig] = true
				m.markInvocation(p.id)
			}
		}
		if best == nil || score(p) >= score(*best) {
			pick := p
			best = &pick
		}
	}

	if best == nil {
		return
	}
	m.errText = clipRunes(errorStatusText(best.e, best.file, best.line), 84)
}

// framesInnermostFirst returns the frames to try for localization, innermost first.
// Go prints the failing frame first; Python's "most recent call last" prints it last.
func framesInnermostFirst(e tracer.TraceError) []tracer.Frame {
	if len(e.Frames) == 0 {
		if e.File == "" {
			return nil
		}
		return []tracer.Frame{{Fn: e.Fn, File: e.File, Line: e.Line}}
	}
	if e.Kind != tracer.ErrException {
		return e.Frames
	}
	out := make([]tracer.Frame, 0, len(e.Frames))
	for i := len(e.Frames) - 1; i >= 0; i-- {
		out = append(out, e.Frames[i])
	}
	return out
}

// errorStatusText renders the one-line status bar summary of a failure.
func errorStatusText(e tracer.TraceError, file string, line int) string {
	msg := e.Message
	if msg == "" {
		msg = e.Kind
	}
	if msg == "" {
		msg = "error"
	}
	if file == "" {
		return msg
	}
	return msg + " · " + shortTail(file) + ":" + strconv.Itoa(line)
}

// shortTail keeps the last two path elements: enough to identify a file in the
// status bar without pushing the message out of view.
func shortTail(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	if len(parts) <= 2 {
		return p
	}
	return strings.Join(parts[len(parts)-2:], "/")
}

// inProject reports whether a frame's file belongs to the analyzed project. Library,
// runtime and site-packages frames are skipped so localization cannot walk out of the
// user's code.
func (m *Model) inProject(file string) bool {
	if file == "" {
		return false
	}
	f, err := filepath.Abs(file)
	if err != nil {
		return false
	}
	root, err := filepath.Abs(m.projectRoot)
	if err != nil {
		return false
	}
	if underPath(f, root) {
		return true
	}
	// macOS: the temp dir is /var/folders/... while its resolved form is
	// /private/var/folders/..., so both sides must be resolved before comparing.
	if resolved, rerr := filepath.EvalSymlinks(root); rerr == nil {
		root = resolved
	}
	if dir, derr := filepath.EvalSymlinks(filepath.Dir(f)); derr == nil {
		f = filepath.Join(dir, filepath.Base(f))
	}
	return underPath(f, root)
}

// underPath reports whether p is root or lives inside it.
func underPath(p, root string) bool {
	root = strings.TrimSuffix(root, string(filepath.Separator))
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}

// markInvocation records a failure against the invocation that most recently ran the
// function, and flags the function itself. A function stays flagged until it runs
// again, so a later batch re-sending the same traceback cannot resurrect a function
// that has since recovered.
func (m *Model) markInvocation(id string) {
	if id == "" {
		return
	}
	m.errored[id] = true
	for i := len(m.history) - 1; i >= 0; i-- {
		if matchesFunctionName(m.history[i].Name, id) {
			m.erroredRows[i] = true
			return
		}
	}
}

// noteReentry clears the function-level mark when the function runs again: its latest
// invocation is no longer known to have failed. Historical rows keep their mark.
func (m *Model) noteReentry(name string) {
	for id := range m.errored {
		if matchesFunctionName(name, id) {
			delete(m.errored, id)
		}
	}
}

// errorSignature identifies one crash record across batches.
func errorSignature(e tracer.TraceError) string {
	return e.Kind + "|" + e.Message + "|" + e.Fn + "|" + strconv.Itoa(e.Line)
}

// rowErrored reports whether any invocation in the group failed.
func (m *Model) rowErrored(g flowGroup) bool {
	for i := g.start; i <= g.end; i++ {
		if m.erroredRows[i] {
			return true
		}
	}
	return false
}

// matchesFunctionName compares a trace/event name with a graph node id, either of
// which may be qualified.
func matchesFunctionName(name, id string) bool {
	if name == "" || id == "" {
		return false
	}
	return name == id || strings.HasSuffix(id, "."+name) || strings.HasSuffix(name, "."+id)
}

// isErrored reports whether a function name refers to a function where the run
// failed. Trace events carry either a short name or a qualified one while
// m.errored is keyed by graph node id, so compare on a dotted suffix.
func (m *Model) isErrored(name string) bool {
	if name == "" || len(m.errored) == 0 {
		return false
	}
	for id := range m.errored {
		if id == name || strings.HasSuffix(id, "."+name) || strings.HasSuffix(name, "."+id) {
			return true
		}
	}
	return false
}

// staticFuncs exposes the graph as source ranges, keyed by node ID so a resolved
// name is directly usable as a tree key.
func (m *Model) staticFuncs() []tracer.StaticFunc {
	out := make([]tracer.StaticFunc, 0, len(m.graph.Nodes))
	for _, n := range m.graph.Nodes {
		if n.Type == graph.FunctionNode {
			out = append(out, tracer.StaticFunc{ID: n.ID, Name: n.Name, File: n.Path, Line: n.Line, EndLine: n.EndLine})
		}
	}
	return out
}

// fitLine truncates s to at most width terminal cells, adding an ellipsis when it
// cuts. Counted in runes so a bar can never exceed the terminal width.
func fitLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return clipRunes(s, width)
}

// clipRunes truncates s to at most n runes, adding an ellipsis when it cuts.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

func (m *Model) applyTraceEvent(e tracer.Event) {
	e = tracer.NormalizeEvent(e)

	if e.Ev == tracer.EvExit {
		idx, ok := m.spanIndex[e.Span]
		if !ok {
			return
		}
		start := m.history[idx].TS
		var dur int64
		if e.TS >= start {
			dur = e.TS - start
		}
		m.durNs[e.Span] = dur
		self := dur - m.childDur[e.Span]
		if self < 0 {
			self = 0
		}
		m.selfNs[e.Span] = self
		if ps := m.parentSpan[e.Span]; ps > 0 {
			m.childDur[ps] += dur
		}
		if ctx, ok := m.spanCtx[e.Span]; ok {
			st := m.ctxStack[ctx]
			for i := len(st) - 1; i >= 0; i-- {
				if m.history[st[i]].Span == e.Span {
					m.ctxStack[ctx] = st[:i]
					break
				}
			}
		}
		return
	}

	// .NET reports a position inside the handler. The graph knows which function that
	// is, also for overloads and lambdas, which share a name or have none.
	if e.Lang == "csharp" {
		if id, ok := tracer.LookupContaining(m.staticFuncs(), e.File, e.Line); ok {
			e.Name = id
		}
	}

	// Enter (legacy v1 events normalize to enter). A function that runs again is no
	// longer known to be broken; the tree red clears while old Flow rows keep theirs.
	m.noteReentry(e.Name)

	ctx := e.Ctx
	stack := m.ctxStack[ctx]
	depth := len(stack)
	idx := len(m.history)
	m.history = append(m.history, e)
	m.depths = append(m.depths, depth)
	m.ctxs = append(m.ctxs, ctx)
	ctxRoot := idx == 0 || ctx != m.ctxs[idx-1]
	m.ctxRoots = append(m.ctxRoots, ctxRoot)
	m.lastChild = append(m.lastChild, true)
	if depth == 0 {
		m.parentIdx = append(m.parentIdx, -1)
	} else {
		m.parentIdx = append(m.parentIdx, stack[depth-1])
	}
	// Preorder last-child, per context: a new row at depth d closes every
	// deeper subtree (those rows become last children) and is a sibling of any
	// previous row at depth d (that row is no longer last).
	mad := m.lastAtDepth[ctx]
	if mad == nil {
		mad = make(map[int]int)
		m.lastAtDepth[ctx] = mad
	}
	for dd, pi := range mad {
		if dd > depth {
			m.lastChild[pi] = true
			delete(mad, dd)
		}
	}
	if prev, ok := mad[depth]; ok {
		m.lastChild[prev] = false
	}
	mad[depth] = idx
	if e.Span > 0 {
		m.spanIndex[e.Span] = idx
		m.spanCtx[e.Span] = ctx
		m.childDur[e.Span] = 0
		if depth > 0 {
			m.parentSpan[e.Span] = m.history[stack[depth-1]].Span
		}
	}
	m.ctxStack[ctx] = append(stack, idx)

	// Heatmap: enter events only, so counts and heat thresholds are unchanged.
	if n, ok := m.graph.Nodes[e.Name]; ok && n.Type == graph.FunctionNode && strings.HasSuffix(e.File, n.Path) {
		m.hitCounts[e.Name]++
		return
	}
	for id, n := range m.graph.Nodes {
		if n.Type == graph.FunctionNode && (n.Name == e.Name || strings.HasSuffix(e.Name, "."+n.Name)) && strings.HasSuffix(e.File, n.Path) {
			m.hitCounts[id]++
			break
		}
	}
}

func (m *Model) rowLast(i int) bool {
	if i >= len(m.lastChild) {
		return true
	}
	return m.lastChild[i]
}

// treeBars returns the vertical continuation bars for row i's ancestors above
// its immediate parent (the level-1..depth-2 prefixes), outermost first. Roots
// never draw a continuation bar.
func (m *Model) treeBars(i int) string {
	if i >= len(m.parentIdx) {
		return ""
	}
	// Skip the immediate parent: its connector is drawn separately.
	p := m.parentIdx[i]
	if p >= 0 && p < len(m.parentIdx) {
		p = m.parentIdx[p]
	}
	var parts []string
	for ; p >= 0 && p < len(m.parentIdx); p = m.parentIdx[p] {
		switch {
		case p < len(m.depths) && m.depths[p] == 0:
			parts = append(parts, "   ")
		case p < len(m.lastChild) && m.lastChild[p]:
			parts = append(parts, "   ")
		default:
			parts = append(parts, "│  ")
		}
	}
	for l, r := 0, len(parts)-1; l < r; l, r = l+1, r-1 {
		parts[l], parts[r] = parts[r], parts[l]
	}
	return strings.Join(parts, "")
}

// flowGroup is one display row in the Flow pane: the history indices start..end
// that render together. start == end is a normal row; end > start is a run of
// consecutive repeated sibling calls rendered as one collapsed row.
type flowGroup struct {
	start, end int
}

// flowGroups is the Flow pane's display-row model over m.history. A maximal run
// of rows with the same Name, depth, parentIdx and context forms one group; a
// run of two or more is collapsed (`worker ×3`), a singleton renders unchanged.
// Grouping requires the same parentIdx, so look-alike calls under different
// parents (`__read_lines` under two different `load_*` functions) stay separate,
// and the same context, so a context switch (▸) is never hidden.
func (m *Model) flowGroups() []flowGroup {
	n := len(m.history)
	groups := make([]flowGroup, 0, n)
	for i := 0; i < n; {
		j := i
		for j+1 < n && m.sameFlowRow(i, j+1) {
			j++
		}
		groups = append(groups, flowGroup{start: i, end: j})
		i = j + 1
	}
	return groups
}

// sameFlowRow reports whether history rows i and j may collapse together.
func (m *Model) sameFlowRow(i, j int) bool {
	if i < 0 || j < 0 || i >= len(m.history) || j >= len(m.history) {
		return false
	}
	if m.history[i].Name != m.history[j].Name {
		return false
	}
	if m.depthAt(i) != m.depthAt(j) {
		return false
	}
	if m.parentIdxAt(i) != m.parentIdxAt(j) {
		return false
	}
	return m.ctxAt(i) == m.ctxAt(j)
}

func (m *Model) depthAt(i int) int {
	if i >= 0 && i < len(m.depths) {
		return m.depths[i]
	}
	return 0
}

func (m *Model) parentIdxAt(i int) int {
	if i >= 0 && i < len(m.parentIdx) {
		return m.parentIdx[i]
	}
	return -1
}

func (m *Model) ctxAt(i int) string {
	if i >= 0 && i < len(m.ctxs) {
		return m.ctxs[i]
	}
	return ""
}

// flowGroupIndex maps a history index to its display row. A stale or empty
// playhead clamps to the first/last valid row instead of panicking.
func flowGroupIndex(groups []flowGroup, playhead int) int {
	if len(groups) == 0 {
		return 0
	}
	if playhead < 0 {
		return 0
	}
	for gi, g := range groups {
		if playhead <= g.end {
			return gi
		}
	}
	return len(groups) - 1
}

// flowStep moves the playhead by delta **display rows** in the Flow pane. A
// collapsed run of repeated calls is one row, so one keypress crosses it
// instead of crawling through every hidden history index (the UI would not
// change until the run ended). playhead lands on the target row's first
// history index.
func (m *Model) flowStep(delta int) {
	groups := m.flowGroups()
	if len(groups) == 0 {
		return
	}
	cur := flowGroupIndex(groups, m.playhead)
	next := cur + delta
	if next < 0 {
		next = 0
	}
	if next >= len(groups) {
		next = len(groups) - 1
	}
	if next == cur {
		return
	}
	m.playhead = groups[next].start
	m.syncToHistory()
}

// groupMarked reports whether any history row in the display row is marked: a
// mark on a hidden member of a collapsed run marks the `name ×N` row, because
// that is the row the user can see.
func (m *Model) groupMarked(g flowGroup) bool {
	for i := g.start; i <= g.end; i++ {
		if m.marks[i] {
			return true
		}
	}
	return false
}

// markCount is the number of marked history rows, for the status row.
func (m *Model) markCount() int {
	return len(m.marks)
}

// toggleMark marks or unmarks the playhead's row. Marking exists in the Flow
// pane only; there is nothing bookmarkable in Preview or Impact.
func (m *Model) toggleMark() {
	if m.rightMode != ModeFlow || len(m.history) == 0 {
		return
	}
	if m.playhead < 0 || m.playhead >= len(m.history) {
		return
	}
	if m.marks[m.playhead] {
		delete(m.marks, m.playhead)
		return
	}
	m.marks[m.playhead] = true
}

// jumpMark moves the playhead to the next (delta 1) or previous (delta -1)
// marked display row, clamped at the ends — no wrap. The playhead lands on the
// target group's first history index and live tracking stops for the same
// reason `H` stops it: otherwise the next trace event drags the playhead back to
// the newest row and the jump is invisible.
func (m *Model) jumpMark(delta int) {
	if m.markCount() == 0 {
		return
	}
	groups := m.flowGroups()
	if len(groups) == 0 {
		return
	}
	cur := flowGroupIndex(groups, m.playhead)
	for k := cur + delta; k >= 0 && k < len(groups); k += delta {
		if m.groupMarked(groups[k]) {
			m.playhead = groups[k].start
			m.isLive = false
			m.syncToHistory()
			return
		}
	}
}

// renderFlowRow renders one display row: a single history row, or a collapsed
// run (`name ×N [Σ total]`, heat from the run's max self-time, cursor when the
// playhead is anywhere inside the run). Bars/connector come from the run's last
// member so the collapse does not change sibling layout.
func (m *Model) renderFlowRow(g flowGroup) string {
	hit := m.history[g.start]
	cursor := "  "
	focused := m.playhead >= g.start && m.playhead <= g.end
	if focused {
		cursor = "> "
	}
	depth := m.depthAt(g.start)
	isRoot := g.start < len(m.ctxRoots) && m.ctxRoots[g.start]
	bars := m.treeBars(g.start)
	conn := ""
	if depth > 0 {
		if m.rowLast(g.end) {
			conn = "└─ "
		} else {
			conn = "├─ "
		}
	}
	marker := ""
	if isRoot {
		marker = "▸ "
	}
	var self, total int64
	for i := g.start; i <= g.end; i++ {
		if s := m.selfNs[m.history[i].Span]; s > self {
			self = s
		}
		total += m.durNs[m.history[i].Span]
	}
	nameStyle := funcStyle
	switch {
	case self >= 100*int64(time.Millisecond):
		nameStyle = heatHigh
	case self >= 20*int64(time.Millisecond):
		nameStyle = heatMed
	case self > 0:
		nameStyle = heatLow
	}
	// Only the invocation that actually failed is marked; the function's later runs
	// stay normal.
	isErr := m.rowErrored(g)
	errMark := ""
	if isErr {
		nameStyle = errStyle
		errMark = "✗ "
	}
	name := marker + errMark + nameStyle.Render(hit.Name)
	if n := g.end - g.start + 1; n > 1 {
		name += " " + faintStyle.Render(fmt.Sprintf("×%d", n))
	}
	if g.end > g.start {
		if total > 0 {
			name += " " + faintStyle.Render("[Σ "+fmtDurTUI(total)+"]")
		}
	} else if d := m.durNs[hit.Span]; d > 0 {
		name += " " + faintStyle.Render("["+fmtDurTUI(d)+"]")
	}
	// The focused row also shows self-time (time in the function itself), which
	// is what the heat colour encodes. For a run it is the run's max self-time.
	if focused && self > 0 {
		name += " " + faintStyle.Render("self "+fmtDurTUI(self))
	}
	line := fmt.Sprintf("%s#%d %s%s%s", cursor, g.start+1, bars, conn, name)
	// The flag is applied outside the focus/error wrap so a selected or failed row
	// keeps the marker's own colour instead of inheriting the row's.
	mark := ""
	if m.groupMarked(g) {
		mark = markStyle.Render("⚑ ")
	}
	if focused {
		// Red must survive the focus glow, or the failing row loses its colour
		// exactly when it is selected.
		if isErr {
			line = errStyle.Render(line)
		} else {
			line = glowStyle.Render(line)
		}
	}
	return mark + line
}

func fmtDurTUI(ns int64) string {
	switch {
	case ns < 1000:
		return fmt.Sprintf("%dns", ns)
	case ns < 1000000:
		return fmt.Sprintf("%.1fµs", float64(ns)/1e3)
	case ns < 1000000000:
		return fmt.Sprintf("%.2fms", float64(ns)/1e6)
	default:
		return fmt.Sprintf("%.2fs", float64(ns)/1e9)
	}
}

func (m Model) Init() tea.Cmd {
	return nil
}

// capturesText reports whether a text-entry mode (the "/" search) currently
// owns the keyboard, so the shell must not intercept digit shortcuts while
// the user is typing.
func (m Model) capturesText() bool {
	return m.searching
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMsg:
		m = m.handleMouse(msg)
	case tea.KeyMsg:
		const jump = 5
		key := msg.String()

		if m.pendingG {
			m.pendingG = false
			if key == "g" {
				m.selected = 0
				m.treeScroll = 0
				m.playhead = 0
				m.syncToHistory()
				return m, nil
			}
		}

		if m.searching {
			switch key {
			case "enter", "esc":
				m.searching = false
			case "backspace":
				if len(m.searchText) > 0 {
					m.searchText = m.searchText[:len(m.searchText)-1]
				}
			default:
				if len(key) == 1 {
					m.searchText += key
					query := strings.ToLower(m.searchText)
					if query == "" {
						break
					}

					if m.focus == 0 {
						// Search GRAPH (Deep search, find then expand ancestors)
						var matchID string
						for id, n := range m.graph.Nodes {
							if strings.Contains(strings.ToLower(n.Name), query) {
								matchID = id
								break
							}
						}

						if matchID != "" {
							// Expand all ancestors
							curr := matchID
							for {
								parentID := ""
								for _, e := range m.graph.Edges {
									if e.To == curr && e.Type == graph.ContainsEdge {
										parentID = e.From
										break
									}
								}
								if parentID == "" {
									break
								}
								m.expanded[parentID] = true
								curr = parentID
							}
							m.refreshTree()
							for i, item := range m.items {
								if item.ID == matchID {
									m.selected = i
									break
								}
							}
							m.ensureTreeVisible(m.treePanelRows())
						}
					} else if m.focus == 1 && m.rightMode == ModeFlow {
						// Search HISTORY (Jump playhead)
						for i := 0; i < len(m.history); i++ {
							if strings.Contains(strings.ToLower(m.history[i].Name), query) {
								m.playhead = i
								m.isLive = false
								m.syncToHistory()
								break
							}
						}
					}
				}
			}
			return m, nil
		}

		switch key {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "?":
			m.showHelp = !m.showHelp
			return m, nil
		case "/":
			if m.showHelp {
				m.showHelp = false
				return m, nil
			}
			m.searching = true
			m.searchText = ""
		case "g":
			m.pendingG = true
		case "n":
			m.nextMatch()
		case "f":
			m.followLive = !m.followLive
		case "j", "down":
			if m.focus == 0 {
				if m.selected < len(m.items)-1 {
					m.selected++
					m.previewScroll = 0
				}
			} else {
				if m.rightMode == ModeFlow {
					m.flowStep(1)
				} else if m.rightMode == ModePreview {
					m.previewScroll++
				} else {
					if m.rightSelected < len(m.rightItems)-1 {
						m.rightSelected++
					}
				}
			}
		case "k", "up":
			if m.focus == 0 {
				if m.selected > 0 {
					m.selected--
					m.previewScroll = 0
				}
			} else {
				if m.rightMode == ModeFlow {
					m.isLive = false
					m.flowStep(-1)
				} else if m.rightMode == ModePreview {
					if m.previewScroll > 0 {
						m.previewScroll--
					}
				} else {
					if m.rightSelected > 0 {
						m.rightSelected--
					}
				}
			}
		case "ctrl+j":
			if m.focus == 0 {
				if len(m.items) > 0 {
					m.selected += jump
					if m.selected >= len(m.items) {
						m.selected = len(m.items) - 1
					}
					m.previewScroll = 0
				}
			} else {
				if m.rightMode == ModeFlow {
					m.flowStep(jump)
				} else if m.rightMode == ModePreview {
					m.previewScroll += jump
				} else {
					m.rightSelected += jump
					if m.rightSelected >= len(m.rightItems) {
						m.rightSelected = len(m.rightItems) - 1
					}
				}
			}
		case "ctrl+k":
			if m.focus == 0 {
				m.selected -= jump
				if m.selected < 0 {
					m.selected = 0
				}
				m.previewScroll = 0
			} else {
				if m.rightMode == ModeFlow {
					m.isLive = false
					m.flowStep(-jump)
				} else if m.rightMode == ModePreview {
					m.previewScroll -= jump
					if m.previewScroll < 0 {
						m.previewScroll = 0
					}
				} else {
					m.rightSelected -= jump
					if m.rightSelected < 0 {
						m.rightSelected = 0
					}
				}
			}
		case "G":
			if m.focus == 0 {
				if len(m.items) > 0 {
					m.selected = len(m.items) - 1
					m.previewScroll = 0
				}
			} else {
				m.playhead = len(m.history) - 1
			}
		case "c": // c: Smart Collapse/Restore Toggle
			isMainlyCollapsed := true
			for id, expanded := range m.expanded {
				if id != "." && id != "/" && expanded {
					isMainlyCollapsed = false
					break
				}
			}

			if isMainlyCollapsed {
				if len(m.oldExpanded) > 0 {
					m.expanded = m.oldExpanded
					m.oldExpanded = nil
				} else {
					for id, n := range m.graph.Nodes {
						if n.Type == graph.DirectoryNode && !strings.Contains(n.Path, string(os.PathSeparator)) {
							m.expanded[id] = true
						}
					}
				}
			} else {
				m.oldExpanded = make(map[string]bool)
				for k, v := range m.expanded {
					m.oldExpanded[k] = v
				}
				m.expanded = make(map[string]bool)
				m.expanded["."] = true
				m.selected = 0
				m.previewScroll = 0
			}
			m.refreshTree()

		case "h", "left":
			if m.focus == 1 {
				m.focus = 0
			} else if len(m.items) > 0 {
				item := &m.items[m.selected]
				if m.expanded[item.ID] && item.HasC {
					m.expanded[item.ID] = false
					m.refreshTree()
				} else {
					// move to parent
					for i := m.selected - 1; i >= 0; i-- {
						if m.items[i].Depth < item.Depth {
							m.selected = i
							m.previewScroll = 0
							break
						}
					}
				}
			}
		case "l", "right":
			if m.focus == 0 && len(m.items) > 0 {
				item := &m.items[m.selected]
				if item.HasC {
					if !m.expanded[item.ID] {
						m.expanded[item.ID] = true
						m.refreshTree()
					} else {
						if m.selected < len(m.items)-1 {
							m.selected++
							m.previewScroll = 0
						}
					}
				} else if item.Type == graph.FunctionNode || item.Type == graph.FileNode {
					m.focus = 1
					if m.rightMode == ModeImpact {
						m.rightSelected = 0
					}
				}
			}
		case "i":
			if m.focus == 0 {
				m.focus = 1
				m.rightSelected = 0
			} else {
				m.focus = 0
			}
		case "t", "tab":
			switch m.rightMode {
			case ModePreview:
				m.rightMode = ModeImpact
			case ModeImpact:
				m.rightMode = ModeFlow
			case ModeFlow:
				m.rightMode = ModePreview
			default:
				m.rightMode = ModePreview
			}
			m.rightSelected = 0
			m.updateRightItems()
		case "a":
			if len(m.items) > 0 && m.diffMgr != nil {
				item := m.items[m.selected]
				switch item.Type {
				case graph.FunctionNode:
					n := m.graph.Nodes[item.ID]
					if n != nil {
						_ = m.diffMgr.AcknowledgeFunction(n.Path, n.Line, n.EndLine)
					}
				case graph.FileNode:
					_ = m.diffMgr.AcknowledgeFile(item.Path)
				case graph.DirectoryNode:
					_ = m.diffMgr.AcknowledgeDir(item.Path)
				}
				if diffs, err := m.diffMgr.ScanAll(); err == nil {
					m.diffMap = diffs
				}
				m.previewScroll = 0
				m.refreshTree()
			}
		case "A":
			if m.diffMgr != nil {
				_ = m.diffMgr.AcknowledgeAll()
				if diffs, err := m.diffMgr.ScanAll(); err == nil {
					m.diffMap = diffs
				}
				m.previewScroll = 0
				m.refreshTree()
			}
		case "enter":
			if m.focus == 0 {
				if len(m.items) == 0 {
					break
				}
				item := m.items[m.selected]
				if item.Type == graph.DirectoryNode {
					m.expanded[item.ID] = !m.expanded[item.ID]
					m.refreshTree()
				} else if item.Type == graph.FunctionNode || item.Type == graph.FileNode {
					return m, openInEditor(&m.items[m.selected])
				}
			} else {
				if m.rightMode == ModePreview {
					if len(m.items) > 0 {
						return m, openInEditor(&m.items[m.selected])
					}
				} else if m.rightMode == ModeFlow {
					if len(m.history) > 0 && m.playhead < len(m.history) {
						hit := m.history[m.playhead]

						// Try to resolve it perfectly to a known graph node
						var target *TreeItem
						for id, n := range m.graph.Nodes {
							if n.Type == graph.FunctionNode && (n.Name == hit.Name || strings.HasSuffix(hit.Name, "."+n.Name)) && strings.HasSuffix(hit.File, n.Path) {
								target = &TreeItem{
									ID:   id,
									Path: n.Path,
									Line: n.Line,
								}
								break
							}
						}

						// Fallback: If it's a class or internal Python module not in the static graph, open it anyway!
						if target == nil {
							target = &TreeItem{
								ID:   "dynamic-fallback",
								Path: hit.File,
								Line: hit.Line,
							}
						}

						return m, openInEditor(target)
					}
				} else if len(m.rightItems) > 0 {
					res := m.rightItems[m.rightSelected]
					n := m.graph.Nodes[res.ID]
					if n != nil {
						target := &TreeItem{
							ID:   n.ID,
							Path: n.Path,
						}
						if !m.impactCallees {
							target.Line = res.Line // call site in caller's file
						} else {
							target.Line = n.Line // callee's definition
						}
						return m, openInEditor(target)
					}
				}
			}
		case " ":
			if m.rightMode == ModeImpact {
				m.impactCallees = !m.impactCallees
				m.rightSelected = 0
				m.updateRightItems()
			} else if m.rightMode == ModeFlow {
				m.isLive = !m.isLive
			}
		case "H":
			if m.rightMode == ModeFlow {
				m.isLive = false
				m.flowStep(-1)
			} else if len(m.history) > 0 && m.playhead > 0 {
				m.playhead--
				m.isLive = false
				m.syncToHistory()
			}
		case "L":
			if m.rightMode == ModeFlow {
				m.flowStep(1)
			} else if len(m.history) > 0 && m.playhead < len(m.history)-1 {
				m.playhead++
				m.syncToHistory()
			}
		case "m":
			m.toggleMark()
		case "]":
			m.jumpMark(1)
		case "[":
			m.jumpMark(-1)
		case "M":
			if m.rightMode == ModeFlow && len(m.marks) > 0 {
				m.marks = make(map[int]bool)
			}
		}
	case TraceErrorsMsg:
		m.applyTraceErrors(msg.Errors)
	case TraceEventMsg:
		m.applyTraceEvent(tracer.Event(msg))
		if m.isLive {
			m.playhead = len(m.history) - 1
			if m.followLive {
				m.syncToHistory()
			}
		}
	case TraceBatchMsg:
		for _, e := range msg {
			m.applyTraceEvent(e)
		}
		if m.isLive && len(msg) > 0 {
			m.playhead = len(m.history) - 1
			if m.followLive {
				m.syncToHistory()
			}
		}
	case DiffUpdatedMsg:
		if m.diffMgr != nil {
			func() {
				defer func() {
					_ = recover()
				}()
				if diffs, err := m.diffMgr.ScanAll(); err == nil {
					m.diffMap = diffs
				}
				m.refreshTree()
			}()
		}
		return m, nil
	case editorDoneMsg:
		// The TUI stayed alive around $EDITOR (tea.ExecProcess); refresh what
		// the edit may have changed.
		if m.diffMgr != nil {
			if diffs, err := m.diffMgr.ScanAll(); err == nil {
				m.diffMap = diffs
			}
		}
		m.refreshTree()
		return m, nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	}

	// Keyboard navigation keeps the cursor on screen; mouse scrolling and
	// clicks adjust the window separately.
	if _, ok := msg.(tea.KeyMsg); ok {
		m.ensureTreeVisible(m.treePanelRows())
	}

	// Update rightItems based on selection
	m.updateRightItems()

	return m, nil
}

// nextMatch jumps to the next hit of the last search query (m.searchText
// survives closing the search), wrapping around: the tree selection when the
// left pane is focused, the flow playhead when the right pane shows a trace.
func (m *Model) nextMatch() {
	if m.searchText == "" {
		return
	}
	q := strings.ToLower(m.searchText)

	if m.focus == 1 && m.rightMode == ModeFlow {
		n := len(m.history)
		if n == 0 {
			return
		}
		for i := 1; i <= n; i++ {
			idx := (m.playhead + i) % n
			if strings.Contains(strings.ToLower(m.history[idx].Name), q) {
				m.playhead = idx
				m.isLive = false
				m.syncToHistory()
				return
			}
		}
		return
	}

	n := len(m.items)
	if n == 0 {
		return
	}
	for i := 1; i <= n; i++ {
		idx := (m.selected + i) % n
		if strings.Contains(strings.ToLower(m.items[idx].Name), q) {
			m.selected = idx
			m.previewScroll = 0
			return
		}
	}
}

func (m Model) View() string {
	if m.width == 0 {
		return "Initializing..."
	}
	if m.showHelp {
		return m.helpOverlay()
	}

	rects := workbench(m.width, m.height, false)
	identity := panel("cadr", false, []string{identityLine(m.identityInfo(), panelContentWidth(rects.Identity.W))}, rects.Identity.W, rects.Identity.H)
	tree := panel("Structure", m.focus == 0,
		m.treeLines(rects.Left1.W-3, rects.Left1.H-2), rects.Left1.W, rects.Left1.H)
	content := panel(rightPaneTitle(m.rightMode, m.impactCallees), m.focus == 1,
		m.contentLines(rects.Content.W-3, rects.Content.H-2), rects.Content.W, rects.Content.H)

	leftCol := lipgloss.JoinVertical(lipgloss.Top, identity, tree)
	return lipgloss.JoinVertical(lipgloss.Top,
		lipgloss.JoinHorizontal(lipgloss.Top, leftCol, content),
		m.statusRow())
}

// statusRow is the one full-width row under the panels: the focused panel's
// keys on the left, trace state on the right. While a search owns the keyboard
// the prompt takes the row.
func (m Model) statusRow() string {
	if m.searching {
		prompt := lipgloss.NewStyle().Foreground(lipgloss.Color("82")).Bold(true).Render("/ " + m.searchText)
		return statusLine(prompt, "", m.width)
	}
	return statusLine(faintStyle.Render(clipHelp(m.keysLine(), m.width-2)), m.traceState(), m.width)
}

// keysLine lists the keys that act on the focused panel.
func (m Model) keysLine() string {
	var parts []string
	if m.focus == 0 {
		parts = []string{"j/k move", "h/l fold", "enter open", "i preview", "/ search"}
	} else {
		switch m.rightMode {
		case ModeFlow:
			parts = []string{"j/k scroll", "H/L scrub", "f follow", "t mode", "i tree"}
		case ModeImpact:
			parts = []string{"j/k select", "enter open", "space callees", "t mode", "i tree"}
		default:
			parts = []string{"j/k scroll", "t mode", "i tree"}
		}
	}
	return strings.Join(parts, " | ")
}

// traceState is the right half of the status row: live/paused plus the hit
// counter when the terminal is wide enough for it.
func (m Model) traceState() string {
	if len(m.history) == 0 {
		return ""
	}
	var state string
	if m.isLive {
		state = lipgloss.NewStyle().Foreground(lipgloss.Color("82")).Bold(true).Render("LIVE")
	} else {
		state = lipgloss.NewStyle().Foreground(lipgloss.Color("208")).Bold(true).Render("PAUSED")
	}
	if m.width >= 80 {
		state += " " + faintStyle.Render(fmt.Sprintf("Hit %d/%d", m.playhead+1, len(m.history)))
		if n := m.markCount(); n > 0 {
			state += " " + faintStyle.Render(fmt.Sprintf("⚑ %d", n))
		}
	}
	return state
}

// identityInfo is the structure section's identity row: the project name, its
// function count, the extensions in play and the live signal.
func (m Model) identityInfo() identityInfo {
	info := identityInfo{
		Name:  m.projectName(),
		Extra: m.languages,
		Live:  liveState(m.liveProbe),
	}
	if m.funcCount > 0 {
		info.Counts = fmt.Sprintf("%d fn", m.funcCount)
	}
	return info
}

// projectName is the directory name the identity row leads with.
func (m Model) projectName() string {
	if m.projectPath != "" {
		return m.projectPath
	}
	if root := strings.TrimSuffix(m.projectRoot, string(filepath.Separator)); root != "" {
		return filepath.Base(root)
	}
	return "."
}

// cursorFocused reports whether the tree cursor paints its selection bar.
func (m Model) cursorFocused() bool { return m.focus == 0 && !m.sectionMuted }

// contentFocused reports whether the content panel paints its selection bar.
func (m Model) contentFocused() bool { return m.focus == 1 && !m.sectionMuted }

// treePanelRows is the tree pane's interior height: injected by the shell
// (which owns the tile rects) or derived from the standalone layout.
func (m Model) treePanelRows() int {
	if m.treeRows > 0 {
		return m.treeRows
	}
	if m.width > 0 && m.height > 0 {
		return innerRows(workbench(m.width, m.height, false).Left1.H)
	}
	return 0
}

// treeWindow returns the visible slice [start, end) of tree items for the
// current scroll offset. The offset is decoupled from the selection: wheel
// scrolling moves the window, clicking a visible row selects it in place, and
// keyboard navigation calls ensureTreeVisible to keep the cursor on screen.
func (m *Model) treeWindow(height int) (int, int) {
	n := len(m.items)
	if n == 0 || height <= 0 {
		return 0, 0
	}
	maxStart := n - height
	if maxStart < 0 {
		maxStart = 0
	}
	if m.treeScroll < 0 {
		m.treeScroll = 0
	}
	if m.treeScroll > maxStart {
		m.treeScroll = maxStart
	}
	end := m.treeScroll + height
	if end > n {
		end = n
	}
	return m.treeScroll, end
}

// clickTreeRow selects the tree item drawn at an interior row of a panel of
// the given interior height without moving the scroll window.
func (m *Model) clickTreeRow(relY, height int) bool {
	start, end := m.treeWindow(height)
	idx := start + relY
	if relY < 0 || idx < start || idx >= end || idx >= len(m.items) {
		return false
	}
	m.selected = idx
	m.previewScroll = 0
	m.updateRightItems()
	return true
}

// ensureTreeVisible minimally scrolls the tree so the selected row is visible.
// It is used by keyboard navigation, never by wheel scrolling or clicks.
func (m *Model) ensureTreeVisible(height int) {
	if height <= 0 || len(m.items) == 0 {
		m.treeScroll = 0
		return
	}
	if m.selected < 0 {
		m.selected = 0
	}
	if m.selected >= len(m.items) {
		m.selected = len(m.items) - 1
	}
	if m.selected < m.treeScroll {
		m.treeScroll = m.selected
	}
	if m.selected >= m.treeScroll+height {
		m.treeScroll = m.selected - height + 1
	}
	maxStart := len(m.items) - height
	if maxStart < 0 {
		maxStart = 0
	}
	if m.treeScroll > maxStart {
		m.treeScroll = maxStart
	}
	if m.treeScroll < 0 {
		m.treeScroll = 0
	}
}

// scrollTreeBy moves the tree viewport by delta rows without changing the
// selected item.
func (m *Model) scrollTreeBy(delta, height int) {
	if height <= 0 || len(m.items) == 0 || delta == 0 {
		return
	}
	maxStart := len(m.items) - height
	if maxStart < 0 {
		maxStart = 0
	}
	m.treeScroll += delta
	if m.treeScroll < 0 {
		m.treeScroll = 0
	}
	if m.treeScroll > maxStart {
		m.treeScroll = maxStart
	}
}

// flowWindow returns the visible flow groups and their [start, end) window.
// The camera tracks the playhead's display row and clamps to the group count;
// m.rightScroll is updated to the clamped window start so rendering and
// click hit-testing share one source of truth.
func (m *Model) flowWindow(height int) ([]flowGroup, int, int) {
	groups := m.flowGroups()
	visibleCount := height
	if visibleCount < 1 {
		visibleCount = 1
	}
	cur := flowGroupIndex(groups, m.playhead)
	if cur < m.rightScroll {
		m.rightScroll = cur
	} else if cur >= m.rightScroll+visibleCount {
		m.rightScroll = cur - visibleCount + 1
	}
	if m.rightScroll < 0 {
		m.rightScroll = 0
	}
	maxScroll := len(groups) - visibleCount
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.rightScroll > maxScroll {
		m.rightScroll = maxScroll
	}
	end := m.rightScroll + visibleCount
	if end > len(groups) {
		end = len(groups)
	}
	return groups, m.rightScroll, end
}

// clickFlowRow selects the history row at an interior row of the Flow pane.
func (m *Model) clickFlowRow(relY, height int) bool {
	groups, start, end := m.flowWindow(height)
	gi := start + relY
	if relY < 0 || gi < start || gi >= end || gi >= len(groups) {
		return false
	}
	m.playhead = groups[gi].start
	m.isLive = false
	m.syncToHistory()
	return true
}

// contentPaneRows is the content pane's usable height after the optional error
// footer, matching contentLines.
func (m *Model) contentPaneRows(height int) int {
	if m.errText != "" && height > 0 {
		return height - 1
	}
	return height
}

// impactRowItem maps an interior content row to the Impact item drawn there,
// walking the same 2/3-row item layout as contentLines.
func (m *Model) impactRowItem(relY, width, paneHeight int) int {
	if relY < 0 || len(m.rightItems) == 0 {
		return -1
	}
	row := 0
	for i := range m.rightItems {
		if row >= paneHeight {
			break
		}
		if relY >= row && relY < row+1 {
			return i
		}
		row++
		if row >= paneHeight {
			break
		}
		if relY >= row && relY < row+1 {
			return i
		}
		row++
		res := m.rightItems[i]
		n := m.graph.Nodes[res.ID]
		if n != nil {
			if sig := getSignature(n.Path, res.Line); sig != "" && row < paneHeight {
				if relY >= row && relY < row+1 {
					return i
				}
				row++
			}
		}
	}
	return -1
}

// clickContentRow selects the row clicked in the content pane (Flow or
// Impact). Preview rows are not selectable; the click still focuses the pane.
func (m *Model) clickContentRow(relY, width, height int) bool {
	paneHeight := m.contentPaneRows(height)
	switch m.rightMode {
	case ModeFlow:
		return m.clickFlowRow(relY, paneHeight)
	case ModeImpact:
		idx := m.impactRowItem(relY, width, paneHeight)
		if idx < 0 || idx >= len(m.rightItems) {
			return false
		}
		m.rightSelected = idx
		return true
	default:
		return false
	}
}

// wheelContent scrolls the content pane for one mouse-wheel notch. Viewport
// content (preview/flow) moves wheelScrollRows; Impact selection moves one row.
func (m *Model) wheelContent(up bool) {
	switch m.rightMode {
	case ModeFlow:
		if up {
			m.isLive = false
			m.flowStep(-wheelScrollRows)
		} else {
			m.flowStep(wheelScrollRows)
		}
	case ModeImpact:
		delta := 1
		if up {
			delta = -1
		}
		if len(m.rightItems) == 0 {
			return
		}
		m.rightSelected += delta
		if m.rightSelected >= len(m.rightItems) {
			m.rightSelected = len(m.rightItems) - 1
		}
		if m.rightSelected < 0 {
			m.rightSelected = 0
		}
	default: // ModePreview
		if up {
			m.previewScroll -= wheelScrollRows
			if m.previewScroll < 0 {
				m.previewScroll = 0
			}
		} else {
			m.previewScroll += wheelScrollRows
		}
	}
}

// treeLines renders the structure tree into exactly height rows of width cells.
func (m *Model) treeLines(width, height int) []string {
	clipStyle := lipgloss.NewStyle().MaxWidth(width)
	leftLines := make([]string, 0, height)

	start, _ := m.treeWindow(height)

	if len(m.items) == 0 {
		leftLines = append(leftLines, clipStyle.Render("  "+faintStyle.Render("No source files found")))
	}

	for i := start; i < len(m.items) && len(leftLines) < height; i++ {
		item := m.items[i]
		indentStr := strings.Repeat("  ", item.Depth)

		var icon string
		if useNerdIcons {
			switch item.Type {
			case graph.DirectoryNode:
				if m.expanded[item.ID] {
					icon = nerdOpen
				} else {
					icon = nerdClosed
				}
			case graph.FileNode:
				icon = nerdFile
			case graph.FunctionNode:
				icon = nerdFunc
			default:
				icon = "  "
			}
		} else {
			switch item.Type {
			case graph.DirectoryNode:
				if m.expanded[item.ID] {
					icon = iconOpen
				} else {
					icon = iconClosed
				}
			case graph.FileNode:
				icon = iconFile
			case graph.FunctionNode:
				icon = iconFunc
			default:
				icon = "  "
			}
		}

		var nameStyle lipgloss.Style
		switch item.Type {
		case graph.DirectoryNode:
			nameStyle = dirStyle
		case graph.FunctionNode:
			// A localized crash overrides the heat colour.
			count := m.hitCounts[item.ID]
			if m.errored[item.ID] {
				nameStyle = errStyle
			} else if count > 100 {
				nameStyle = heatBlazing
			} else if count > 20 {
				nameStyle = heatHigh
			} else if count > 5 {
				nameStyle = heatMed
			} else if count > 0 {
				nameStyle = heatLow
			} else {
				nameStyle = funcStyle
			}
		case graph.FileNode:
			if isCodeFile(item.Name) {
				nameStyle = textStyle
			} else {
				nameStyle = faintStyle
			}
		default:
			nameStyle = textStyle
		}

		// Folder and file icons use brighter accents; other rows stay faint.
		iconStyle := faintStyle
		switch item.Type {
		case graph.DirectoryNode:
			iconStyle = dirIconStyle
		case graph.FileNode:
			iconStyle = fileIconStyle
		}

		// YELLOW GLOW: Is this the current hit?
		isHit := false
		if len(m.history) > 0 && m.playhead < len(m.history) {
			hit := m.history[m.playhead]
			if item.Name == hit.Name || strings.HasSuffix(hit.Name, "."+item.Name) {
				if item.Type == graph.FunctionNode {
					isHit = true
				}
			}
		}

		displayName := item.Name
		if m.errored[item.ID] {
			displayName = "✗ " + displayName
		}
		plainLeft := indentStr + icon + displayName
		leftWidth := lipgloss.Width(plainLeft)
		if leftWidth > width {
			leftWidth = width
		}

		var line string
		isSelected := i == m.selected && m.cursorFocused()

		if item.ShowBadge {
			age := item.DiffAge
			if age == "" {
				age = "changed"
			}
			badgePlain := age + " ~"
			badgeWidth := lipgloss.Width(badgePlain)

			// Space for dotted connector
			avail := width - leftWidth - badgeWidth
			if avail < 1 {
				avail = 1
			}

			connector := strings.Repeat("·", avail)
			if avail >= 2 {
				connector = " " + strings.Repeat("·", avail-2) + " "
			}

			if isSelected {
				// FULL SOLID WHITE BAR: unstyled text so background color is never canceled mid-line
				row := plainLeft + connector + badgePlain
				padLen := width - lipgloss.Width(row)
				if padLen > 0 {
					row += strings.Repeat(" ", padLen)
				}
				line = selectedStyle.Render(row)
			} else {
				styledLeft := indentStr + iconStyle.Render(icon) + nameStyle.Render(displayName)
				if isHit {
					baseColor := nameStyle.GetForeground()
					if baseColor == lipgloss.Color("") {
						baseColor = lipgloss.Color("220")
					}
					styledLeft = indentStr + lipgloss.NewStyle().Foreground(baseColor).Bold(true).Background(lipgloss.Color("235")).Render(icon+displayName)
				}
				styledConnector := faintStyle.Render(connector)
				styledBadge := faintStyle.Render(age) + " " + diffBadgeStyle.Render("~")
				line = styledLeft + styledConnector + styledBadge
			}
		} else {
			padLen := width - leftWidth
			if padLen < 0 {
				padLen = 0
			}

			if isSelected {
				// FULL SOLID WHITE BAR
				row := plainLeft + strings.Repeat(" ", padLen)
				line = selectedStyle.Render(row)
			} else if i == m.selected {
				line = indentStr + iconStyle.Render(icon) + nameStyle.Underline(true).Render(displayName)
			} else if isHit {
				line = indentStr + glowStyle.Bold(true).Render("▶ "+icon+displayName)
			} else {
				line = indentStr + iconStyle.Render(icon) + nameStyle.Render(displayName)
			}
		}
		leftLines = append(leftLines, clipStyle.Render(line))
	}

	if len(leftLines) > height {
		leftLines = leftLines[:height]
	}
	for len(leftLines) < height {
		leftLines = append(leftLines, "")
	}

	return leftLines
}

// contentLines renders the content panel body (preview / impact / flow) into
// exactly height rows, reserving the last row for the crash footer.
func (m *Model) contentLines(width, height int) []string {
	paneHeight := height
	paneContent := height
	if m.errText != "" && paneHeight > 0 {
		paneContent = paneHeight - 1
	}
	rightContentWidth := width
	clipStyle := lipgloss.NewStyle().MaxWidth(width)
	rightLines := make([]string, 0, paneHeight)

	if m.rightMode == ModePreview {
		previewLines := m.renderPreview(rightContentWidth, paneContent)
		rightLines = append(rightLines, previewLines...)
	} else if m.rightMode == ModeFlow {
		groups, start, end := m.flowWindow(paneContent)
		for gi := start; gi < end; gi++ {
			rightLines = append(rightLines, clipStyle.Render(m.renderFlowRow(groups[gi])))
		}
	} else if len(m.rightItems) > 0 {
		for i := 0; i < len(m.rightItems); i++ {
			if len(rightLines) >= paneHeight {
				break
			}
			res := m.rightItems[i]
			n := m.graph.Nodes[res.ID]
			if n != nil {
				filename := filepath.Base(n.Path)
				funcName := n.Name
				line1 := funcStyle.Render("ƒ ") + funcStyle.Render(funcName)
				line2 := "  " + faintStyle.Render(fmt.Sprintf("%s:%d", filename, res.Line))
				sig := getSignature(n.Path, res.Line)
				line3 := ""
				if sig != "" {
					line3 = "  " + faintStyle.Italic(true).Render(sig)
				}
				if i == m.rightSelected && m.contentFocused() {
					padLen := rightContentWidth - lipgloss.Width(line1)
					if padLen < 0 {
						padLen = 0
					}
					line1 = selectedStyle.Render(line1 + strings.Repeat(" ", padLen))
				}
				rightLines = append(rightLines, clipStyle.Render(line1))
				if len(rightLines) < paneHeight {
					rightLines = append(rightLines, clipStyle.Render(line2))
				}
				if line3 != "" && len(rightLines) < paneHeight {
					rightLines = append(rightLines, clipStyle.Render(line3))
				}
			}
		}
	} else {
		kindStr := "callers"
		if m.impactCallees {
			kindStr = "callees"
		}
		rightLines = append(rightLines, clipStyle.Render("  "+faintStyle.Render(fmt.Sprintf("No %s found", kindStr))))
		rightLines = append(rightLines, clipStyle.Render("  "+faintStyle.Render("Press 'Space' to toggle Callers / Callees")))
	}
	if len(rightLines) > paneContent {
		rightLines = rightLines[:paneContent]
	}
	for len(rightLines) < paneContent {
		rightLines = append(rightLines, "")
	}
	if paneContent < paneHeight {
		rightLines = append(rightLines, errStyle.Render("✗ "+fitLine(m.errText, rightContentWidth-3)))
	}

	return rightLines
}

// helpOverlay is the `?` card: the key map on a raised panel over the workbench.
func (m Model) helpOverlay() string {
	// Sections are flattened to rendered rows so the card can be trimmed to
	// the terminal height without cutting a section header from its rule.
	rows := []string{}
	add := func(lines ...string) { rows = append(rows, lines...) }
	header := func(title string) {
		add(strings.Split(headerStyle.Width(40).Render(title), "\n")...)
	}
	key := func(k, desc string) {
		add("  " + funcStyle.Render(k) + faintStyle.Render("  "+desc))
	}

	header("Keybindings")
	add("")
	key("j/k", "move up/down")
	key("ctrl+j/k", "jump 5")
	key("h/l", "collapse/expand")
	key("i", "toggle focus")
	key("enter", "open in editor")
	key("t / tab", "cycle mode (Preview/Impact/Flow)")
	key("space", "toggle callers/callees or live")
	key("/", "search")
	key("c", "collapse/restore")
	key("g g / G", "top / bottom")
	add("")
	header("Panels")
	add("")
	key("0", "focus the content panel")
	key("1", "focus the structure panel")
	key("2", "focus the endpoints panel")
	key("3", "open the logs page")
	add("")
	header("Trace Controls")
	add("")
	key("H/L", "scrub history")
	key("f", "follow mode")
	add("")
	header("Flow marks")
	add("")
	key("m", "mark / unmark the selected row")
	key("[ / ]", "jump to previous / next mark")
	key("M", "clear all marks")
	add("")
	add(faintStyle.Render("       press ? to close"))

	// A short terminal cannot hold the whole card: keep the top rows and pin
	// the close hint to the last one instead of overflowing the screen.
	if maxRows := m.height - 4; len(rows) > maxRows && maxRows > 0 {
		rows = rows[:maxRows]
		rows[maxRows-1] = faintStyle.Render("       press ? to close")
	}

	// The card wears the same sharp square border as every panel: one border
	// family, no rounded exceptions.
	helpBox := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240")).
		Padding(1, 2).
		Background(lipgloss.Color("235")).
		Render(strings.Join(rows, "\n"))

	// Center the overlay
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, helpBox)
}

// rightPaneTitle is the chip title for the right pane's current mode.
func rightPaneTitle(mode Mode, callees bool) string {
	switch mode {
	case ModeImpact:
		if callees {
			return "Impact (Callees)"
		}
		return "Impact (Callers)"
	case ModeFlow:
		return "Flow"
	default:
		return "Preview"
	}
}

// editorCommand builds the $EDITOR command for a file location. The terminal
// itself is managed by bubbletea (tea.ExecProcess), so no stty juggling.
func editorCommand(path string, line int) *exec.Cmd {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		if runtime.GOOS == "windows" {
			editor = "code"
		} else {
			editor = "nvim"
		}
	}
	if strings.Contains(editor, "vim") || strings.Contains(editor, "nvim") {
		return exec.Command(editor, fmt.Sprintf("+%d", line), path)
	} else if strings.Contains(editor, "code") || strings.Contains(editor, "cursor") {
		return exec.Command(editor, "-g", fmt.Sprintf("%s:%d", path, line))
	}
	return exec.Command(editor, path)
}

// openInEditor suspends the TUI via tea.ExecProcess, runs $EDITOR on the
// location with the terminal released (no alt-screen flash), and reports back
// with editorDoneMsg so diffs and the tree can be refreshed.
func openInEditor(item *TreeItem) tea.Cmd {
	cmd := editorCommand(item.Path, item.Line)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editorDoneMsg{} })
}

// editorDoneMsg arrives after $EDITOR exits from a tea.ExecProcess round-trip.
type editorDoneMsg struct{}

func startEventDispatcher(getProg func() *tea.Program) chan<- tracer.Event {
	events := make(chan tracer.Event, 10000)

	go func() {
		var batch []tracer.Event
		var ticker *time.Ticker
		var tickerChan <-chan time.Time

		flush := func() {
			if len(batch) == 0 {
				return
			}
			prog := getProg()
			if prog != nil {
				if len(batch) == 1 {
					prog.Send(TraceEventMsg(batch[0]))
				} else {
					toSend := make([]tracer.Event, len(batch))
					copy(toSend, batch)
					prog.Send(TraceBatchMsg(toSend))
				}
			}
			batch = nil
			if ticker != nil {
				ticker.Stop()
				ticker = nil
				tickerChan = nil
			}
		}

		for {
			select {
			case e, ok := <-events:
				if !ok {
					flush()
					return
				}
				batch = append(batch, e)
				if ticker == nil {
					ticker = time.NewTicker(33 * time.Millisecond)
					tickerChan = ticker.C
				}

			case <-tickerChan:
				flush()
			}
		}
	}()

	return events
}

// startErrorDispatcher turns parsed crash records into TUI messages.
func startErrorDispatcher(getProg func() *tea.Program) chan<- []tracer.TraceError {
	errs := make(chan []tracer.TraceError, 16)
	go func() {
		for list := range errs {
			if len(list) == 0 {
				continue
			}
			if prog := getProg(); prog != nil {
				prog.Send(TraceErrorsMsg{Errors: list})
			}
		}
	}()
	return errs
}

func Start(g *graph.Graph, projectRoot string) error {
	// The standalone main TUI was folded into the unified shell (screens:
	// 1 main, 2 api, 3 logs); entry points open StartUnified now.
	return StartUnified(g, projectRoot, nil, APIConfig{}, ShellOptions{StartScreen: ScreenMain})
}

func StartMonitor(g *graph.Graph, target string, projectRoot string) error {
	m := NewModel(g, projectRoot)
	m.isMonitoring = true
	m.rightMode = ModeFlow

	// Active Listening: Error if socket/port is busy
	var prog *tea.Program
	eventChan := startEventDispatcher(func() *tea.Program { return prog })
	errChan := startErrorDispatcher(func() *tea.Program { return prog })

	listener, err := tracer.StartListener(projectRoot, func(e tracer.Event) {
		eventChan <- e
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: monitor could not start listener: %v\n", err)
		os.Exit(1)
	}
	defer listener.Close()
	m.liveProbe = func() bool { return listener.Active() > 0 }

	monitorWatcher, _ := diff.StartWatcher(m.projectRoot, func() {
		if prog != nil {
			prog.Send(DiffUpdatedMsg{})
		}
	})
	if monitorWatcher != nil {
		defer monitorWatcher.Close()
	}

	// Optionally start the target
	if target != "" {
		go func() {
			time.Sleep(100 * time.Millisecond)
			diag := tracer.NewDiagnostics()
			inCrash := false
			push := func() {
				if list := diag.Errors(); len(list) > 0 {
					select {
					case errChan <- list:
					default:
					}
				}
			}
			_ = tracer.RunCommand(target, tracer.RunOptions{
				OnEvent: func(e tracer.Event) { eventChan <- e },
				OnDiagnostic: func(line string) {
					diag.Add(line)
					if tracer.LooksLikeCrash(line) {
						inCrash = true
					}
					if inCrash {
						push()
					}
				},
			})
			push()
		}()
	}

	prog = tea.NewProgram(&m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err = prog.Run()
	return err
}

func formatFileSize(b int64) string {
	if b < 1024 {
		return fmt.Sprintf("%d B", b)
	} else if b < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(b)/1024.0)
	}
	return fmt.Sprintf("%.1f MB", float64(b)/(1024.0*1024.0))
}

func isCodeFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".py", ".go", ".js", ".jsx", ".ts", ".tsx", ".c", ".h",
		".rs", ".java", ".rb", ".cpp", ".cc", ".cxx", ".hpp",
		".cs", ".php", ".kt", ".swift", ".scala", ".m", ".dart",
		".lua", ".zig", ".sh", ".bash", ".zsh":
		return true
	}
	return false
}

func isBinaryExt(ext string) bool {
	binaryExts := map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".ico": true,
		".svg": true, ".webp": true, ".pdf": true, ".zip": true, ".tar": true,
		".gz": true, ".exe": true, ".bin": true, ".dylib": true, ".so": true,
		".woff": true, ".woff2": true, ".ttf": true, ".eot": true, ".mp4": true,
		".mp3": true, ".lock": true,
	}
	return binaryExts[ext]
}

func (m *Model) updateRightItems() {
	if len(m.items) > 0 {
		selectedItem := m.items[m.selected]
		if selectedItem.Type == graph.FunctionNode && m.rightMode == ModeImpact {
			if !m.impactCallees {
				m.rightItems = analyzer.ImpactAnalysis(m.graph, selectedItem.ID)
			} else {
				m.rightItems = analyzer.TraceAnalysis(m.graph, selectedItem.ID)
			}
		} else {
			m.rightItems = nil
		}
	} else {
		m.rightItems = nil
	}
}

func (m *Model) renderPreview(contentWidth int, maxLines int) []string {
	clipStyle := lipgloss.NewStyle().MaxWidth(contentWidth)
	var lines []string
	if len(m.items) == 0 {
		return []string{"  " + faintStyle.Render("No items in project")}
	}

	item := m.items[m.selected]

	resolvePath := func(p string) string {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		if m.projectRoot != "" {
			candidate := filepath.Join(m.projectRoot, p)
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		candidate := filepath.Join(m.projectPath, p)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		return p
	}

	if item.Type == graph.DirectoryNode {
		if item.HasDiff {
			lines = append(lines, clipStyle.Render("  "+dirStyle.Render("\uf07b "+item.Name)+"  "+diffBadgeStyle.Render("~ modified")+" "+faintStyle.Render("("+item.DiffAge+")")))
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render(item.Path)))
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render("Press 'a' to acknowledge directory | 'A' acknowledge all")))
			lines = append(lines, "")
			lines = append(lines, clipStyle.Render("  "+textStyle.Bold(true).Render("Changed files in this directory:")))

			prefix := filepath.Clean(item.Path)
			if prefix == "." {
				prefix = ""
			} else if !strings.HasSuffix(prefix, "/") {
				prefix += "/"
			}

			count := 0
			// Map iteration order is random and would shuffle the list on
			// every frame — collect and sort deterministically.
			dirs := make([]string, 0, len(m.diffMap))
			for dRel := range m.diffMap {
				if prefix == "" || strings.HasPrefix(dRel, prefix) {
					dirs = append(dirs, dRel)
				}
			}
			sort.Strings(dirs)
			for _, dRel := range dirs {
				fd := m.diffMap[dRel]
				count++
				fileLine := fmt.Sprintf("  ~ %s (+%d -%d, %s)", dRel, fd.AddedCount, fd.DeletedCount, diff.FormatRelativeTime(fd.ModTime))
				lines = append(lines, clipStyle.Render(diffBadgeStyle.Render(fileLine)))

				var fns []*graph.Node
				for _, node := range m.graph.Nodes {
					if node.Type == graph.FunctionNode && filepath.Clean(node.Path) == dRel {
						if fd.FunctionHasDiff(node.Line, node.EndLine) {
							fns = append(fns, node)
						}
					}
				}
				sort.Slice(fns, func(a, b int) bool { return fns[a].Line < fns[b].Line })
				for _, node := range fns {
					fnAdded := 0
					fnDeleted := 0
					for _, l := range fd.Lines {
						targetLine := l.NewLine
						if l.Op == diff.OpDelete {
							targetLine = l.DeletedNearLine
						}
						if targetLine >= node.Line && targetLine <= node.EndLine {
							if l.Op == diff.OpInsert {
								fnAdded++
							} else if l.Op == diff.OpDelete {
								fnDeleted++
							}
						}
					}
					fnStats := fmt.Sprintf("(+%d -%d) :%d", fnAdded, fnDeleted, node.Line)
					lines = append(lines, clipStyle.Render("      "+funcStyle.Render("ƒ "+node.Name)+" "+faintStyle.Render(fnStats)))
				}
			}
			if count == 0 {
				lines = append(lines, clipStyle.Render("  "+faintStyle.Render("No active diffs")))
			}
			return lines
		}

		lines = append(lines, clipStyle.Render("  "+dirStyle.Render("\uf07b "+item.Name)))
		lines = append(lines, clipStyle.Render("  "+faintStyle.Render(item.Path)))
		lines = append(lines, "")
		lines = append(lines, clipStyle.Render("  "+faintStyle.Render("Press 'l' or 'Enter' to expand directory")))
		return lines
	}

	if item.Type == graph.FileNode {
		relPath := filepath.Clean(item.Path)
		fd := m.diffMap[relPath]

		if item.HasDiff && fd != nil {
			// DIFF VIEW FOR FILE
			lines = append(lines, clipStyle.Render("  "+textStyle.Bold(true).Render(item.Name)+"  "+diffBadgeStyle.Render("~ modified")+" "+faintStyle.Render(fmt.Sprintf("(+%d -%d, %s)", fd.AddedCount, fd.DeletedCount, item.DiffAge))))
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render(item.Path)+"  "+faintStyle.Render("Press 'a' to acknowledge | 'A' acknowledge all")))
			lines = append(lines, "")

			start := m.previewScroll
			if start < 0 {
				start = 0
			}
			if start >= len(fd.Lines) {
				start = len(fd.Lines) - 1
			}
			if start < 0 {
				start = 0
			}

			for i := start; i < len(fd.Lines) && len(lines) < maxLines; i++ {
				l := fd.Lines[i]
				switch l.Op {
				case diff.OpInsert:
					lineNum := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(fmt.Sprintf("%4d │ + ", l.NewLine))
					content := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(l.Text)
					lines = append(lines, clipStyle.Render(lineNum+content))
				case diff.OpDelete:
					lineNum := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(fmt.Sprintf("%4s │ - ", "-"))
					content := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(l.Text)
					lines = append(lines, clipStyle.Render(lineNum+content))
				default:
					lineNum := faintStyle.Render(fmt.Sprintf("%4d │   ", l.NewLine))
					content := textStyle.Render(l.Text)
					lines = append(lines, clipStyle.Render(lineNum+content))
				}
			}
			return lines
		}

		fullPath := resolvePath(item.Path)
		lines = append(lines, clipStyle.Render("  "+textStyle.Bold(true).Render(item.Name)))
		lines = append(lines, clipStyle.Render("  "+faintStyle.Render(item.Path)))
		lines = append(lines, "")

		ext := strings.ToLower(filepath.Ext(item.Path))
		if isBinaryExt(ext) {
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render("Binary file — preview not available")))
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render("Press 'Enter' to open in editor")))
			return lines
		}

		rawBytes, err := os.ReadFile(fullPath)
		if err != nil {
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render("Could not read file: "+err.Error())))
			return lines
		}

		fileLines := strings.Split(string(rawBytes), "\n")
		start := m.previewScroll
		if start < 0 {
			start = 0
		}
		if start >= len(fileLines) {
			start = len(fileLines) - 1
		}
		if start < 0 {
			start = 0
		}

		for i := start; i < len(fileLines) && len(lines) < maxLines; i++ {
			rawLine := strings.TrimRight(fileLines[i], "\r")
			rawLine = strings.ReplaceAll(rawLine, "\t", "    ")
			maxW := contentWidth - 7
			if maxW < 0 {
				maxW = 0
			}
			clipped := lipgloss.NewStyle().MaxWidth(maxW).Render(rawLine)
			lineNum := faintStyle.Render(fmt.Sprintf("%4d │ ", i+1))
			lines = append(lines, lineNum+textStyle.Render(clipped))
		}
		return lines
	}

	if item.Type == graph.FunctionNode {
		n := m.graph.Nodes[item.ID]
		if n == nil {
			return []string{"  " + faintStyle.Render("Function node not found in graph")}
		}

		relPath := filepath.Clean(n.Path)
		fd := m.diffMap[relPath]

		if item.HasDiff && fd != nil {
			var fnDiffLines []diff.Line
			fnAdded := 0
			fnDeleted := 0
			for _, l := range fd.Lines {
				targetLine := l.NewLine
				if l.Op == diff.OpDelete {
					targetLine = l.DeletedNearLine
				}
				if targetLine >= n.Line && targetLine <= n.EndLine {
					fnDiffLines = append(fnDiffLines, l)
					if l.Op == diff.OpInsert {
						fnAdded++
					} else if l.Op == diff.OpDelete {
						fnDeleted++
					}
				}
			}

			// DIFF VIEW FOR FUNCTION
			lines = append(lines, clipStyle.Render("  "+funcStyle.Render("ƒ "+n.Name)+"  "+diffBadgeStyle.Render("~ modified")+" "+faintStyle.Render(fmt.Sprintf("(+%d -%d, %s)", fnAdded, fnDeleted, item.DiffAge))))
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render(fmt.Sprintf("%s:%d", filepath.Base(n.Path), n.Line))+"  "+faintStyle.Render("Press 'a' to acknowledge | 'A' acknowledge all")))
			lines = append(lines, "")

			start := m.previewScroll
			if start < 0 {
				start = 0
			}
			if start >= len(fnDiffLines) {
				start = len(fnDiffLines) - 1
			}
			if start < 0 {
				start = 0
			}

			for i := start; i < len(fnDiffLines) && len(lines) < maxLines; i++ {
				l := fnDiffLines[i]
				switch l.Op {
				case diff.OpInsert:
					lineNum := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(fmt.Sprintf("%4d │ + ", l.NewLine))
					content := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(l.Text)
					lines = append(lines, clipStyle.Render(lineNum+content))
				case diff.OpDelete:
					lineNum := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(fmt.Sprintf("%4s │ - ", "-"))
					content := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(l.Text)
					lines = append(lines, clipStyle.Render(lineNum+content))
				default:
					lineNum := faintStyle.Render(fmt.Sprintf("%4d │   ", l.NewLine))
					content := textStyle.Render(l.Text)
					lines = append(lines, clipStyle.Render(lineNum+content))
				}
			}
			return lines
		}

		fullPath := resolvePath(n.Path)
		lines = append(lines, clipStyle.Render("  "+funcStyle.Render("ƒ "+n.Name)+"  "+faintStyle.Render(fmt.Sprintf("%s:%d", filepath.Base(n.Path), n.Line))))
		lines = append(lines, clipStyle.Render("  "+faintStyle.Render(n.Path)))
		lines = append(lines, "")

		rawBytes, err := os.ReadFile(fullPath)
		if err != nil {
			lines = append(lines, clipStyle.Render("  "+faintStyle.Render("Could not read file: "+err.Error())))
			return lines
		}

		fileLines := strings.Split(string(rawBytes), "\n")
		fnStart := n.Line - 1
		fnEnd := n.EndLine
		if fnStart < 0 {
			fnStart = 0
		}
		if fnEnd <= 0 || fnEnd > len(fileLines) {
			fnEnd = len(fileLines)
		}

		start := fnStart + m.previewScroll
		if start < fnStart {
			start = fnStart
		}
		if start >= fnEnd {
			start = fnEnd - 1
		}
		if start < 0 {
			start = 0
		}

		for i := start; i < fnEnd && len(lines) < maxLines; i++ {
			rawLine := strings.TrimRight(fileLines[i], "\r")
			rawLine = strings.ReplaceAll(rawLine, "\t", "    ")
			maxW := contentWidth - 7
			if maxW < 0 {
				maxW = 0
			}
			clipped := lipgloss.NewStyle().MaxWidth(maxW).Render(rawLine)
			lineNum := faintStyle.Render(fmt.Sprintf("%4d │ ", i+1))
			lines = append(lines, lineNum+textStyle.Render(clipped))
		}
		return lines
	}

	return lines
}
