// Package tui implements the interactive terminal user interface for Monogrove
// using the Bubbletea framework (Elm architecture for the terminal).
//
// Bubbletea works like React but for terminals:
//   - Model: your state (like React state/useState)
//   - Update: handles messages/events (like a reducer/event handler)
//   - View: renders state to a string (like React's render/JSX)
//
// Instead of HTML, you return plain strings with ANSI styling.
// Lipgloss is the styling library — think of it as CSS-in-Go for terminals.
package tui

import (
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Color palette — adaptive role colors for light and dark terminals:
//
//	accent — selection, active scope, dialog border, histogram
//	muted  — secondary text, separators, help bar
//	green  — ready, current, and patch
//	amber  — minor and major
//	red    — critical and errors
//
// Everything else uses the terminal's default foreground. Color comes from
// dots and the accent bar; no full-row colored text, no colored backgrounds.
var (
	colorAccent = lipgloss.AdaptiveColor{Light: "#315E7E", Dark: "#87A6C4"}
	colorMuted  = lipgloss.AdaptiveColor{Light: "#58636F", Dark: "#8E96A1"}
	colorGreen  = lipgloss.AdaptiveColor{Light: "#287A48", Dark: "#70B489"}
	colorAmber  = lipgloss.AdaptiveColor{Light: "#986213", Dark: "#F1B467"}
	colorRed    = lipgloss.AdaptiveColor{Light: "#B42D4C", Dark: "#FC6B83"}
)

// ConfigureColorProfile repairs a subtle boundary between Bubble Tea and
// Lipgloss. Lipgloss normally detects color support itself, but its package-
// level renderer can be initialized before a terminal program has attached its
// final PTY. In that case Ghostty and Kitty can advertise true color and still
// receive an ASCII-only renderer for the lifetime of the process.
//
// We only override that stale detection when the environment gives an
// unambiguous capability signal. NO_COLOR and CLICOLOR=0 remain authoritative.
func ConfigureColorProfile() {
	if profile, explicit := colorProfileForEnvironment(os.Getenv); explicit {
		lipgloss.SetColorProfile(profile)
	}
}

func colorProfileForEnvironment(getenv func(string) string) (termenv.Profile, bool) {
	if getenv("NO_COLOR") != "" || getenv("CLICOLOR") == "0" {
		return termenv.Ascii, true
	}

	colorTerm := strings.ToLower(getenv("COLORTERM"))
	term := strings.ToLower(getenv("TERM"))
	switch {
	case colorTerm == "truecolor", colorTerm == "24bit":
		return termenv.TrueColor, true
	case term == "xterm-ghostty", term == "xterm-kitty", term == "wezterm":
		return termenv.TrueColor, true
	case strings.Contains(term, "256color"):
		return termenv.ANSI256, true
	default:
		return termenv.Ascii, false
	}
}

// Styles used throughout the TUI.
var (
	// titleStyle prints the "monogrove" mark at the top — bold default fg, no bg.
	// The terminal's own theme provides the surface. Dropping the colored
	// background fixes the old "branded blue bar" feel.
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1)

	// dimStyle is for muted/secondary text. Used everywhere.
	dimStyle = lipgloss.NewStyle().
			Foreground(colorMuted)

	// accentStyle paints the 1-cell ▌ selection bar and other accent marks.
	accentStyle = lipgloss.NewStyle().
			Foreground(colorAccent)

	// accentBoldStyle is for help-bar keys: [k], in accent.
	accentBoldStyle = lipgloss.NewStyle().
			Foreground(colorAccent).
			Bold(true)

	// focusedTextStyle adds hierarchy without painting the entire row.
	focusedTextStyle = lipgloss.NewStyle().Bold(true)

	// chipActiveStyle wraps the active scope chip — `[outdated]`.
	chipActiveStyle = lipgloss.NewStyle().
			Foreground(colorAccent).
			Bold(true)

	// chipInactiveStyle is dim — `all · internal`.
	chipInactiveStyle = lipgloss.NewStyle().
				Foreground(colorMuted)

	// dividerStyle is the muted vertical rule between workspace columns.
	dividerStyle = lipgloss.NewStyle().
			Foreground(colorMuted)

	// helpStyle wraps the bottom help bar.
	helpStyle = lipgloss.NewStyle().
			Foreground(colorMuted).
			Padding(1, 0, 0, 0)

	// dialogStyle: thin accent border, padded, auto width.
	dialogStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(colorAccent).
			Padding(1, 2)

	// errorStyle for inline errors. Red, no bold — the dot already shouts.
	errorStyle = lipgloss.NewStyle().
			Foreground(colorRed)

	// successStyle for inline successes. Same restraint.
	successStyle = lipgloss.NewStyle().
			Foreground(colorGreen)

	// Severity dot styles paint the dot only — never text.
	dotGreen = lipgloss.NewStyle().Foreground(colorGreen)
	dotAmber = lipgloss.NewStyle().Foreground(colorAmber)
	dotRed   = lipgloss.NewStyle().Foreground(colorRed)
)

// SeverityDot returns a colored, shape-distinct glyph for a severity. The
// lowercase word next to it stays in default fg, and the shape ensures the
// status remains legible when color is unavailable.
//
// Mapping:
//
//	current  → green ○
//	patch    → green ●
//	minor    → amber ▲
//	major    → amber ●
//	critical → red ◆
func SeverityDot(severity string) string {
	switch severity {
	case "patch":
		return dotGreen.Render("●")
	case "minor":
		return dotAmber.Render("▲")
	case "major":
		return dotAmber.Render("●")
	case "critical":
		return dotRed.Render("◆")
	case "current":
		return dotGreen.Render("○")
	default:
		return dimStyle.Render("·")
	}
}

// SeverityTag combines the dot and the lowercase severity word, e.g.
// `● major`. Used in lists where space allows the word.
func SeverityTag(severity string) string {
	return SeverityDot(severity) + " " + dimStyle.Render(severity)
}

// BarChart draws a horizontal bar of `width` cells. Bars use accent for the
// "selected/focused" version and muted for everything else — severity is
// carried by the dot, not by the bar color.
func BarChart(width int, focused bool) string {
	if width <= 0 {
		return ""
	}
	bar := ""
	for range width {
		bar += "█"
	}
	if focused {
		return accentStyle.Render(bar)
	}
	return dimStyle.Render(bar)
}

// PulseDot returns the status dot for the title pill. When pulseOn is true and
// the system is not Ready, it switches between filled and hollow to give the
// "thinking" feel. Otherwise it returns a solid dot in the right color.
func PulseDot(pulseOn bool, ready bool) string {
	if ready {
		return dotGreen.Render("●")
	}
	if pulseOn {
		return accentStyle.Render("●")
	}
	return accentStyle.Render("○")
}
