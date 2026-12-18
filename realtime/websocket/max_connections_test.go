package websocket

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	ws "github.com/coder/websocket"

	"github.com/angvp/tango"
	"github.com/angvp/tango/realtime"
)

func dialOK(t *testing.T, url string) *ws.Conn {
	t.Helper()
	conn, _, err := ws.Dial(context.Background(), url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func TestTheConnectionOverTheCapIsRefusedWith503AndRetryAfter(t *testing.T) {
	fc := &fakeCoordinator{}
	server := serve(t, View(fc, alwaysAuth("alice"), fixedRoom("r1"), WithMaxConnections(2)))
	url := toWSURL(server.URL) + "/ws"

	first := dialOK(t, url)
	dialOK(t, url)
	waitForCondition(t, func() bool { return fc.joinCallCount() == 2 }, "two connections never joined")

	_, resp, err := ws.Dial(context.Background(), url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("third dial = %v, %v; want 503", resp, err)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("the refusal has no Retry-After")
	}
	if fc.joinCallCount() != 2 {
		t.Fatal("a refused connection joined")
	}

	// One ends: the slot is free again.
	_ = first.Close(ws.StatusNormalClosure, "")
	waitForCondition(t, func() bool { return fc.leaveCallCount() == 1 }, "the first connection never left")
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, _, err := ws.Dial(context.Background(), url, nil)
		if err == nil {
			conn.CloseNow()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the slot was never freed: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAFailedJoinFreesItsSlot(t *testing.T) {
	fc := &fakeCoordinator{joinErr: errors.New("join refused")}
	server := serve(t, View(fc, alwaysAuth("alice"), fixedRoom("r1"), WithMaxConnections(1)))
	url := toWSURL(server.URL) + "/ws"
	for i := 0; i < 5; i++ {
		conn, _, err := ws.Dial(context.Background(), url, nil)
		if err != nil {
			t.Fatalf("dial %d after failed joins: %v (a slot leaked)", i, err)
		}
		conn.CloseNow()
		waitForCondition(t, func() bool { return fc.joinCallCount() == i+1 }, "join not attempted")
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAnUnauthenticatedVisitorGets401EvenWhenTheViewIsFull(t *testing.T) {
	fc := &fakeCoordinator{}
	var allow atomic.Bool
	allow.Store(true)
	view := ViewContext(fc, func(*tango.Context) (realtime.Principal, error) {
		if !allow.Load() {
			return realtime.Principal{}, errors.New("no")
		}
		return realtime.Principal{UserID: "alice"}, nil
	}, fixedRoom("r1"), WithMaxConnections(1))
	server := serve(t, view)
	url := toWSURL(server.URL) + "/ws"
	dialOK(t, url)
	waitForCondition(t, func() bool { return fc.joinCallCount() == 1 }, "never joined")
	allow.Store(false)
	_, resp, err := ws.Dial(context.Background(), url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("dial = %v, %v; want 401", resp, err)
	}
}

func TestZeroMeansNoCapAndNegativeIsRefused(t *testing.T) {
	fc := &fakeCoordinator{}
	server := serve(t, View(fc, alwaysAuth("alice"), fixedRoom("r1"), WithMaxConnections(0)))
	for i := 0; i < 5; i++ {
		dialOK(t, toWSURL(server.URL)+"/ws")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a negative cap was accepted")
		}
	}()
	View(fc, alwaysAuth("alice"), fixedRoom("r1"), WithMaxConnections(-1))
}
