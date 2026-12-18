package websocket

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	ws "github.com/coder/websocket"
)

// ghost opens a WebSocket by hand and then never reads from it again, which
// is what a client that lost its network looks like to the server: nothing
// answers a ping and nothing closes the connection.
func ghost(t *testing.T, serverURL, path string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(serverURL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	request := "GET " + path + " HTTP/1.1\r\nHost: " + strings.TrimPrefix(serverURL, "http://") + "\r\n" +
		"Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err := conn.Write([]byte(request)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("handshake = %v, %v", resp, err)
	}
	return conn
}

func TestAConnectionThatStopsAnsweringPingsIsLeftWithinIntervalPlusTimeout(t *testing.T) {
	fc := &fakeCoordinator{}
	const interval, timeout = 100 * time.Millisecond, 60 * time.Millisecond
	server := serve(t, View(fc, alwaysAuth("alice"), fixedRoom("r1"), WithPing(interval, timeout)))

	ghost(t, server.URL, "/ws")
	waitForCondition(t, func() bool { return fc.joinCallCount() == 1 }, "the ghost never joined")
	start := time.Now()
	deadline := interval + timeout + 500*time.Millisecond
	for fc.leaveCallCount() == 0 {
		if time.Since(start) > deadline {
			t.Fatalf("a connection that answers no ping was still there after %s", deadline)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if took := time.Since(start); took < interval {
		t.Fatalf("left after %s, before the first ping was due", took)
	}
}

func TestAConnectionThatAnswersPingsStaysAndKeepsWorking(t *testing.T) {
	fc := &fakeCoordinator{}
	server := serve(t, View(fc, alwaysAuth("alice"), fixedRoom("r1"), WithPing(60*time.Millisecond, 40*time.Millisecond)))
	conn, _, err := ws.Dial(context.Background(), toWSURL(server.URL)+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	// The client's read loop is what answers pings.
	go func() {
		for {
			if _, _, err := conn.Read(context.Background()); err != nil {
				return
			}
		}
	}()
	time.Sleep(400 * time.Millisecond) // several pings
	if fc.leaveCallCount() != 0 {
		t.Fatal("a healthy connection was closed")
	}
	if err := conn.Write(context.Background(), ws.MessageText, []byte("hi")); err != nil {
		t.Fatalf("write after pings: %v", err)
	}
	waitForCondition(t, func() bool { return fc.dispatchCount() == 1 }, "a message sent between pings never arrived")
}

func TestWithoutPingAGhostIsNeverNoticed(t *testing.T) {
	fc := &fakeCoordinator{}
	server := serve(t, View(fc, alwaysAuth("alice"), fixedRoom("r1")))
	ghost(t, server.URL, "/ws")
	waitForCondition(t, func() bool { return fc.joinCallCount() == 1 }, "the ghost never joined")
	time.Sleep(500 * time.Millisecond)
	if fc.leaveCallCount() != 0 {
		t.Fatal("ping is meant to be off by default")
	}
}

func TestWithPingRefusesSettingsThatCannotWork(t *testing.T) {
	cases := []struct {
		name              string
		interval, timeout time.Duration
		panics            bool
	}{
		{"both zero is off", 0, 0, false},
		{"valid", time.Second, 500 * time.Millisecond, false},
		{"interval only", time.Second, 0, true},
		{"timeout only", 0, time.Second, true},
		{"negative interval", -time.Second, time.Millisecond, true},
		{"timeout equal to interval", time.Second, time.Second, true},
		{"timeout longer than interval", time.Second, 2 * time.Second, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				if got := recover() != nil; got != c.panics {
					t.Fatalf("panicked = %v, want %v", got, c.panics)
				}
			}()
			View(&fakeCoordinator{}, alwaysAuth("a"), fixedRoom("r"), WithPing(c.interval, c.timeout))
		})
	}
}
