package tasks

import (
	"context"
	"errors"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/mailredact"
	"github.com/angvp/tango/mail"
)

// MailKind is the name of the kind that sends one mail.Message.
const MailKind = "tango.mail.send"

// mailKind enqueues without sending: only WithMail gives it a handler.
var mailKind = Define[mail.Message](MailKind, nil)

// EnqueueMail stores a Task that sends message, by the Sender given to
// WithMail in the process that runs Tasks. The message is stored as it is,
// body included: do not put a token or a one-time link in it, which
// belongs in a kind whose handler makes it when it runs. Given the Store of
// an InTx callback, the mail is queued only if that transaction commits.
func EnqueueMail(ctx context.Context, store *db.Store, message mail.Message, opts ...EnqueueOption) error {
	return mailKind.Enqueue(ctx, store, message, opts...)
}

// WithMail makes the application send the mail EnqueueMail stores, through
// sender. A send that fails in a way mail.Temporary says a retry can fix is
// retried; any other failure (a refusal, an invalid message, an error the
// Sender did not classify) sends the Task to dead-letter at once. opts adjust
// the kind, such as Timeout or MaxAttempts.
func WithMail(sender mail.Sender, opts ...KindOption) Option {
	return func(w *worker) { w.mail = sender; w.mailOptions = opts }
}

// sendMail is the handler of MailKind.
func sendMail(sender mail.Sender) func(context.Context, mail.Message) error {
	return func(ctx context.Context, message mail.Message) error {
		err := sender.Send(ctx, message)
		if err == nil {
			return nil
		}
		// A Sender's error may echo the recipient or the body, and it is
		// stored with the Task and logged.
		redacted := errors.New(mailredact.Text(err.Error(), message))
		if mail.Temporary(err) {
			return redacted
		}
		return Permanent(redacted)
	}
}
