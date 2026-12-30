package desktopprotocol

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"sync"
)

type wireRequest struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type activeRequest struct {
	method string
	cancel context.CancelFunc
}

type updateParamsWire struct {
	PlanID   string          `json:"planId,omitempty"`
	Package  string          `json:"package"`
	Version  string          `json:"version,omitempty"`
	Projects []string        `json:"projects"`
	Strategy json.RawMessage `json:"strategy"`
}

type projectUpdateParamsWire struct {
	PlanID   string          `json:"planId,omitempty"`
	Projects []string        `json:"projects"`
	Strategy json.RawMessage `json:"strategy"`
}

type Server struct {
	handler Handler
	input   io.Reader
	output  io.Writer
	stderr  io.Writer

	writeMu  sync.Mutex
	writeErr error              // the first failed write; nothing can be answered after it
	stop     context.CancelFunc // ends Serve
	active   struct {
		sync.Mutex
		items        map[string]activeRequest
		updateChecks int
	}
	wg sync.WaitGroup
}

func NewServer(handler Handler, input io.Reader, output, stderr io.Writer) *Server {
	server := &Server{
		handler: handler,
		input:   input,
		output:  output,
		stderr:  stderr,
	}
	server.active.items = make(map[string]activeRequest)
	return server
}

// Serve reads newline-delimited requests until EOF. Every accepted request is
// resolved exactly once. EOF cancels in-flight work and waits for handlers to
// return so package-manager process groups can be reaped before helper exit.
// Cancelling ctx, or losing the output, does the same.
func (s *Server) Serve(ctx context.Context) error {
	if s.handler == nil {
		return errors.New("desktop protocol: nil handler")
	}
	ctx, s.stop = context.WithCancel(ctx)
	defer s.stop()
	frames := make(chan inputFrame)
	go readFrames(ctx, s.input, frames)

	err := s.serveFrames(ctx, frames)
	s.cancelAll()
	s.wg.Wait()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return cmp.Or(s.writeErr, err)
}

func (s *Server) serveFrames(ctx context.Context, frames <-chan inputFrame) error {
	for {
		var frame inputFrame
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame = <-frames:
		}
		if frame.err != nil {
			return frame.err
		}
		switch frame.state {
		case frameEOF:
			return nil
		case frameTooLarge:
			_ = s.writeError("", CodeFrameTooLarge, "request frame exceeds 1 MiB")
		case frameTruncated:
			_ = s.writeError("", CodeInvalidRequest, "truncated request frame")
			return nil
		default:
			s.accept(ctx, frame.data)
		}
	}
}

func (s *Server) accept(parent context.Context, frame []byte) {
	request, rpcErr := decodeRequest(frame)
	if rpcErr != nil {
		_ = s.writeError(request.ID, rpcErr.Code, rpcErr.Message)
		return
	}
	if request.Method == MethodCancel {
		_, cancel := context.WithCancel(parent)
		if rpcErr := s.reserve(request.ID, request.Method, cancel, true); rpcErr != nil {
			cancel()
			_ = s.writeError(request.ID, rpcErr.Code, rpcErr.Message)
			return
		}
		defer cancel()
		defer s.release(request.ID)
		params := request.Params.(CancelParams)
		cancelled := s.cancelLoad(params.RequestID)
		_ = s.writeResult(request.ID, CancelResult{Cancelled: cancelled})
		return
	}

	requestCtx, cancel := context.WithCancel(parent)
	if rpcErr := s.reserve(request.ID, request.Method, cancel, false); rpcErr != nil {
		cancel()
		_ = s.writeError(request.ID, rpcErr.Code, rpcErr.Message)
		return
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer s.release(request.ID)
		s.handle(requestCtx, request)
	}()
}

func (s *Server) reserve(id, method string, cancel context.CancelFunc, bypassLimit bool) *RPCError {
	s.active.Lock()
	defer s.active.Unlock()
	if _, duplicate := s.active.items[id]; duplicate {
		return &RPCError{Code: CodeInvalidRequest, Message: "duplicate active request id"}
	}
	if !bypassLimit && len(s.active.items) >= MaxActiveRequests {
		return &RPCError{Code: CodeBusy, Message: "too many active desktop requests"}
	}
	if method == MethodCheckForUpdate && s.active.updateChecks >= MaxConcurrentUpdateChecks {
		return &RPCError{Code: CodeBusy, Message: "too many concurrent update checks"}
	}
	s.active.items[id] = activeRequest{method: method, cancel: cancel}
	if method == MethodCheckForUpdate {
		s.active.updateChecks++
	}
	return nil
}

func (s *Server) release(id string) {
	s.active.Lock()
	defer s.active.Unlock()
	active, ok := s.active.items[id]
	if !ok {
		return
	}
	delete(s.active.items, id)
	if active.method == MethodCheckForUpdate {
		s.active.updateChecks--
	}
}

