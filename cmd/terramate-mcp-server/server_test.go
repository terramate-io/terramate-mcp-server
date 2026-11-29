package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestNewServer_RequiresConfig(t *testing.T) {
	_, err := newServer(nil)
	if err == nil || err.Error() != "config is required" {
		t.Fatalf("expected config required error, got: %v", err)
	}
}

func TestNewServer_ValidatesAPIKey(t *testing.T) {
	// When no API key or credential file is provided, should error
	_, err := newServer(&Config{
		APIKey:         "",
		CredentialFile: "/nonexistent/path/credentials.json",
		Region:         "eu",
		BaseURL:        "https://api.terramate.io",
	})
	if err == nil {
		t.Fatalf("expected error for missing credentials")
	}
}

func TestNewServer_WithJWT(t *testing.T) {
	// Create a temporary credential file
	tmpDir := t.TempDir()
	credFile := filepath.Join(tmpDir, "credentials.tmrc.json")

	// Create a test JWT token
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": "https://accounts.google.com",
		"sub": "test-user",
		"exp": time.Now().Add(1 * time.Hour).Unix(),
		"iat": time.Now().Unix(),
	})
	tokenString, _ := token.SignedString([]byte("test-secret"))

	// Write credential file
	cred := map[string]string{
		"provider":      "Google",
		"id_token":      tokenString,
		"refresh_token": "refresh-token",
	}
	data, _ := json.Marshal(cred)
	if err := os.WriteFile(credFile, data, 0o600); err != nil {
		t.Fatalf("failed to write credential file: %v", err)
	}

	// Create server with JWT credential
	s, err := newServer(&Config{
		APIKey:         "",
		CredentialFile: credFile,
		Region:         "eu",
		BaseURL:        "https://api.terramate.io",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s == nil {
		t.Fatal("expected server instance")
	}
}

func TestNewServer_Success(t *testing.T) {
	s, err := newServer(&Config{
		APIKey:  "test-key",
		Region:  "eu",
		BaseURL: "https://api.terramate.io",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s == nil {
		t.Fatal("expected server instance")
		return
	}
	if s.mcp == nil {
		t.Fatal("expected MCP server to be initialized")
	}
	if s.toolHandlers == nil {
		t.Fatal("expected tool handlers to be initialized")
	}
}

func TestConfig_Struct(t *testing.T) {
	cfg := &Config{
		APIKey:  "key",
		Region:  "us",
		BaseURL: "https://api.us.terramate.io",
	}
	if cfg.APIKey != "key" || cfg.Region != "us" {
		t.Fatalf("config fields not set correctly")
	}
}

func TestNewServer_ServesSkillResources(t *testing.T) {
	s, err := newServer(&Config{
		APIKey:  "test-key",
		Region:  "eu",
		BaseURL: "https://api.terramate.io",
	})
	if err != nil {
		t.Fatalf("newServer error: %v", err)
	}

	call := func(t *testing.T, request string) map[string]any {
		t.Helper()
		raw, err := json.Marshal(s.mcp.HandleMessage(context.Background(), json.RawMessage(request)))
		if err != nil {
			t.Fatalf("failed to encode response: %v", err)
		}
		var response struct {
			Result map[string]any `json:"result"`
			Error  map[string]any `json:"error"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		if response.Error != nil {
			t.Fatalf("unexpected error response: %v", response.Error)
		}
		return response.Result
	}

	const skillURI = "skill://terramate-best-practices/SKILL.md"

	listed := call(t, `{"jsonrpc":"2.0","id":1,"method":"resources/list","params":{}}`)
	resources, _ := listed["resources"].([]any)
	found := false
	for _, r := range resources {
		resource, _ := r.(map[string]any)
		uri, _ := resource["uri"].(string)
		if !strings.HasPrefix(uri, "skill://terramate-best-practices/") {
			t.Errorf("unexpected resource %q: only the Terramate skill is served", uri)
		}
		if resource["mimeType"] != "text/markdown" {
			t.Errorf("%s: unexpected MIME type %v", uri, resource["mimeType"])
		}
		if uri == skillURI {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected %s in resources/list, got %d resources", skillURI, len(resources))
	}

	read := call(t, `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"`+skillURI+`"}}`)
	contents, _ := read["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("expected one content item, got %d", len(contents))
	}
	content, _ := contents[0].(map[string]any)
	text, _ := content["text"].(string)
	if !strings.HasPrefix(text, "---\nname: terramate-best-practices\n") {
		t.Errorf("expected SKILL.md to start with its frontmatter, got %q", text[:min(len(text), 60)])
	}
}
