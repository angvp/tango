package releasecheck

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }

// A lookup that could not be made is never read as "no" or "not published".
func TestLiveReportsALookupItCouldNotMake(t *testing.T) {
	ctx := context.Background()
	r := newModuleRepo(t)
	commit := r.commit()
	corpus := "internal/migrationcompat/v0_4_0"
	r.module(corpus, "") // the directory exists, versions.go does not
	withCorpus := r.commit()
	live := Live{Dir: r.dir, Repo: "angvp/tango", Module: "github.com/angvp/tango", Client: &http.Client{Transport: offline{}}}

	_, published := live.PublishedCommit(ctx, "v0.4.0")
	_, ci := live.CIRuns(ctx, commit)
	_, _, tree := live.CorpusRegistered(ctx, "no-such-commit", "v0_4_0")
	exists, _, versions := live.CorpusRegistered(ctx, withCorpus, "v0_4_0")
	for name, got := range map[string]struct {
		err  error
		want string
	}{
		"the module proxy":  {published, "query module proxy"},
		"GitHub":            {ci, "query GitHub API"},
		"an unknown commit": {tree, "git ls-tree"},
		"no versions.go":    {versions, "git show"},
	} {
		if got.err == nil || !strings.Contains(got.err.Error(), got.want) {
			t.Errorf("%s: %v, want an error containing %q", name, got.err, got.want)
		}
	}
	if !exists {
		t.Error("the corpus directory was not seen")
	}
}

func TestAFailedLookupRefusesTheReleaseAndWarns(t *testing.T) {
	sources := fakeSources{err: errors.New("offline")}
	if warnings := Warnings(context.Background(), Release{}, sources); len(warnings) != 1 || !strings.Contains(warnings[0], "could not check the adapter tags") {
		t.Errorf("warnings = %q", warnings)
	}
	if err := checkPublished(context.Background(), Release{Tag: "v0.4.0"}, sources); err == nil || !strings.Contains(err.Error(), "look up v0.4.0") {
		t.Errorf("checkPublished = %v, want a refusal", err)
	}
}
