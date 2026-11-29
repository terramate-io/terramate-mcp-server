package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/terramate-io/terramate-mcp-server/skills"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	s, err := newServer(&Config{APIKey: "test-key", Region: "eu", BaseURL: "https://api.terramate.io"})
	if err != nil {
		t.Fatalf("newServer error: %v", err)
	}
	return s
}

// modernMeta is the request metadata of protocol 2026-07-28.
const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},` +
	`"io.modelcontextprotocol/clientCapabilities":{}}`

// runStdio feeds input to the server and returns the responses by request id.
func runStdio(t *testing.T, input string) map[string]map[string]any {
	t.Helper()
	s := newTestServer(t)

	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := serveStdio(ctx, s.mcp, s.skills, strings.NewReader(input), &out); err != nil {
		t.Fatalf("serveStdio error: %v", err)
	}

	responses := map[string]map[string]any{}
	scanner := bufio.NewScanner(&out)
	scanner.Buffer(make([]byte, 0, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		var message map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			t.Fatalf("output line is not one JSON message: %v\n%s", err, scanner.Text())
		}
		id, _ := json.Marshal(message["id"])
		responses[string(id)] = message
	}
	return responses
}

func TestServeStdio_ModernProtocol(t *testing.T) {
	const skillURI = "skill://terramate-best-practices/SKILL.md"
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{` + modernMeta + `}}`,
		`{"jsonrpc":"2.0","id":2,"method":"skills/list","params":{` + modernMeta + `}}`,
		`{"jsonrpc":"2.0","id":3,"method":"skills/get","params":{"uri":"` + skillURI + `",` + modernMeta + `}}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"` + skillURI + `",` + modernMeta + `}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{` + modernMeta + `}}`,
		`{"jsonrpc":"2.0","id":6,"method":"skills/get","params":{"uri":"skill://nope/SKILL.md",` + modernMeta + `}}`,
	}, "\n") + "\n"

	responses := runStdio(t, input)
	if len(responses) != 6 {
		t.Fatalf("expected 6 responses, got %d", len(responses))
	}

	// server/discover declares the extension together with the resources capability.
	discover, _ := responses["1"]["result"].(map[string]any)
	capabilities, _ := discover["capabilities"].(map[string]any)
	if _, ok := capabilities["resources"]; !ok {
		t.Errorf("expected the resources capability, got %v", capabilities)
	}
	extensions, _ := capabilities["extensions"].(map[string]any)
	if _, ok := extensions[skills.ExtensionID]; !ok {
		t.Errorf("expected the %s extension to be declared, got %v", skills.ExtensionID, extensions)
	}

	// skills/list is answered by the filter.
	list, _ := responses["2"]["result"].(map[string]any)
	entries, _ := list["skills"].([]any)
	if len(entries) != 1 {
		t.Fatalf("expected one skill, got %v", responses["2"])
	}
	entry, _ := entries[0].(map[string]any)
	if entry["uri"] != skillURI {
		t.Errorf("expected %s, got %v", skillURI, entry["uri"])
	}

	// skills/get returns the same entry.
	get, _ := responses["3"]["result"].(map[string]any)
	if got, _ := json.Marshal(get["skill"]); string(got) != mustJSON(t, entry) {
		t.Errorf("skills/get entry differs from the skills/list entry")
	}

	// resources/read is answered by the SDK and matches the manifest.
	read, _ := responses["4"]["result"].(map[string]any)
	contents, _ := read["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("expected one content item, got %v", responses["4"])
	}
	content, _ := contents[0].(map[string]any)
	text, _ := content["text"].(string)
	manifest, _ := entry["resources"].([]any)
	first, _ := manifest[0].(map[string]any)
	if size, _ := first["size"].(float64); int(size) != len(text) {
		t.Errorf("manifest size %v does not match the %d bytes served", first["size"], len(text))
	}
	if !strings.HasPrefix(text, "---\nname: terramate-best-practices\n") {
		t.Errorf("expected SKILL.md to start with its frontmatter")
	}

	// The frontmatter is published as it is written in SKILL.md.
	frontmatter, _ := entry["frontmatter"].(map[string]any)
	if frontmatter["name"] != "terramate-best-practices" || frontmatter["license"] != "MIT" {
		t.Errorf("unexpected frontmatter %v", frontmatter)
	}
	metadata, _ := frontmatter["metadata"].(map[string]any)
	if version, ok := metadata["version"].(string); !ok || !strings.Contains(text, `version: "`+version+`"`) {
		t.Errorf("expected metadata.version to stay the quoted string from SKILL.md, got %#v", metadata["version"])
	}
	for _, key := range []string{"resultType", "ttlMs", "cacheScope"} {
		if _, ok := read[key]; !ok {
			t.Errorf("expected %s on the resources/read result", key)
		}
		if _, ok := list[key]; !ok {
			t.Errorf("expected %s on the skills/list result", key)
		}
	}
	if read["cacheScope"] != "public" {
		t.Errorf("expected public cache scope for skill files, got %v", read["cacheScope"])
	}

	// Other methods still reach the SDK.
	tools, _ := responses["5"]["result"].(map[string]any)
	if list, _ := tools["tools"].([]any); len(list) == 0 {
		t.Errorf("expected tools/list to return tools, got %v", responses["5"])
	}

	// An unknown skill is an invalid-params error.
	rpcErr, _ := responses["6"]["error"].(map[string]any)
	if code, _ := rpcErr["code"].(float64); code != -32602 {
		t.Errorf("expected error -32602 for an unknown skill, got %v", responses["6"])
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	return string(encoded)
}

