package skills

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mark3labs/mcp-go/mcp"
)

const terramateSkill = "terramate-best-practices"

func TestCatalogServesTerramateSkillOnly(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	if len(catalog) != 1 {
		t.Fatalf("expected exactly one embedded skill, got %d", len(catalog))
	}

	skill := catalog[0]
	if skill.Name != terramateSkill {
		t.Errorf("expected skill %q, got %q", terramateSkill, skill.Name)
	}
	if skill.Description == "" {
		t.Error("expected a description")
	}
	if want := "skill://" + terramateSkill + "/SKILL.md"; skill.URI != want {
		t.Errorf("expected URI %q, got %q", want, skill.URI)
	}
	if skill.Frontmatter["name"] != terramateSkill {
		t.Errorf("expected frontmatter name %q, got %v", terramateSkill, skill.Frontmatter["name"])
	}
	if _, ok := skill.Frontmatter["metadata"].(map[string]any); !ok {
		t.Errorf("expected nested frontmatter to be preserved, got %T", skill.Frontmatter["metadata"])
	}
}

func TestCatalogManifest(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	files := catalog[0].Files

	if files[0].Path != "SKILL.md" {
		t.Errorf("expected SKILL.md first, got %q", files[0].Path)
	}
	if len(files) < 2 {
		t.Fatalf("expected SKILL.md and rule files, got %d files", len(files))
	}

	seen := map[string]bool{}
	total := 0
	for i, file := range files {
		if seen[file.URI] {
			t.Errorf("duplicate URI %q", file.URI)
		}
		seen[file.URI] = true

		if want := "skill://" + terramateSkill + "/" + file.Path; file.URI != want {
			t.Errorf("expected URI %q, got %q", want, file.URI)
		}
		if i > 0 && !strings.HasPrefix(file.Path, "rules/") {
			t.Errorf("unexpected supporting file %q: only rules/ is vendored", file.Path)
		}
		if strings.HasSuffix(file.Path, "AGENTS.md") {
			t.Errorf("%q must not be vendored: it is a generated copy of the rules", file.Path)
		}
		if i > 1 && files[i-1].Path >= file.Path {
			t.Errorf("supporting files are not sorted: %q before %q", files[i-1].Path, file.Path)
		}

		sum := sha256.Sum256([]byte(file.Content()))
		if want := "sha256:" + hex.EncodeToString(sum[:]); file.Digest != want {
			t.Errorf("%s: digest %q does not match the content", file.Path, file.Digest)
		}
		if file.Size != len(file.Content()) || file.Size == 0 {
			t.Errorf("%s: size %d does not match the content length %d", file.Path, file.Size, len(file.Content()))
		}
		total += file.Size
	}

	if len(files) > MaxFiles {
		t.Errorf("skill has %d files, the limit is %d", len(files), MaxFiles)
	}
	if total > MaxBytes {
		t.Errorf("skill has %d bytes, the limit is %d", total, MaxBytes)
	}
}

// TestEmbeddedFilesUseLFLineEndings guards the bytes the digests are computed
// from. Without the eol=lf rule in .gitattributes, a checkout on Windows turns
// the line endings into CRLF and the server publishes content that differs from
// the upstream skill.
func TestEmbeddedFilesUseLFLineEndings(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	for _, file := range catalog[0].Files {
		if strings.Contains(file.Content(), "\r") {
			t.Errorf("%s contains carriage returns: check the eol=lf rule in .gitattributes", file.Path)
		}
	}
}

func TestResources(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	res, err := Resources()
	if err != nil {
		t.Fatalf("Resources error: %v", err)
	}
	files := catalog[0].Files
	if len(res) != len(files) {
		t.Fatalf("expected %d resources, got %d", len(files), len(res))
	}

	for i, r := range res {
		file := files[i]
		if r.Resource.URI != file.URI {
			t.Errorf("expected resource URI %q, got %q", file.URI, r.Resource.URI)
		}
		if r.Resource.MIMEType != MIMEType {
			t.Errorf("%s: expected MIME type %q, got %q", file.URI, MIMEType, r.Resource.MIMEType)
		}
		wantName := terramateSkill + "/" + file.Path
		if file.Path == "SKILL.md" {
			wantName = terramateSkill
		}
		if r.Resource.Name != wantName {
			t.Errorf("%s: expected name %q, got %q", file.URI, wantName, r.Resource.Name)
		}
		if r.Resource.Description == "" {
			t.Errorf("%s: expected a description", file.URI)
		}

		contents, err := r.Handler(context.Background(), mcp.ReadResourceRequest{})
		if err != nil {
			t.Fatalf("%s: handler error: %v", file.URI, err)
		}
		if len(contents) != 1 {
			t.Fatalf("%s: expected one content item, got %d", file.URI, len(contents))
		}
		text, ok := contents[0].(mcp.TextResourceContents)
		if !ok {
			t.Fatalf("%s: expected text contents, got %T", file.URI, contents[0])
		}
		if text.URI != file.URI || text.MIMEType != MIMEType {
			t.Errorf("%s: unexpected contents header %q %q", file.URI, text.URI, text.MIMEType)
		}
		// A host verifies the served bytes against the manifest digest.
		sum := sha256.Sum256([]byte(text.Text))
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != file.Digest {
			t.Errorf("%s: served content does not match the manifest digest", file.URI)
		}
	}

	if res[0].Resource.Description != catalog[0].Description {
		t.Errorf("expected SKILL.md resource to carry the skill description")
	}
}

