package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// pane drawing shared by every screen of the unified TUI. Panes are rigid
// rounded boxes with the section title as a pill on the top border, so each
// block reads as a tile:
//
//	╭── ● Structure ─────────────╮
//	│                            │
//	│  content                   │
//	│                            │
//	╰────────────────────────────╯

var (
	// Focused panes wear the theme's highlight color (brightYellow, the same
	// accent used for the active-function marker and glow) across their whole
	// border and title pill; unfocused ones stay grey. A border is never
	// mixed: it is entirely the active color or entirely grey.
	boxBorderFocused = lipgloss.NewStyle().Foreground(brightYellow)
	boxBorderFaint   = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	boxPillFocused   = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("235")).Foreground(brightYellow)
	boxPillFaint     = lipgloss.NewStyle().Background(lipgloss.Color("235")).Foreground(lipgloss.Color("245"))
)

// boxChip renders the `> Title` pill embedded in a pane's top border. The pill
// has a subtle background fill and cushion on both sides (not cramped against
// the border corners). Focused panes get the active-color glyph + bold title.
func boxChip(title string, focused bool) string {
	if focused {
		return boxPillFocused.Render(" > ") + boxPillFocused.Render(title) + boxPillFocused.Render(" ")
	}
	return boxPillFaint.Render(" > ") + boxPillFaint.Render(title) + boxPillFaint.Render(" ")
}

// boxTop draws the top border row with the chip: total width is outer, so
// corners and the chip together consume exactly `width` cells. An empty title
// draws a plain border.
func boxTop(title string, focused bool, width int) string {
	border := boxBorderFaint
	if focused {
		border = boxBorderFocused
	}
	if title == "" {
		return border.Render("╭" + strings.Repeat("─", width-2) + "╮")
	}
	chip := boxChip(title, focused)
	// "╭──" + chip + dashes + "╮" — two dashes of cushion before the pill.
	// Each segment carries its own style: the pill's background emits an
	// ESC[0m reset that would cancel a single outer Render and leave the rest
	// of the top border uncoloured (white).
	dashes := width - 4 - lipgloss.Width(chip)
	if dashes < 0 {
		dashes = 0
	}
	return border.Render("╭──") + chip + border.Render(strings.Repeat("─", dashes)+"╮")
}

// paneBox wraps content lines in a bordered tile of exactly width×height
// cells (borders included). Titled boxes get one blank row of breathing room
// under the top border and above the bottom border; content is clipped to the
// inner width and padded to the inner height, so panes joined side by side
// always stay aligned.
func paneBox(title string, focused bool, content []string, width, height int) string {
	if width < 4 {
		width = 4
	}
	if height < 2 {
		height = 2
	}
	innerW := width - 2 // between the side borders
	padW := innerW - 2  // one space of padding each side
	// MaxWidth alone truncates cleanly; Width would word-wrap a long line
	// into embedded newlines and break the side borders.
	clip := lipgloss.NewStyle().MaxWidth(padW)

	blankRow := boxSide(focused) + strings.Repeat(" ", innerW) + boxSide(focused)
	padded := func(line string) string {
		line = clip.Render(line)
		line += strings.Repeat(" ", padW-lipgloss.Width(line))
		return boxSide(focused) + " " + line + " " + boxSide(focused)
	}

	// Titled boxes breathe: a blank row under the chip and above the bottom.
	breathes := title != ""
	rows := height - 2
	if breathes {
		rows -= 2
	}
	if rows < 0 {
		rows = 0
	}

	body := make([]string, 0, rows+2)
	if breathes {
		body = append(body, blankRow)
	}
	for i := 0; i < rows; i++ {
		line := ""
		if i < len(content) {
			line = content[i]
		}
		body = append(body, padded(line))
	}
	if breathes {
		body = append(body, blankRow)
	}

	border := boxBorderFaint
	if focused {
		border = boxBorderFocused
	}
	bottom := border.Render("╰" + strings.Repeat("─", width-2) + "╯")

	lines := append([]string{boxTop(title, focused, width)}, body...)
	lines = append(lines, bottom)
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

// boxSide renders one side-border cell in the pane's border color, so the
// whole frame is uniform: active color when focused, grey when not.
func boxSide(focused bool) string {
	if focused {
		return boxBorderFocused.Render("│")
	}
	return boxBorderFaint.Render("│")
}

// sepLine is the faint separator drawn between endpoint entries so each
// endpoint reads as its own block.
func sepLine(width int) string {
	if width < 1 {
		width = 1
	}
	return faintStyle.Render(strings.Repeat("─", width))
}
