package mailredact_test

import (
	"testing"

	"github.com/angvp/tango/internal/mailredact"
	"github.com/angvp/tango/mail"
)

func TestTextHidesTheRecipientTheBodyItsLinesAndSecrets(t *testing.T) {
	message := mail.Message{To: "Ana@Example.com", Text: "Hello Ana\nhttps://x.test/reset?token=abc"}
	cases := map[string]struct{ in, want string }{
		"recipient, any case": {"rejected ana@example.com", "rejected [redacted]"},
		"a line of the body":  {"bad line https://x.test/reset?token=abc here", "bad line [redacted] here"},
		"the whole body":      {"echo " + message.Text, "echo [redacted]"},
		"a secret":            {"token s3cret failed", "token [redacted] failed"},
		"any case, after a letter whose lower case is longer": {"İ: rejected ana@example.com", "İ: rejected [redacted]"},
		"twice, with other letters around":                    {"éana@example.comİANA@EXAMPLE.COM", "é[redacted]İ[redacted]"},
		"broken text":                                         {"\xff ana@example.com \xff", "\xff [redacted] \xff"},
		"nothing to hide":                                     {"connection refused", "connection refused"},
	}
	for name, tc := range cases {
		if got := mailredact.Text(tc.in, message, "s3cret"); got != tc.want {
			t.Errorf("%s: Text(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
	}
}
