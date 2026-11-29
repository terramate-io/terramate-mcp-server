package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type testResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  *struct {
		ResultType string         `json:"resultType"`
		Skills     []Entry        `json:"skills"`
		Skill      *Entry         `json:"skill"`
		TTLMs      *int64         `json:"ttlMs"`
		CacheScope string         `json:"cacheScope"`
		NextCursor string         `json:"nextCursor"`
		Meta       map[string]any `json:"_meta"`
	} `json:"result"`
	Error *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

func testHandler(t *testing.T) *Handler {
	t.Helper()
	h, err := NewHandler("terramate-mcp-server", "1.2.3")
	if err != nil {
		t.Fatalf("NewHandler error: %v", err)
	}
	return h
}

func handle(t *testing.T, h *Handler, request string) testResponse {
	t.Helper()
	raw, ok := h.Handle([]byte(request))
	if !ok {
		t.Fatalf("expected request to be handled: %s", request)
	}
	if strings.Contains(string(raw), "\n") {
		t.Fatalf("response must be a single line: %q", raw)
	}
	var response testResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if response.JSONRPC != "2.0" {
		t.Errorf("expected jsonrpc 2.0, got %q", response.JSONRPC)
	}
	return response
}

// modernParams is the request metadata a client sends under protocol 2026-07-28.
const modernParams = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},` +
	`"io.modelcontextprotocol/clientCapabilities":{}}`

func TestHandleList(t *testing.T) {
	h := testHandler(t)

	tests := []struct {
		name    string
		request string
	}{
		{name: "with request metadata", request: `{"jsonrpc":"2.0","id":4,"method":"skills/list","params":{` + modernParams + `}}`},
		{name: "empty params", request: `{"jsonrpc":"2.0","id":4,"method":"skills/list","params":{}}`},
		{name: "no params", request: `{"jsonrpc":"2.0","id":4,"method":"skills/list"}`},
		{name: "null params", request: `{"jsonrpc":"2.0","id":4,"method":"skills/list","params":null}`},
		// Encoders may escape the slash or any other character of the method name.
		{name: "escaped slash", request: `{"jsonrpc":"2.0","id":4,"method":"skills\/list","params":{}}`},
		{name: "unicode escape", request: `{"jsonrpc":"2.0","id":4,"method":"skills\u002flist","params":{}}`},
		{name: "members in another order", request: `{"params":{},"method":"skills/list","id":4,"jsonrpc":"2.0"}`},
		{name: "legacy protocol version in metadata", request: `{"jsonrpc":"2.0","id":4,"method":"skills/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2025-06-18"}}}`},
		{name: "metadata without protocol version", request: `{"jsonrpc":"2.0","id":4,"method":"skills/list","params":{"_meta":{"progressToken":1}}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := handle(t, h, tt.request)
			if response.Error != nil {
				t.Fatalf("unexpected error: %+v", response.Error)
			}
			if string(response.ID) != "4" {
				t.Errorf("expected id 4, got %s", response.ID)
			}
			result := response.Result
			if result.ResultType != "complete" {
				t.Errorf("expected resultType complete, got %q", result.ResultType)
			}
			if result.TTLMs == nil || *result.TTLMs != CacheTTLMs {
				t.Errorf("expected ttlMs %d, got %v", CacheTTLMs, result.TTLMs)
			}
			if result.CacheScope != "public" {
				t.Errorf("expected cacheScope public, got %q", result.CacheScope)
			}
			if result.NextCursor != "" {
				t.Errorf("expected no nextCursor, got %q", result.NextCursor)
			}
			info, _ := result.Meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
			if info["name"] != "terramate-mcp-server" || info["version"] != "1.2.3" {
				t.Errorf("unexpected serverInfo %v", info)
			}
			if len(result.Skills) != 1 || result.Skills[0].URI != "skill://terramate-best-practices/SKILL.md" {
				t.Fatalf("expected the Terramate skill only, got %+v", result.Skills)
			}
		})
	}
}

