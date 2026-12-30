package desktopprotocol

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type handlerFunc func(context.Context, Request, EventEmitter) (any, error)

func (f handlerFunc) Handle(ctx context.Context, request Request, emit EventEmitter) (any, error) {
	return f(ctx, request, emit)
}

type synchronizedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *synchronizedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(data)
}

func (b *synchronizedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *synchronizedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buf.Bytes())
}

func runServer(t *testing.T, input string, handler Handler) []Envelope {
	t.Helper()
	var stdout synchronizedBuffer
	server := NewServer(handler, strings.NewReader(input), &stdout, io.Discard)
	if err := server.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var envelopes []Envelope
	scanner := bufio.NewScanner(bytes.NewReader(stdout.Bytes()))
	for scanner.Scan() {
		var envelope Envelope
		if err := json.Unmarshal(scanner.Bytes(), &envelope); err != nil {
			t.Fatalf("decode response %q: %v", scanner.Text(), err)
		}
		envelopes = append(envelopes, envelope)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan responses: %v", err)
	}
	return envelopes
}

func TestServerDecodesFragmentedAndCoalescedFrames(t *testing.T) {
	reader, writer := io.Pipe()
	var stdout synchronizedBuffer
	server := NewServer(handlerFunc(func(_ context.Context, request Request, _ EventEmitter) (any, error) {
		return map[string]string{"method": request.Method}, nil
	}), reader, &stdout, io.Discard)

	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background()) }()
	for _, fragment := range []string{
		`{"id":"one","method":"bootstrap","params":`,
		`{}}`,
		"\n",
		`{"id":"two","method":"checkForUpdate","params":{"currentVersion":"0.3.0","currentOS":"26.0"}}`,
		"\n",
	} {
		if _, err := io.WriteString(writer, fragment); err != nil {
			t.Fatalf("write fragment: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("responses = %d (%q), want 2", len(lines), stdout.String())
	}
}

func TestServerRejectsUnknownEnvelopeAndParameterFields(t *testing.T) {
	handler := handlerFunc(func(_ context.Context, _ Request, _ EventEmitter) (any, error) {
		t.Fatal("handler must not be called")
		return nil, nil
	})
	input := strings.Join([]string{
		`{"id":"envelope","method":"bootstrap","bogus":true}`,
		`{"id":"params","method":"load","params":{"projectFilter":[],"bogus":true}}`,
		`{"id":"method","method":"notARealMethod","params":{}}`,
	}, "\n") + "\n"
	envelopes := runServer(t, input, handler)
	if len(envelopes) != 3 {
		t.Fatalf("responses = %d, want 3", len(envelopes))
	}
	wantCodes := map[string]string{
		"":       CodeInvalidRequest,
		"params": CodeInvalidParams,
		"method": CodeInvalidRequest,
	}
	for _, envelope := range envelopes {
		if envelope.Error == nil || envelope.Error.Code != wantCodes[envelope.ID] {
			t.Fatalf("response = %+v, want %s", envelope, wantCodes[envelope.ID])
		}
	}
}

func TestServerRejectsUnknownStrategyButDefaultsOmittedStrategy(t *testing.T) {
	var mu sync.Mutex
	var strategies []string
	handler := handlerFunc(func(_ context.Context, request Request, _ EventEmitter) (any, error) {
		params := request.Params.(UpdateParams)
		mu.Lock()
		strategies = append(strategies, params.Strategy)
		mu.Unlock()
		return map[string]bool{"ok": true}, nil
	})
	input := strings.Join([]string{
		`{"id":"bad","method":"dryRunUpdate","params":{"package":"react","projects":["a"],"strategy":"surprise"}}`,
		`{"id":"default","method":"dryRunUpdate","params":{"package":"react","projects":["a"]}}`,
	}, "\n") + "\n"
	envelopes := runServer(t, input, handler)

	if envelopes[0].Error == nil || envelopes[0].Error.Code != CodeInvalidParams {
		t.Fatalf("bad strategy response = %+v", envelopes[0])
	}
	if envelopes[1].Error != nil {
		t.Fatalf("omitted strategy response = %+v", envelopes[1])
	}
	mu.Lock()
	defer mu.Unlock()
	if len(strategies) != 1 || strategies[0] != DefaultUpdateStrategy {
		t.Fatalf("strategies = %v, want [%s]", strategies, DefaultUpdateStrategy)
	}
}

func TestServerRejectsExplicitEmptyOrNullStrategy(t *testing.T) {
	t.Parallel()

	input := strings.Join([]string{
		`{"id":"update-empty","method":"dryRunUpdate","params":{"package":"react","projects":["a"],"strategy":""}}`,
		`{"id":"update-null","method":"dryRunUpdate","params":{"package":"react","projects":["a"],"strategy":null}}`,
		`{"id":"project-empty","method":"dryRunProjectUpdateAll","params":{"projects":["a"],"strategy":""}}`,
		`{"id":"project-null","method":"dryRunProjectUpdateAll","params":{"projects":["a"],"strategy":null}}`,
	}, "\n") + "\n"
	envelopes := runServer(t, input, handlerFunc(func(_ context.Context, _ Request, _ EventEmitter) (any, error) {
		t.Fatal("handler must not run")
		return nil, nil
	}))

	if len(envelopes) != 4 {
		t.Fatalf("responses = %d, want 4", len(envelopes))
	}
	for _, envelope := range envelopes {
		if envelope.Error == nil || envelope.Error.Code != CodeInvalidParams {
			t.Fatalf("response %q = %+v, want %s", envelope.ID, envelope, CodeInvalidParams)
		}
	}
}

func TestServerRejectsNonObjectParamsAndOversizedCollections(t *testing.T) {
	projects := make([]string, MaxCollectionItems+1)
	for i := range projects {
		projects[i] = "project"
	}
	encodedProjects, err := json.Marshal(projects)
	if err != nil {
		t.Fatal(err)
	}
	input := `{"id":"null","method":"bootstrap","params":null}` + "\n" +
		`{"id":"array","method":"load","params":{"projectFilter":` + string(encodedProjects) + `}}` + "\n"
	envelopes := runServer(t, input, handlerFunc(func(_ context.Context, _ Request, _ EventEmitter) (any, error) {
		t.Fatal("handler must not run")
		return nil, nil
	}))
	for _, envelope := range envelopes {
		if envelope.Error == nil || envelope.Error.Code != CodeInvalidParams {
			t.Fatalf("response = %+v, want %s", envelope, CodeInvalidParams)
		}
	}
}

func TestServerPreservesUnicodePayloads(t *testing.T) {
	handler := handlerFunc(func(_ context.Context, request Request, emit EventEmitter) (any, error) {
		params := request.Params.(SetRootParams)
		if err := emit("loadProgress", map[string]string{"label": "読み込み中 🌿"}); err != nil {
			return nil, err
		}
		return map[string]string{"rootDir": params.RootDir}, nil
	})
	envelopes := runServer(
		t,
		`{"id":"unicode","method":"setRoot","params":{"rootDir":"/Users/élise/项目"}}`+"\n",
		handler,
	)
	if len(envelopes) != 2 {
		t.Fatalf("frames = %d, want event + response", len(envelopes))
	}
	encoded, err := json.Marshal(envelopes)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte("élise")) || !bytes.Contains(encoded, []byte("読み込み中")) {
		t.Fatalf("encoded frames lost Unicode: %s", encoded)
	}
}

