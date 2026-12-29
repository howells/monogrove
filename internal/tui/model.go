package tui

import (
	"context"
	"sync"

	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/scanner"
)

// Scope filters the package list. The scopes are the row of chips above it.
type Scope int

const (
	ScopeOutdated Scope = iota
	ScopeAll
	ScopeInternal
)

func (s Scope) String() string {
	switch s {
	case ScopeAll:
		return "all"
	case ScopeInternal:
		return "internal"
	default:
		return "outdated"
	}
}

// Phase tracks where we are in the app lifecycle.
type Phase int

const (
	Scanning    Phase = iota // Reading the projects folder
	Fetching                 // Querying npm registry
	Ready                    // Data loaded, interactive mode
	Planning                 // Working out an update's commands
	Updating                 // Running a reviewed plan
	ShowingHelp              // Help overlay is visible
)

// Model is the terminal app's state.
type Model struct {
	// ctx ends when the program is told to stop. Everything in the background
	// runs under it. jobs counts updates that are still running.
	ctx     context.Context
	jobs    *sync.WaitGroup
	service *desktop.Service

	// Core data
	scanResult    *scanner.ScanResult
	stats         analyzer.OverallStats
	spreads       []analyzer.PackageSpread
	gaps          []scanner.GraphCoverage // Projects that could not be fully checked
	lookups       string                  // Lookups that failed or were skipped, if any
	filteredItems []listItem              // Current items shown in the list (after filtering)

	// UI state
	scope      Scope  // Filter chip inside the workspace
	phase      Phase  // Current lifecycle phase
	cursor     int    // Which list item is selected (0-indexed)
	scrollY    int    // Scroll offset for the list
	filterText string // Current search/filter text
	filtering  bool   // Is the filter input active?
	width      int    // Terminal width (updated on resize)
	height     int    // Terminal height (updated on resize)
	pulseOn    bool   // Toggle for the status pill dot pulse
	notice     string // A message shown until the next key press
	noticeIsOK bool   // The notice is information, not a failure

	// RequestRootChange is set when the user presses `r` to choose another
	// projects folder. The terminal app quits, and cmd/monogrove/main.go reads
	// this from the final model, shows the picker and starts a new one.
	RequestRootChange bool

	// StoppedUpdate says how an update ended when the user quit during it. The
	// caller prints it, because the terminal app is gone by then.
	StoppedUpdate string

	// Loading state
	rootDir       string // Directory being scanned (e.g. ~/Sites)
	statusMsg     string // What a busy phase is doing
	progressDone  int    // How many packages fetched so far
	progressTotal int    // Total packages to fetch
	loadProgress  <-chan loadProgressMsg

	// Update picker
	showUpdatePicker bool
	updateChoices    []updateTarget // Candidate project updates for one package
	selectedUpdates  map[int]bool   // Checked rows in the update picker
	updateCursor     int            // Focused row in the update picker
	updateScroll     int            // Scroll offset inside the update picker
	updatePickerMsg  string         // Validation message inside the update picker

	// Reviewed plan
	plan           *desktop.UpdatePlan // Shown for confirmation, commands and all
	planScroll     int                 // First plan line on screen
	updateProgress <-chan updateProgressMsg
	cancelUpdate   context.CancelFunc // Set while an update runs
	stopping       bool               // The user quit during an update
}

// listItem is one row of the package list.
type listItem struct {
	key     string // Unique identifier
	primary string // Main display text
	sortVal int    // For sorting
}

// updateTarget is a project the picker offers to update.
type updateTarget struct {
	projectName string
	projectPath string
	packageName string
	oldVersion  string
	newVersion  string
	severity    scanner.UpdateSeverity
	security    string // Worst advisory rating, if any
}

// loadDoneMsg is sent when the scan and every lookup have finished.
type loadDoneMsg struct {
	result *groveapp.LoadResult
	err    error
}

// loadProgressMsg counts registry lookups. The first one means the scan is over.
type loadProgressMsg desktop.LoadProgress

// planDoneMsg carries the commands to review.
type planDoneMsg struct {
	plan *desktop.UpdatePlan
	err  error
}

type updateProgressMsg desktop.UpdateProgress

type updateDoneMsg struct {
	run *desktop.UpdateRun
	err error
}

// editorClosedMsg is sent when the editor opened by `o` exits or fails to start.
type editorClosedMsg struct {
	editor string
	err    error
}

// NewModel creates the initial model state. Cancelling ctx stops everything it
// has running, including an update.
func NewModel(ctx context.Context, rootDir string) Model {
	return Model{
		ctx:             ctx,
		jobs:            &sync.WaitGroup{},
		service:         desktop.NewService(rootDir),
		rootDir:         rootDir,
		scope:           ScopeOutdated,
		phase:           Scanning,
		selectedUpdates: make(map[int]bool),
		statusMsg:       "Scanning projects...",
	}
}

// Wait returns once no update is running. Call it after cancelling the context,
// so the program doesn't exit while a package manager is still being stopped.
func (m Model) Wait() { m.jobs.Wait() }
