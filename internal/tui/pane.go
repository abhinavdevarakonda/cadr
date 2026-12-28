package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Workbench chrome shared by every screen: each region is a sharp-cornered
// panel and the panel's number sits in the top border, which is also the key
// that focuses it (lazygit's [n]-Name grammar):
//
//	┌[1]-Structure──────────┐
//
// The focused panel is bold + accent; every other panel is regular faint, so
// focus is always two cues (weight and colour), never colour alone. Corners are
// square — rounded borders and pill chips are not part of the system.

var (
	panelBorderFocus = lipgloss.NewStyle().Foreground(brightYellow)
	panelBorderFaint = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	panelTitleFocus  = lipgloss.NewStyle().Bold(true).Foreground(brightYellow)
	panelTitleFaint  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

// panelTitle renders one top border row: `┌title─────┐`. A title that does not
// fit (or an empty title) degrades to a plain border, so a long title can never
// wrap or push the corner off the row.
func panelTitle(title string, focused bool, width int) string {
	if width <= 0 {
		return ""
	}
	border, label := panelBorderFaint, panelTitleFaint
	if focused {
		border, label = panelBorderFocus, panelTitleFocus
	}
	if width < 4 || title == "" || lipgloss.Width(title) > width-2 {
		pad := width - 2
		if pad < 0 {
			pad = 0
		}
		return border.Render("┌" + strings.Repeat("─", pad) + "┐")
	}
	fill := strings.Repeat("─", width-2-lipgloss.Width(title))
	return border.Render("┌") + label.Render(title) + border.Render(fill+"┐")
}

// panel renders a sharp box of exactly width×height cells. Content lines are
// clipped (never wrapped) to the interior and padded to fill it; one leading
// space of padding keeps text off the border, like lazygit.
func panel(title string, focused bool, lines []string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if height < 3 || width < 4 {
		// Too small for an interior: keep the two border rows rather than a
		// box with nothing inside it.
		border := panelBorderFaint
		if focused {
			border = panelBorderFocus
		}
		if height == 1 {
			return panelTitle(title, focused, width)
		}
		pad := width - 2
		if pad < 0 {
			pad = 0
		}
		return panelTitle(title, focused, width) + "\n" + border.Render("└"+strings.Repeat("─", pad)+"┘")
	}
	border := panelBorderFaint
	if focused {
		border = panelBorderFocus
	}
	contentW := panelContentWidth(width)
	clip := lipgloss.NewStyle().MaxWidth(contentW)

	rows := make([]string, 0, height)
	rows = append(rows, panelTitle(title, focused, width))
	for i := 0; i < height-2; i++ {
		line := ""
		if i < len(lines) {
			line = clip.Render(lines[i])
		}
		rows = append(rows, border.Render("│")+" "+padRight(line, contentW)+border.Render("│"))
	}
	rows = append(rows, border.Render("└"+strings.Repeat("─", width-2)+"┘"))
	return strings.Join(rows, "\n")
}

// tile is one panel rect. W/H are the outer box size, borders included; X/Y
// are the panel's origin in terminal cells. View composition and mouse
// hit-testing both read these rects so clicks and drawn rows can never drift.
type tile struct {
	X, Y int
	W, H int
}

// contains reports whether a terminal cell falls inside the tile's box,
// borders included.
func (t tile) contains(x, y int) bool {
	return x >= t.X && x < t.X+t.W && y >= t.Y && y < t.Y+t.H
}

// workbenchRects is the single row/column budget for the workbench: identity
// panel above the left column, one or two section tiles, one content tile, and
// the status row that is the only full-width furniture.
//
// Total: identity(3) + left tiles + status(1) = height, and the content tile is
// exactly as tall as the whole left column, so the two columns always butt
// together with no filler rows.
type workbenchRects struct {
	Identity tile
	Left1    tile // first section tile (structure / endpoints)
	Left2    tile // second section tile; zero H when the left column has one tile
	Content  tile
}

// twoTiles reports whether the left column shows both section tiles.
func (r workbenchRects) twoTiles() bool { return r.Left2.H > 0 }

const (
	identityRows = 3
	// minTileRows is the smallest interior that still reads as a panel.
	minTileRows = 3
	// degradeWidth/degradeHeight switch the left column to a single section
	// tile, so panels never collapse to border-only slivers.
	degradeWidth  = 56
	degradeHeight = 14
)

// workbench computes the shared layout. twoTiles asks for both section tiles;
// the degradation rules may still drop the second one.
func workbench(width, height int, twoTiles bool) workbenchRects {
	if width < 4 {
		width = 4
	}
	if height < 4 {
		height = 4
	}
	bodyH := height - 1 // status row
	if bodyH < 1 {
		bodyH = 1
	}

	leftW := width * 2 / 5
	if leftW < 18 {
		leftW = 18
	}
	if maxLeft := width - 20; leftW > maxLeft {
		leftW = maxLeft
	}
	if leftW < 1 {
		leftW = 1
	}
	if leftW > width-1 {
		leftW = width - 1
	}
	rightW := width - leftW
	if rightW < 1 {
		rightW = 1
	}

	// A terminal too short for an identity panel plus one panel interior
	// collapses the identity to a border row instead of overflowing.
	identH := identityRows
	if bodyH-identH < minTileRows {
		identH = 1
	}

	rects := workbenchRects{
		Identity: tile{X: 0, Y: 0, W: leftW, H: identH},
		Content:  tile{X: leftW, Y: 0, W: rightW, H: bodyH},
	}

	if twoTiles && width >= degradeWidth && height >= degradeHeight {
		interior := bodyH - identH - 4 // two boxes cost two border rows each
		top := interior * 6 / 10
		if top < minTileRows {
			top = minTileRows
		}
		bottom := interior - top
		if bottom < minTileRows {
			bottom = minTileRows
			top = interior - bottom
		}
		if top < 1 {
			top = 1
		}
		if bottom < 1 {
			bottom = 1
		}
		rects.Left1 = tile{X: 0, Y: identH, W: leftW, H: top + 2}
		rects.Left2 = tile{X: 0, Y: identH + top + 2, W: leftW, H: bottom + 2}
		return rects
	}

	rects.Left1 = tile{X: 0, Y: identH, W: leftW, H: bodyH - identH}
	if rects.Left1.H < 1 {
		rects.Left1.H = 1
	}
	return rects
}

// panelContentWidth is the cell budget for text inside a panel of the given
// outer width: two border cells plus one leading space of padding.
func panelContentWidth(panelW int) int {
	if w := panelW - 3; w > 0 {
		return w
	}
	return 1
}

// padRight pads s with spaces to exactly width cells (already-clipped input).
func padRight(s string, width int) string {
	if pad := width - lipgloss.Width(s); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

// statusLine renders one padded row: left content flush left, right content
// flush right, one cell of breathing room on each side. A single row is all
// the bottom chrome gets.
func statusLine(left, right string, width int) string {
	if width <= 0 {
		return ""
	}
	clip := lipgloss.NewStyle().MaxWidth(width)
	if right == "" {
		return clip.Render(" " + left)
	}
	leftW, rightW := lipgloss.Width(left), lipgloss.Width(right)
	if leftW+rightW+3 > width {
		// No room for both halves: keep the left (the actionable half) and clip.
		return clip.Render(" " + left)
	}
	gap := width - leftW - rightW - 2
	return " " + left + strings.Repeat(" ", gap) + right + " "
}

// Identity row. The identity panel's one content row starts with the project
// name, then the state that matters for the focused section, then the live
// signal. The panel title keeps the tool name (`cadr` / `cadr api`).
var (
	identityNameStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Bold(true)
	identityLiveStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("82")).Bold(true)
	identityIdleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

const identitySep = " · "

// identityInfo is the identity panel's one content row.
type identityInfo struct {
	Name   string // project / directory name; clipped first when the row is tight
	Counts string // "210 fn" / "9 ep" / "" (omitted); never clipped
	Live   *bool  // nil = no live signal (no dot, no word)
	Extra  string // languages ("go, js, py") or the api target URL; clips after the name
}

// identityLive is the live segment. Shape and word change with the colour, so
// the state never reads by colour alone.
func identityLive(live bool) string {
	if live {
		return identityLiveStyle.Render("● live")
	}
	return identityIdleStyle.Render("○ offline")
}

// liveState samples a live probe at render time: one atomic read, always fresh,
// no extra tea messages. A nil probe means "no signal" (no dot, no word).
func liveState(probe func() bool) *bool {
	if probe == nil {
		return nil
	}
	live := probe()
	return &live
}

// identityLine renders the identity row: name · counts · ● live · extra, joined
// with faint separators. Counts and the live dot are the state, so they are
// laid out first and never clipped; the name gets what is left (ellipsis when
// it must), and the extra segment takes the remainder, disappearing below six
// cells.
func identityLine(info identityInfo, width int) string {
	if width < 1 {
		return ""
	}
	name := strings.TrimSpace(info.Name)
	counts := strings.TrimSpace(info.Counts)
	extra := strings.TrimSpace(info.Extra)
	live := ""
	if info.Live != nil {
		live = identityLive(*info.Live)
	}

	type seg struct {
		text  string
		style lipgloss.Style
	}
	segs := func(name, extra string) []seg {
		out := make([]seg, 0, 4)
		if name != "" {
			out = append(out, seg{name, identityNameStyle})
		}
		if counts != "" {
			out = append(out, seg{counts, textStyle})
		}
		if live != "" {
			out = append(out, seg{live, lipgloss.NewStyle()})
		}
		if extra != "" {
			out = append(out, seg{extra, faintStyle})
		}
		return out
	}
	rowWidth := func(list []seg) int {
		w := 0
		for i, s := range list {
			if i > 0 {
				w += lipgloss.Width(identitySep)
			}
			w += lipgloss.Width(s.text)
		}
		return w
	}

	if name != "" {
		room := width - rowWidth(segs("", ""))
		if len(segs("", "")) > 0 {
			room -= lipgloss.Width(identitySep)
		}
		if room < 2 {
			name = "" // the state matters more than a one-letter name
		} else if lipgloss.Width(name) > room {
			name = clipRunes(name, room)
		}
	}
	if extra != "" {
		base := segs(name, "")
		room := width
		if len(base) > 0 {
			room -= rowWidth(base) + lipgloss.Width(identitySep)
		}
		if room < 6 {
			extra = ""
		} else if lipgloss.Width(extra) > room {
			extra = clipRunes(extra, room)
		}
	}

	list := segs(name, extra)
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.style.Render(s.text))
	}
	return strings.Join(out, faintStyle.Render(identitySep))
}

// clipHelp trims a ` | `-separated help line to the cells available, dropping
// whole segments so it never ends mid-command or on a dangling separator.
func clipHelp(help string, width int) string {
	if width < 1 || lipgloss.Width(help) <= width {
		return help
	}
	segs := strings.Split(help, " | ")
	for len(segs) > 1 {
		segs = segs[:len(segs)-1]
		joined := strings.Join(segs, " | ")
		if lipgloss.Width(joined) <= width {
			return joined
		}
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(help)
}