func TestServerRejectsDuplicateActiveIDs(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	handler := handlerFunc(func(ctx context.Context, request Request, _ EventEmitter) (any, error) {
		if request.ID == "same" {
			select {
			case <-started:
			default:
				close(started)
			}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return map[string]bool{"ok": true}, nil
	})

	reader, writer := io.Pipe()
	var stdout synchronizedBuffer
	server := NewServer(handler, reader, &stdout, io.Discard)
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background()) }()
	if _, err := io.WriteString(writer, `{"id":"same","method":"load","params":{"projectFilter":[]}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := io.WriteString(writer, `{"id":"same","method":"load","params":{"projectFilter":[]}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for !strings.Contains(stdout.String(), CodeInvalidRequest) {
		select {
		case <-deadline:
			t.Fatalf("stdout = %q, duplicate-id response did not arrive", stdout.String())
		case <-time.After(time.Millisecond):
		}
	}
	close(release)
	_ = writer.Close()
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}

	if !strings.Contains(stdout.String(), CodeInvalidRequest) {
		t.Fatalf("stdout = %q, want duplicate-id error", stdout.String())
	}
}

func TestServerCancelCancelsActiveLoad(t *testing.T) {
	started := make(chan struct{})
	handler := handlerFunc(func(ctx context.Context, request Request, _ EventEmitter) (any, error) {
		if request.Method != MethodLoad {
			return nil, nil
		}
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	reader, writer := io.Pipe()
	var stdout bytes.Buffer
	server := NewServer(handler, reader, &stdout, io.Discard)
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background()) }()
	_, _ = io.WriteString(writer, `{"id":"load-id","method":"load","params":{"projectFilter":[]}}`+"\n")
	<-started
	_, _ = io.WriteString(writer, `{"id":"cancel-id","method":"cancel","params":{"requestId":"load-id"}}`+"\n")
	_ = writer.Close()
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if !strings.Contains(stdout.String(), `"cancelled":true`) {
		t.Fatalf("stdout = %q, want successful cancel response", stdout.String())
	}
}

