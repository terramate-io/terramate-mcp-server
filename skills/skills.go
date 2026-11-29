// Package skills embeds the agent skills served by this server and exposes
// them as MCP resources.
//
// The skill content is vendored from https://github.com/terramate-io/agent-skills
// by scripts/sync-skills.sh. Do not edit the files below this directory by hand:
// the digests published for a skill are computed from the embedded bytes.
package skills

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"
)

//go:embed terramate-best-practices
var embedded embed.FS

const (
	// URIScheme is the URI scheme of skill resources, as recommended by the
	// MCP Skills extension (io.modelcontextprotocol/skills).
	URIScheme = "skill"

	// MIMEType is the MIME type of every served skill file.
	MIMEType = "text/markdown"

	// MaxFiles is the number of files per skill that the MCP Skills extension
	// asks servers not to exceed.
	MaxFiles = 512

	// MaxBytes is the total size per skill that the MCP Skills extension asks
	// servers not to exceed.
	MaxBytes = 16 << 20

	skillFileName   = "SKILL.md"
	frontmatterMark = "---"
)

// File is one file of a skill.
type File struct {
	// URI is the resource URI of the file, for example
	// skill://terramate-best-practices/rules/cli-stack-config.md.
	URI string
	// Path is the file path relative to the skill directory.
	Path string
	// Digest is the SHA-256 digest of the file content in the form "sha256:<hex>".
	Digest string
	// Size is the size of the file content in bytes.
	Size int

	content []byte
}

// Content returns the file content exactly as it is served.
func (f File) Content() string {
	return string(f.content)
}

// Skill is an agent skill: a SKILL.md file and its supporting files.
type Skill struct {
	// Name is the skill name from the SKILL.md frontmatter. It equals the name
	// of the skill directory.
	Name string
	// Description is the skill description from the SKILL.md frontmatter.
	Description string
	// URI is the resource URI of the skill's SKILL.md.
	URI string
	// Frontmatter holds all YAML frontmatter fields of SKILL.md, unchanged.
	Frontmatter map[string]any
	// Files is the complete file manifest of the skill. SKILL.md comes first,
	// the supporting files follow sorted by path.
	Files []File
}

// Catalog returns the skills embedded in this binary, sorted by name.
func Catalog() ([]Skill, error) {
	return load(embedded)
}

// Resources returns one MCP resource per file of every embedded skill.
func Resources() ([]server.ServerResource, error) {
	catalog, err := Catalog()
	if err != nil {
		return nil, err
	}
	return resources(catalog), nil
}

func resources(catalog []Skill) []server.ServerResource {
	var out []server.ServerResource
	for _, skill := range catalog {
		for _, file := range skill.Files {
			// The SKILL.md resource carries the name and description from its
			// frontmatter, as the MCP Skills extension recommends.
			name := path.Join(skill.Name, file.Path)
			description := fmt.Sprintf("Supporting file of the %s skill.", skill.Name)
			if file.Path == skillFileName {
				name = skill.Name
				description = skill.Description
			}
			out = append(out, server.ServerResource{
				Resource: mcp.NewResource(
					file.URI,
					name,
					mcp.WithResourceDescription(description),
					mcp.WithMIMEType(MIMEType),
				),
				Handler: readHandler(file),
			})
		}
	}
	return out
}

func readHandler(file File) server.ResourceHandlerFunc {
	return func(_ context.Context, _ mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      file.URI,
				MIMEType: MIMEType,
				Text:     file.Content(),
			},
		}, nil
	}
}

// load reads every skill directory at the root of fsys.
func load(fsys fs.FS) ([]Skill, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("failed to read skills: %w", err)
	}

	var catalog []Skill
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skill, err := loadSkill(fsys, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("skill %q: %w", entry.Name(), err)
		}
		catalog = append(catalog, skill)
	}

	sort.Slice(catalog, func(i, j int) bool { return catalog[i].Name < catalog[j].Name })
	return catalog, nil
}

