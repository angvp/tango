# Routes as tools for AI agents

The `mcp` package lets an AI agent call your routes. It speaks the [Model Context Protocol](https://modelcontextprotocol.io) (MCP), which agents use to discover tools and call them. You write one typed JSON route; your clients call it over HTTP, and an agent calls it as a tool, with the same middleware, authentication, validation and errors.

It is **experimental**: a release may change it, until [its condition](../compatibility.md#experimental-features) is met. It is its own Go module, so an application that does not use it gains no dependency:

```sh
go get github.com/angvp/tango/mcp
```

[`examples/mcp`](../../examples/mcp) is the complete program behind this page.

## Name a route as a tool

Set `Tool` in the route's `tango.Doc`. A route without it is never exposed.

<!-- snippet: mcp-routes -->
```go
tango.JSONPath("GET", "/", s.list, tango.Doc(tango.RouteDoc{
	Summary: "List orders, newest last.",
	Tool:    "list_orders",
})),
tango.JSONPath("GET", "/{order_id}/", s.get, tango.Doc(tango.RouteDoc{
	Summary: "Get one order with its status and notes.",
	Tool:    "get_order",
})),
```

Then install the app. Its place in the list does not matter:

```go
config.InstalledApps = []tango.App{
	orders,
	mcp.New(mcp.Options{Name: "orders", Version: "1.0.0"}), // POST /mcp
}
```

`GET /orders/A101/` still answers as before, and an agent connected to `/mcp` now has the tools `list_orders` and `get_order`. `Options.Path` changes `/mcp`.

A tool's name is 1 to 64 letters, digits, `_` or `-`, and is unique in the application. `tango check` fails and names the route when a name is invalid or taken, or when the route cannot be a tool.

## Write for the agent

An agent chooses a tool from its name and description, and fills the arguments from their descriptions. That text is all it knows:

- `Summary` and `Description` become the tool's description. Say what the tool answers and when to use it.
- A `doc:"..."` tag describes a path, query, body or response field. Name the units and what the value looks like.
- A [`check:"..."`](context-and-binding.md#checks) tag tells the agent the limits and the allowed values, and refuses the rest.

<!-- snippet: mcp-types -->
```go
// OrderFilter is the input of the list route.
type OrderFilter struct {
	Status string `query:"status" doc:"Only orders in this state." check:"oneof=packed shipped delivered"`
}

// OrderID is the input of the route of one order.
type OrderID struct {
	ID string `path:"order_id" doc:"An id from list_orders, such as A101."`
}

// NewNote is the input of the note route: the order in its path, and the body.
type NewNote struct {
	OrderID string `path:"order_id" doc:"An id from list_orders, such as A101."`
	Text    string `json:"text" doc:"What to write on the order, in one sentence." check:"required,max=200"`
}
```

The arguments are one flat object: the path, query and body fields, with their own names. A path parameter has the type of the field that reads it, or is a string without one, and cannot contain `/`. In a path with two parameters in one segment, such as `/{a}-{b}`, a value that the route would split in another place is refused. A body that is not an object with named fields, such as a list, is the argument `body`. `tango check` fails when a name is in more than one of the three.

Arguments are checked against that schema before the route runs, so a missing, misspelled or wrongly typed one comes back to the agent by name. An agent must send every body field that is not a pointer or `omitempty`.

Return little. Every byte of a response is text for a model to read, so filter and page a list as you would for a slow client. A response over 1 MiB is refused.

## Errors the agent can act on

An error status becomes a tool error with the same body an HTTP client reads. Return a [status error](context-and-binding.md) with a message that says what to do next:

```go
&tango.Error{Status: http.StatusNotFound, Message: "no order has this id; list_orders shows them", Code: "not_found"}
```

Any other error, or a panic, is logged and reaches the agent only as an internal error. A redirect, or a response that is not text, is a tool error too: give agents JSON routes.

## Authentication

A call runs with the caller's `Authorization` header and nothing else of theirs, so the guard your route already has decides:

<!-- snippet: mcp-guard -->
```go
tango.JSONPath("POST", "/{order_id}/notes/", s.addNote, tango.Strict(),
	tango.Use(tokens.Middleware(jwt.BearerToken)), jwt.RequireToken(),
	tango.Doc(tango.RouteDoc{
		Summary: "Write a note on an order. Staff only.",
		Tool:    "add_order_note",
	})),
```

Without a valid token, the agent gets the route's own `401` as a tool error.

- **The list of tools is open** unless you guard it. `Options.Middleware` runs before both listing and calling. It must refuse by itself: `jwt`'s `Service.Middleware` alone lets a request without a token through, for the View to decide.
- **Guard the route as well.** What `Options.Middleware` stores in the request's context, such as verified claims, does not reach the route. Each route checks the token it receives.
- **Cookies are never forwarded**, so a tool cannot act with a browser's session, and a route behind a cookie session does not work as a tool.
- **Other headers** are forwarded only when `Options.ForwardHeaders` names them.

A client is configured with a token you issue. The OAuth sign-in that MCP describes is not implemented.

## Decide what to expose

A call runs the named route or nothing: with `DELETE /items/{id}` as a tool and `DELETE /items/all` not, an agent that sends `all` as the `id` is refused.

Name a route as a tool only when you would let the caller's token do it unattended. An agent can be misled by the text it reads, including text your own users wrote and a tool returned.

- Start with `GET` routes.
- For a write, check in the route what this account may do, and refuse a value that is out of range. The descriptions are advice; the route is the rule.
- Clients are told that a `GET` tool only reads, that `PUT` and `DELETE` can be repeated, and that `DELETE` destroys. Many ask a person before a tool that writes. These are hints, taken from the method, and enforce nothing: a `GET` that writes will mislead them.

## What a call does to your middleware

A call is two requests: `POST /mcp`, then the route.

- **Global middleware runs for both.** The access log has two lines, which [the tool call's line](#reading-the-log) ties together, and a global [rate limit](rate-limiting.md) counts two.
- **A rate limit by address** sees the caller's address on both. If it reads `X-Forwarded-For` from a trusted proxy, add that header to `Options.ForwardHeaders`; without it, every agent shares the proxy's limit.
- **A global `csrf.Protect`** refuses `/mcp` and every tool that is not a `GET`, because an agent has no form token. Exempt those routes and authenticate them with a token ([CSRF guide](csrf.md)), or protect only the group that serves forms.

## Reading the log

Each tool call also logs one line at info, `mcp.EventToolCall`:

```text
INFO tango.mcp.tool_call tool=get_ticket request_id=9f2c route_request_id=41d7 status=404
INFO tango.mcp.tool_call tool=create_ticket request_id=b310 refused="the arguments do not match the tool's schema" argument=title
```

- `request_id` is the ID of `POST /mcp` and `route_request_id` the ID of the route's own request, so you can put the lines of one call together. Both need [`tango.RequestID`](observability.md#request-middleware).
- `status` is the route's answer. A call refused before its route has `refused` instead, with the `argument` at fault when it is one the tool has.
- What the agent sent is never in the line. A call to a tool that does not exist logs only its `POST /mcp`.

There are no sessions, so [any replica](running-more-than-one-instance.md) can answer any request.

## Behind a proxy on the same machine

A request that arrives on a loopback address must name a loopback host, or it is refused with `403`. This stops a web page from reaching a server on a developer's machine. A proxy on the same machine that passes on the public host name meets the same rule; name the host to allow it:

```go
mcp.New(mcp.Options{Name: "orders", Version: "1.0.0", Hosts: []string{"shop.example.com"}})
```

With `Hosts` set, any other host is refused. A request that a browser sends from another origin is always refused.

## Connect a client

Give the client the URL, `https://shop.example.com/mcp`, and the header `Authorization: Bearer <token>`. With Claude Code:

```sh
claude mcp add --transport http orders https://shop.example.com/mcp \
  --header "Authorization: Bearer <token>"
```

[The example's README](../../examples/mcp/README.md) has the same call with `curl`, to try a tool without an agent.

## Limits

Only tools are served: no resources, prompts, progress or streaming, no `stdio` transport, and no OAuth. A route with a wildcard path cannot be a tool. A JSON-RPC batch is refused. Tools are not generated from models: you write the route.
