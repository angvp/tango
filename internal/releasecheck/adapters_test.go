package releasecheck

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// moduleRepo is a throwaway repository with a root module and submodules.
type moduleRepo struct {
	t   *testing.T
	dir string
}

func newModuleRepo(t *testing.T, modules ...string) moduleRepo {
	t.Helper()
	r := moduleRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.module(".", "")
	for _, m := range modules {
		r.module(m, "v0.1.0")
	}
	return r
}

func (r moduleRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r moduleRepo) module(dir, requires string) {
	r.t.Helper()
	gomod := "module example.test/" + dir + "\n"
	if requires != "" {
		gomod += "\nrequire (\n\tgithub.com/angvp/tango " + requires + "\n)\n"
	}
	if err := os.MkdirAll(filepath.Join(r.dir, dir), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r moduleRepo) commit() string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", "c")
	return r.git("rev-parse", "HEAD")
}

func TestLiveListsTheAdaptersOfThePreviousRelease(t *testing.T) {
	r := newModuleRepo(t, "storage/s3", "compress/brotli", "examples/shop", "browsersmoke")
	r.commit()
	r.git("tag", "v0.1.0")
	r.git("tag", "storage/s3/v0.9.0")
	r.git("tag", "storage/s3/v0.10.0")
	r.module("cache/new", "v0.1.0")
	head := r.commit()

	previous, adapters, err := Live{Dir: r.dir}.Adapters(context.Background(), head)

	if err != nil {
		t.Fatal(err)
	}
	want := []Adapter{{Dir: "compress/brotli"}, {Dir: "storage/s3", Tag: "storage/s3/v0.10.0", Requires: "v0.1.0"}}
	if previous != "v0.1.0" || !reflect.DeepEqual(adapters, want) {
		t.Fatalf("Adapters = %q, %+v; want v0.1.0, %+v", previous, adapters, want)
	}
}

func TestLiveFailsWhenThereIsNoPreviousRelease(t *testing.T) {
	r := newModuleRepo(t, "storage/s3")
	r.commit()
	head := r.commit()

	if _, _, err := (Live{Dir: r.dir}).Adapters(context.Background(), head); err == nil {
		t.Fatal("no previous release tag must be an error, not an empty list")
	}
}

func TestCheckRefusesAReleaseWhenAnAdapterWasNeverTagged(t *testing.T) {
	s := fakeSources{onMain: true, runs: []CIRun{greenRun()}, adapters: []Adapter{
		{Dir: "compress/brotli"},
		{Dir: "storage/s3", Tag: "storage/s3/v0.1.0", Requires: "v0.1.0"},
	}}

	_, err := Check(context.Background(), Release{Tag: "v0.1.1", Commit: taggedCommit, Changelog: []byte(changelog), Gorelease: "# summary\n"}, s)

	if err == nil || !strings.Contains(err.Error(), "compress/brotli has no tag") || strings.Contains(err.Error(), "storage/s3 has") {
		t.Fatalf("err = %v, want only compress/brotli refused", err)
	}
}

func TestWarningsNameAdaptersBehindThePreviousMinor(t *testing.T) {
	s := fakeSources{previous: "v0.3.1", adapters: []Adapter{
		{Dir: "cache/redis", Tag: "cache/redis/v0.2.0", Requires: "v0.2.4"},
		{Dir: "storage/s3", Tag: "storage/s3/v0.3.0", Requires: "v0.3.0"},
	}}

	got := Warnings(context.Background(), Release{Commit: taggedCommit}, s)

	if len(got) != 1 || !strings.Contains(got[0], "cache/redis/v0.2.0") {
		t.Fatalf("Warnings = %q, want one, for cache/redis", got)
	}
}