func TestLoad(t *testing.T) {
	const valid = "---\nname: demo\ndescription: A demo skill.\n---\n\n# Demo\n"

	tests := []struct {
		name    string
		fsys    fstest.MapFS
		wantErr string
	}{
		{
			name: "valid skill with supporting files",
			fsys: fstest.MapFS{
				"demo/SKILL.md":        {Data: []byte(valid)},
				"demo/rules/b.md":      {Data: []byte("b\n")},
				"demo/rules/a.md":      {Data: []byte("a\n")},
				"README.md":            {Data: []byte("ignored: not inside a skill directory\n")},
				"demo/references/x.md": {Data: []byte("x\n")},
			},
		},
		{
			name:    "missing SKILL.md",
			fsys:    fstest.MapFS{"demo/rules/a.md": {Data: []byte("a\n")}},
			wantErr: "missing SKILL.md",
		},
		{
			name:    "no frontmatter",
			fsys:    fstest.MapFS{"demo/SKILL.md": {Data: []byte("# Demo\n")}},
			wantErr: "must begin with YAML frontmatter",
		},
		{
			name:    "unclosed frontmatter",
			fsys:    fstest.MapFS{"demo/SKILL.md": {Data: []byte("---\nname: demo\n")}},
			wantErr: "frontmatter is not closed",
		},
		{
			name:    "invalid YAML",
			fsys:    fstest.MapFS{"demo/SKILL.md": {Data: []byte("---\nname: [demo\n---\n")}},
			wantErr: "invalid frontmatter",
		},
		{
			name:    "missing description",
			fsys:    fstest.MapFS{"demo/SKILL.md": {Data: []byte("---\nname: demo\n---\n")}},
			wantErr: "must set name and description",
		},
		{
			name:    "unquoted timestamp in frontmatter",
			fsys:    fstest.MapFS{"demo/SKILL.md": {Data: []byte("---\nname: demo\ndescription: A demo skill.\nmetadata:\n  released: 2026-01-15\n---\n")}},
			wantErr: `frontmatter field "metadata.released" is a YAML timestamp`,
		},
		{
			name:    "frontmatter value JSON cannot represent",
			fsys:    fstest.MapFS{"demo/SKILL.md": {Data: []byte("---\nname: demo\ndescription: A demo skill.\nweight: .nan\n---\n")}},
			wantErr: "frontmatter cannot be encoded as JSON",
		},
		{
			name:    "name does not match directory",
			fsys:    fstest.MapFS{"other/SKILL.md": {Data: []byte(valid)}},
			wantErr: "does not match the directory name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			catalog, err := load(tt.fsys)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("load error: %v", err)
			}
			if len(catalog) != 1 {
				t.Fatalf("expected one skill, got %d", len(catalog))
			}
			var paths []string
			for _, f := range catalog[0].Files {
				paths = append(paths, f.Path)
			}
			want := "SKILL.md references/x.md rules/a.md rules/b.md"
			if got := strings.Join(paths, " "); got != want {
				t.Errorf("expected files %q, got %q", want, got)
			}
		})
	}
}

func TestLoadWindowsLineEndings(t *testing.T) {
	fsys := fstest.MapFS{
		"demo/SKILL.md": {Data: []byte("---\r\nname: demo\r\ndescription: A demo skill.\r\n---\r\n# Demo\r\n")},
	}
	catalog, err := load(fsys)
	if err != nil {
		t.Fatalf("load error: %v", err)
	}
	if catalog[0].Description != "A demo skill." {
		t.Errorf("unexpected description %q", catalog[0].Description)
	}
}
