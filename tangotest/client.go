// Package tangotest drives a tanGO handler from tests the way a browser
// would: cookies kept between requests, redirects returned instead of
// followed, and the csrf token a form would carry copied into PostForm.
package tangotest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// origin is the address requests are made to. It is plain http, so cookies
// marked Secure are neither set nor sent, as a browser on http would do.
const origin = "http://tango.test"

// defaultCSRFCookie is the csrf package's default cookie name.
const defaultCSRFCookie = "tango_csrf"

// csrfField is the csrf package's form field.
const csrfField = "csrf_token"

// Client sends requests straight to a handler, without a network. It is
// not safe for concurrent use.
type Client struct {
	t          testing.TB
	handler    http.Handler
	jar        http.CookieJar
	csrfCookie string
}

// Option configures NewClient.
type Option func(*Client)

// CSRFCookie names the cookie PostForm reads the token from, for a project
// that renamed it with csrf.WithCookieName. The default is "tango_csrf".
func CSRFCookie(name string) Option {
	return func(c *Client) { c.csrfCookie = name }
}

// NewClient returns a Client for handler with an empty cookie jar.
func NewClient(t testing.TB, handler http.Handler, opts ...Option) *Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("tangotest: %v", err)
	}
	c := &Client{t: t, handler: handler, jar: jar, csrfCookie: defaultCSRFCookie}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Get sends a GET for path, such as "/books/?page=2".
func (c *Client) Get(path string) *http.Response {
	c.t.Helper()
	return c.Do(c.NewRequest(http.MethodGet, path, nil))
}

// PostForm posts form, urlencoded, to path. When form has no csrf_token
// field it adds the value of the csrf cookie, as the hidden field of a
// page served by csrf.Protect would carry; with no cookie it adds nothing,
// so the request fails the check as a real one would.
func (c *Client) PostForm(path string, form url.Values) *http.Response {
	c.t.Helper()
	values := url.Values{}
	for key, list := range form {
		values[key] = append([]string(nil), list...)
	}
	if _, set := values[csrfField]; !set {
		target, err := url.Parse(origin + path)
		if err != nil {
			c.t.Fatalf("tangotest: %s %s: %v", http.MethodPost, path, err)
		}
		if token := c.cookieAt(target, c.csrfCookie); token != "" {
			values.Set(csrfField, token)
		}
	}
	request := c.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.Do(request)
}

// NewRequest builds a request for path, for headers or methods Get and
// PostForm do not cover. Send it with Do.
func (c *Client) NewRequest(method, path string, body io.Reader) *http.Request {
	c.t.Helper()
	request, err := http.NewRequest(method, origin+path, body)
	if err != nil {
		c.t.Fatalf("tangotest: %s %s: %v", method, path, err)
	}
	return request
}

// Do sends request with the jar's cookies and stores the cookies the
// response sets. A redirect is returned as is, its Location unfollowed.
// The response body is in memory; closing it is optional.
func (c *Client) Do(request *http.Request) *http.Response {
	c.t.Helper()
	for _, cookie := range c.jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	request.RemoteAddr = "192.0.2.1:1234"
	recorder := httptest.NewRecorder()
	c.handler.ServeHTTP(recorder, request)
	response := recorder.Result()
	response.Request = request
	c.jar.SetCookies(request.URL, response.Cookies())
	return response
}

// Cookie returns the value of the named cookie the jar holds, or "".
func (c *Client) Cookie(name string) string {
	u, _ := url.Parse(origin + "/")
	return c.cookieAt(u, name)
}

func (c *Client) cookieAt(u *url.URL, name string) string {
	for _, cookie := range c.jar.Cookies(u) {
		if cookie.Name == name {
			return cookie.Value
		}
	}
	return ""
}

// ErrorBody is tanGO's Error body.
type ErrorBody struct {
	Error  string            `json:"error"`
	Code   string            `json:"code"`
	Fields map[string]string `json:"fields"`
}

// ReadErrorBody reads response's body as an Error body, failing the test
// when it is not JSON. It consumes the body.
func ReadErrorBody(t testing.TB, response *http.Response) ErrorBody {
	t.Helper()
	defer response.Body.Close()
	var body ErrorBody
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("tangotest: the response is not an Error body: %v", err)
	}
	return body
}
