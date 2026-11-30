package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// The MCP Skills extension (io.modelcontextprotocol/skills) lets a host discover
// the skills a server publishes. A server that declares it must answer the
// skills/list and skills/get methods. The skill files themselves are read with
// resources/read.
//
// Specification: https://github.com/modelcontextprotocol/ext-skills
const (
	// ExtensionID identifies the Skills extension in the server capabilities.
	ExtensionID = "io.modelcontextprotocol/skills"

	// MethodList is the JSON-RPC method that lists the skills of a server.
	MethodList = "skills/list"

	// MethodGet is the JSON-RPC method that returns one skill by the URI of its SKILL.md.
	MethodGet = "skills/get"

	// CacheTTLMs is how long a host may treat a listing or an entry as current.
	// The skills are compiled into the binary, so they only change with a new
	// server version.
	CacheTTLMs = 60 * 60 * 1000

	// CacheScope marks listings and entries as shareable between users: the
	// content is the same for every user of this server.
	CacheScope = "public"

	resultTypeComplete = "complete"
	jsonRPCVersion     = "2.0"
	jsonNull           = "null"
)

// ExtensionCapability is the value a server declares for ExtensionID. The empty
// object means the extension is supported without optional features: this
// server does not implement resources/directory/read.
func ExtensionCapability() map[string]any {
	return map[string]any{}
}

// Entry describes one skill as returned by skills/list and skills/get.
type Entry struct {
	// URI is the resource URI of the skill's SKILL.md.
	URI string `json:"uri"`
	// Frontmatter holds all YAML frontmatter fields of SKILL.md, unchanged.
	Frontmatter map[string]any `json:"frontmatter"`
	// Resources is the complete file manifest of the skill.
	Resources []EntryResource `json:"resources"`
}

// EntryResource is one file in the manifest of a skill.
type EntryResource struct {
	// URI is the resource URI of the file.
	URI string `json:"uri"`
	// Digest is the SHA-256 digest of the raw file content as "sha256:<hex>".
	Digest string `json:"digest"`
	// Size is the length of the raw file content in bytes.
	Size int `json:"size"`
}

// Handler answers the skills/list and skills/get requests of the MCP Skills
// extension from the embedded skill catalog.
type Handler struct {
	entries    []Entry
	byURI      map[string]Entry
	serverInfo map[string]any
}

// NewHandler returns a Handler for the embedded skills. The server name and
// version are reported in the metadata of every result.
func NewHandler(serverName, serverVersion string) (*Handler, error) {
	catalog, err := Catalog()
	if err != nil {
		return nil, err
	}
	return newHandler(catalog, serverName, serverVersion), nil
}

func newHandler(catalog []Skill, serverName, serverVersion string) *Handler {
	h := &Handler{
		entries:    make([]Entry, 0, len(catalog)),
		byURI:      make(map[string]Entry, len(catalog)),
		serverInfo: map[string]any{"name": serverName, "version": serverVersion},
	}
	for _, skill := range catalog {
		entry := Entry{
			URI:         skill.URI,
			Frontmatter: skill.Frontmatter,
			Resources:   make([]EntryResource, 0, len(skill.Files)),
		}
		for _, file := range skill.Files {
			entry.Resources = append(entry.Resources, EntryResource{
				URI:    file.URI,
				Digest: file.Digest,
				Size:   file.Size,
			})
		}
		h.entries = append(h.entries, entry)
		h.byURI[entry.URI] = entry
	}
	return h
}

// Entries returns the entries of all served skills.
func (h *Handler) Entries() []Entry {
	return h.entries
}

type rpcRequest struct {
	ID     json.RawMessage
	Params json.RawMessage
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type resultEnvelope struct {
	ResultType string         `json:"resultType"`
	Skills     *[]Entry       `json:"skills,omitempty"`
	Skill      *Entry         `json:"skill,omitempty"`
	TTLMs      int64          `json:"ttlMs"`
	CacheScope string         `json:"cacheScope"`
	Meta       map[string]any `json:"_meta"`
}

// Handle answers message if it is a skills/list or skills/get request.
//
// It returns the encoded JSON-RPC response and true when the message was a
// request for one of the two methods. It returns false for every other
// message, which the caller passes on to the MCP server unchanged. That
// includes messages that are not well-formed requests: the MCP server rejects
// those with the error the protocol defines.
func (h *Handler) Handle(message []byte) ([]byte, bool) {
	members, ok := requestMembers(message)
	if !ok {
		return nil, false
	}

	// Decoding the value resolves JSON escapes: "skills\/list" is skills/list.
	var method string
	if err := json.Unmarshal(members["method"], &method); err != nil {
		return nil, false
	}
	if method != MethodList && method != MethodGet {
		return nil, false
	}

	// A message without an id is a notification and gets no response.
	id := members["id"]
	if len(id) == 0 || string(id) == jsonNull {
		return nil, false
	}

	var version string
	if err := json.Unmarshal(members["jsonrpc"], &version); err != nil || version != jsonRPCVersion {
		return encode(errorResponse(id, mcp.INVALID_REQUEST, "jsonrpc must be \"2.0\"")), true
	}

	request := rpcRequest{ID: id, Params: members["params"]}
	if rpcErr := validateRequestMeta(request.Params); rpcErr != nil {
		return encode(rpcResponse{JSONRPC: jsonRPCVersion, ID: id, Error: rpcErr}), true
	}

	if method == MethodList {
		return encode(h.list(request)), true
	}
	return encode(h.get(request)), true
}

// requestMembers returns the top-level members of a JSON-RPC message.
//
// It reports false when the message is not a single JSON object, when a member
// occurs twice, or when one of the JSON-RPC member names is spelled with
// different letter case. The MCP server rejects such messages, so they are not
// answered here.
func requestMembers(message []byte) (map[string]json.RawMessage, bool) {
	decoder := json.NewDecoder(bytes.NewReader(message))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, false
	}

	members := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, false
		}
		name, ok := token.(string)
		if !ok {
			return nil, false
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, false
		}
		if _, duplicate := members[name]; duplicate {
			return nil, false
		}
		switch strings.ToLower(name) {
		case "jsonrpc", "id", "method", "params":
			if name != strings.ToLower(name) {
				return nil, false
			}
		}
		members[name] = value
	}

	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, false
	}
	// Anything after the object makes the line something other than one message.
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return members, true
}

