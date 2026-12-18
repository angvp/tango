package accounts_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/mail"
	"github.com/angvp/tango/mail/mailtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/tasks"
)

func taskRows(t *testing.T, site *mailSite) []tasks.TaskRecord {
	t.Helper()
	models := model.NewRegistry()
	if err := models.Register(tasks.TaskRecord{}); err != nil {
		t.Fatal(err)
	}
	meta, _ := models.Get("TaskRecord")
	var rows []tasks.TaskRecord
	if err := site.store.List(context.Background(), meta, db.Query{}, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func noBackoff(int) time.Duration { return 0 }

func TestAResetEmailAskedForBeforeARestartIsStillSentAfterIt(t *testing.T) {
	site := newTaskSite(t, &mailtest.Sender{}, false)
	site.createAccount("alice@example.com", true)
	if response := site.askForReset("alice@example.com"); response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}

	// Nothing runs yet, as in a process that died after the request.
	rows := taskRows(t, site)
	if len(rows) != 1 || rows[0].Kind != accounts.MailTaskKind {
		t.Fatalf("tasks = %+v, want one %s", rows, accounts.MailTaskKind)
	}
	if got := len(site.sender.Messages()); got != 0 {
		t.Fatalf("sent %d before the worker ran", got)
	}
	if got := len(site.tokens()); got != 0 {
		t.Fatalf("%d tokens issued before the worker ran, want none", got)
	}
	// The Task holds intent only: no token, no link, no message text.
	for _, secret := range []string{"token", "http", "example.com/accounts", "Hello", "Subject"} {
		if strings.Contains(strings.ToLower(rows[0].Payload), secret) {
			t.Errorf("payload %q holds %q", rows[0].Payload, secret)
		}
	}

	site.start()
	message := site.sent(1)[0]
	tokenIn(t, message, testBaseURL+"/accounts/password-reset/confirm/")
	deadline := time.Now().Add(5 * time.Second)
	for len(taskRows(t, site)) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the Task was not deleted after it was sent")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAVerificationEmailGoesThroughATaskThatHoldsNoAddress(t *testing.T) {
	site := newTaskSite(t, &mailtest.Sender{}, false)
	response := site.postForm("/accounts/register/", url.Values{"email": {"dora@example.com"}, "password": {"a long enough password"}})
	if response.Code != http.StatusSeeOther && response.Code != http.StatusFound {
		t.Fatalf("register status = %d: %s", response.Code, response.Body.String())
	}
	rows := taskRows(t, site)
	if len(rows) != 1 {
		t.Fatalf("tasks = %+v, want one", rows)
	}
	if strings.Contains(rows[0].Payload, "dora") || strings.Contains(rows[0].Payload, "token") {
		t.Errorf("payload %q holds the address or a token", rows[0].Payload)
	}
	site.start()
	message := site.sent(1)[0]
	if message.To != "dora@example.com" {
		t.Fatalf("sent to %q", message.To)
	}
	tokenIn(t, message, testBaseURL+"/accounts/verify/")
}

func TestTheCooldownHoldsWithTasksToo(t *testing.T) {
	site := newTaskSite(t, &mailtest.Sender{}, false)
	site.createAccount("alice@example.com", true)
	for range 3 {
		site.askForReset("alice@example.com")
	}
	if got := len(taskRows(t, site)); got != 1 {
		t.Fatalf("%d Tasks for one address inside its cooldown, want 1", got)
	}
	site.advance(6 * time.Minute)
	site.askForReset("alice@example.com")
	if got := len(taskRows(t, site)); got != 2 {
		t.Fatalf("%d Tasks after the cooldown, want 2", got)
	}
}

func TestEveryAddressTakesTheSamePathWithTasks(t *testing.T) {
	site := newTaskSite(t, &mailtest.Sender{}, false)
	site.createAccount("alice@example.com", true)
	site.askForReset("alice@example.com")
	site.askForReset("nobody@example.com", func(r *http.Request) { r.RemoteAddr = "192.0.2.9:1" })
	if got := len(taskRows(t, site)); got != 2 {
		t.Fatalf("%d Tasks, want one for the known and one for the unknown address", got)
	}
	site.start()
	site.sent(1) // only the account that exists gets mail
	time.Sleep(100 * time.Millisecond)
	if got := len(site.sender.Messages()); got != 1 {
		t.Fatalf("sent %d, want 1", got)
	}
}

// flakySender fails with temporary errors a number of times, then sends.
type flakySender struct {
	mu       sync.Mutex
	failures int
	inner    mailtest.Sender
}

type temporaryError struct{}

func (temporaryError) Error() string   { return "421 try again later" }
func (temporaryError) Temporary() bool { return true }

func (f *flakySender) Send(ctx context.Context, m mail.Message) error {
	f.mu.Lock()
	if f.failures > 0 {
		f.failures--
		f.mu.Unlock()
		return temporaryError{}
	}
	f.mu.Unlock()
	return f.inner.Send(ctx, m)
}

func TestATemporaryFailureIsRetriedAndTheEmailArrives(t *testing.T) {
	sender := &flakySender{failures: 2}
	site := newTaskSite(t, sender, true, accounts.WithTasks(tasks.Backoff(noBackoff)))
	site.createAccount("alice@example.com", true)
	site.askForReset("alice@example.com")
	deadline := time.Now().Add(5 * time.Second)
	for len(sender.inner.Messages()) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the email never arrived after temporary failures")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestARefusedEmailGoesToDeadLetterWithoutTheAddressOrToken(t *testing.T) {
	site := newTaskSite(t, echoingSender{}, true)
	site.createAccount("alice@example.com", true)
	site.askForReset("alice@example.com")

	var dead tasks.TaskRecord
	deadline := time.Now().Add(5 * time.Second)
	for {
		if rows := taskRows(t, site); len(rows) == 1 && !rows[0].DeadAt.IsZero() {
			dead = rows[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no dead-letter row: %+v", taskRows(t, site))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if dead.Attempts != 1 {
		t.Errorf("attempts = %d, want 1: a refusal is not retried", dead.Attempts)
	}
	for _, leak := range []string{"alice", "token=", "example.com/accounts"} {
		if strings.Contains(strings.ToLower(dead.LastError), leak) {
			t.Errorf("LastError %q leaks %q", dead.LastError, leak)
		}
	}
	logs := site.logs.byMessage(accounts.EventMailFailed)
	if len(logs) != 1 || logs[0].attrs["purpose"] != "password_reset" {
		t.Fatalf("mail_failed logs = %+v", logs)
	}
	for key, value := range logs[0].attrs {
		if strings.Contains(strings.ToLower(value), "alice") || strings.Contains(value, "token=") {
			t.Errorf("mail_failed %s = %q leaks the address or the link", key, value)
		}
	}
}

func TestWithTasksNeedsWithMail(t *testing.T) {
	store := newTestStore(t)
	registry := tango.NewRegistry()
	if err := registry.Register(accounts.New(store, accounts.WithTasks())); err != nil {
		t.Fatal(err)
	}
	err := registry.RunRegistration()
	if err == nil || !strings.Contains(err.Error(), "WithTasks needs WithMail") {
		t.Fatalf("RunRegistration = %v, want it to refuse WithTasks without WithMail", err)
	}
}

func TestWithoutWithTasksNoTaskKindIsRegistered(t *testing.T) {
	registry := tango.NewRegistry()
	store := newTestStore(t)
	err := registry.Register(accounts.New(store, accounts.WithMail(accounts.MailConfig{Sender: &mailtest.Sender{}, From: "a@example.com", BaseURL: testBaseURL})))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	if kinds := registry.TaskKinds(); len(kinds) != 0 {
		t.Fatalf("task kinds = %v, want none", kinds)
	}
}

func TestTheJSONFlowsLinkSurvivesTheTask(t *testing.T) {
	site := newTaskSite(t, &mailtest.Sender{}, true,
		accounts.WithJSON(accounts.JSONConfig{Auth: &fakeAuth{}, VerifyURL: testVerifyURL, ResetURL: testResetURL}))
	site.createAccount("alice@example.com", true)
	if got := site.postJSON(resetRequest, emailBody("alice@example.com")).Code; got != http.StatusAccepted {
		t.Fatalf("status %d", got)
	}
	message := site.sent(1)[0]
	if !strings.Contains(message.Text, "https://app.example.com/reset#token=") || strings.Contains(message.Text, "/accounts/password-reset/") {
		t.Fatalf("the reset mail links the wrong place:\n%s", message.Text)
	}
}