func TestServerRejectsCancelThatReusesAnActiveRequestID(t *testing.T) {
	started := make(chan struct{})
	handler := handlerFunc(func(ctx context.Context, request Request, _ EventEmitter) (any, error) {
		if request.Method != MethodLoad {
			return nil, nil
		}
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	reader, writer := io.Pipe()
	var stdout synchronizedBuffer
	server := NewServer(handler, reader, &stdout, io.Discard)
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background()) }()

	_, _ = io.WriteString(writer, `{"id":"load-id","method":"load","params":{"projectFilter":[]}}`+"\n")
	<-started
	_, _ = io.WriteString(writer, `{"id":"load-id","method":"cancel","params":{"requestId":"load-id"}}`+"\n")

	deadline := time.After(2 * time.Second)
	for !strings.Contains(stdout.String(), CodeInvalidRequest) {
		select {
		case <-deadline:
			t.Fatalf("stdout = %q, duplicate cancel-id response did not arrive", stdout.String())
		case <-time.After(time.Millisecond):
		}
	}
	_, _ = io.WriteString(writer, `{"id":"cancel-id","method":"cancel","params":{"requestId":"load-id"}}`+"\n")
	_ = writer.Close()
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if !strings.Contains(stdout.String(), `"cancelled":true`) {
		t.Fatalf("stdout = %q, unique cancel did not cancel the load", stdout.String())
	}
}

