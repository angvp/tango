package tango

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/angvp/tango/internal/input"
)

// JSONOption configures JSONPath and JSONView. SuccessStatus and Strict
// configure the View; every RouteOption (Name, Use, Doc) is one too, for
// JSONPath only.
type JSONOption interface {
	applyJSON(*jsonRoute)
}

type jsonSettings struct {
	status int
	strict bool
}

type jsonRoute struct {
	settings  jsonSettings
	routeOpts []RouteOption
}

type jsonSetting func(*jsonRoute)

func (s jsonSetting) applyJSON(r *jsonRoute) { s(r) }

func (o RouteOption) applyJSON(r *jsonRoute) { r.routeOpts = append(r.routeOpts, o) }

// SuccessStatus sets the status of a successful JSON response (200 by default).
// 204 writes no body. It panics outside 200-299.
func SuccessStatus(code int) JSONOption {
	if code < 200 || code > 299 {
		panic(fmt.Sprintf("tango: SuccessStatus(%d): a JSON success status is 200-299", code))
	}
	return jsonSetting(func(r *jsonRoute) { r.settings.status = code })
}

// Strict refuses a request body with a member In does not have: 400 with
// the Error body's code "invalid_body".
func Strict() JSONOption {
	return jsonSetting(func(r *jsonRoute) { r.settings.strict = true })
}

func collectJSON(opts []JSONOption) jsonRoute {
	route := jsonRoute{settings: jsonSettings{status: http.StatusOK}}
	for _, opt := range opts {
		opt.applyJSON(&route)
	}
	return route
}

// JSONView is a View that binds the request body into In, calls fn and
// writes Out as JSON. When In is struct{} the body is not read. An error from
// fn is answered like any View error, so a status error chooses the status.
//
// A field of In tagged path:"name" or query:"name" is read from there, never
// from the body, and a struct with only such fields reads no body. A
// check:"..." tag refuses a value before fn runs. See Context.BindParams for
// the tags and the answers. JSONView panics when In's tags are wrong.
// It takes only SuccessStatus and Strict, and panics on a route option: put those
// on the route, or use JSONPath.
func JSONView[In, Out any](fn func(*Context, In) (Out, error), opts ...JSONOption) View {
	route := collectJSON(opts)
	if len(route.routeOpts) > 0 {
		panic("tango: JSONView takes only SuccessStatus and Strict; pass route options to Path or JSONPath")
	}
	return jsonView(fn, route.settings)
}

// JSONPath declares a route whose View is JSONView(fn). SuccessStatus and Strict
// configure the View; Name, Use and Doc configure the route. Unless the
// route's RouteDoc sets them, Body is filled from In and Responses from Out
// at the success status; when In has path or query fields, Input is filled
// instead of Body. A path field with no placeholder in the mounted pattern
// fails Include.
func JSONPath[In, Out any](method, pattern string, fn func(*Context, In) (Out, error), opts ...JSONOption) Route {
	settings := collectJSON(opts)
	route := Path(method, pattern, jsonView(fn, settings.settings), settings.routeOpts...)
	route.input = reflect.TypeFor[In]()
	route.doc = fillJSONDoc[In, Out](route.doc, settings.settings.status)
	return route
}

// checkPathFields refuses an input struct that reads a path value the mounted
// pattern does not have.
func checkPathFields(in reflect.Type, method, pattern string) error {
	if in == nil {
		return nil
	}
	plan, err := input.For(in)
	if err != nil {
		return err
	}
	declared := input.Placeholders(pattern)
	for _, param := range plan.Params {
		if param.InPath && !slices.Contains(declared, param.Name) {
			return fmt.Errorf("tango: %s %s: %s.%s reads path value %q, which the pattern does not have", method, pattern, in, param.Field.Name, param.Name)
		}
	}
	return nil
}

func jsonView[In, Out any](fn func(*Context, In) (Out, error), settings jsonSettings) View {
	plan, err := input.For(reflect.TypeFor[In]())
	if err != nil {
		panic("tango: JSON route: " + err.Error())
	}
	return func(ctx *Context) error {
		var in In
		if plan.HasBody {
			if err := bindJSON(ctx, &in, settings.strict); err != nil {
				return err
			}
		}
		if settings.strict && plan.AnySet(reflect.ValueOf(&in).Elem()) {
			return &Error{Status: http.StatusBadRequest, Message: invalidBodyMessage, Code: "invalid_body", Err: errors.New("the body has a member that is read from the path or the query")}
		}
		if err := ctx.apply(plan, reflect.ValueOf(&in).Elem()); err != nil {
			return err
		}
		out, err := fn(ctx, in)
		if err != nil {
			return err
		}
		if settings.status == http.StatusNoContent {
			ctx.ResponseWriter().WriteHeader(http.StatusNoContent)
			return nil
		}
		return ctx.JSON(settings.status, out)
	}
}

func bindJSON(ctx *Context, dst any, strict bool) error {
	if !strict {
		return ctx.Bind(dst)
	}
	decoder := json.NewDecoder(ctx.request.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(dst)
	if isMalformedBody(err) {
		return fmt.Errorf("%w: %w", ErrInvalidBody, err)
	}
	if err != nil && strings.HasPrefix(err.Error(), "json: unknown field ") {
		return &Error{Status: http.StatusBadRequest, Message: "invalid request body", Code: "invalid_body", Err: err}
	}
	return err
}

func fillJSONDoc[In, Out any](doc *RouteDoc, status int) *RouteDoc {
	filled := RouteDoc{}
	if doc != nil {
		filled = *doc
	}
	var in In
	switch plan, _ := input.For(reflect.TypeFor[In]()); {
	case len(plan.Params) > 0:
		if filled.Input == nil {
			filled.Input = in
		}
	case filled.Body == nil && plan.HasBody:
		filled.Body = in
	}
	if filled.Responses == nil {
		var out any
		if status != http.StatusNoContent {
			var zero Out
			out = zero
		}
		filled.Responses = map[int]any{status: out}
	}
	return &filled
}