func TestServeStdio_LegacyProtocol(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`,
	}, "\n") // no trailing newline after the last message

	responses := runStdio(t, input)
	if len(responses) != 3 {
		t.Fatalf("expected 3 responses, got %d: %v", len(responses), responses)
	}
	initialize, _ := responses["1"]["result"].(map[string]any)
	if initialize["protocolVersion"] != "2025-06-18" {
		t.Errorf("expected the legacy protocol version to be accepted, got %v", initialize["protocolVersion"])
	}
	list, _ := responses["2"]["result"].(map[string]any)
	if resources, _ := list["resources"].([]any); len(resources) < 2 {
		t.Errorf("expected the skill files in resources/list, got %v", responses["2"])
	}
	if _, ok := responses["3"]["result"]; !ok {
		t.Errorf("expected tools/list to succeed, got %v", responses["3"])
	}
}

func TestFilterSkillRequests(t *testing.T) {
	handler, err := skills.NewHandler("test", "0")
	if err != nil {
		t.Fatalf("NewHandler error: %v", err)
	}

	big := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"arguments":{"blob":"` + strings.Repeat("x", 3<<20) + `"}}}`
	lines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"skills/list"}`,
		big,
		`{"jsonrpc":"2.0","id":3,"method":"skills/get","params":{"uri":"skill://terramate-best-practices/SKILL.md"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	}
	input := strings.Join(lines, "\n") // last line without newline

	var forwarded, answered bytes.Buffer
	if err := filterSkillRequests(strings.NewReader(input), &forwarded, &answered, handler, newRequestTracker()); err != nil {
		t.Fatalf("filterSkillRequests error: %v", err)
	}

	// The last message gets the newline it came without.
	wantForwarded := lines[0] + "\n" + big + "\n" + lines[4] + "\n"
	if forwarded.String() != wantForwarded {
		t.Errorf("forwarded messages were not passed on byte for byte (got %d bytes, want %d)", forwarded.Len(), len(wantForwarded))
	}

	answers := strings.Split(strings.TrimSuffix(answered.String(), "\n"), "\n")
	if len(answers) != 2 {
		t.Fatalf("expected 2 answers, got %d", len(answers))
	}
	for i, id := range []string{"2", "3"} {
		var response struct {
			ID     json.RawMessage `json:"id"`
			Result map[string]any  `json:"result"`
		}
		if err := json.Unmarshal([]byte(answers[i]), &response); err != nil {
			t.Fatalf("answer %d is not JSON: %v", i, err)
		}
		if string(response.ID) != id || response.Result == nil {
			t.Errorf("answer %d: expected a result for id %s, got %s", i, id, answers[i][:min(len(answers[i]), 120)])
		}
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestFilterSkillRequests_Errors(t *testing.T) {
	handler, err := skills.NewHandler("test", "0")
	if err != nil {
		t.Fatalf("NewHandler error: %v", err)
	}
	boom := errors.New("boom")

	if err := filterSkillRequests(failingReader{boom}, io.Discard, io.Discard, handler, newRequestTracker()); !errors.Is(err, boom) {
		t.Errorf("expected the read error, got %v", err)
	}
	other := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"
	if err := filterSkillRequests(strings.NewReader(other), failingWriter{boom}, io.Discard, handler, newRequestTracker()); !errors.Is(err, boom) {
		t.Errorf("expected the forward error, got %v", err)
	}
	skill := `{"jsonrpc":"2.0","id":1,"method":"skills/list"}` + "\n"
	if err := filterSkillRequests(strings.NewReader(skill), io.Discard, failingWriter{boom}, handler, newRequestTracker()); !errors.Is(err, boom) {
		t.Errorf("expected the output error, got %v", err)
	}
}

func TestLockedWriter(t *testing.T) {
	var buf bytes.Buffer
	w := &lockedWriter{w: &buf}

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = w.Write([]byte("0123456789\n"))
		}()
	}
	wg.Wait()

	for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		if line != "0123456789" {
			t.Fatalf("writes interleaved: %q", line)
		}
	}
}

