package tui

import tea "github.com/charmbracelet/bubbletea"

const (
	// wheelScrollRows is the viewport scroll step for one vertical wheel notch.
	wheelScrollRows = 3
	// wheelScrollCols is the horizontal scroll step for one notch / shift-wheel.
	wheelScrollCols = 4
)

func isWheelEvent(msg tea.MouseMsg) bool {
	return tea.MouseEvent(msg).IsWheel()
}

func isLeftClick(msg tea.MouseMsg) bool {
	return msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
}

func wheelDirection(msg tea.MouseMsg) (up bool, ok bool) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		return true, true
	case tea.MouseButtonWheelDown:
		return false, true
	default:
		return false, false
	}
}

// tileInteriorRow converts a terminal cell to a panel interior row (0 is the
// first content row, below the title border). Border/title clicks are inside
// the tile but have no interior row.
func tileInteriorRow(t tile, x, y int) (int, bool) {
	if !t.contains(x, y) {
		return 0, false
	}
	inner := t.H - 2
	if inner <= 0 {
		return 0, false
	}
	row := y - t.Y - 1
	return row, row >= 0 && row < inner
}

// Shell panel hit regions.
type shellPanel int

const (
	shellPanelNone shellPanel = iota
	shellPanelIdentity
	shellPanelStructure
	shellPanelEndpoints
	shellPanelContent
	shellPanelLogs
	shellPanelStatus
)

type shellHit struct {
	panel  shellPanel
	row    int
	hasRow bool
	rect   tile
}

func hitTile(t tile, panel shellPanel, x, y int) shellHit {
	if !t.contains(x, y) {
		return shellHit{}
	}
	row, has := tileInteriorRow(t, x, y)
	return shellHit{panel: panel, row: row, hasRow: has, rect: t}
}

// hitTest maps a terminal cell to the panel drawn there, using the same layout
// rects the shell renders from.
func (m ShellModel) hitTest(x, y int) shellHit {
	if m.main.width == 0 || m.main.height == 0 {
		return shellHit{}
	}
	lay := m.layout()
	if m.active == ScreenLogs {
		if y >= 0 && y < identityRows && x >= 0 && x < lay.Width {
			return shellHit{panel: shellPanelIdentity, rect: tile{X: 0, Y: 0, W: lay.Width, H: identityRows}}
		}
		if h := hitTile(lay.Logs, shellPanelLogs, x, y); h.panel != shellPanelNone {
			return h
		}
		if y == lay.Height-1 {
			return shellHit{panel: shellPanelStatus}
		}
		return shellHit{}
	}

	rects := lay.workbenchRects
	if h := hitTile(rects.Identity, shellPanelIdentity, x, y); h.panel != shellPanelNone {
		return h
	}
	if h := hitTile(rects.Content, shellPanelContent, x, y); h.panel != shellPanelNone {
		return h
	}
	if rects.twoTiles() {
		if h := hitTile(rects.Left1, shellPanelStructure, x, y); h.panel != shellPanelNone {
			return h
		}
		if h := hitTile(rects.Left2, shellPanelEndpoints, x, y); h.panel != shellPanelNone {
			return h
		}
	} else {
		p := shellPanelStructure
		if m.active == ScreenAPI {
			p = shellPanelEndpoints
		}
		if h := hitTile(rects.Left1, p, x, y); h.panel != shellPanelNone {
			return h
		}
	}
	if y == lay.Height-1 {
		return shellHit{panel: shellPanelStatus}
	}
	return shellHit{}
}

// handleMouse routes a mouse event in the unified shell. Wheel scroll targets
// the panel under the cursor without moving keyboard focus; a left click
// focuses the panel and selects the row drawn under the cursor.
func (m ShellModel) handleMouse(msg tea.MouseMsg) ShellModel {
	if isWheelEvent(msg) {
		return m.handleWheel(msg)
	}
	if !isLeftClick(msg) || m.capturesText() {
		return m
	}
	if m.active == ScreenLogs {
		return m
	}
	hit := m.hitTest(msg.X, msg.Y)
	switch hit.panel {
	case shellPanelStructure:
		m.active = ScreenMain
		m.main.focus = 0
		if hit.hasRow {
			m.main.clickTreeRow(hit.row, innerRows(hit.rect.H))
		}
	case shellPanelEndpoints:
		m.active = ScreenAPI
		m.api.focusRight = false
		if hit.hasRow {
			m.api.clickEndpointRow(hit.row, innerRows(hit.rect.H))
		}
	case shellPanelContent:
		if m.active == ScreenAPI {
			m.api.focusRight = true
			if hit.hasRow {
				m.api.clickContentRow(hit.row, innerRows(hit.rect.H))
			}
		} else {
			m.main.focus = 1
			if hit.hasRow {
				m.main.clickContentRow(hit.row, panelContentWidth(hit.rect.W), innerRows(hit.rect.H))
			}
		}
	}
	return m
}

