package security

import "testing"

func TestSafeMethod(t *testing.T) {
	for method, want := range map[string]bool{
		"GET": true, "HEAD": true, "OPTIONS": true, "TRACE": true,
		"POST": false, "PUT": false, "PATCH": false, "DELETE": false, "CONNECT": false,
		"get": false, "": false, "PURGE": false,
	} {
		if got := SafeMethod(method); got != want {
			t.Errorf("SafeMethod(%q) = %v, want %v", method, got, want)
		}
	}
}