// TestEntryMatchesServedContent checks what a host verifies before it loads a
// skill: every manifest entry matches the bytes resources/read returns, and the
// entry frontmatter equals the frontmatter of the served SKILL.md.
func TestEntryMatchesServedContent(t *testing.T) {
	h := testHandler(t)
	catalog, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	served := map[string]string{}
	for _, file := range catalog[0].Files {
		served[file.URI] = file.Content()
	}

	entry := h.Entries()[0]
	if len(entry.Resources) != len(served) {
		t.Fatalf("manifest has %d files, %d are served", len(entry.Resources), len(served))
	}
	if entry.Resources[0].URI != entry.URI {
		t.Errorf("expected the manifest to start with SKILL.md, got %q", entry.Resources[0].URI)
	}
	for _, resource := range entry.Resources {
		content, ok := served[resource.URI]
		if !ok {
			t.Errorf("%s is in the manifest but not served", resource.URI)
			continue
		}
		sum := sha256.Sum256([]byte(content))
		if resource.Digest != "sha256:"+hex.EncodeToString(sum[:]) {
			t.Errorf("%s: digest does not match the served content", resource.URI)
		}
		if resource.Size != len(content) {
			t.Errorf("%s: size %d does not match the served content length %d", resource.URI, resource.Size, len(content))
		}
		if len(resource.Digest) != len("sha256:")+64 || resource.Digest != strings.ToLower(resource.Digest) {
			t.Errorf("%s: digest %q is not sha256:<64 lowercase hex>", resource.URI, resource.Digest)
		}
	}

	// The published frontmatter must equal what a host parses from the served
	// SKILL.md. Check the fields against the text of the file itself.
	skillText := served[entry.URI]
	published, err := json.Marshal(entry.Frontmatter)
	if err != nil {
		t.Fatalf("frontmatter cannot be encoded: %v", err)
	}
	var frontmatter struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		License     string `json:"license"`
		Metadata    struct {
			Author  string `json:"author"`
			Version string `json:"version"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(published, &frontmatter); err != nil {
		t.Fatalf("published frontmatter has an unexpected shape: %v\n%s", err, published)
	}
	for field, line := range map[string]string{
		"name":             "\nname: " + frontmatter.Name + "\n",
		"description":      "\ndescription: " + frontmatter.Description + "\n",
		"license":          "\nlicense: " + frontmatter.License + "\n",
		"metadata.author":  "\n  author: " + frontmatter.Metadata.Author + "\n",
		"metadata.version": "\n  version: \"" + frontmatter.Metadata.Version + "\"\n",
	} {
		if !strings.Contains(skillText, line) {
			t.Errorf("published frontmatter field %s does not match SKILL.md, expected the line %q", field, line)
		}
	}
	if frontmatter.Name != "terramate-best-practices" {
		t.Errorf("expected frontmatter name to equal the final URI path segment, got %q", frontmatter.Name)
	}
	var fields map[string]any
	_ = json.Unmarshal(published, &fields)
	if len(fields) != 4 {
		t.Errorf("expected exactly the four frontmatter fields of SKILL.md, got %v", fields)
	}
}

func TestHandleGet(t *testing.T) {
	h := testHandler(t)
	const uri = "skill://terramate-best-practices/SKILL.md"

	response := handle(t, h, `{"jsonrpc":"2.0","id":"req-5","method":"skills/get","params":{"uri":"`+uri+`",`+modernParams+`}}`)
	if response.Error != nil {
		t.Fatalf("unexpected error: %+v", response.Error)
	}
	if string(response.ID) != `"req-5"` {
		t.Errorf("expected the string id to be echoed, got %s", response.ID)
	}
	result := response.Result
	if result.ResultType != "complete" || result.TTLMs == nil || result.CacheScope != "public" {
		t.Errorf("expected resultType, ttlMs and cacheScope, got %+v", result)
	}
	if result.Skill == nil || !reflect.DeepEqual(*result.Skill, roundTrip(t, h.Entries()[0])) {
		t.Errorf("expected skills/get to return the same entry as skills/list")
	}
	if result.Skills != nil {
		t.Errorf("skills/get must not return a skills list")
	}
}

func roundTrip(t *testing.T, entry Entry) Entry {
	t.Helper()
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	var out Entry
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	return out
}

func TestHandleErrors(t *testing.T) {
	h := testHandler(t)

	tests := []struct {
		name        string
		request     string
		wantCode    int
		wantMessage string
	}{
		{
			name:        "unknown skill",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/get","params":{"uri":"skill://nope/SKILL.md"}}`,
			wantCode:    -32602,
			wantMessage: "No skill is served at skill://nope/SKILL.md",
		},
		{
			name:        "supporting file is not a skill",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/get","params":{"uri":"skill://terramate-best-practices/rules/cli-stack-config.md"}}`,
			wantCode:    -32602,
			wantMessage: "No skill is served at",
		},
		{
			name:        "missing uri",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/get","params":{}}`,
			wantCode:    -32602,
			wantMessage: "params.uri is required",
		},
		{
			name:        "get without params",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/get"}`,
			wantCode:    -32602,
			wantMessage: "params.uri is required",
		},
		{
			name:        "params is not an object",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/get","params":"skill://x/SKILL.md"}`,
			wantCode:    -32602,
			wantMessage: "params must be an object",
		},
		{
			name:        "unknown cursor",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/list","params":{"cursor":"abc"}}`,
			wantCode:    -32602,
			wantMessage: "Invalid cursor",
		},
		{
			name:        "unsupported protocol version",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2099-01-01","io.modelcontextprotocol/clientCapabilities":{}}}}`,
			wantCode:    -32022,
			wantMessage: `unsupported protocol version: "2099-01-01"`,
		},
		{
			name:        "modern request without client capabilities",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
			wantCode:    -32602,
			wantMessage: "io.modelcontextprotocol/clientCapabilities",
		},
		{
			name:        "client capabilities is not an object",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/get","params":{"uri":"skill://terramate-best-practices/SKILL.md","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":"x"}}}`,
			wantCode:    -32602,
			wantMessage: "io.modelcontextprotocol/clientCapabilities",
		},
		{
			name:        "metadata is not an object",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/list","params":{"_meta":"x"}}`,
			wantCode:    -32600,
			wantMessage: "params._meta must be an object",
		},
		{
			name:        "protocol version is not a string",
			request:     `{"jsonrpc":"2.0","id":1,"method":"skills/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":7}}}`,
			wantCode:    -32600,
			wantMessage: "io.modelcontextprotocol/protocolVersion",
		},
		{
			name:        "missing jsonrpc member",
			request:     `{"id":1,"method":"skills/list"}`,
			wantCode:    -32600,
			wantMessage: "jsonrpc",
		},
		{
			name:        "wrong jsonrpc version",
			request:     `{"jsonrpc":"1.0","id":1,"method":"skills/list"}`,
			wantCode:    -32600,
			wantMessage: "jsonrpc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := handle(t, h, tt.request)
			if response.Result != nil {
				t.Fatalf("expected an error, got a result")
			}
			if response.Error == nil || response.Error.Code != tt.wantCode {
				t.Fatalf("expected error code %d, got %+v", tt.wantCode, response.Error)
			}
			if !strings.Contains(response.Error.Message, tt.wantMessage) {
				t.Errorf("expected message containing %q, got %q", tt.wantMessage, response.Error.Message)
			}
			if string(response.ID) != "1" {
				t.Errorf("expected id 1, got %s", response.ID)
			}
			if tt.wantCode == -32022 {
				var data struct {
					Supported []string `json:"supported"`
					Requested string   `json:"requested"`
				}
				if err := json.Unmarshal(response.Error.Data, &data); err != nil || len(data.Supported) == 0 || data.Requested != "2099-01-01" {
					t.Errorf("expected the supported versions in the error data, got %s", response.Error.Data)
				}
			}
		})
	}
}