func (m ShellModel) handleWheel(msg tea.MouseMsg) ShellModel {
	hit := m.hitTest(msg.X, msg.Y)
	if m.active == ScreenLogs {
		if hit.panel != shellPanelLogs {
			return m
		}
		rows := m.logs.visibleRows(m.main.height)
		width := panelContentWidth(m.main.width)
		switch msg.Button {
		case tea.MouseButtonWheelLeft:
			m.logs.scrollXBy(-wheelScrollCols, width)
		case tea.MouseButtonWheelRight:
			m.logs.scrollXBy(wheelScrollCols, width)
		case tea.MouseButtonWheelUp:
			if msg.Shift {
				m.logs.scrollXBy(-wheelScrollCols, width)
			} else {
				for i := 0; i < wheelScrollRows; i++ {
					m.logs.scroll("k", rows)
				}
			}
		case tea.MouseButtonWheelDown:
			if msg.Shift {
				m.logs.scrollXBy(wheelScrollCols, width)
			} else {
				for i := 0; i < wheelScrollRows; i++ {
					m.logs.scroll("j", rows)
				}
			}
		}
		return m
	}

	up, ok := wheelDirection(msg)
	if !ok {
		return m
	}
	switch hit.panel {
	case shellPanelStructure:
		delta := wheelScrollRows
		if up {
			delta = -wheelScrollRows
		}
		m.main.scrollTreeBy(delta, innerRows(hit.rect.H))
	case shellPanelEndpoints:
		delta := wheelScrollRows
		if up {
			delta = -wheelScrollRows
		}
		m.api.scrollEndpointWindow(delta, innerRows(hit.rect.H))
	case shellPanelContent:
		if m.active == ScreenAPI {
			m.api.wheelContent(up)
		} else {
			m.main.wheelContent(up)
		}
	}
	return m
}

// handleMouse is the standalone main TUI's mouse path (cadr run --tui monitor).
func (m Model) handleMouse(msg tea.MouseMsg) Model {
	if m.width == 0 || m.height == 0 || m.showHelp {
		return m
	}
	rects := workbench(m.width, m.height, false)
	if isWheelEvent(msg) {
		up, ok := wheelDirection(msg)
		if !ok {
			return m
		}
		if rects.Left1.contains(msg.X, msg.Y) {
			delta := wheelScrollRows
			if up {
				delta = -wheelScrollRows
			}
			m.scrollTreeBy(delta, innerRows(rects.Left1.H))
		} else if rects.Content.contains(msg.X, msg.Y) {
			m.wheelContent(up)
		}
		return m
	}
	if !isLeftClick(msg) || m.capturesText() {
		return m
	}
	if rects.Left1.contains(msg.X, msg.Y) {
		m.focus = 0
		if row, ok := tileInteriorRow(rects.Left1, msg.X, msg.Y); ok {
			m.clickTreeRow(row, innerRows(rects.Left1.H))
		}
	} else if rects.Content.contains(msg.X, msg.Y) {
		m.focus = 1
		if row, ok := tileInteriorRow(rects.Content, msg.X, msg.Y); ok {
			m.clickContentRow(row, panelContentWidth(rects.Content.W), innerRows(rects.Content.H))
		}
	}
	return m
}

// handleMouse is the standalone API explorer's mouse path (cadr api).
func (m APIModel) handleMouse(msg tea.MouseMsg) APIModel {
	if m.width == 0 || m.height == 0 {
		return m
	}
	leftW, leftH, contentW, contentH := m.apiLayout()
	leftTile := tile{X: 0, Y: identityRows, W: leftW, H: leftH + 2}
	contentTile := tile{X: leftW, Y: 0, W: contentW, H: contentH + 2}

	if isWheelEvent(msg) {
		up, ok := wheelDirection(msg)
		if !ok {
			return m
		}
		if leftTile.contains(msg.X, msg.Y) {
			if m.screen == ListScreen {
				delta := wheelScrollRows
				if up {
					delta = -wheelScrollRows
				}
				m.scrollEndpointWindow(delta, leftH)
			}
		} else if contentTile.contains(msg.X, msg.Y) {
			m.wheelContent(up)
		}
		return m
	}
	if !isLeftClick(msg) || m.capturesText() {
		return m
	}
	if leftTile.contains(msg.X, msg.Y) {
		m.focusRight = false
		if row, ok := tileInteriorRow(leftTile, msg.X, msg.Y); ok && m.screen == ListScreen {
			m.clickEndpointRow(row, leftH)
		}
	} else if contentTile.contains(msg.X, msg.Y) {
		m.focusRight = true
		if row, ok := tileInteriorRow(contentTile, msg.X, msg.Y); ok {
			m.clickContentRow(row, contentH)
		}
	}
	return m
}

// clickContentRow selects a call-graph node when the content pane shows the
// call graph; response clicks only focus the pane.
func (m *APIModel) clickContentRow(relY, height int) bool {
	ep := m.getCurrentEndpoint()
	if ep.Framework == "external" || m.rightTab != TabCallGraph {
		return false
	}
	return m.clickCallGraphRow(relY, height)
}
