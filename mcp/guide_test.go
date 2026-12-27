package mcp_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func squash(s string) string { return strings.Join(strings.Fields(s), "") }

// Each marked block of the guide is code of examples/mcp, which has its own
// tests.
func TestGuideSnippetsAreTheExamplesCode(t *testing.T) {
	guide, err := os.ReadFile("../docs/guides/mcp.md")
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../examples/mcp/orders.go")
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)<!-- snippet: (mcp-[a-z]+) -->\n```go\n(.*?)\n```").FindAllStringSubmatch(string(guide), -1)
	if len(blocks) != 3 {
		t.Fatalf("found %d marked blocks, want 3", len(blocks))
	}
	for _, block := range blocks {
		if !strings.Contains(squash(string(example)), squash(block[2])) {
			t.Errorf("%s is not in examples/mcp/orders.go; update one to match the other", block[1])
		}
	}
}
