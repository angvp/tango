package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ws "github.com/coder/websocket"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/mail"
	"github.com/angvp/tango/mail/mailtest"
	"github.com/angvp/tango/migration"
	"github.com/angvp/tango/tasks"
	"github.com/angvp/tango/testdb"

	"realtime-chat/migrations"
)

// testWindows are short, so a notice is due in tens of milliseconds.
var testWindows = windows{Urgent: 60 * time.Millisecond, Digest: 250 * time.Millisecond}

// testApp is the real chat served over HTTP, with its worker running and a
// sender that records the mail.
type testApp struct {
	t       *testing.T
	base    string
	service *chatService
	sender  *mailtest.Sender
	token   func(user string) string
}

func newTestApp(t *testing.T, w windows) *testApp {
	t.Helper()
	sqlDB, dialect := testdb.Open(t)
	if err := migration.ApplyPending(context.Background(), sqlDB, dialect, migrations.Migrations); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	service, err := newChatService(db.NewStore(sqlDB, dialect), w)
	if err != nil {
		t.Fatal(err)
	}
	jwtService, err := newJWTService()
	if err != nil {
		t.Fatal(err)
	}
	hub, err := newChatHub(service)
	if err != nil {
		t.Fatal(err)
	}
	sender := &mailtest.Sender{}
	registry, err := buildRegistry(service, hub, jwtService, sender, tasks.PollInterval(10*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	// What ServeContext would run: the tasks worker and the hub's shutdown.
	lifecycles := registry.Lifecycles()
	for _, l := range lifecycles {
		if l.Start != nil {
			if err := l.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		for i := len(lifecycles) - 1; i >= 0; i-- {
			if lifecycles[i].Stop != nil {
				_ = lifecycles[i].Stop(context.Background())
			}
		}
	})
	app := &testApp{t: t, base: toWSURL(server.URL), service: service, sender: sender}
	app.token = func(user string) string {
		token, err := jwtService.Issue(user, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	for _, name := range []string{"alice", "bob", "carol"} {
		if err := service.addMember(context.Background(), name, name+"@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	return app
}

// join connects user to room and reads the welcome frame.
func (a *testApp) join(room, user string) *ws.Conn {
	a.t.Helper()
	conn, _, err := ws.Dial(context.Background(), a.base+"/rooms/"+room+"/ws?token="+a.token(user), nil)
	if err != nil {
		a.t.Fatalf("%s dial: %v", user, err)
	}
	a.t.Cleanup(func() { conn.CloseNow() })
	if got := readFrame(a.t, conn); !strings.HasPrefix(got.text, "welcome ") {
		a.t.Fatalf("first frame = %+v, want the welcome", got)
	}
	return conn
}

func (a *testApp) say(conn *ws.Conn, text string) {
	a.t.Helper()
	if err := conn.Write(context.Background(), ws.MessageBinary, []byte(text)); err != nil {
		a.t.Fatalf("write: %v", err)
	}
}

// leave closes conn and waits until alice, still in the room, is told.
func (a *testApp) leave(watcher, leaver *ws.Conn, name string) {
	a.t.Helper()
	_ = leaver.Close(ws.StatusNormalClosure, "")
	for {
		if got := readFrame(a.t, watcher); got.text == name+" left" {
			return
		}
	}
}

// stored waits until the room has kept n messages. A say is a write on its
// own connection, so without this a later join can be handled first and the
// joiner would receive the message live instead of catching up with it.
func (a *testApp) stored(room string, n int64) {
	a.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		last, err := a.service.latest(ctx, room)
		cancel()
		if err != nil {
			a.t.Fatalf("latest: %v", err)
		}
		if last >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.t.Fatalf("the room never kept message %d", n)
}

// mailTo waits for n mails to address and returns them.
func (a *testApp) mailTo(address string, n int) []mail.Message {
	a.t.Helper()
	var got []mail.Message
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got = got[:0]
		for _, m := range a.sender.Messages() {
			if m.To == address {
				got = append(got, m)
			}
		}
		if len(got) >= n {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(got) != n {
		a.t.Fatalf("%d mails to %s, want %d: %+v", len(got), address, n, a.sender.Messages())
	}
	return got
}

// quiet waits long enough for every window to pass, then reports the mails
// sent to address.
func (a *testApp) quiet(address string) int {
	time.Sleep(4 * testWindows.Digest)
	count := 0
	for _, m := range a.sender.Messages() {
		if m.To == address {
			count++
		}
	}
	return count
}

// absentBob has joined room "r" and left it, with alice still there.
func (a *testApp) absentBob() *ws.Conn {
	a.t.Helper()
	alice := a.join("r", "alice")
	bob := a.join("r", "bob")
	if got := readFrame(a.t, alice); got.text != "bob joined" {
		a.t.Fatalf("alice saw %+v", got)
	}
	a.leave(alice, bob, "bob")
	return alice
}

func TestAMentionMailsAnAbsentMember(t *testing.T) {
	app := newTestApp(t, testWindows)
	alice := app.absentBob()
	app.say(alice, "hey @bob, look at this")

	mails := app.mailTo("bob@example.com", 1)
	if !strings.Contains(mails[0].Text, "alice: hey @bob, look at this") || !strings.Contains(mails[0].Subject, "for you") {
		t.Fatalf("mail = %+v", mails[0])
	}
	if got := app.quiet("alice@example.com"); got != 0 {
		t.Fatalf("the sender was mailed %d times", got)
	}
}

func TestADirectMessageMailsAPersonWhoNeverJoined(t *testing.T) {
	app := newTestApp(t, testWindows)
	alice := app.join("dm:alice:bob", "alice")
	app.say(alice, "are you there?")

	mails := app.mailTo("bob@example.com", 1)
	if !strings.Contains(mails[0].Text, "alice: are you there?") || !strings.Contains(mails[0].Subject, "for you") {
		t.Fatalf("mail = %+v", mails[0])
	}
}

func TestRoomMessagesToAnAbsentMemberAreOneDigest(t *testing.T) {
	app := newTestApp(t, testWindows)
	alice := app.absentBob()
	for _, text := range []string{"one", "two", "three"} {
		app.say(alice, text)
	}
	mails := app.mailTo("bob@example.com", 1)
	for _, line := range []string{"alice: one", "alice: two", "alice: three"} {
		if !strings.Contains(mails[0].Text, line) {
			t.Errorf("the digest lacks %q:\n%s", line, mails[0].Text)
		}
	}
	if strings.Contains(mails[0].Subject, "for you") {
		t.Errorf("a digest is not urgent: %q", mails[0].Subject)
	}
	if got := app.quiet("bob@example.com"); got != 1 {
		t.Fatalf("%d mails after the digest, want just the one", got)
	}
}

func TestNothingIsSentForWhatWasReadLive(t *testing.T) {
	app := newTestApp(t, testWindows)
	alice := app.join("r", "alice")
	bob := app.join("r", "bob")
	if got := readFrame(t, alice); got.text != "bob joined" {
		t.Fatalf("alice saw %+v", got)
	}
	app.say(alice, "hello @bob")
	if got := readFrame(t, bob); got.text != "alice: hello @bob" {
		t.Fatalf("bob saw %+v", got)
	}
	if got := app.quiet("bob@example.com"); got != 0 {
		t.Fatalf("bob was mailed %d times for a message he read", got)
	}
}

func TestNothingIsSentForWhatWasReadByJoiningBeforeTheNoticeIsDue(t *testing.T) {
	app := newTestApp(t, testWindows)
	alice := app.absentBob()
	app.say(alice, "anyone?")
	app.join("r", "bob") // catching up with the room reads it
	if got := app.quiet("bob@example.com"); got != 0 {
		t.Fatalf("bob was mailed %d times for what he caught up with", got)
	}
}

func TestALaterMessageIsNotMailedWithTheBacklog(t *testing.T) {
	app := newTestApp(t, testWindows)
	alice := app.absentBob()
	app.say(alice, "first")
	app.mailTo("bob@example.com", 1)
	app.say(alice, "second")

	mails := app.mailTo("bob@example.com", 2)
	if strings.Contains(mails[1].Text, "first") || !strings.Contains(mails[1].Text, "alice: second") {
		t.Fatalf("the second mail repeats the first:\n%s", mails[1].Text)
	}
}

func TestAMentionAfterAPendingDigestIsNotDelayedAndNothingIsMailedTwice(t *testing.T) {
	app := newTestApp(t, windows{Urgent: 60 * time.Millisecond, Digest: 600 * time.Millisecond})
	alice := app.absentBob()
	app.say(alice, "plain news")
	app.say(alice, "@bob this one is for you")

	start := time.Now()
	mails := app.mailTo("bob@example.com", 1)
	if took := time.Since(start); took > 400*time.Millisecond {
		t.Fatalf("the urgent mail waited %s behind the digest", took)
	}
	if !strings.Contains(mails[0].Text, "plain news") || !strings.Contains(mails[0].Text, "this one is for you") {
		t.Fatalf("the urgent mail should carry both:\n%s", mails[0].Text)
	}
	// The digest comes due and finds nothing left to say.
	time.Sleep(900 * time.Millisecond)
	if got := len(app.mailTo("bob@example.com", 1)); got != 1 {
		t.Fatalf("%d mails", got)
	}
}

func TestWhatWasReadLiveIsNotMailedWhenAnEarlierNoticeComesDue(t *testing.T) {
	app := newTestApp(t, windows{Urgent: 60 * time.Millisecond, Digest: 700 * time.Millisecond})
	alice := app.absentBob()
	app.say(alice, "said while bob was away") // a notice for bob is now waiting
	app.stored("r", 1)                        // the room has handled it before bob arrives
	bob := app.join("r", "bob")               // catching up reads that message
	app.say(alice, "said while bob watched")  // read live: the marker must move
	if got := readFrame(t, bob); got.text != "alice: said while bob watched" {
		t.Fatalf("bob saw %+v", got)
	}
	app.leave(alice, bob, "bob")
	// The waiting notice comes due after bob has read everything.
	if got := app.quiet("bob@example.com"); got != 0 {
		t.Fatalf("bob was mailed %d times for what he had read", got)
	}
}