func TestHandlePassesOtherMessagesOn(t *testing.T) {
	h := testHandler(t)

	messages := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"skill://terramate-best-practices/SKILL.md"}}`,
		// Mentions a skills method in an argument, but is a tool call.
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"x","arguments":{"q":"skills/list"}}}`,
		// Another method of the same family that this server does not implement.
		`{"jsonrpc":"2.0","id":4,"method":"skills/unknown","params":{}}`,
		// A notification gets no response, so the server may see it.
		`{"jsonrpc":"2.0","method":"skills/list"}`,
		`{"jsonrpc":"2.0","id":null,"method":"skills/list"}`,
		// A response from the client that happens to carry the text.
		`{"jsonrpc":"2.0","id":5,"result":{"note":"skills/get"}}`,
		`not json "skills/list"`,
		// Malformed requests are left to the MCP server, which rejects them.
		`{"jsonrpc":"2.0","id":6,"Method":"skills/list"}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/list","method":"skills/list"}`,
		`{"jsonrpc":"2.0","id":6,"method":"skills/list","ID":7}`,
		`{"jsonrpc":"2.0","id":6,"method":"skills/list"} trailing`,
		`[{"jsonrpc":"2.0","id":6,"method":"skills/list"}]`,
		`{"jsonrpc":"2.0","id":6,"method":["skills/list"]}`,
		`"skills/list"`,
		``,
	}
	for _, message := range messages {
		if response, ok := h.Handle([]byte(message)); ok {
			t.Errorf("expected %q to be passed on, got response %s", message, response)
		}
	}
}

func TestExtensionCapability(t *testing.T) {
	capability := ExtensionCapability()
	if capability == nil || len(capability) != 0 {
		t.Errorf("expected an empty object: directoryRead is not implemented, got %v", capability)
	}
	encoded, _ := json.Marshal(map[string]any{ExtensionID: capability})
	if string(encoded) != `{"io.modelcontextprotocol/skills":{}}` {
		t.Errorf("unexpected capability encoding %s", encoded)
	}
}

func TestHandleEchoesIDsVerbatim(t *testing.T) {
	h := testHandler(t)
	for _, id := range []string{`1`, `0`, `-3`, `1.5`, `12345678901234567890`, `"abc"`, `""`, `"with \"quotes\""`} {
		raw, ok := h.Handle([]byte(`{"jsonrpc":"2.0","id":` + id + `,"method":"skills/list"}`))
		if !ok {
			t.Fatalf("id %s: expected the request to be handled", id)
		}
		var response struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatalf("id %s: invalid response: %v", id, err)
		}
		if string(response.ID) != id {
			t.Errorf("expected id %s to be echoed verbatim, got %s", id, response.ID)
		}
	}
}
