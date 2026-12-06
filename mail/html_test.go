package mail_test

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"testing"

	tangomail "github.com/angvp/tango/mail"
)

// node is one MIME entity with its decoded body, or its children when it is
// multipart.
type node struct {
	mediaType string
	headers   map[string]string
	data      string
	children  []node
}

func parseNode(t *testing.T, header func(string) string, body io.Reader, encoding string) node {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(header("Content-Type"))
	if err != nil {
		t.Fatalf("Content-Type %q: %v", header("Content-Type"), err)
	}
	n := node{mediaType: mediaType, headers: map[string]string{
		"Content-ID": header("Content-ID"), "Content-Disposition": header("Content-Disposition"),
	}}
	if strings.HasPrefix(mediaType, "multipart/") {
		reader := multipart.NewReader(body, params["boundary"])
		for {
			p, err := reader.NextRawPart()
			if err == io.EOF {
				return n
			}
			if err != nil {
				t.Fatal(err)
			}
			n.children = append(n.children, parseNode(t, p.Header.Get, p, p.Header.Get("Content-Transfer-Encoding")))
		}
	}
	data, err := io.ReadAll(decode(t, body, encoding))
	if err != nil {
		t.Fatal(err)
	}
	n.data = strings.ReplaceAll(string(data), "\r\n", "\n")
	return n
}

func parseMessage(t *testing.T, raw []byte) node {
	t.Helper()
	msg := readMessage(t, raw)
	return parseNode(t, msg.Header.Get, msg.Body, msg.Header.Get("Content-Transfer-Encoding"))
}

func htmlMessage() tangomail.Message {
	return tangomail.Message{
		From: "noreply@example.com", To: "alice@example.com", Subject: "Your ticket",
		Text: "Your ticket is attached.\n", HTML: "<p>Your <b>ticket</b> — ñ</p>\n",
	}
}

func TestHTMLIsSentAsAlternativeAfterTheText(t *testing.T) {
	raw, err := send(t, htmlMessage())
	if err != nil {
		t.Fatal(err)
	}
	root := parseMessage(t, raw)
	if root.mediaType != "multipart/alternative" || len(root.children) != 2 {
		t.Fatalf("root = %s with %d parts", root.mediaType, len(root.children))
	}
	if root.children[0].mediaType != "text/plain" || root.children[0].data != "Your ticket is attached.\n" {
		t.Errorf("first part = %+v, want the text", root.children[0])
	}
	if root.children[1].mediaType != "text/html" || root.children[1].data != "<p>Your <b>ticket</b> — ñ</p>\n" {
		t.Errorf("last part = %+v, want the HTML", root.children[1])
	}
}

func TestHTMLWithAttachmentsIsMixedAroundAlternative(t *testing.T) {
	m := htmlMessage()
	m.Attachments = []tangomail.Attachment{{Filename: "ticket.pdf", ContentType: "application/pdf", Data: []byte("%PDF")}}
	raw, err := send(t, m)
	if err != nil {
		t.Fatal(err)
	}
	root := parseNode(t, readMessage(t, raw).Header.Get, readMessage(t, raw).Body, "")
	if root.mediaType != "multipart/mixed" || len(root.children) != 2 || root.children[0].mediaType != "multipart/alternative" {
		t.Fatalf("tree = %+v", root)
	}
	if root.children[1].data != "%PDF" || !strings.Contains(root.children[1].headers["Content-Disposition"], "attachment") {
		t.Errorf("attachment = %+v", root.children[1])
	}
}

func TestInlineImageIsRelatedToTheHTML(t *testing.T) {
	m := htmlMessage()
	m.HTML = `<p><img src="cid:qr1"></p>`
	m.Attachments = []tangomail.Attachment{{Filename: "qr.png", ContentType: "image/png", ContentID: "qr1", Data: []byte{0x89, 'P', 'N', 'G'}}}
	raw, err := send(t, m)
	if err != nil {
		t.Fatal(err)
	}
	root := parseMessage(t, raw)
	if root.mediaType != "multipart/alternative" || len(root.children) != 2 {
		t.Fatalf("root = %+v, want alternative with no mixed wrapper when every attachment is inline", root)
	}
	related := root.children[1]
	if related.mediaType != "multipart/related" || len(related.children) != 2 || related.children[0].mediaType != "text/html" {
		t.Fatalf("related = %+v", related)
	}
	image := related.children[1]
	if image.headers["Content-ID"] != "<qr1>" || !strings.HasPrefix(image.headers["Content-Disposition"], "inline") || image.data != "\x89PNG" {
		t.Errorf("image = %+v", image)
	}
}

func TestHTMLNeedsATextAlternative(t *testing.T) {
	m := htmlMessage()
	m.Text = ""
	if _, err := send(t, m); !errors.Is(err, tangomail.ErrInvalidMessage) {
		t.Errorf("err = %v, want ErrInvalidMessage", err)
	}
}

func TestInvalidContentIDsAreRefused(t *testing.T) {
	for _, id := range []string{"a b", "a\r\nBcc: x@example.com", "<a>", "a>b", "a\x00"} {
		m := htmlMessage()
		m.Attachments = []tangomail.Attachment{{Filename: "qr.png", ContentType: "image/png", ContentID: id, Data: []byte("x")}}
		if _, err := send(t, m); !errors.Is(err, tangomail.ErrInvalidAttachment) {
			t.Errorf("ContentID %q: err = %v, want ErrInvalidAttachment", id, err)
		}
	}
}

func TestAnInlineImageWithoutHTMLIsRefused(t *testing.T) {
	m := htmlMessage()
	m.HTML = ""
	m.Attachments = []tangomail.Attachment{{Filename: "qr.png", ContentID: "qr1", Data: []byte("x")}}
	if _, err := send(t, m); !errors.Is(err, tangomail.ErrInvalidAttachment) {
		t.Errorf("err = %v, want ErrInvalidAttachment", err)
	}
}

func TestHTMLBodyCannotInjectHeaders(t *testing.T) {
	m := htmlMessage()
	m.HTML = "<p>x</p>\r\nBcc: evil@example.com\r\n"
	raw, err := send(t, m)
	if err != nil {
		t.Fatal(err)
	}
	if got := readMessage(t, raw).Header.Get("Bcc"); got != "" {
		t.Errorf("Bcc header = %q, want none", got)
	}
}

func decode(t *testing.T, r io.Reader, encoding string) io.Reader {
	t.Helper()
	switch encoding {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		return qpReader(r)
	}
	t.Fatalf("part encoding = %q", encoding)
	return nil
}
