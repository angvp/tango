package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
)

// Temporary reports whether sending the same message again later can
// succeed where err failed. It is true for a lost or refused connection, a
// timeout and an SMTP 4xx reply, and false for an SMTP 5xx reply, an
// invalid message, ErrNotConfigured, nil and any error it cannot classify.
//
// The first error in err's chain that is a net.Error, or that has a
// Temporary() bool method, decides,
// so a host's own Sender can classify its errors. A joined error is
// temporary only when every part is.
func Temporary(err error) bool {
	for err != nil {
		// A network error's own Temporary method is deprecated and says
		// false for a refused connection, so network errors are judged
		// here instead.
		if _, ok := err.(net.Error); ok {
			return isNetworkFailure(err)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return true
		}
		if classified, ok := err.(interface{ Temporary() bool }); ok {
			return classified.Temporary()
		}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			return allTemporary(joined.Unwrap())
		}
		err = errors.Unwrap(err)
	}
	return false
}

func allTemporary(errs []error) bool {
	found := false
	for _, err := range errs {
		if err == nil {
			continue
		}
		if !Temporary(err) {
			return false
		}
		found = true
	}
	return found
}

// isNetworkFailure reports whether err is a failure to reach or hear from
// the server, as opposed to a refusal or a misconfiguration.
func isNetworkFailure(err error) bool {
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return false
	}
	var network net.Error
	return errors.As(err, &network) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF)
}
