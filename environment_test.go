package tango_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/angvp/tango"
)

const sampleSecret = "s3cret-value-that-must-not-leak-0123456789"

func TestLoadConfigFromEnvReadsTheEnvironmentAndTheSecretKey(t *testing.T) {
	t.Setenv("TANGO_ENV", "  qa ")
	t.Setenv("TANGO_SECRET_KEY", sampleSecret)
	config := tango.LoadConfigFromEnv()
	if config.Environment != "qa" {
		t.Fatalf("Environment = %q, want the trimmed value %q", config.Environment, "qa")
	}
	if config.SecretKey.Len() != len(sampleSecret) || string(config.SecretKey.Bytes()) != sampleSecret {
		t.Fatalf("SecretKey did not carry the variable's value")
	}
}

func TestLoadConfigFromEnvLeavesBothUnsetByDefault(t *testing.T) {
	t.Setenv("TANGO_ENV", "")
	t.Setenv("TANGO_SECRET_KEY", "")
	config := tango.LoadConfigFromEnv()
	if config.Environment != "" || config.SecretKey.Len() != 0 {
		t.Fatalf("got %q and a key of length %d, want both unset", config.Environment, config.SecretKey.Len())
	}
}

func TestEnvironmentIsAFreeNameTheConstantsRestrictNothing(t *testing.T) {
	if tango.Production != "production" || tango.Development != "development" || tango.Staging != "staging" {
		t.Fatalf("constants = %q %q %q", tango.Production, tango.Development, tango.Staging)
	}
	// Any name is accepted: it is a string, so "qa" and "demo-acme" need nothing from the framework.
	config := tango.Config{Environment: "demo-acme"}
	if _, err := tango.BuildRegistry(config); err != nil {
		t.Fatalf("BuildRegistry rejected a free environment name: %v", err)
	}
}

func TestSecretNeverPrintsItsValue(t *testing.T) {
	config := tango.Config{Environment: "production", SecretKey: tango.Secret(sampleSecret)}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	logger.Info("config", "key", config.SecretKey, "config", config)
	jsonLogs := new(bytes.Buffer)
	slog.New(slog.NewJSONHandler(jsonLogs, nil)).Info("config", "key", config.SecretKey)
	asJSON, err := json.Marshal(config.SecretKey)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	for name, rendered := range map[string]string{
		"%v":       fmt.Sprintf("%v", config),
		"%+v":      fmt.Sprintf("%+v", config),
		"%#v":      fmt.Sprintf("%#v", config),
		"%s":       fmt.Sprintf("%s", config.SecretKey),
		"%q":       fmt.Sprintf("%q", config.SecretKey),
		"%x":       fmt.Sprintf("%x", config.SecretKey),
		"text log": logs.String(),
		"json log": jsonLogs.String(),
		"json":     string(asJSON),
		"Sprint":   fmt.Sprint(config.SecretKey),
	} {
		if strings.Contains(rendered, sampleSecret) {
			t.Errorf("%s printed the secret: %s", name, rendered)
		}
	}
}

func TestRegistryExposesTheEnvironmentAndSecretKeyFromTheConfig(t *testing.T) {
	registry, err := tango.BuildRegistry(tango.Config{Environment: "staging", SecretKey: tango.Secret(sampleSecret)})
	if err != nil {
		t.Fatalf("BuildRegistry: %v", err)
	}
	if registry.Environment() != "staging" || string(registry.SecretKey().Bytes()) != sampleSecret {
		t.Fatal("the registry does not carry the config's environment and secret key")
	}
}

func TestCheckPrintsTheTierItRead(t *testing.T) {
	cases := []struct {
		env  string
		want string
	}{
		{"production", "environment: production\n"},
		{"qa", "environment: qa (no deploy audit rules apply)\n"},
		{"prodution", "environment: prodution (no deploy audit rules apply)\n"},
		{"", ""},
	}
	for _, c := range cases {
		t.Run("env="+c.env, func(t *testing.T) {
			var out bytes.Buffer
			if err := tango.CheckTo(tango.Config{Environment: c.env, SecretKey: goodKey}, &out); err != nil {
				t.Fatalf("CheckTo: %v", err)
			}
			if out.String() != c.want {
				t.Fatalf("output = %q, want %q", out.String(), c.want)
			}
		})
	}
}

func TestCheckStillReturnsTheSameErrorsAsBefore(t *testing.T) {
	var out bytes.Buffer
	bad := tango.Config{InstalledApps: []tango.App{failingCheckApp{}}}
	if err := tango.CheckTo(bad, &out); err == nil || !strings.Contains(err.Error(), "tango check failed") {
		t.Fatalf("got %v, want the aggregated check failure", err)
	}
}

type failingCheckApp struct{}

func (failingCheckApp) Name() string                   { return "failing" }
func (failingCheckApp) Register(*tango.Registry) error { return nil }
func (failingCheckApp) Checks() []tango.AppCheck {
	return []tango.AppCheck{{Description: "always fails", Err: fmt.Errorf("nope")}}
}