func TestServerBoundsInflightRequestsBeforeSpawningHandlers(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	handler := handlerFunc(func(ctx context.Context, _ Request, _ EventEmitter) (any, error) {
		select {
		case <-release:
			return map[string]bool{"ok": true}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})

	var input strings.Builder
	for index := 0; index < MaxActiveRequests; index++ {
		fmt.Fprintf(&input, `{"id":"load-%d","method":"load","params":{"projectFilter":[]}}`, index)
		input.WriteByte('\n')
	}
	input.WriteString(`{"id":"overflow","method":"load","params":{"projectFilter":[]}}`)
	input.WriteByte('\n')

	envelopes := runServer(t, input.String(), handler)
	close(release)
	byID := make(map[string]Envelope, len(envelopes))
	for _, envelope := range envelopes {
		byID[envelope.ID] = envelope
	}
	if response := byID["overflow"]; response.Error == nil || response.Error.Code != CodeBusy {
		t.Fatalf("overflow response = %+v, want %s", response, CodeBusy)
	}
}

func TestServerAllowsCancelAtInflightLimit(t *testing.T) {
	t.Parallel()

	started := make(chan string, MaxActiveRequests)
	handler := handlerFunc(func(ctx context.Context, request Request, _ EventEmitter) (any, error) {
		started <- request.ID
		<-ctx.Done()
		return nil, ctx.Err()
	})
	reader, writer := io.Pipe()
	var stdout synchronizedBuffer
	server := NewServer(handler, reader, &stdout, io.Discard)
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background()) }()

	for index := 0; index < MaxActiveRequests; index++ {
		if _, err := fmt.Fprintf(
			writer,
			"{\"id\":\"load-%d\",\"method\":\"load\",\"params\":{\"projectFilter\":[]}}\n",
			index,
		); err != nil {
			t.Fatalf("write request: %v", err)
		}
	}
	for range MaxActiveRequests {
		<-started
	}
	if _, err := io.WriteString(
		writer,
		`{"id":"cancel-at-capacity","method":"cancel","params":{"requestId":"load-0"}}`+"\n",
	); err != nil {
		t.Fatalf("write cancel: %v", err)
	}

	deadline := time.After(2 * time.Second)
	for !strings.Contains(stdout.String(), `"cancelled":true`) {
		select {
		case <-deadline:
			t.Fatalf("stdout = %q, cancel response did not arrive", stdout.String())
		case <-time.After(time.Millisecond):
		}
	}
	_ = writer.Close()
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
}

