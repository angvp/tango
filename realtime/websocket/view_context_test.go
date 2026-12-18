package websocket

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	ws "github.com/coder/websocket"

	"github.com/angvp/tango"
	"github.com/angvp/tango/realtime"
)

// serve mounts view at /ws and /rooms/{id}/ws on a real server.
func serve(t *testing.T, view tango.View) *httptest.Server {
	t.Helper()
	app := tango.NewApp("ws-test", func(registry *tango.Registry) error {
		return registry.Routes().Include("/", tango.URLs{
			tango.Path(http.MethodGet, "/ws", view),
			tango.Path(http.MethodGet, "/rooms/{id}/ws", view),
		})
	})
	registry, err := tango.BuildRegistry(tango.Config{InstalledApps: []tango.App{app}})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func TestViewContextAuthenticatesWithTheRequestContext(t *testing.T) {
	fc := &fakeCoordinator{}
	var sawParam string
	view := ViewContext(fc, func(ctx *tango.Context) (realtime.Principal, error) {
		sawParam = ctx.Param("id")
		if ctx.Request().Header.Get("X-Session") != "good" {
			return realtime.Principal{}, errors.New("no session")
		}
		return realtime.Principal{UserID: "alice"}, nil
	}, func(ctx *tango.Context) (string, error) { return ctx.Param("id"), nil })
	server := serve(t, view)

	conn, _, err := ws.Dial(context.Background(), toWSURL(server.URL)+"/rooms/r1/ws", &ws.DialOptions{HTTPHeader: http.Header{"X-Session": {"good"}}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseNow()
	waitForCondition(t, func() bool { return fc.joinCallCount() == 1 }, "the authenticated socket never joined")
	if sawParam != "r1" {
		t.Fatalf("authenticate saw the route param %q, want r1", sawParam)
	}
}

func TestViewContextRejectsWithA401BeforeAnyUpgrade(t *testing.T) {
	fc := &fakeCoordinator{}
	view := ViewContext(fc, func(*tango.Context) (realtime.Principal, error) {
		return realtime.Principal{}, errors.New("no session")
	}, fixedRoom("r1"))
	server := serve(t, view)

	_, resp, err := ws.Dial(context.Background(), toWSURL(server.URL)+"/ws", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("dial = %v, %v; want a 401", resp, err)
	}
	if fc.joinCallCount() != 0 {
		t.Fatal("a rejected socket joined a room")
	}
}

func TestViewIsStillTheSameAsViewContextOverARequest(t *testing.T) {
	fc := &fakeCoordinator{}
	server := serve(t, View(fc, alwaysAuth("alice"), fixedRoom("r1")))
	conn, _, err := ws.Dial(context.Background(), toWSURL(server.URL)+"/ws", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseNow()
	waitForCondition(t, func() bool { return fc.joinCallCount() == 1 }, "View no longer joins")
}
