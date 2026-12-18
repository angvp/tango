package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/angvp/tango"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/observabilitysafe"
	tangomail "github.com/angvp/tango/mail"
	"github.com/angvp/tango/tasks"
)

// MailTaskKind is the name of the kind of Task that sends the emails of
// password reset and email verification when WithTasks is on.
const MailTaskKind = "accounts.mail"

// WithTasks keeps the emails of password reset and email verification in
// the host's database and sends them from the worker tasks.New installs,
// instead of from accounts' in-memory outbox. A restart or a crash then
// loses no email, a full queue drops none, and a send that fails the way
// mail.Temporary calls temporary is retried with backoff; any other failure
// goes to dead-letter. It needs WithMail, and tasks.New in InstalledApps;
// tango check fails without the second. Experimental.
//
// A Task holds what was asked and never a secret: the purpose, the address
// or the account, the locale and which flow built the link. The token is
// issued, and the link built, when the worker runs the Task, so each
// attempt issues its own token; one that was never sent stays valid until
// it expires. The per-address cooldown stays in memory, so it is per
// process. Without WithTasks nothing changes.
//
// opts adjust the kind of Task, as tasks.Define takes them: Timeout,
// MaxAttempts and Backoff.
func WithTasks(opts ...tasks.KindOption) Option {
	return func(c *accountsConfig) { c.tasks, c.taskOptions = true, opts }
}

// mailRequest is one email asked for, as plain data a Task can store.
type mailRequest struct {
	Purpose TokenPurpose `json:"purpose"`
	// Email is the address a reset was asked for; AccountID is the account a
	// verification is for. One of the two is set, by purpose.
	Email     string   `json:"email,omitempty"`
	AccountID int64    `json:"account_id,omitempty"`
	Flow      linkFlow `json:"flow"`
	// Locale is the locale of the request, "" for English.
	Locale string `json:"locale,omitempty"`
}

// enqueue hands job to whatever sends the email and reports whether it
// accepted it. A Task that cannot be stored is logged and reports false,
// like a full outbox.
func (m *mailer) enqueue(ctx context.Context, job outboxJob) bool {
	if m.outbox != nil {
		return m.outbox.enqueue(ctx, job)
	}
	request := job.request
	request.Locale = job.locale
	if err := mailKind.Enqueue(ctx, m.store, request); err != nil {
		m.logFailure(ctx, EventMailFailed, job.purpose, "queueing the email failed")
		return false
	}
	return true
}

// mailKind is only enqueued through; mailTaskKind is what runs.
var mailKind = tasks.Define[mailRequest](MailTaskKind, nil)

func (m *mailer) mailTaskKind() tango.TaskKind {
	return tasks.Define(MailTaskKind, m.runMailTask, m.cfg.taskOptions...)
}

// runMailTask prepares and sends one email, as the outbox does, but lets
// the worker retry what can be retried.
func (m *mailer) runMailTask(ctx context.Context, request mailRequest) error {
	link, err := m.linkFor(request.Flow, request.Purpose)
	if err != nil {
		return tasks.Permanent(err)
	}
	if request.Locale != "" {
		ctx = i18n.WithLocale(ctx, request.Locale)
	}
	var (
		d  delivery
		ok bool
	)
	switch request.Purpose {
	case PurposePasswordReset:
		d, ok, err = m.prepareReset(ctx, request.Email, link)
	case PurposeEmailVerification:
		d, ok, err = m.prepareVerification(ctx, request.AccountID, link)
	default:
		return tasks.Permanent(fmt.Errorf("accounts: no email for purpose %q", request.Purpose))
	}
	if err != nil {
		// What a failed lookup says could carry anything it touched.
		m.logFailure(ctx, EventMailFailed, request.Purpose, fmt.Sprintf("preparing the email failed (%T)", err))
		return fmt.Errorf("preparing the email failed (%T)", err)
	}
	if !ok {
		return nil
	}
	if err := m.cfg.mail.Sender.Send(ctx, d.message); err != nil {
		text := redact(err.Error(), d)
		m.logFailure(ctx, EventMailFailed, request.Purpose, text)
		failure := errors.New(text)
		if tangomail.Temporary(err) {
			return failure
		}
		return tasks.Permanent(failure)
	}
	return nil
}

func (m *mailer) logFailure(ctx context.Context, event string, purpose TokenPurpose, text string) {
	logger := m.cfg.mail.Logger
	if logger == nil {
		logger = slog.Default()
	}
	observabilitysafe.Call(func() {
		logger.LogAttrs(ctx, slog.LevelError, event, slog.String("purpose", string(purpose)), slog.String("error", text))
	})
}
