package tango_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/angvp/tango"
)

const goodKey = tango.Secret("0123456789abcdef0123456789abcdef-long-enough")

func checkOutput(t *testing.T, config tango.Config) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := tango.CheckTo(config, &out)
	return out.String(), err
}

func TestProductionWithoutASecretKeyWarnsAndStillPasses(t *testing.T) {
	out, err := checkOutput(t, tango.Config{Environment: "production", Addr: ":8000"})
	if err != nil {
		t.Fatalf("a warning must not fail the check: %v", err)
	}
	if !strings.Contains(out, "warning:") || !strings.Contains(out, "SecretKey") {
		t.Fatalf("output = %q, want a warning about the missing SecretKey", out)
	}
}

func TestProductionWithAShortKeyFailsWithoutPrintingIt(t *testing.T) {
	short := tango.Secret("short-but-secret-value")
	out, err := checkOutput(t, tango.Config{Environment: "production", Addr: ":8000", SecretKey: short})
	if err == nil {
		t.Fatal("a key under 32 bytes must fail the check")
	}
	for _, s := range []string{out, err.Error()} {
		if strings.Contains(s, string(short)) {
			t.Fatalf("the key's value leaked: %q", s)
		}
	}
	if !strings.Contains(err.Error(), "22") || !strings.Contains(err.Error(), "32") {
		t.Fatalf("error = %q, want the key's length and the minimum", err)
	}
}

func TestProductionWithAGoodKeyAndPublicAddrIsClean(t *testing.T) {
	out, err := checkOutput(t, tango.Config{Environment: "Production", Addr: ":8000", SecretKey: goodKey})
	if err != nil || strings.Contains(out, "warning") {
		t.Fatalf("got %v and %q, want a clean pass", err, out)
	}
}

func TestProductionOnALoopbackAddrWarns(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8000", "localhost:8000", "[::1]:8000"} {
		out, err := checkOutput(t, tango.Config{Environment: "production", Addr: addr, SecretKey: goodKey})
		if err != nil {
			t.Errorf("%s: a warning must not fail the check: %v", addr, err)
		}
		if !strings.Contains(out, "warning:") || !strings.Contains(out, "loopback") {
			t.Errorf("%s: output = %q, want a loopback warning", addr, out)
		}
	}
	for _, addr := range []string{"", ":8000", "0.0.0.0:8000", "app.example.com:8000", "not an addr"} {
		if out, _ := checkOutput(t, tango.Config{Environment: "production", Addr: addr, SecretKey: goodKey}); strings.Contains(out, "loopback") {
			t.Errorf("%q wrongly reported as loopback: %q", addr, out)
		}
	}
}

func TestNonProductionTiersRunNoAudit(t *testing.T) {
	for _, env := range []string{"", "development", "staging", "qa", "prodution"} {
		out, err := checkOutput(t, tango.Config{Environment: env, Addr: "127.0.0.1:8000", SecretKey: "tiny"})
		if err != nil || strings.Contains(out, "warning") {
			t.Errorf("env %q: got %v and %q, want no audit", env, err, out)
		}
	}
}

type levelApp struct{ checks []tango.AppCheck }

func (levelApp) Name() string                   { return "levels" }
func (levelApp) Register(*tango.Registry) error { return nil }
func (a levelApp) Checks() []tango.AppCheck     { return a.checks }

func TestAnAppWarningIsPrintedAndDoesNotFail(t *testing.T) {
	app := levelApp{checks: []tango.AppCheck{{Description: "has a logo", Err: errors.New("none set"), Level: tango.Warning}}}
	out, err := checkOutput(t, tango.Config{InstalledApps: []tango.App{app}})
	if err != nil {
		t.Fatalf("a warning must not fail the check: %v", err)
	}
	if !strings.Contains(out, "warning: has a logo: none set") {
		t.Fatalf("output = %q", out)
	}
}

func TestTheZeroLevelIsStillAFailure(t *testing.T) {
	app := levelApp{checks: []tango.AppCheck{{Description: "has a logo", Err: errors.New("none set")}}}
	if _, err := checkOutput(t, tango.Config{InstalledApps: []tango.App{app}}); err == nil || !strings.Contains(err.Error(), "none set") {
		t.Fatalf("err = %v, want the failure", err)
	}
}

func TestFailuresAndWarningsTogetherStillFail(t *testing.T) {
	app := levelApp{checks: []tango.AppCheck{
		{Description: "soft", Err: errors.New("w"), Level: tango.Warning},
		{Description: "hard", Err: errors.New("f")},
	}}
	out, err := checkOutput(t, tango.Config{InstalledApps: []tango.App{app}})
	if err == nil || strings.Contains(err.Error(), "soft") || !strings.Contains(err.Error(), "hard") {
		t.Fatalf("err = %v, want only the failure listed", err)
	}
	if !strings.Contains(out, "warning: soft: w") {
		t.Fatalf("output = %q, want the warning printed", out)
	}
}
