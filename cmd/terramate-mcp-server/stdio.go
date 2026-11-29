package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/server"
	"github.com/terramate-io/terramate-mcp-server/skills"
)

// drainTimeout is how long the server waits, after the client closed stdin,
// for requests that are still running to be answered.
const drainTimeout = 30 * time.Second

// serveStdio runs the MCP server on the given input and output streams until
// the input ends or ctx is canceled.
//
// The MCP SDK answers every method it does not know with "method not found" and
// offers no way to register one. The two methods of the MCP Skills extension,
// skills/list and skills/get, are therefore answered here, in front of the SDK.
// Every other message is passed to the SDK unchanged.
//
// When the input ends, the SDK cancels the requests it is still working on.
// A client that closes stdin right after its last request would then get a
// "context canceled" result. The end of input is therefore held back until the
// forwarded requests are answered, for at most drainTimeout.
func serveStdio(
	ctx context.Context,
	mcpServer *server.MCPServer,
	skillHandler *skills.Handler,
	stdin io.Reader,
	stdout io.Writer,
) error {
	tracker := newRequestTracker()

	// The SDK and the filter both write to stdout. Each writes one complete
	// message per call, so one lock keeps the messages from interleaving.
	out := &lockedWriter{w: stdout, tracker: tracker}

	forwardReader, forwardWriter := io.Pipe()
	defer func() { _ = forwardReader.Close() }()

	go func() {
		err := filterSkillRequests(stdin, forwardWriter, out, skillHandler, tracker)
		if err == nil {
			tracker.wait(ctx, drainTimeout)
		}
		// A nil error closes the pipe with io.EOF, which ends the SDK's read loop.
		_ = forwardWriter.CloseWithError(err)
	}()

	return server.NewStdioServer(mcpServer).Listen(ctx, forwardReader, out)
}

// filterSkillRequests reads newline-delimited JSON-RPC messages from in. It
// writes the response to requests of the Skills extension to out and copies
// every other message to forward. It returns nil when in ends.
func filterSkillRequests(
	in io.Reader,
	forward, out io.Writer,
	skillHandler *skills.Handler,
	tracker *requestTracker,
) error {
	reader := bufio.NewReader(in)
	for {
		// ReadBytes has no line length limit. The last message may come
		// without a trailing newline, together with io.EOF. It gets one here:
		// the SDK only processes a line once it is terminated or its input
		// ends, and the end of input is held back until that message is answered.
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] != '\n' {
			line = append(line, '\n')
		}
		if len(line) > 0 {
			if response, handled := skillHandler.Handle(line); handled {
				// The response passes through the same writer as the SDK's
				// responses, so it is counted like a forwarded request.
				tracker.add()
				if _, err := out.Write(append(response, '\n')); err != nil {
					return err
				}
			} else {
				tracker.forwarded(line)
				if _, err := forward.Write(line); err != nil {
					return err
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// rpcEnvelope holds the members that tell a request from a response.
type rpcEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method *string         `json:"method"`
}

func (e rpcEnvelope) hasID() bool {
	return len(e.ID) > 0 && string(e.ID) != "null"
}

// requestTracker counts the requests that were passed to the SDK and are not
// answered yet. It never looks at or stores message content beyond the two
// members of rpcEnvelope.
type requestTracker struct {
	mu      sync.Mutex
	pending int
	changed chan struct{}
}

func newRequestTracker() *requestTracker {
	return &requestTracker{changed: make(chan struct{}, 1)}
}

// forwarded records a message that is passed to the SDK. Only requests count:
// notifications and responses from the client get no answer.
func (t *requestTracker) forwarded(message []byte) {
	var envelope rpcEnvelope
	if err := json.Unmarshal(message, &envelope); err != nil || envelope.Method == nil || !envelope.hasID() {
		return
	}
	t.add()
}

// add records one request that will be answered through the tracked writer.
func (t *requestTracker) add() {
	t.mu.Lock()
	t.pending++
	t.mu.Unlock()
}

// written records a message that was written to the client. Only responses
// count: requests and notifications from the server carry a method.
func (t *requestTracker) written(message []byte) {
	var envelope rpcEnvelope
	if err := json.Unmarshal(message, &envelope); err != nil || envelope.Method != nil || !envelope.hasID() {
		return
	}
	t.mu.Lock()
	if t.pending > 0 {
		t.pending--
	}
	t.mu.Unlock()

	select {
	case t.changed <- struct{}{}:
	default:
	}
}

func (t *requestTracker) idle() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pending == 0
}

// wait returns when no forwarded request is unanswered, when timeout has
// passed, or when ctx is canceled.
func (t *requestTracker) wait(ctx context.Context, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for !t.idle() {
		select {
		case <-t.changed:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// lockedWriter serializes writes to w and reports each written message to the
// tracker.
type lockedWriter struct {
	mu      sync.Mutex
	w       io.Writer
	tracker *requestTracker
}

func (lw *lockedWriter) Write(p []byte) (int, error) {
	lw.mu.Lock()
	n, err := lw.w.Write(p)
	lw.mu.Unlock()

	if err == nil && lw.tracker != nil {
		lw.tracker.written(p)
	}
	return n, err
}
