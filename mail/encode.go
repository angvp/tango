package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
)

// encoded is a validated message: its wire format, with CRLF line endings,
// and the bare addresses its envelope uses. Every sender sends exactly
// these bytes.
type encoded struct {
	raw      []byte
	from, to string
}

// encode validates message and encodes it.
func encode(message Message, o options) (encoded, error) {
	from, err := parseAddress("From", message.From)
	if err != nil {
		return encoded{}, err
	}
	to, err := parseAddress("To", message.To)
	if err != nil {
		return encoded{}, err
	}
	if hasLineBreak(message.Subject) {
		return encoded{}, fmt.Errorf("%w: Subject contains a line break", ErrInvalidMessage)
	}
	attachments, err := checkAttachments(message.Attachments, o.maxAttachmentSize)
	if err != nil {
		return encoded{}, err
	}
	if err := checkBodies(message.Text, message.HTML, attachments); err != nil {
		return encoded{}, err
	}
	raw, err := serialize(message, from, to, attachments)
	if err != nil {
		return encoded{}, err
	}
	return encoded{raw: raw, from: from.Address, to: to.Address}, nil
}

// serialize writes a validated message in wire format. The tree is
// mixed[ alternative[ text, related[ html, inline... ] ], attachment... ],
// and each wrapper is left out when it would hold a single part.
func serialize(message Message, from, to *mail.Address, attachments []Attachment) ([]byte, error) {
	var inline, regular []Attachment
	for _, a := range attachments {
		if a.ContentID != "" {
			inline = append(inline, a)
		} else {
			regular = append(regular, a)
		}
	}
	body := textPart(textContentType, message.Text)
	if message.HTML != "" {
		html := textPart(htmlContentType, message.HTML)
		if len(inline) > 0 {
			related := []mimePart{html}
			for _, a := range inline {
				related = append(related, attachmentPart(a))
			}
			html = multipartOf("related", related)
		}
		body = multipartOf("alternative", []mimePart{body, html})
	}
	if len(regular) > 0 {
		parts := []mimePart{body}
		for _, a := range regular {
			parts = append(parts, attachmentPart(a))
		}
		body = multipartOf("mixed", parts)
	}

	var b bytes.Buffer
	header := func(name, value string) { fmt.Fprintf(&b, "%s: %s\r\n", name, value) }
	header("From", from.String())
	header("To", to.String())
	header("Subject", mime.QEncoding.Encode("utf-8", message.Subject))
	header("Date", time.Now().Format(time.RFC1123Z))
	header("Message-ID", messageID(from.Address))
	header("MIME-Version", "1.0")
	header("Content-Type", body.header.Get("Content-Type"))
	if cte := body.header.Get("Content-Transfer-Encoding"); cte != "" {
		header("Content-Transfer-Encoding", cte)
	}
	b.WriteString("\r\n")
	b.Write(body.body)
	return b.Bytes(), nil
}

// mimePart is one MIME entity: its headers and its encoded body.
type mimePart struct {
	header textproto.MIMEHeader
	body   []byte
}

func textPart(contentType, text string) mimePart {
	var body bytes.Buffer
	writeText(&body, text)
	return mimePart{textproto.MIMEHeader{
		"Content-Type":              {contentType},
		"Content-Transfer-Encoding": {"quoted-printable"},
	}, body.Bytes()}
}

func attachmentPart(a Attachment) mimePart {
	header := textproto.MIMEHeader{
		"Content-Type":              {a.ContentType},
		"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename})},
		"Content-Transfer-Encoding": {"base64"},
	}
	if a.ContentID != "" {
		header["Content-Disposition"] = []string{mime.FormatMediaType("inline", map[string]string{"filename": a.Filename})}
		header["Content-Id"] = []string{"<" + a.ContentID + ">"}
	}
	var body bytes.Buffer
	writeBase64(&body, a.Data)
	return mimePart{header, body.Bytes()}
}

// multipartOf wraps parts in a multipart entity of the given subtype. It
// writes only to an in-memory buffer, which can't fail.
func multipartOf(subtype string, parts []mimePart) mimePart {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, p := range parts {
		out, _ := w.CreatePart(p.header)
		_, _ = out.Write(p.body)
	}
	_ = w.Close()
	// Folded, so the long boundary doesn't push the line past 78 characters.
	return mimePart{textproto.MIMEHeader{
		"Content-Type": {"multipart/" + subtype + ";\r\n boundary=" + w.Boundary()},
	}, body.Bytes()}
}

