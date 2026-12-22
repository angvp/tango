package tango_test

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
)

// answer is a View that names itself in a header, so a test sees which route
// answered a HEAD, whose body never travels.
func answer(name string) tango.View {
	return func(ctx *tango.Context) error {
		ctx.ResponseWriter().Header().Set("X-View", name)
		ctx.ResponseWriter().Header().Set("X-Method", ctx.Request().Method)
		ctx.ResponseWriter().Header().Set("X-Id", ctx.Param("id"))
		ctx.Logger().Info("in view")
		return ctx.JSON(http.StatusAccepted, name)
	}
}

func mark(value string) tango.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("X-Middleware", value)
			next.ServeHTTP(w, r)
		})
	}
}

func headServer(t *testing.T, config tango.Config, routes tango.URLs, global ...tango.Middleware) *httptest.Server {
	t.Helper()
	handler, _, _ := observedSite(t, config, routes, func(*slog.Logger) []tango.Middleware { return global })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func TestAGETRouteAnswersHEADWithoutABody(t *testing.T) {
	for name, scope := range scopes {
		t.Run(name, func(t *testing.T) {
			server := headServer(t, tango.Config{MiddlewareScope: scope}, tango.URLs{
				tango.Path(http.MethodGet, "/{id}/", answer("get"), tango.Use(mark("route"))),
			}, mark("global"))
			get, body := fetch(t, server, http.MethodGet, "/items/7/", nil)
			if len(body) == 0 {
				t.Fatal("the GET has no body, so the HEAD below proves nothing")
			}
			head, body := fetch(t, server, http.MethodHead, "/items/7/", nil)
			if head.StatusCode != http.StatusAccepted || len(body) != 0 {
				t.Fatalf("HEAD = %d with %d body bytes, want 202 and none", head.StatusCode, len(body))
			}
			if got := head.Header.Get("X-Method"); got != http.MethodHead {
				t.Errorf("the View saw method %q, want HEAD", got)
			}
			if got := head.Header.Values("X-Middleware"); !slices.Equal(got, []string{"global", "route"}) {
				t.Errorf("middleware ran = %v, want global then route, once each", got)
			}
			for _, header := range []http.Header{get.Header, head.Header} {
				header.Del("X-Method")
				header.Del("Date")
			}
			if len(get.Header) != len(head.Header) {
				t.Fatalf("headers differ:\nGET  %v\nHEAD %v", get.Header, head.Header)
			}
			for key, want := range get.Header {
				if !slices.Equal(head.Header[key], want) {
					t.Errorf("%s = %v on HEAD, %v on GET", key, head.Header[key], want)
				}
			}
		})
	}
}

// ResponseRecorder keeps a body a server would drop, so the bytes on the
// connection are read raw: nothing may follow the headers.
func TestNoBodyTravelsAfterAHEAD(t *testing.T) {
	server := headServer(t, tango.Config{}, tango.URLs{tango.Path(http.MethodGet, "/", answer("get"))})
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "HEAD /items/ HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	head, rest, found := strings.Cut(string(raw), "\r\n\r\n")
	if !found || !strings.HasPrefix(head, "HTTP/1.1 202") || rest != "" {
		t.Fatalf("raw response = %q, want a 202 and nothing after its headers", raw)
	}
}

func TestAnExplicitHEADRouteAlwaysWins(t *testing.T) {
	get := func(pattern string) tango.Route { return tango.Path(http.MethodGet, pattern, answer("get")) }
	head := func(pattern string) tango.Route { return tango.Path(http.MethodHead, pattern, answer("head")) }
	for name, routes := range map[string]tango.URLs{
		"HEAD first":               {head("/{id}/"), get("/{id}/")},
		"HEAD last":                {get("/{id}/"), head("/{id}/")},
		"another parameter, first": {head("/{key}/"), get("/{id}/")},
		"another parameter, last":  {get("/{id}/"), head("/{key}/")},
		"wider pattern, first":     {head("/*"), get("/7/")},
		"wider pattern, last":      {get("/7/"), head("/*")},
	} {
		t.Run(name, func(t *testing.T) {
			response, _ := fetch(t, headServer(t, tango.Config{}, routes), http.MethodHead, "/items/7/", nil)
			if got := response.Header.Get("X-View"); got != "head" {
				t.Fatalf("answered by %q, want the HEAD route", got)
			}
		})
	}
}

func TestAPathWithoutAGETRouteStillRefusesHEAD(t *testing.T) {
	for name, scope := range scopes {
		for views, config := range map[string]tango.Config{
			"router's answers": {MiddlewareScope: scope},
			"host's answers":   {MiddlewareScope: scope, MethodNotAllowed: methodPage, NotFound: notFoundPage},
		} {
			t.Run(name+", "+views, func(t *testing.T) {
				server := headServer(t, config, tango.URLs{tango.Path(http.MethodPost, "/", answer("post"))})
				refused, _ := fetch(t, server, http.MethodHead, "/items/", nil)
				if allow := refused.Header.Values("Allow"); refused.StatusCode != 405 || !slices.Equal(allow, []string{"POST"}) {
					t.Errorf("HEAD on a POST path = %d, Allow %v; want 405 with POST", refused.StatusCode, allow)
				}
				if missing, _ := fetch(t, server, http.MethodHead, "/items/none/", nil); missing.StatusCode != 404 {
					t.Errorf("HEAD on no path = %d, want 404", missing.StatusCode)
				}
			})
		}
	}
}

func TestAllowNamesHEADWithGET(t *testing.T) {
	for views, config := range map[string]tango.Config{
		"router's 405": {},
		"host's 405":   {MethodNotAllowed: methodPage},
	} {
		t.Run(views, func(t *testing.T) {
			server := headServer(t, config, tango.URLs{
				tango.Path(http.MethodGet, "/get/", ok),
				tango.Path(http.MethodPut, "/get/", ok),
				tango.Path(http.MethodGet, "/both/", ok),
				tango.Path(http.MethodHead, "/both/", ok),
				tango.Path(http.MethodPost, "/post/", ok),
			})
			for path, want := range map[string][]string{
				"get": {"GET", "HEAD", "PUT"}, "both": {"GET", "HEAD"}, "post": {"POST"},
			} {
				response, _ := fetch(t, server, http.MethodDelete, "/items/"+path+"/", nil)
				allow := response.Header.Values("Allow")
				slices.Sort(allow)
				if response.StatusCode != 405 || !slices.Equal(allow, want) {
					t.Errorf("DELETE %s = %d, Allow %v; want 405, %v", path, response.StatusCode, allow, want)
				}
			}
		})
	}
}

func TestAHEADIsObservedAsItsGETRoute(t *testing.T) {
	for name, scope := range scopes {
		t.Run(name, func(t *testing.T) {
			handler, logs, metrics := scopeSite(t, scope, func(logger *slog.Logger) []tango.Middleware { return observedMiddleware(logger) })
			if r := serve(handler, http.MethodHead, "/items/7/", ""); r.Code != http.StatusOK {
				t.Fatalf("HEAD = %d, want 200", r.Code)
			}
			records := append(logs.byMessage("in view"), logs.byMessage(tango.EventAccessLog)...)
			if len(records) != 2 || len(metrics.observations) != 1 {
				t.Fatalf("%d records and %d observations, want 2 and 1", len(records), len(metrics.observations))
			}
			for _, attrs := range []map[string]any{records[0].attrs, records[1].attrs, metrics.observations[0]} {
				if attrs["route"] != "/items/{id}/" || attrs["method"] != http.MethodHead {
					t.Errorf("reported %v %v, want HEAD /items/{id}/", attrs["method"], attrs["route"])
				}
			}
		})
	}
}

// A HEAD is over once its headers are sent, so a View that streams until its
// client leaves must be told so: the server swallows what it writes.
func TestAStreamingViewEndsOnHEAD(t *testing.T) {
	for name, stream := range map[string]func(*tango.Context) error{
		"waits for the context": func(ctx *tango.Context) error {
			if err := http.NewResponseController(ctx.ResponseWriter()).Flush(); err != nil {
				return err
			}
			<-ctx.Context().Done()
			return nil
		},
		"asserts http.Flusher and watches its writes": func(ctx *tango.Context) error {
			w := ctx.ResponseWriter()
			for {
				if _, err := io.WriteString(w, "data: tick\n\n"); err != nil {
					return nil
				}
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				} else if err := http.NewResponseController(w).Flush(); err != nil {
					return err
				}
				time.Sleep(time.Millisecond)
			}
		},
	} {
		for scopeName, scope := range scopes {
			t.Run(name+", "+scopeName, func(t *testing.T) {
				ended := make(chan struct{})
				server := headServer(t, tango.Config{MiddlewareScope: scope}, tango.URLs{
					tango.Path(http.MethodGet, "/", func(ctx *tango.Context) error {
						defer close(ended)
						ctx.ResponseWriter().Header().Set("Content-Type", "text/event-stream")
						return stream(ctx)
					}, tango.Compress()),
				}, tango.AccessLogger())
				response, _ := fetch(t, server, http.MethodHead, "/items/", nil)
				if response.StatusCode != 200 || response.Header.Get("Content-Type") != "text/event-stream" {
					t.Errorf("HEAD = %d, %q", response.StatusCode, response.Header.Get("Content-Type"))
				}
				select {
				case <-ended:
				case <-time.After(5 * time.Second):
					t.Error("the View is still running after the HEAD was answered")
					server.CloseClientConnections()
				}
			})
		}
	}
}

func TestAnsweringHEADAddsNoRoute(t *testing.T) {
	registry := tango.NewRegistry()
	if err := registry.Routes().Include("/items/", tango.URLs{tango.Path(http.MethodGet, "/{id}/", ok, tango.Name("detail"))}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Routes().Handler(); err != nil {
		t.Fatal(err)
	}
	reverser, err := registry.Routes().Reverser()
	if err != nil {
		t.Fatal(err)
	}
	if url, err := reverser.Reverse("items:detail", tango.Params{"id": "7"}); err != nil || url != "/items/7/" {
		t.Errorf("Reverse = %q, %v", url, err)
	}
	if described := registry.Routes().Described(); len(described) != 1 || described[0].Method != http.MethodGet {
		t.Errorf("Described = %+v, want the GET route alone", described)
	}
}
