# Agent Recipe: Outgoing Email

Use this when an app sends email, or tests code that does.

Canonical files: `mail/mail.go`, `mail/smtp.go`, `mail/writer.go`, and `mail/mailtest/mailtest.go`. Runnable proof: `examples/accounts-mail` (`WriterSender` in development, `mailtest.Sender` in its test).

## Rule
- To queue a message so it survives a restart and is retried (experimental), use `tasks.WithMail(sender)` and `tasks.EnqueueMail`, ideally inside `Store.InTx`; only mail without a secret, because the message is stored. See `tasks.md`.

- Depend on `mail.Sender` (`Send(ctx, mail.Message) error`), and construct the concrete sender in `main`.
- Production: `mail.SMTPSenderFromEnv()` reads `TANGO_SMTP_URL`, and returns `mail.ErrNotConfigured` when it's unset. Schemes:
  - `smtp://` requires STARTTLS;
  - `smtps://` is implicit TLS;
  - `smtp+insecure://` is plaintext, only to a loopback host, never with credentials, and only with an explicit port (`smtp+insecure://localhost:1025`).
- Development: choose `mail.WriterSender(os.Stdout)` explicitly. Never fall back to it automatically.
- A custom `Sender` must return promptly once `ctx` is done.
- Tests: use `&mailtest.Sender{}` and read `Messages()`; set `Err` to simulate a failing relay.
- `From` is application configuration, not an environment variable.
- HTML: set `Message.HTML` and keep `Text` (required with it). An inline image is an `Attachment` with a bare `ContentID`, referenced as `cid:ID`; a `ContentID` without `HTML` is refused. Escape HTML you build with `html/template`. One recipient per `Message`: loop to send to several.
- Attachments: `Attachment.Data` is a `[]byte` held in memory. By default all of a message's attachments may total 10 MiB raw (`mail.WithMaxAttachmentSize(n)` changes it; over it is `mail.ErrMessageTooLarge`), and base64 adds about a third on the wire. There are no streamed or file-path attachments.

Tiny shape:

```go
sender, err := mail.SMTPSenderFromEnv()
if err != nil {
	return err
}
err = sender.Send(ctx, mail.Message{From: from, To: to, Subject: "Hi", Text: "…"})
```

## Don't

- Do not build email links from `Request.Host`; use a configured base URL.
- Do not log message text, recipients, links or SMTP URLs.
- Do not call `Send` inside a request when its timing could reveal something, such as whether an account exists. Queue the work instead, as `accounts` does.
- Do not expect several recipients, `Cc`/`Bcc`, streamed attachments, HTML sanitising, retries or queueing from `mail`.
- Mail you render in a background worker needs the request's locale captured as a string and restored with `i18n.WithLocale`; `accounts` does this for its own emails (`examples/accounts-mail` shows them in Spanish).

## Check

- Invalid messages fail with `mail.ErrInvalidMessage`, attachments with `mail.ErrInvalidAttachment`, and oversized ones with `mail.ErrMessageTooLarge`.
- Read `docs/guides/mail.md`, and run `docs/agents/checklist.md`.
