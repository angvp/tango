# Guide: sending email with `mail`

`github.com/angvp/tango/mail` sends outgoing email: one message to one recipient: plain text, optionally with an HTML alternative, inline images and attachments. It's what [`accounts`](accounts.md#password-reset-and-email-verification) uses for password reset and email verification, and any app can use it directly.

```go
sender, err := mail.SMTPSenderFromEnv()
if err != nil {
	return err // mail.ErrNotConfigured when TANGO_SMTP_URL is unset
}
err = sender.Send(ctx, mail.Message{
	From:    "Shop <noreply@example.com>",
	To:      "alice@example.com",
	Subject: "Your invoice",
	Text:    "Your invoice is attached.\n",
	Attachments: []mail.Attachment{
		{Filename: "invoice.pdf", ContentType: "application/pdf", Data: pdf},
	},
})
```

## Senders

A `mail.Sender` has one method, `Send(ctx, Message) error`. It's synchronous and truthful: it returns `nil` only once the message has been handed on. It must also return promptly once `ctx` is done, because `accounts` relies on that to finish within its shutdown deadline. Three come with tanGO:

- `mail.NewSMTPSender(url)`, or `mail.SMTPSenderFromEnv()` reading `TANGO_SMTP_URL`: an SMTP server.
- `mail.WriterSender(w)`: writes each message to `w` in the exact wire format SMTP would send. For development.
- `mailtest.Sender` from `mail/mailtest`: records messages for your tests, and rejects invalid ones exactly as a real sender does.

A provider with an HTTP API is a `Sender` you write yourself. 

## SMTP

The URL's scheme decides how the connection is secured:

| URL | Security | Default port |
|---|---|---|
| `smtp://user:pass@smtp.example.com` | STARTTLS, required: a server that doesn't offer it is refused before any credentials are sent | 587 |
| `smtps://user:pass@smtp.example.com` | TLS from the first byte | 465 |
| `smtp+insecure://localhost:1025` | Plaintext. Only for `localhost` or a loopback IP, never with credentials, and only with an explicit port | none: required |

`smtp+insecure` is for local tools such as [Mailpit](https://mailpit.axllent.org/); give their port, since they differ (1025, 2525, …). There's no plaintext mode for a real server. Each message opens one connection, bounded by the context's deadline, or 30 seconds when it has none. Errors never contain the URL, the credentials, the recipient or the message: when the server refuses a command, the error names the stage and reply code but not the reply's text, which can echo what tanGO sent, and any other failure names only the server and the stage. `errors.Is` still matches a timeout or cancellation.

Put `From` in your code or config, not in `TANGO_SMTP_URL`.

## Development

Nothing falls back to printing mail when SMTP isn't configured; choose a sender explicitly:

```go
var sender mail.Sender
if smtp, err := mail.SMTPSenderFromEnv(); err == nil {
	sender = smtp
} else if errors.Is(err, mail.ErrNotConfigured) {
	sender = mail.WriterSender(os.Stdout) // development only
} else {
	return err
}
```

Messages carry live links, such as password-reset links, so don't use `WriterSender` in production.

## Validation

Every sender validates a message the same way before sending anything:

- `From` and `To` must each be one address that `net/mail` can parse, optionally with a display name.
- A line break in `From`, `To` or `Subject` is rejected, which closes header injection.
- Both fail with `mail.ErrInvalidMessage`.

## Attachments

- A message with attachments is sent as `multipart/mixed`: the text first, then each attachment base64-encoded.
- `Filename` is required, and must not contain control characters.
- An empty `ContentType` is sent as `application/octet-stream`, and empty `Data` is fine.
- A bad attachment fails with an error matching both `mail.ErrInvalidAttachment` and `mail.ErrInvalidMessage`.

By default a message's attachments may total 10 MiB of raw bytes; `mail.WithMaxAttachmentSize(n)` changes that, and over the limit is `mail.ErrMessageTooLarge`. Base64 makes attachments about a third larger on the wire. The limit bounds what is sent, not the memory your `Data` already uses.

## HTML and inline images

Set `HTML` next to `Text` and the message is sent as `multipart/alternative`, the text first and the HTML last. `Text` is required with `HTML`: clients that cannot show HTML and spam filters read it. An attachment with a `ContentID` is an inline image: the HTML refers to it as `<img src="cid:ID">`, and it travels in a `multipart/related` with the HTML. Attachments without a `ContentID` are wrapped around the whole in `multipart/mixed`.

```go
err := sender.Send(ctx, mail.Message{
	From: "tickets@example.com", To: buyer, Subject: "Your ticket",
	Text: "Your ticket QR code is attached.\n",
	HTML: `<p>Your ticket:</p><img src="cid:qr" alt="Ticket QR code">`,
	Attachments: []mail.Attachment{
		{Filename: "qr.png", ContentType: "image/png", ContentID: "qr", Data: qrPNG},
		{Filename: "ticket.pdf", ContentType: "application/pdf", Data: pdf},
	},
})
```

`ContentID` is bare: a space, angle bracket or control character in it, or a `ContentID` without `HTML`, fails with `mail.ErrInvalidAttachment`. The HTML is not sanitised; escape what you put in it with `html/template`. Header injection through the HTML body is not possible, because the body is encoded quoted-printable.

## Retrying a failed send

`mail.Temporary(err)` reports whether sending the same message again later can help:

| Failure | `Temporary` |
|---|---|
| A refused or dropped connection, a timeout | `true` |
| An SMTP `4xx` reply, such as `421` or `451` | `true` |
| An SMTP `5xx` reply, such as `550` or `554` | `false` |
| An invalid message, `ErrNotConfigured`, `nil`, any other error | `false` |

A network error from the standard library (`net.Error`) is judged by tanGO, whatever its own deprecated `Temporary` method says, and an `io.EOF` or `io.ErrUnexpectedEOF` in the chain counts as a dropped connection. Any other error with a `Temporary() bool` method decides for itself, found through wrapping, so a `Sender` of your own can classify its errors. A joined error is temporary only when every part is.

`Send` itself does not retry. A `Sender` of your own whose errors are not classified (no `Temporary() bool`, no `net.Error`) is never retried by durable tasks: its first failure goes to dead-letter. To have the send queued, kept across a restart and retried by that rule, use [durable tasks](tasks.md#mail-that-survives-a-restart) (experimental). A retry loop of your own looks like this:

```go
func sendWithRetry(ctx context.Context, sender mail.Sender, message mail.Message) error {
	wait := time.Second
	for attempt := 1; ; attempt++ {
		err := sender.Send(ctx, message)
		if err == nil || !mail.Temporary(err) || attempt == 4 {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		wait *= 2
	}
}
```

## One recipient per send

A `Message` still has one `To`. Sending to several people is a loop of `Send` calls, so each person sees only their own address, one failure does not hide the others, and you decide whether to retry. `Cc`, `Bcc` and a recipient list are not planned.

## Translated accounts emails

The verification and reset emails that [`accounts`](accounts.md#email-language) sends follow the language of the request that asked for them. Mail you send yourself is yours to render: call `i18n.T` with the context you captured when the request arrived (a background worker has no request, so keep the locale string and restore it with `i18n.WithLocale`).

## Not included

Streamed or file-path attachments, more than one recipient, DKIM signing, queueing and retries inside `Send` (durable tasks can queue and retry a send; see [retrying a failed send](#retrying-a-failed-send)), delivery receipts and bounce handling. `accounts` queues its own emails; a `Send` that fails returns the error, and nothing retries it. See [retrying a failed send](#retrying-a-failed-send).
