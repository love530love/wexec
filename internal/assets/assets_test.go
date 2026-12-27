package assets

import (
	"os"
	"testing"
)

// TestEmbeddedAssetsUpToDate is the markdown twin of lint.TestEmbeddedRulesUpToDate.
// `wexec snippet` and `wexec escapes` print these constants, so a doc edit that skips
// go generate ships a binary whose advice disagrees with the repository it came from.
func TestEmbeddedAssetsUpToDate(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"Snippet", "../../snippets/AGENTS.md", Snippet},
		{"EscapeTable", "../../docs/ESCAPES.md", EscapeTable},
	}
	for _, c := range cases {
		canonical, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatalf("read %s: %v", c.path, err)
		}
		if string(canonical) != c.want {
			t.Errorf("%s is stale versus %s; run: go generate ./internal/assets/", c.name, c.path)
		}
	}
}
