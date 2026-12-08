package mail_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	tangomail "github.com/angvp/tango/mail"
)

func TestSMTPReplyCodesDecideTemporary(t *testing.T) {
	tests := []struct {
		failOn, code string
		want         bool
	}{
		{"RCPT", "421", true},
		{"RCPT", "451", true},
		{"DATA", "452", true},
		{"RCPT", "550", false},
		{"DATA", "554", false},
	}
	for _, tt := range tests {
		t.Run(tt.failOn+" "+tt.code, func(t *testing.T) {
			server := smtpServer{failOn: tt.failOn, failCode: tt.code}
			startSMTPServer(t, &server)
			sender, err := tangomail.NewSMTPSender("smtp+insecure://" + server.addr)
			if err != nil {
				t.Fatal(err)
			}
			err = sender.Send(context.Background(), invoice)
			if err == nil {
				t.Fatal("the server refused, but Send succeeded")
			}
			if got := tangomail.Temporary(err); got != tt.want {
				t.Fatalf("Temporary(%v) = %v, want %v", err, got, tt.want)
			}
		})
	}
}

func TestNetworkFailuresAreTemporary(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := listener.Addr().String()
	listener.Close()
	refused, _ := tangomail.NewSMTPSender("smtp+insecure://" + closedAddr)
	if err := refused.Send(context.Background(), invoice); err == nil || !tangomail.Temporary(err) {
		t.Fatalf("refused connection: Temporary(%v) = false", err)
	}

	// A host's own Sender dials with the standard library; *net.OpError's
	// deprecated Temporary method says false for a refused connection.
	if _, err := net.Dial("tcp", closedAddr); err == nil || !tangomail.Temporary(fmt.Errorf("host sender: %w", err)) {
		t.Fatalf("refused dial: Temporary(%v) = false", err)
	}

	server := smtpServer{stall: true}
	startSMTPServer(t, &server)
	stalled, _ := tangomail.NewSMTPSender("smtp+insecure://"+server.addr, tangomail.WithDefaultTimeout(100*time.Millisecond))
	if err := stalled.Send(context.Background(), invoice); err == nil || !tangomail.Temporary(err) {
		t.Fatalf("timeout: Temporary(%v) = false", err)
	}
}

func TestPermanentAndUnknownErrorsAreNotTemporary(t *testing.T) {
	for _, err := range []error{
		nil,
		tangomail.ErrNotConfigured,
		fmt.Errorf("render: %w", tangomail.ErrInvalidMessage),
		errors.New("something nobody classified"),
	} {
		if tangomail.Temporary(err) {
			t.Fatalf("Temporary(%v) = true", err)
		}
	}
	sender, _ := tangomail.NewSMTPSender("smtp+insecure://127.0.0.1:1")
	if err := sender.Send(context.Background(), tangomail.Message{}); err == nil || tangomail.Temporary(err) {
		t.Fatalf("invalid message: Temporary(%v) = true", err)
	}
}

type hostError struct{ temporary bool }

func (e hostError) Error() string   { return "host sender failed" }
func (e hostError) Temporary() bool { return e.temporary }

func TestATemporaryMethodDecides(t *testing.T) {
	wrapped := fmt.Errorf("queue: %w", fmt.Errorf("send: %w", hostError{temporary: true}))
	if !tangomail.Temporary(wrapped) {
		t.Fatal("a host error saying temporary, wrapped twice, is not temporary")
	}
	if tangomail.Temporary(fmt.Errorf("send: %w", hostError{temporary: false})) {
		t.Fatal("a host error saying permanent is temporary")
	}
}

func TestAJoinedErrorIsTemporaryOnlyWhenEveryPartIs(t *testing.T) {
	temporary := hostError{temporary: true}
	if tangomail.Temporary(errors.Join(temporary, tangomail.ErrInvalidMessage)) {
		t.Fatal("a join with a permanent part is temporary")
	}
	if !tangomail.Temporary(errors.Join(temporary, fmt.Errorf("again: %w", temporary))) {
		t.Fatal("a join of temporary parts is not temporary")
	}
}

func TestDirectEOFIsTemporaryUnlessOverridden(t *testing.T) {
	for _, err := range []error{io.EOF, io.ErrUnexpectedEOF, fmt.Errorf("reading banner: %w", io.ErrUnexpectedEOF)} {
		if !tangomail.Temporary(err) {
			t.Fatalf("Temporary(%v) = false", err)
		}
	}
	// Outermost Temporary() bool classifier still wins.
	if tangomail.Temporary(fmt.Errorf("wrap: %w", hostError{temporary: false})) {
		t.Fatal("permanent hostError returned true")
	}
}