func loadSkill(fsys fs.FS, dir string) (Skill, error) {
	var files []File
	total := 0

	err := fs.WalkDir(fsys, dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(name, dir+"/")
		sum := sha256.Sum256(content)
		files = append(files, File{
			URI:     fileURI(dir, rel),
			Path:    rel,
			Digest:  "sha256:" + hex.EncodeToString(sum[:]),
			Size:    len(content),
			content: content,
		})
		total += len(content)
		return nil
	})
	if err != nil {
		return Skill{}, fmt.Errorf("failed to read files: %w", err)
	}

	if len(files) > MaxFiles {
		return Skill{}, fmt.Errorf("has %d files, the limit is %d", len(files), MaxFiles)
	}
	if total > MaxBytes {
		return Skill{}, fmt.Errorf("has %d bytes, the limit is %d", total, MaxBytes)
	}

	// SKILL.md first, supporting files sorted by path.
	sort.Slice(files, func(i, j int) bool {
		if (files[i].Path == skillFileName) != (files[j].Path == skillFileName) {
			return files[i].Path == skillFileName
		}
		return files[i].Path < files[j].Path
	})
	if len(files) == 0 || files[0].Path != skillFileName {
		return Skill{}, errors.New("missing " + skillFileName)
	}

	frontmatter, err := parseFrontmatter(files[0].content)
	if err != nil {
		return Skill{}, err
	}
	if err := checkFrontmatter(frontmatter); err != nil {
		return Skill{}, err
	}
	name, _ := frontmatter["name"].(string)
	description, _ := frontmatter["description"].(string)
	if name == "" || description == "" {
		return Skill{}, errors.New("frontmatter must set name and description")
	}
	if name != dir {
		return Skill{}, fmt.Errorf("frontmatter name %q does not match the directory name", name)
	}

	return Skill{
		Name:        name,
		Description: description,
		URI:         files[0].URI,
		Frontmatter: frontmatter,
		Files:       files,
	}, nil
}

// checkFrontmatter rejects frontmatter that cannot be published unchanged.
//
// A host compares the frontmatter of a skill entry field by field with the
// frontmatter it parses from SKILL.md. An unquoted YAML timestamp would be
// published as an RFC 3339 string that differs from the source text, and values
// such as .nan cannot be encoded as JSON at all.
func checkFrontmatter(frontmatter map[string]any) error {
	if err := checkFrontmatterValue("", frontmatter); err != nil {
		return err
	}
	if _, err := json.Marshal(frontmatter); err != nil {
		return fmt.Errorf("frontmatter cannot be encoded as JSON: %w", err)
	}
	return nil
}

func checkFrontmatterValue(field string, value any) error {
	switch v := value.(type) {
	case time.Time:
		return fmt.Errorf("frontmatter field %q is a YAML timestamp: quote the value", field)
	case map[string]any:
		for key, nested := range v {
			if err := checkFrontmatterValue(strings.TrimPrefix(field+"."+key, "."), nested); err != nil {
				return err
			}
		}
	case []any:
		for _, nested := range v {
			if err := checkFrontmatterValue(field, nested); err != nil {
				return err
			}
		}
	}
	return nil
}

func fileURI(skill, rel string) string {
	return URIScheme + "://" + skill + "/" + rel
}

// parseFrontmatter returns the YAML frontmatter a SKILL.md file must begin with.
func parseFrontmatter(content []byte) (map[string]any, error) {
	lines := bytes.Split(content, []byte("\n"))
	if len(lines) == 0 || strings.TrimRight(string(lines[0]), "\r") != frontmatterMark {
		return nil, errors.New(skillFileName + " must begin with YAML frontmatter")
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(string(lines[i]), "\r") != frontmatterMark {
			continue
		}
		var frontmatter map[string]any
		if err := yaml.Unmarshal(bytes.Join(lines[1:i], []byte("\n")), &frontmatter); err != nil {
			return nil, fmt.Errorf("invalid frontmatter: %w", err)
		}
		return frontmatter, nil
	}
	return nil, errors.New(skillFileName + " frontmatter is not closed")
}
