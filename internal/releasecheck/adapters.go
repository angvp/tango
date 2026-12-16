package releasecheck

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// Adapter is a module of its own that the previous release already had. It is
// tagged by hand, after the root tag it requires (see RELEASING.md).
type Adapter struct {
	Dir      string // e.g. storage/s3
	Tag      string // its newest tag, or "" if it was never tagged
	Requires string // the tanGO version that tag requires
}

// checkAdapters refuses a release while a module the previous release already
// had was never tagged: nobody can install it. A module new in this release is
// not asked for, since its tag needs this release's root tag first.
func checkAdapters(ctx context.Context, commit string, s Sources) error {
	previous, adapters, err := s.Adapters(ctx, commit)
	if err != nil {
		return fmt.Errorf("list the adapter modules of the previous release: %w", err)
	}
	var problems []error
	for _, a := range adapters {
		if a.Tag == "" {
			problems = append(problems, fmt.Errorf("%s has no tag, though %s already had it: tag it (see RELEASING.md, Adapter modules)", a.Dir, previous))
		}
	}
	return errors.Join(problems...)
}

// Warnings names the adapters whose newest tag requires a tanGO older than the
// previous release's minor version. They do not stop a release: a host's own
// requirement already picks the newer tanGO.
func Warnings(ctx context.Context, r Release, s Sources) []string {
	previous, adapters, err := s.Adapters(ctx, r.Commit)
	if err != nil {
		return []string{fmt.Sprintf("could not check the adapter tags: %v", err)}
	}
	var warnings []string
	for _, a := range adapters {
		if a.Tag != "" && minorOf(a.Requires) != minorOf(previous) {
			warnings = append(warnings, fmt.Sprintf("%s requires tanGO %s, and the previous release was %s", a.Tag, a.Requires, previous))
		}
	}
	return warnings
}

// minorOf turns v0.12.1 into v0.12.
func minorOf(version string) string {
	if i := strings.LastIndex(version, "."); i >= 0 {
		return version[:i]
	}
	return version
}

var requiredTango = regexp.MustCompile(`(?m)^\s*(?:require\s+)?github\.com/angvp/tango\s+(v\S+)`)

// Adapters reads the newest release before commit, the modules it had, and
// each one's newest tag. It needs every tag to be fetched.
func (l Live) Adapters(ctx context.Context, commit string) (string, []Adapter, error) {
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = l.Dir
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	previous, err := git("describe", "--tags", "--abbrev=0", "--match", "v[0-9]*", commit+"^")
	if err != nil {
		return "", nil, err
	}
	files, err := git("ls-tree", "-r", "--name-only", previous)
	if err != nil {
		return "", nil, err
	}
	var adapters []Adapter
	for _, file := range strings.Split(files, "\n") {
		dir, ok := strings.CutSuffix(file, "/go.mod")
		if !ok || dir == "browsersmoke" || strings.HasPrefix(dir, "examples/") {
			continue
		}
		tags, err := git("tag", "--list", dir+"/v*", "--sort=-v:refname")
		if err != nil {
			return "", nil, err
		}
		adapter := Adapter{Dir: dir}
		if tags != "" {
			adapter.Tag, _, _ = strings.Cut(tags, "\n")
			gomod, err := git("show", adapter.Tag+":"+file)
			if err != nil {
				return "", nil, err
			}
			if match := requiredTango.FindStringSubmatch(gomod); match != nil {
				adapter.Requires = match[1]
			}
		}
		adapters = append(adapters, adapter)
	}
	return previous, adapters, nil
}
