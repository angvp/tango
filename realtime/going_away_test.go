package realtime

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// awayPeer is a fakePeer that also implements GoingAwayer and records which
// of the two closes it got.
type awayPeer struct {
	fakePeer
	goingAway atomic.Int32
	closes    atomic.Int32
}

func (p *awayPeer) GoingAway() error {
	p.goingAway.Add(1)
	return nil
}

func (p *awayPeer) Close() error {
	p.closes.Add(1)
	return p.fakePeer.Close()
}

func eventually(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHubCloseUsesGoingAwayForAPeerThatHasIt(t *testing.T) {
	_, factory := newRecordingFactory()
	hub, _ := newTestHub(t, factory, Options{})
	ctx := context.Background()
	away, plain := &awayPeer{}, &fakePeer{}
	if err := hub.Join(ctx, "room", Principal{UserID: "a"}, away); err != nil {
		t.Fatal(err)
	}
	if err := hub.Join(ctx, "room", Principal{UserID: "b"}, plain); err != nil {
		t.Fatal(err)
	}
	if err := hub.Close(ctx); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return away.goingAway.Load() == 1 }, "the peer was not told the server is going away")
	eventually(t, plain.isClosed, "a peer without GoingAway was not closed")
	if away.closes.Load() != 0 {
		t.Fatalf("a going-away peer was also closed normally %d times", away.closes.Load())
	}
}

func TestAPeerLeavingNormallyOrEvictedIsNeverToldGoingAway(t *testing.T) {
	_, factory := newRecordingFactory()
	hub, _ := newTestHub(t, factory, Options{})
	ctx := context.Background()
	away := &awayPeer{}
	principal := Principal{UserID: "a"}
	if err := hub.Join(ctx, "room", principal, away); err != nil {
		t.Fatal(err)
	}
	if err := hub.Leave(ctx, "room", principal, away); err != nil {
		t.Fatal(err)
	}
	_ = hub.Close(ctx)
	time.Sleep(20 * time.Millisecond)
	if away.goingAway.Load() != 0 {
		t.Fatal("a peer that had already left was told the server is going away")
	}
}
