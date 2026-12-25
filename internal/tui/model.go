package tui

import (
	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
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
	Updating                 // Running an update command
	ShowingHelp              // Help overlay is visible
)

// Model is the terminal app's state.
type Model struct {
	// Core data
	scanResult    *scanner.ScanResult
	registryData  map[string]*registry.PackageInfo
	stats         analyzer.OverallStats
	spreads       []analyzer.PackageSpread
	gaps          []scanner.GraphCoverage // Projects that could not be fully checked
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

	// RequestRootChange is set when the user presses `r` to choose another
	// projects folder. The terminal app quits, and cmd/monogrove/main.go reads
	// this from the final model, shows the picker and starts a new one.
	RequestRootChange bool

	// Scanning state
	rootDir       string // Directory being scanned (e.g. ~/Sites)
	statusMsg     string // Status text shown during scanning/fetching
	progressDone  int    // How many packages fetched so far
	progressTotal int    // Total packages to fetch
	fetchProgress <-chan fetchProgressMsg

	// Update dialog state
	showUpdateDialog bool
	showUpdatePicker bool
	updateTarget     *updateTarget         // What we're about to update
	updateChoices    []updateTarget        // Candidate project updates for one package
	selectedUpdates  map[int]bool          // Checked rows in the update picker
	updateCursor     int                   // Focused row in the update picker
	updateScroll     int                   // Scroll offset inside the update picker
	updatePickerMsg  string                // Validation message inside the update picker
	pendingUpdates   []updateTarget        // Confirmed batch of package updates
	updateResult     *updater.UpdateResult // Result of last update
	updateResults    []*updater.UpdateResult
	editorError      string // Why the last `o` failed, until the next key press
	updateProgress   <-chan updateProgressMsg

	// Config
	scanner  *scanner.Scanner
	registry *registry.Client
	advisory *advisory.Client
}

// listItem is one row of the package list.
type listItem struct {
	key     string // Unique identifier
	primary string // Main display text
	sortVal int    // For sorting
}

// updateTarget holds info about what we're about to update.
type updateTarget struct {
	projectName  string
	projectPath  string
	packageName  string
	registryName string
	oldVersion   string
	newVersion   string
	severity     scanner.UpdateSeverity
	kind         scanner.DependencyKind
	pm           scanner.PackageManager
	updateAll    bool // true = update all deps in project
}

// scanDoneMsg is sent when the filesystem scan completes.
type scanDoneMsg struct {
	result *scanner.ScanResult
	err    error
}

// fetchDoneMsg is sent when all npm registry lookups complete.
type fetchDoneMsg struct {
	data           map[string]*registry.PackageInfo
	advisoryData   map[string][]advisory.Advisory
	errors         map[string]error
	advisoryErrors map[string]error
	advisorySkips  map[string]error
	gaps           []scanner.GraphCoverage
	err            error
}

// fetchProgressMsg updates the progress bar during registry fetching.
type fetchProgressMsg struct {
	done  int
	total int
}

// updateDoneMsg is sent when a package update command finishes.
type updateDoneMsg struct {
	result *updater.UpdateResult
}

type updateBatchDoneMsg struct {
	results []*updater.UpdateResult
}

// editorClosedMsg is sent when the editor opened by `o` exits or fails to start.
type editorClosedMsg struct {
	editor string
	err    error
}

type updateProgressMsg struct {
	Package        string
	Project        string
	Command        string
	Done           int
	Total          int
	Running        bool
	Completed      bool
	CompletedOK    bool
	CompletedError string
}

// NewModel creates the initial model state.
func NewModel(rootDir string) Model {
	return Model{
		rootDir:         rootDir,
		scanner:         scanner.New(rootDir),
		registry:        registry.New(registry.WithNPMConfigFromRoot(rootDir)),
		advisory:        advisory.New(),
		scope:           ScopeOutdated,
		phase:           Scanning,
		selectedUpdates: make(map[int]bool),
		statusMsg:       "Scanning projects...",
	}
}