func TestServerBoundsConcurrentUpdateChecks(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	handler := handlerFunc(func(ctx context.Context, _ Request, _ EventEmitter) (any, error) {
		select {
		case <-release:
			return map[string]bool{"ok": true}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})

	var input strings.Builder
	for index := 0; index < MaxConcurrentUpdateChecks; index++ {
		fmt.Fprintf(
			&input,
			`{"id":"check-%d","method":"checkForUpdate","params":{"currentVersion":"0.3.0","currentOS":"26.0"}}`,
			index,
		)
		input.WriteByte('\n')
	}
	input.WriteString(`{"id":"check-overflow","method":"checkForUpdate","params":{"currentVersion":"0.3.0","currentOS":"26.0"}}`)
	input.WriteByte('\n')

	envelopes := runServer(t, input.String(), handler)
	close(release)
	byID := make(map[string]Envelope, len(envelopes))
	for _, envelope := range envelopes {
		byID[envelope.ID] = envelope
	}
	if response := byID["check-overflow"]; response.Error == nil || response.Error.Code != CodeBusy {
		t.Fatalf("overflow response = %+v, want %s", response, CodeBusy)
	}
}

func TestServerRecoversHandlerPanicAndContinues(t *testing.T) {
	handler := handlerFunc(func(_ context.Context, request Request, _ EventEmitter) (any, error) {
		if request.ID == "panic" {
			panic("secret request contents must not escape")
		}
		return map[string]bool{"ok": true}, nil
	})
	envelopes := runServer(t, strings.Join([]string{
		`{"id":"panic","method":"bootstrap","params":{}}`,
		`{"id":"after","method":"bootstrap","params":{}}`,
	}, "\n")+"\n", handler)
	byID := make(map[string]Envelope, len(envelopes))
	for _, envelope := range envelopes {
		byID[envelope.ID] = envelope
	}
	if byID["panic"].Error == nil || byID["panic"].Error.Code != CodeInternal {
		t.Fatalf("panic response = %+v", byID["panic"])
	}
	if byID["after"].Error != nil || byID["after"].Result == nil {
		t.Fatalf("post-panic response = %+v", byID["after"])
	}
}

func TestServerRejectsOversizedAndTruncatedFrames(t *testing.T) {
	oldLimit := MaxRequestFrameBytes
	MaxRequestFrameBytes = 128
	t.Cleanup(func() { MaxRequestFrameBytes = oldLimit })

	input := `{"id":"large","method":"bootstrap","params":{"padding":"` + strings.Repeat("x", 256) + `"}}` + "\n" +
		`{"id":"truncated","method":"bootstrap","params":{}`
	envelopes := runServer(t, input, handlerFunc(func(_ context.Context, _ Request, _ EventEmitter) (any, error) {
		return nil, errors.New("handler should not run")
	}))
	if len(envelopes) != 2 {
		t.Fatalf("responses = %d, want 2", len(envelopes))
	}
	if envelopes[0].Error == nil || envelopes[0].Error.Code != CodeFrameTooLarge {
		t.Fatalf("oversized response = %+v", envelopes[0])
	}
	if envelopes[1].Error == nil || envelopes[1].Error.Code != CodeInvalidRequest {
		t.Fatalf("truncated response = %+v", envelopes[1])
	}
}

func TestServerReplacesOversizedResponseWithBoundedError(t *testing.T) {
	handler := handlerFunc(func(_ context.Context, _ Request, _ EventEmitter) (any, error) {
		return map[string]string{"data": strings.Repeat("x", MaxResponseFrameBytes)}, nil
	})
	envelopes := runServer(t, `{"id":"huge","method":"bootstrap","params":{}}`+"\n", handler)
	if len(envelopes) != 1 {
		t.Fatalf("responses = %d, want 1", len(envelopes))
	}
	if envelopes[0].Error == nil || envelopes[0].Error.Code != CodeFrameTooLarge {
		t.Fatalf("response = %+v, want %s", envelopes[0], CodeFrameTooLarge)
	}
}

func TestServerSerializesEventsAndResponses(t *testing.T) {
	const requests = 50
	var input strings.Builder
	for i := 0; i < requests; i++ {
		input.WriteString(`{"id":"id-`)
		input.WriteString(time.Unix(0, int64(i)).Format("150405.000000000"))
		input.WriteString(`","method":"bootstrap","params":{}}`)
		input.WriteByte('\n')
	}
	handler := handlerFunc(func(_ context.Context, request Request, emit EventEmitter) (any, error) {
		if err := emit("loadProgress", map[string]int{"done": 1, "total": 1}); err != nil {
			return nil, err
		}
		return map[string]string{"id": request.ID}, nil
	})
	envelopes := runServer(t, input.String(), handler)
	if len(envelopes) != requests*2 {
		t.Fatalf("frames = %d, want %d", len(envelopes), requests*2)
	}
}

type closedWriter struct{}

func (closedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestServerStopsWhenItCannotAnswer(t *testing.T) {
	handler := handlerFunc(func(context.Context, Request, EventEmitter) (any, error) { return EmptyParams{}, nil })
	input, app := io.Pipe() // stays open, so only the failed write can end Serve
	defer app.Close()
	done := make(chan error, 1)
	go func() { done <- NewServer(handler, input, closedWriter{}, io.Discard).Serve(t.Context()) }()
	if _, err := io.WriteString(app, `{"id":"a","method":"bootstrap"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("Serve returned %v, want the write error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running with nobody listening")
	}
}

func TestAdvisoryPermissionMustSayWhetherItIsAllowed(t *testing.T) {
	for _, params := range []string{`{"package":"lib"}`, `{"package":"lib","allowed":null}`} {
		if _, err := decodeRequest([]byte(`{"id":"a","method":"setAdvisoryPermission","params":` + params + `}`)); err == nil {
			t.Errorf("accepted %s", params)
		}
	}
}

func TestAMissingStarIsNotReadAsNo(t *testing.T) {
	for _, request := range []string{
		`{"id":"a","method":"starPackage","params":{"package":"react"}}`,
		`{"id":"a","method":"markProject","params":{"path":"/work/web"}}`,
	} {
		if _, err := decodeRequest([]byte(request)); err == nil {
			t.Errorf("accepted %s", request)
		}
	}
}