const (
	textContentType = "text/plain; charset=utf-8"
	htmlContentType = "text/html; charset=utf-8"
)

// parseAddress parses one address for header field, refusing line breaks
// (header injection) and lists.
func parseAddress(field, raw string) (*mail.Address, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("%w: %s is empty", ErrInvalidMessage, field)
	}
	if hasLineBreak(raw) {
		return nil, fmt.Errorf("%w: %s contains a line break", ErrInvalidMessage, field)
	}
	address, err := mail.ParseAddress(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not one address", ErrInvalidMessage, field)
	}
	if hasLineBreak(address.Name) {
		return nil, fmt.Errorf("%w: %s's name contains a line break", ErrInvalidMessage, field)
	}
	return address, nil
}

// checkAttachments validates attachments against the size limit and
// returns them with their content types normalized.
func checkAttachments(attachments []Attachment, limit int64) ([]Attachment, error) {
	checked := make([]Attachment, 0, len(attachments))
	var total int64
	for _, a := range attachments {
		if a.Filename == "" || strings.ContainsFunc(a.Filename, isControl) {
			return nil, invalidAttachment("a filename is empty or contains a control character")
		}
		contentType := "application/octet-stream"
		if a.ContentType != "" {
			mediaType, params, err := mime.ParseMediaType(a.ContentType)
			if err != nil || strings.ContainsFunc(a.ContentType, isControl) {
				return nil, invalidAttachment("a content type is malformed")
			}
			contentType = mime.FormatMediaType(mediaType, params)
		}
		total += int64(len(a.Data))
		if total > limit {
			return nil, fmt.Errorf("%w: attachments exceed %d bytes", ErrMessageTooLarge, limit)
		}
		checked = append(checked, Attachment{Filename: a.Filename, ContentType: contentType, ContentID: a.ContentID, Data: a.Data})
	}
	return checked, nil
}

// checkBodies validates the HTML body and the inline images against each
// other: HTML needs a Text alternative, and an inline image needs HTML to
// refer to it. An attachment's ContentID is checked here too.
func checkBodies(text, html string, attachments []Attachment) error {
	if html != "" && strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: HTML needs a Text alternative", ErrInvalidMessage)
	}
	for _, a := range attachments {
		if a.ContentID == "" {
			continue
		}
		if html == "" {
			return invalidAttachment("an inline image needs an HTML body")
		}
		if strings.ContainsFunc(a.ContentID, func(r rune) bool { return isControl(r) || r == ' ' || r == '<' || r == '>' }) {
			return invalidAttachment("a ContentID contains a space, angle bracket or control character")
		}
	}
	return nil
}

func invalidAttachment(reason string) error {
	return fmt.Errorf("%w: %w: %s", ErrInvalidMessage, ErrInvalidAttachment, reason)
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

func hasLineBreak(s string) bool { return strings.ContainsAny(s, "\r\n") }

// writeText writes text quoted-printable, with CRLF line endings. It
// writes only to in-memory buffers, which can't fail.
func writeText(w io.Writer, text string) {
	qp := quotedprintable.NewWriter(w)
	_, _ = qp.Write([]byte(strings.ReplaceAll(text, "\r\n", "\n")))
	_ = qp.Close()
}

// base64LineLength is how many base64 characters each line carries, within
// RFC 2045's limit of 76.
const base64LineLength = 76

// writeBase64 writes data base64-encoded, in CRLF-terminated lines, to an
// in-memory buffer, which can't fail.
func writeBase64(w io.Writer, data []byte) {
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > base64LineLength {
		_, _ = io.WriteString(w, encoded[:base64LineLength]+"\r\n")
		encoded = encoded[base64LineLength:]
	}
	if encoded != "" {
		_, _ = io.WriteString(w, encoded+"\r\n")
	}
}

// messageID returns a unique Message-ID at the sender's domain.
func messageID(fromAddress string) string {
	random := make([]byte, 16)
	_, _ = rand.Read(random) // crypto/rand.Read never fails (Go 1.24+)
	domain := fromAddress[strings.LastIndexByte(fromAddress, '@')+1:]
	return "<" + hex.EncodeToString(random) + "@" + domain + ">"
}