func (s *Server) handle(ctx context.Context, request Request) {
	var result any
	var err error
	func() {
		defer func() {
			if recover() != nil {
				_, _ = fmt.Fprintln(s.stderr, "desktop helper recovered a request panic")
				err = &RPCError{Code: CodeInternal, Message: "the desktop helper encountered an internal error"}
			}
		}()
		result, err = s.handler.Handle(ctx, request, func(event string, payload any) error {
			return s.writeEvent(request.ID, event, payload)
		})
	}()
	if err != nil {
		code := CodeInternal
		message := "the desktop helper encountered an internal error"
		var rpcErr *RPCError
		var coded ErrorCoder
		switch {
		case errors.As(err, &rpcErr):
			code, message = rpcErr.Code, rpcErr.Message
		case errors.As(err, &coded):
			code, message = coded.ErrorCode(), coded.Error()
		case errors.Is(err, context.Canceled):
			code, message = CodeCancelled, "request cancelled"
		}
		_ = s.writeError(request.ID, code, message)
		return
	}
	_ = s.writeResult(request.ID, result)
	if request.Method == MethodLoad {
		// A scan leaves hundreds of megabytes behind, then the helper sits idle.
		result = nil
		debug.FreeOSMemory()
	}
}

func (s *Server) cancelLoad(id string) bool {
	s.active.Lock()
	defer s.active.Unlock()
	active, ok := s.active.items[id]
	if !ok || active.method != MethodLoad {
		return false
	}
	active.cancel()
	return true
}

func (s *Server) cancelAll() {
	s.active.Lock()
	defer s.active.Unlock()
	for _, active := range s.active.items {
		active.cancel()
	}
}

func decodeRequest(frame []byte) (Request, *RPCError) {
	var wire wireRequest
	if err := decodeStrict(frame, &wire); err != nil {
		return Request{}, &RPCError{Code: CodeInvalidRequest, Message: "invalid request envelope"}
	}
	request := Request{ID: strings.TrimSpace(wire.ID), Method: wire.Method}
	if request.ID == "" {
		return request, &RPCError{Code: CodeInvalidRequest, Message: "request id is required"}
	}
	if request.Method == "" {
		return request, &RPCError{Code: CodeInvalidRequest, Message: "request method is required"}
	}
	raw := wire.Params
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return request, &RPCError{Code: CodeInvalidParams, Message: "request params must be an object"}
	}
	params, err := decodeMethodParams(request.Method, raw)
	if err != nil {
		code := CodeInvalidParams
		if errors.Is(err, errUnknownMethod) {
			code = CodeInvalidRequest
		}
		return request, &RPCError{Code: code, Message: err.Error()}
	}
	request.Params = params
	return request, nil
}

var errUnknownMethod = errors.New("unknown method")

