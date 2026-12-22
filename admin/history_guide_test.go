package admin_test

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
)

// purgeJob is the guide's `<!-- snippet: purge-history -->` block, compiled.
func purgeJob(registry *tango.Registry, store *db.Store) error {
	return registry.RegisterJob(tango.Job{
		Name:     "purge-admin-history",
		Interval: time.Hour,
		Run: func(ctx context.Context) error {
			_, err := admin.PurgeHistory(ctx, store, time.Now().AddDate(-1, 0, 0))
			return err
		},
	})
}

func TestHistoryGuideJobIsThisFile(t *testing.T) {
	guide, err := os.ReadFile("../docs/guides/admin-registration.md")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile("(?s)<!-- snippet: purge-history -->\n```go\n(.*?)\n```").FindSubmatch(guide)
	if match == nil {
		t.Fatal("the guide has no purge-history snippet")
	}
	self, err := os.ReadFile("history_guide_test.go")
	if err != nil {
		t.Fatal(err)
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if !strings.Contains(squash(string(self)), squash(string(match[1]))) {
		t.Errorf("the guide's snippet no longer appears in this file:\n%s", match[1])
	}
	if err := purgeJob(tango.NewRegistry(), nil); err != nil {
		t.Error(err)
	}
}