// validateRequestMeta applies the checks the MCP server makes on the request
// metadata of its own methods, so that the two extension methods behave the
// same. Requests of protocol revisions before 2026-07-28 carry no such
// metadata and pass.
func validateRequestMeta(params json.RawMessage) *rpcError {
	if len(params) == 0 || string(params) == jsonNull {
		return nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(params, &object); err != nil {
		return &rpcError{Code: mcp.INVALID_PARAMS, Message: "params must be an object"}
	}
	rawMeta, ok := object["_meta"]
	if !ok {
		return nil
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(rawMeta, &meta); err != nil || meta == nil {
		return &rpcError{Code: mcp.INVALID_REQUEST, Message: "params._meta must be an object"}
	}

	rawVersion, ok := meta[mcp.MetaKeyProtocolVersion]
	if !ok {
		return nil
	}
	var version string
	if err := json.Unmarshal(rawVersion, &version); err != nil {
		return &rpcError{Code: mcp.INVALID_REQUEST, Message: "invalid _meta field " + mcp.MetaKeyProtocolVersion}
	}
	if !mcp.IsValidProtocolVersion(version) {
		return &rpcError{
			Code:    mcp.UNSUPPORTED_PROTOCOL_VERSION,
			Message: fmt.Sprintf("unsupported protocol version: %q", version),
			Data: mcp.UnsupportedProtocolVersionData{
				Supported: mcp.ValidProtocolVersions,
				Requested: version,
			},
		}
	}
	if !mcp.IsModernProtocol(version) {
		return nil
	}

	var capabilities map[string]json.RawMessage
	if err := json.Unmarshal(meta[mcp.MetaKeyClientCapabilities], &capabilities); err != nil || capabilities == nil {
		return &rpcError{
			Code:    mcp.INVALID_PARAMS,
			Message: "missing or invalid _meta field " + mcp.MetaKeyClientCapabilities,
		}
	}
	return nil
}

func (h *Handler) list(request rpcRequest) rpcResponse {
	var params struct {
		Cursor string `json:"cursor"`
	}
	if !decodeParams(request.Params, &params) {
		return errorResponse(request.ID, mcp.INVALID_PARAMS, "params must be an object")
	}
	// All entries fit on one page, so this server never hands out a cursor.
	if params.Cursor != "" {
		return errorResponse(request.ID, mcp.INVALID_PARAMS, "Invalid cursor")
	}

	entries := h.entries
	return h.result(request.ID, resultEnvelope{Skills: &entries})
}

func (h *Handler) get(request rpcRequest) rpcResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if !decodeParams(request.Params, &params) {
		return errorResponse(request.ID, mcp.INVALID_PARAMS, "params must be an object")
	}
	if params.URI == "" {
		return errorResponse(request.ID, mcp.INVALID_PARAMS, "params.uri is required: the URI of a skill's SKILL.md")
	}

	entry, ok := h.byURI[params.URI]
	if !ok {
		return errorResponse(request.ID, mcp.INVALID_PARAMS, fmt.Sprintf("No skill is served at %s", params.URI))
	}
	return h.result(request.ID, resultEnvelope{Skill: &entry})
}

func (h *Handler) result(id json.RawMessage, result resultEnvelope) rpcResponse {
	result.ResultType = resultTypeComplete
	result.TTLMs = CacheTTLMs
	result.CacheScope = CacheScope
	result.Meta = map[string]any{mcp.MetaKeyServerInfo: h.serverInfo}
	return rpcResponse{JSONRPC: jsonRPCVersion, ID: id, Result: result}
}

func errorResponse(id json.RawMessage, code int, message string) rpcResponse {
	return rpcResponse{JSONRPC: jsonRPCVersion, ID: id, Error: &rpcError{Code: code, Message: message}}
}

// decodeParams decodes the params object of a request. Absent params are valid.
func decodeParams(raw json.RawMessage, into any) bool {
	if len(raw) == 0 || string(raw) == jsonNull {
		return true
	}
	return json.Unmarshal(raw, into) == nil
}

func encode(response rpcResponse) []byte {
	encoded, err := json.Marshal(response)
	if err != nil {
		// The frontmatter is checked to be encodable when the skills are
		// loaded, so this cannot happen. Still answer under the request id, so
		// that the client does not wait for a response that never comes.
		fallback, _ := json.Marshal(rpcResponse{
			JSONRPC: jsonRPCVersion,
			ID:      response.ID,
			Error:   &rpcError{Code: mcp.INTERNAL_ERROR, Message: "failed to encode response"},
		})
		return fallback
	}
	return encoded
}