// TestServeStdio_ManifestMatchesWire reads every file of the skill through the
// server, as a host does, and compares the bytes that arrive with the manifest.
func TestServeStdio_ManifestMatchesWire(t *testing.T) {
	handler, err := skills.NewHandler("test", "0")
	if err != nil {
		t.Fatalf("NewHandler error: %v", err)
	}
	manifest := handler.Entries()[0].Resources

	var input strings.Builder
	for i, resource := range manifest {
		request := map[string]any{
			"jsonrpc": "2.0", "id": i + 1, "method": "resources/read",
			"params": map[string]any{"uri": resource.URI, "_meta": json.RawMessage("{" + strings.TrimPrefix(modernMeta, `"_meta":{`))},
		}
		input.WriteString(mustJSON(t, request) + "\n")
	}

	responses := runStdio(t, input.String())
	if len(responses) != len(manifest) {
		t.Fatalf("expected %d responses, got %d", len(manifest), len(responses))
	}
	for i, resource := range manifest {
		result, _ := responses[mustJSON(t, i+1)]["result"].(map[string]any)
		contents, _ := result["contents"].([]any)
		if len(contents) != 1 {
			t.Fatalf("%s: expected one content item, got %v", resource.URI, responses[mustJSON(t, i+1)])
		}
		content, _ := contents[0].(map[string]any)
		text, _ := content["text"].(string)
		sum := sha256.Sum256([]byte(text))
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != resource.Digest {
			t.Errorf("%s: bytes on the wire have digest %s, manifest says %s", resource.URI, got, resource.Digest)
		}
		if len(text) != resource.Size {
			t.Errorf("%s: %d bytes on the wire, manifest says %d", resource.URI, len(text), resource.Size)
		}
		if content["mimeType"] != skills.MIMEType {
			t.Errorf("%s: unexpected MIME type %v", resource.URI, content["mimeType"])
		}
	}
}

// TestServeStdio_AnswersRunningRequestsBeforeExit covers a client that closes
// stdin right after its last request: the request must still be answered.
func TestServeStdio_AnswersRunningRequestsBeforeExit(t *testing.T) {
	s := newTestServer(t)
	s.mcp.AddTool(mcp.NewTool("slow"), func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		select {
		case <-time.After(300 * time.Millisecond):
			return mcp.NewToolResultText("done"), nil
		case <-ctx.Done():
			return mcp.NewToolResultError("canceled"), nil
		}
	})

	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slow","arguments":{},` + modernMeta + `}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"skills/list","params":{` + modernMeta + `}}` + "\n"

	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := serveStdio(ctx, s.mcp, s.skills, strings.NewReader(input), &out); err != nil {
		t.Fatalf("serveStdio error: %v", err)
	}

	if !strings.Contains(out.String(), `"text":"done"`) {
		t.Errorf("expected the running tool call to finish, got %s", out.String())
	}
	if strings.Contains(out.String(), "canceled") {
		t.Errorf("the running tool call was canceled when stdin closed: %s", out.String())
	}
}

