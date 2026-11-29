package skills

import (
	"regexp"
	"strings"
	"testing"
)

// markdownPath matches relative paths to Markdown files, such as
// rules/cli-stack-config.md or ./rules/cli-stack-config.md, in text, code
// spans and link targets. URLs are excluded by the leading boundary.
var markdownPath = regexp.MustCompile("(?:^|[\\s`(\\[\"'])(?:\\./)?((?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_.-]+\\.md)\\b")

func TestMarkdownPathPattern(t *testing.T) {
	text := "see `rules/a.md`, (./rules/b.md), [rules/c.md], AGENTS.md and https://example.com/docs/d.md"
	var got []string
	for _, match := range markdownPath.FindAllStringSubmatch(text, -1) {
		got = append(got, match[1])
	}
	want := []string{"rules/a.md", "rules/b.md", "rules/c.md", "AGENTS.md"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("expected %v, got %v", want, got)
	}
}

// TestSkillReferencesAreServed fails when a SKILL.md points at a file that is
// not part of the served skill. A host resolves such a reference against the
// skill root and would get "resource not found".
func TestSkillReferencesAreServed(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}

	for _, skill := range catalog {
		served := map[string]bool{}
		for _, file := range skill.Files {
			served[file.Path] = true
		}

		references := 0
		for _, match := range markdownPath.FindAllStringSubmatch(skill.Files[0].Content(), -1) {
			references++
			if !served[match[1]] {
				t.Errorf("%s: SKILL.md references %q, which is not served", skill.Name, match[1])
			}
		}
		if references == 0 {
			t.Errorf("%s: expected SKILL.md to reference its rule files", skill.Name)
		}
	}
}
