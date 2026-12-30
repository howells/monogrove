// Package desktopprotocol implements Monogrove's private, versioned desktop
// helper protocol. It deliberately depends only on the standard library so the
// framing and validation boundary can be tested independently of the desktop
// service and command-line entrypoint.
package desktopprotocol

import (
	"context"
	"encoding/json"
)

const (
	ProtocolVersion           = 1
	DefaultUpdateStrategy     = "latest"
	DefaultMaxRequestFrame    = 1 << 20
	MaxResponseFrameBytes     = 64 << 20
	MaxCollectionItems        = 10_000
	MaxActiveRequests         = 64
	MaxConcurrentUpdateChecks = 4
	CodeInvalidRequest        = "protocol/invalid-request"
	CodeInvalidParams         = "protocol/invalid-params"
	CodeFrameTooLarge         = "protocol/frame-too-large"
	CodeCancelled             = "protocol/cancelled"
	CodeBusy                  = "desktop/busy"
	CodeStalePlan             = "desktop/stale-plan"
	CodeOutcomeUnknown        = "desktop/outcome-unknown"
	CodeInternal              = "core/internal"
	MethodBootstrap           = "bootstrap"
	MethodSetRoot             = "setRoot"
	MethodLoad                = "load"
	MethodAdvisoryPermission  = "setAdvisoryPermission"
	MethodDryRunUpdate        = "dryRunUpdate"
	MethodDryRunProjectAll    = "dryRunProjectUpdateAll"
	MethodRunUpdate           = "runUpdate"
	MethodRunProjectAll       = "runProjectUpdateAll"
	MethodCheckForUpdate      = "checkForUpdate"
	MethodInstallCLI          = "installCLI"
	MethodCancel              = "cancel"
	MethodHeapStats           = "heapStats"
	EventLoadProgress         = "loadProgress"
	EventUpdateProgress       = "updateProgress"
)

// MaxRequestFrameBytes is a variable to permit bounded tests. Production code
// leaves it at DefaultMaxRequestFrame.
var MaxRequestFrameBytes = DefaultMaxRequestFrame

type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return e.Message }

// Envelope is the one-frame response/event representation. Result and Payload
// remain raw here so contract tests can inspect framing without knowing every
// domain result shape.
type Envelope struct {
	ID        string          `json:"id,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *RPCError       `json:"error,omitempty"`
	Event     string          `json:"event,omitempty"`
	RequestID string          `json:"requestId,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type Request struct {
	ID     string
	Method string
	Params any
}

type EmptyParams struct{}

// HeapStatsResult reports the helper's live Go heap after a forced collection.
// The memory contract gates on it because RSS and footprint readings swing by
// more than the per-scan growth a leak would add.
type HeapStatsResult struct {
	LiveHeapBytes uint64 `json:"liveHeapBytes"`
}

type SetRootParams struct {
	RootDir string `json:"rootDir"`
}

type LoadParams struct {
	Force         bool     `json:"force,omitempty"`
	ProjectFilter []string `json:"projectFilter"`
}

type UpdateParams struct {
	PlanID   string   `json:"planId,omitempty"`
	Package  string   `json:"package"`
	Version  string   `json:"version,omitempty"`
	Projects []string `json:"projects"`
	Strategy string   `json:"strategy,omitempty"`
}

type ProjectUpdateParams struct {
	PlanID   string   `json:"planId,omitempty"`
	Projects []string `json:"projects"`
	Strategy string   `json:"strategy,omitempty"`
}

type CheckForUpdateParams struct {
	CurrentVersion string `json:"currentVersion"`
	CurrentOS      string `json:"currentOS"`
}

type CancelParams struct {
	RequestID string `json:"requestId"`
}

type CancelResult struct {
	Cancelled bool `json:"cancelled"`
}

type BootstrapResult struct {
	ProtocolVersion      int      `json:"protocolVersion"`
	RootDir              string   `json:"rootDir"`
	NeedsSetup           bool     `json:"needsSetup"`
	SuggestedRoots       []string `json:"suggestedRoots"`
	HelperVersion        string   `json:"helperVersion"`
	InstalledViaHomebrew bool     `json:"installedViaHomebrew"`
}

type SetRootResult struct {
	RootDir string `json:"rootDir"`
}

type InstallCLIResult struct {
	Destination string `json:"destination"`
}

type EventEmitter func(event string, payload any) error

type Handler interface {
	Handle(ctx context.Context, request Request, emit EventEmitter) (any, error)
}

// ErrorCoder lets the desktop host preserve a stable namespaced error across
// this transport without coupling the protocol package to domain packages.
type ErrorCoder interface {
	error
	ErrorCode() string
}

type AdvisoryPermissionParams struct {
	Package string `json:"package"`
	Allowed bool   `json:"allowed"`
}

const MethodWritePrompt = "writePrompt"
const MethodDeferRelease = "deferRelease"
const MethodStarPackage = "starPackage"
const MethodMarkProject = "markProject"

type StarPackageParams struct {
	Package string `json:"package"`
	Starred bool   `json:"starred"`
}

// MarkProjectParams has the folder of a repository from the snapshot, and
// "starred", "ignored" or nothing.
type MarkProjectParams struct {
	Path string `json:"path"`
	Mark string `json:"mark"`
}

type WritePromptParams struct {
	Task            string          `json:"task"`
	Strategy        string          `json:"strategy"`
	Packages        []string        `json:"packages"`
	Projects        []string        `json:"projects,omitempty"`
	ExceptProjects  []string        `json:"exceptProjects"`
	Instructions    map[string]bool `json:"instructions"`
	OwnInstructions []string        `json:"ownInstructions"`
}

type DeferReleaseParams struct {
	Package  string   `json:"package"`
	Version  string   `json:"version"`
	Projects []string `json:"projects"`
	Deferred bool     `json:"deferred"`
}