func TestServeStdio_StopsOnContextCancel(t *testing.T) {
	s := newTestServer(t)
	reader, writer := io.Pipe()
	defer func() { _ = writer.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveStdio(ctx, s.mcp, s.skills, reader, io.Discard) }()

	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("expected nil or context.Canceled, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveStdio did not return after the context was canceled")
	}
}

func TestRequestTracker(t *testing.T) {
	request := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`)
	response := []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)

	t.Run("only requests and responses count", func(t *testing.T) {
		tracker := newRequestTracker()
		for _, message := range []string{
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			`{"jsonrpc":"2.0","id":null,"method":"x"}`,
			`{"jsonrpc":"2.0","id":7,"result":{}}`,
			`not json`,
		} {
			tracker.forwarded([]byte(message))
		}
		if !tracker.idle() {
			t.Fatal("expected no pending request")
		}
		tracker.forwarded(request)
		// A request or notification from the server is not an answer.
		tracker.written([]byte(`{"jsonrpc":"2.0","id":9,"method":"elicitation/create"}`))
		tracker.written([]byte(`{"jsonrpc":"2.0","method":"notifications/message"}`))
		if tracker.idle() {
			t.Fatal("expected the request to stay pending")
		}
		tracker.written(response)
		tracker.written(response) // an extra response must not go below zero
		if !tracker.idle() {
			t.Fatal("expected the request to be answered")
		}
	})

	t.Run("wait returns when answered", func(t *testing.T) {
		tracker := newRequestTracker()
		tracker.forwarded(request)
		go func() {
			time.Sleep(50 * time.Millisecond)
			tracker.written(response)
		}()
		start := time.Now()
		tracker.wait(context.Background(), 5*time.Second)
		if !tracker.idle() || time.Since(start) > 2*time.Second {
			t.Errorf("expected wait to return once the request was answered")
		}
	})

	t.Run("wait gives up after the timeout", func(t *testing.T) {
		tracker := newRequestTracker()
		tracker.forwarded(request)
		start := time.Now()
		tracker.wait(context.Background(), 50*time.Millisecond)
		if time.Since(start) > 2*time.Second || tracker.idle() {
			t.Errorf("expected wait to return at the timeout with the request still pending")
		}
	})

	t.Run("wait stops on cancel", func(t *testing.T) {
		tracker := newRequestTracker()
		tracker.forwarded(request)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		start := time.Now()
		tracker.wait(ctx, 5*time.Second)
		if time.Since(start) > 2*time.Second {
			t.Errorf("expected wait to return when the context is canceled")
		}
	})
}

func TestClassifyServerExit(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name       string
		err        error
		wantReason string
		wantErr    error
	}{
		{name: "client closed stdin", err: nil, wantReason: "Client disconnected", wantErr: nil},
		{name: "signal", err: context.Canceled, wantReason: "Received signal", wantErr: nil},
		{name: "wrapped cancel", err: fmt.Errorf("listen: %w", context.Canceled), wantReason: "Received signal", wantErr: nil},
		{name: "real error", err: boom, wantReason: "Server error", wantErr: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason, exitErr := classifyServerExit(tt.err)
			if !strings.HasPrefix(reason, tt.wantReason) {
				t.Errorf("expected reason starting with %q, got %q", tt.wantReason, reason)
			}
			if !errors.Is(exitErr, tt.wantErr) || (tt.wantErr == nil && exitErr != nil) {
				t.Errorf("expected exit error %v, got %v", tt.wantErr, exitErr)
			}
		})
	}
}
