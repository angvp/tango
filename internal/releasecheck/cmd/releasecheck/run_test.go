package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angvp/tango/internal/releasecheck"
)

// github answers the Actions API with one green run for commit, and fails the
// test for any other host: a rehearsal must never reach the module proxy.
type github struct {
	t      *testing.T
	commit string
	auth   []string
}

func (g *github) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "api.github.com" {
		g.t.Errorf("asked %s", r.URL)
		return nil, fmt.Errorf("unexpected host %s", r.URL.Host)
	}
	g.auth = append(g.auth, r.Header.Get("Authorization"))
	body := `{"workflow_runs":[{"id":1,"path":".github/workflows/ci.yml","head_sha":"` + g.commit + `","status":"completed","conclusion":"success"}]}`
	if strings.HasSuffix(r.URL.Path, "/jobs") {
		var jobs []string
		for _, name := range releasecheck.RequiredJobs {
			jobs = append(jobs, fmt.Sprintf(`{"name":%q,"status":"completed","conclusion":"success"}`, name))
		}
		body = `{"jobs":[` + strings.Join(jobs, ",") + `]}`
	}
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// readyRepo is a checkout with v0.3.0 released and v0.4.0 ready, and the
// working directory of the test.
func readyRepo(t *testing.T) (git func(args ...string) string) {
	t.Helper()
	dir := t.TempDir()
	git = func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "first")
	git("tag", "v0.3.0")
	for path, content := range map[string]string{
		"CHANGELOG.md":                                readyChangelog,
		"internal/migrationcompat/versions.go":        `{Dir: "v0_4_0"}`,
		"internal/migrationcompat/v0_4_0/models.json": "{}",
	} {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-q", "-m", "ready")
	t.Chdir(dir)
	return git
}

func TestRunRehearsesARelease(t *testing.T) {
	tests := []struct {
		name        string
		tagged      bool
		dryRun      bool
		token, auth string
		fallback    string
	}{
		{name: "a commit not tagged yet", dryRun: true, token: "one", fallback: "two", auth: "Bearer one"},
		{name: "a tag that exists", tagged: true, dryRun: true, fallback: "two", auth: "Bearer two"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", tt.token)
			t.Setenv("GH_TOKEN", tt.fallback)
			git := readyRepo(t)
			head := git("rev-parse", "HEAD")
			commit := head
			if tt.tagged {
				git("tag", "v0.4.0")
				commit = "" // resolved from the tag
			}
			api := &github{t: t, commit: head}
			real := http.DefaultTransport
			http.DefaultTransport = api
			t.Cleanup(func() { http.DefaultTransport = real })

			if err := run("v0.4.0", commit, "CHANGELOG.md", "", "notes.md", "angvp/tango", tt.dryRun); err != nil {
				t.Fatal(err)
			}
			if notes, err := os.ReadFile("notes.md"); err != nil || !strings.Contains(string(notes), "Caching.") {
				t.Fatalf("notes = %q, %v", notes, err)
			}
			if len(api.auth) != 2 || api.auth[0] != tt.auth || api.auth[1] != tt.auth {
				t.Fatalf("GitHub was asked with %q, want %q twice", api.auth, tt.auth)
			}
		})
	}
}
