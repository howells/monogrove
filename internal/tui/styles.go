package tui

import (
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Color palette, with a light and a dark value for each role:
//
//	accent — selection, active scope, dialog border, histogram
//	muted  — secondary text, separators, help bar
//	green  — ready, current, and patch
//	amber  — minor, major and high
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

// ConfigureColorProfile sets Lipgloss's color support from the environment.
// Lipgloss detects color itself, but its package-level renderer can start before
// the terminal is attached. Ghostty and Kitty then get no color for the life of
// the process.
//
// The detected value is only replaced when the environment is unambiguous.
// NO_COLOR and CLICOLOR=0 always win.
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
	// titleStyle prints the app name at the top, bold on the terminal's own
	// background.
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1)

	// dimStyle is for muted/secondary text.
	dimStyle = lipgloss.NewStyle().
			Foreground(colorMuted)

	// accentStyle paints the 1-cell ▌ selection bar and other accent marks.
	accentStyle = lipgloss.NewStyle().
			Foreground(colorAccent)

	// accentBoldStyle is for help-bar keys: [k], in accent.
	accentBoldStyle = lipgloss.NewStyle().
			Foreground(colorAccent).
			Bold(true)

	// focusedTextStyle marks the focused row without coloring all of it.
	focusedTextStyle = lipgloss.NewStyle().Bold(true)

	// chipActiveStyle is for the active scope chip, `[outdated]`.
	chipActiveStyle = lipgloss.NewStyle().
			Foreground(colorAccent).
			Bold(true)

	// chipInactiveStyle is for the other chips, `all · internal`.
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

	// errorStyle is for inline errors.
	errorStyle = lipgloss.NewStyle().
			Foreground(colorRed)

	// successStyle is for inline successes.
	successStyle = lipgloss.NewStyle().
			Foreground(colorGreen)

	// Severity styles color the dot only, never text.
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
//	high     → amber ◆
//	critical → red ◆
func SeverityDot(severity string) string {
	switch severity {
	case "patch":
		return dotGreen.Render("●")
	case "minor":
		return dotAmber.Render("▲")
	case "major":
		return dotAmber.Render("●")
	case "high":
		return dotAmber.Render("◆")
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

// BarChart draws a horizontal bar of `width` cells, in accent for the focused
// version and muted for the rest. The dot shows the severity, not the bar.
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

// PulseDot returns the status dot. While the system is not Ready, pulseOn
// switches it between filled and hollow. Otherwise it is solid.
func PulseDot(pulseOn bool, ready bool) string {
	if ready {
		return dotGreen.Render("●")
	}
	if pulseOn {
		return accentStyle.Render("●")
	}
	return accentStyle.Render("○")
}
