package tango_test

import (
	"strings"
	"testing"

	"github.com/angvp/tango"
)

func TestSecurityHeadersRendersFrameSrcAfterConnectSrc(t *testing.T) {
	policy := tango.StrictCSP()
	policy.ConnectSrc = []tango.Source{tango.Self()}
	policy.FrameSrc = []tango.Source{tango.Host("https://challenges.cloudflare.com")}
	response := serveThroughSecurityHeaders(t, tango.SecurityHeaders(tango.WithContentSecurityPolicy(policy)))

	got := response.Header().Get("Content-Security-Policy")
	if !strings.Contains(got, "connect-src 'self'; frame-src https://challenges.cloudflare.com; form-action 'self'") {
		t.Fatalf("Content-Security-Policy = %q, want frame-src between connect-src and form-action", got)
	}
}

func TestStrictCSPHasNoFrameSrc(t *testing.T) {
	if len(tango.StrictCSP().FrameSrc) != 0 {
		t.Fatal("StrictCSP sets FrameSrc, want it empty so existing headers do not move")
	}
	response := serveThroughSecurityHeaders(t, tango.SecurityHeaders())
	if got := response.Header().Get("Content-Security-Policy"); strings.Contains(got, "frame-src") {
		t.Fatalf("baseline policy %q contains frame-src", got)
	}
}

func TestFrameSrcAloneBesideTheBaselineIsAccepted(t *testing.T) {
	policy := tango.StrictCSP()
	policy.FrameSrc = []tango.Source{tango.Self()}
	response := serveThroughSecurityHeaders(t, tango.SecurityHeaders(tango.WithContentSecurityPolicy(policy)))
	if got := response.Header().Get("Content-Security-Policy"); !strings.Contains(got, "frame-src 'self'") || !strings.Contains(got, "default-src 'self'") {
		t.Fatalf("Content-Security-Policy = %q, want the baseline plus frame-src 'self'", got)
	}
}

func TestFrameSrcRefusesUnsafeInlineStyle(t *testing.T) {
	defer func() {
		got, _ := recover().(string)
		if got != "tango: UnsafeInlineStyle is valid only in style-src, not in frame-src" {
			t.Fatalf("panic = %q", got)
		}
	}()
	tango.WithContentSecurityPolicy(tango.CSP{FrameSrc: []tango.Source{tango.UnsafeInlineStyle()}})
}

func TestFrameSrcIsCopiedNotAliased(t *testing.T) {
	sources := []tango.Source{tango.Host("https://a.example")}
	policy := tango.CSP{FrameSrc: sources}
	middleware := tango.SecurityHeaders(tango.WithContentSecurityPolicy(policy))
	sources[0] = tango.Host("https://evil.example")
	response := serveThroughSecurityHeaders(t, middleware)
	if got := response.Header().Get("Content-Security-Policy"); !strings.Contains(got, "https://a.example") || strings.Contains(got, "evil") {
		t.Fatalf("Content-Security-Policy = %q, want the sources as given", got)
	}
}