func decodeMethodParams(method string, raw []byte) (any, error) {
	switch method {
	case MethodBootstrap, MethodInstallCLI, MethodHeapStats:
		var params EmptyParams
		if err := decodeStrict(raw, &params); err != nil {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return params, nil
	case MethodSetRoot:
		var params SetRootParams
		if err := decodeStrict(raw, &params); err != nil || strings.TrimSpace(params.RootDir) == "" {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return params, nil
	case MethodWritePrompt:
		var params WritePromptParams
		if err := decodeStrict(raw, &params); err != nil ||
			len(params.Packages) > MaxCollectionItems ||
			len(params.ExceptProjects) > MaxCollectionItems {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return params, nil
	case MethodDeferRelease:
		var params DeferReleaseParams
		if err := decodeStrict(raw, &params); err != nil || params.Package == "" || params.Version == "" ||
			len(params.Projects) == 0 || len(params.Projects) > MaxCollectionItems {
			return nil, fmt.Errorf("select a package and its projects")
		}
		return params, nil
	case MethodAdvisoryPermission:
		// A missing answer must not be read as "no".
		var params struct {
			Package string `json:"package"`
			Allowed *bool  `json:"allowed"`
		}
		if err := decodeStrict(raw, &params); err != nil || strings.TrimSpace(params.Package) == "" || params.Allowed == nil {
			return nil, fmt.Errorf("invalid advisory permission parameters")
		}
		return AdvisoryPermissionParams{Package: params.Package, Allowed: *params.Allowed}, nil
	case MethodStarPackage:
		// A missing answer must not be read as "no".
		var params struct {
			Package string `json:"package"`
			Starred *bool  `json:"starred"`
		}
		if err := decodeStrict(raw, &params); err != nil || params.Package == "" || params.Starred == nil {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return StarPackageParams{Package: params.Package, Starred: *params.Starred}, nil
	case MethodMarkProject:
		var params struct {
			Path string  `json:"path"`
			Mark *string `json:"mark"`
		}
		if err := decodeStrict(raw, &params); err != nil || params.Path == "" || params.Mark == nil {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return MarkProjectParams{Path: params.Path, Mark: *params.Mark}, nil
	case MethodLoad:
		var params LoadParams
		if err := decodeStrict(raw, &params); err != nil || len(params.ProjectFilter) > MaxCollectionItems {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return params, nil
	case MethodDryRunUpdate, MethodRunUpdate:
		var wire updateParamsWire
		if err := decodeStrict(raw, &wire); err != nil ||
			len(wire.Projects) > MaxCollectionItems ||
			strings.TrimSpace(wire.Package) == "" {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		strategy, err := decodeStrategy(wire.Strategy)
		if err != nil {
			return nil, err
		}
		return UpdateParams{
			PlanID: wire.PlanID, Package: wire.Package, Version: wire.Version,
			Projects: wire.Projects, Strategy: strategy,
		}, nil
	case MethodDryRunProjectAll, MethodRunProjectAll:
		var wire projectUpdateParamsWire
		if err := decodeStrict(raw, &wire); err != nil ||
			len(wire.Projects) == 0 ||
			len(wire.Projects) > MaxCollectionItems {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		strategy, err := decodeStrategy(wire.Strategy)
		if err != nil {
			return nil, err
		}
		return ProjectUpdateParams{
			PlanID: wire.PlanID, Projects: wire.Projects, Strategy: strategy,
		}, nil
	case MethodCheckForUpdate:
		var params CheckForUpdateParams
		if err := decodeStrict(raw, &params); err != nil || strings.TrimSpace(params.CurrentVersion) == "" {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return params, nil
	case MethodCancel:
		var params CancelParams
		if err := decodeStrict(raw, &params); err != nil || strings.TrimSpace(params.RequestID) == "" {
			return nil, fmt.Errorf("invalid parameters for %s", method)
		}
		return params, nil
	default:
		return nil, fmt.Errorf("%w %q", errUnknownMethod, method)
	}
}

func decodeStrategy(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return DefaultUpdateStrategy, nil
	}
	var strategy string
	if err := decodeStrict(raw, &strategy); err != nil {
		return "", errors.New("update strategy must be a string")
	}
	switch strategy {
	case "currentRange", "nextMajor", "latest", "security":
		return strategy, nil
	default:
		return "", fmt.Errorf("unknown update strategy %q", strategy)
	}
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("trailing JSON value")
		}
		return err
	}
	return nil
}

func (s *Server) writeResult(id string, result any) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return s.writeError(id, CodeInternal, "could not encode helper response")
	}
	return s.writeEnvelope(Envelope{ID: id, Result: raw})
}

func (s *Server) writeError(id, code, message string) error {
	return s.writeEnvelope(Envelope{ID: id, Error: &RPCError{Code: code, Message: message}})
}

func (s *Server) writeEvent(requestID, event string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.writeEnvelope(Envelope{Event: event, RequestID: requestID, Payload: raw})
}

func (s *Server) writeEnvelope(envelope Envelope) error {
	data, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	if len(data) > MaxResponseFrameBytes {
		if envelope.Error != nil && envelope.Error.Code == CodeFrameTooLarge {
			return errors.New("desktop protocol: error frame exceeds response limit")
		}
		return s.writeError(envelope.ID, CodeFrameTooLarge, "response frame exceeds 64 MiB")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.writeErr != nil {
		return s.writeErr
	}
	if _, s.writeErr = s.output.Write(append(data, '\n')); s.writeErr != nil {
		s.stop()
	}
	return s.writeErr
}

type frameState int

const (
	frameComplete frameState = iota
	frameEOF
	frameTooLarge
	frameTruncated
)

type inputFrame struct {
	data  []byte
	state frameState
	err   error
}

// readFrames sends every frame of input until it ends or ctx is cancelled.
func readFrames(ctx context.Context, input io.Reader, frames chan<- inputFrame) {
	reader := bufio.NewReaderSize(input, 64*1024)
	for {
		data, state, err := readFrame(reader, MaxRequestFrameBytes)
		select {
		case frames <- inputFrame{data, state, err}:
		case <-ctx.Done():
			return
		}
		if err != nil || state == frameEOF || state == frameTruncated {
			return
		}
	}
}

func readFrame(reader *bufio.Reader, limit int) ([]byte, frameState, error) {
	var frame []byte
	oversized := false
	for {
		part, err := reader.ReadSlice('\n')
		if !oversized {
			maxBuffered := limit
			if err == nil && len(part) > 0 && part[len(part)-1] == '\n' {
				maxBuffered++
			}
			if len(frame)+len(part) > maxBuffered {
				oversized = true
				frame = nil
			} else {
				frame = append(frame, part...)
			}
		}
		switch {
		case err == nil:
			if oversized {
				return nil, frameTooLarge, nil
			}
			return bytes.TrimSuffix(frame, []byte{'\n'}), frameComplete, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			if oversized {
				return nil, frameTooLarge, nil
			}
			if len(frame) == 0 {
				return nil, frameEOF, nil
			}
			return frame, frameTruncated, nil
		default:
			return nil, frameEOF, err
		}
	}
}
