package tasks_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angvp/tango/mail"
	"github.com/angvp/tango/mail/mailtest"
	"github.com/angvp/tango/tasks"
)

// timeoutErr is a network timeout, which mail.Temporary says a retry can fix.
type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

var _ net.Error = timeoutErr{}

// flaky is a Sender that fails with errs in turn, then succeeds.
type flaky struct {
	mu   sync.Mutex
	errs []error
	sent []mail.Message
}

func (f *flaky) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return err
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *flaky) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.sent) }

var hello = mail.Message{From: "shop@example.com", To: "ana@example.com", Subject: "Hi", Text: "Hello Ana, your order shipped"}

func TestMailIsSentByTheWorker(t *testing.T) {
	store := migratedStore(t)
	sender := &mailtest.Sender{}
	if err := tasks.EnqueueMail(context.Background(), store, hello); err != nil {
		t.Fatalf("EnqueueMail: %v", err)
	}
	startApp(t, store, tasks.WithMail(sender))
	eventually(t, "the mail to be sent", func() bool { return len(sender.Messages()) == 1 && len(queued(t, store)) == 0 })
	if got := sender.Messages()[0]; got.To != hello.To || got.Text != hello.Text || got.Subject != hello.Subject {
		t.Fatalf("sent %+v, want %+v", got, hello)
	}
}

func TestMailRetriesWhatTemporaryAcceptsAndNothingElse(t *testing.T) {
	refused := errors.New("550 mailbox unavailable for ana@example.com")
	cases := map[string]struct {
		errs      []error
		wantSent  int
		wantAlive bool // the Task is still waiting, dead or not
		wantDead  bool
	}{
		"temporary then fine": {errs: []error{timeoutErr{}, timeoutErr{}}, wantSent: 1},
		"refused":             {errs: []error{refused}, wantDead: true, wantAlive: true},
		"unclassified":        {errs: []error{errors.New("boom")}, wantDead: true, wantAlive: true},
		"invalid message":     {errs: []error{mail.ErrInvalidMessage}, wantDead: true, wantAlive: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store := migratedStore(t)
			sender := &flaky{errs: tc.errs}
			if err := tasks.EnqueueMail(context.Background(), store, hello); err != nil {
				t.Fatalf("EnqueueMail: %v", err)
			}
			startApp(t, store, tasks.WithMail(sender, tasks.Backoff(func(int) time.Duration { return 0 })))
			if tc.wantDead {
				row := dead(t, store)
				if row.Attempts != 1 || sender.count() != 0 {
					t.Fatalf("attempts = %d, sent = %d; want one attempt and none sent", row.Attempts, sender.count())
				}
				for _, secret := range []string{"ana@example.com", "Hello Ana"} {
					if strings.Contains(row.LastError, secret) {
						t.Errorf("LastError %q repeats %q", row.LastError, secret)
					}
				}
				return
			}
			eventually(t, "the mail to be sent", func() bool { return sender.count() == tc.wantSent && len(queued(t, store)) == 0 })
		})
	}
}

func TestEnqueueMailRefusesWhatCannotBeStored(t *testing.T) {
	if err := tasks.EnqueueMail(context.Background(), nil, hello); err == nil {
		t.Fatal("nil store: want an error")
	}
}
