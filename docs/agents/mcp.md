# Agent Recipe: Routes as Agent Tools (MCP)

Use this when AI agents should call an app's routes over the Model Context Protocol. Experimental.

Canonical example: `examples/mcp`. Human guide: `docs/guides/mcp.md`.

## Build

- Add the module `github.com/angvp/tango/mcp` and install `mcp.New(mcp.Options{Name, Version})` in `InstalledApps`. It serves `POST /mcp`.
- Mark a route with `tango.Doc(tango.RouteDoc{Tool: "get_order", Summary: "..."})`. Prefer `tango.JSONPath`, which fills the body and response types. Put path, query and body in one input struct with `path`, `query` and `json` tags, and guard it with `jwt.RequireToken()` or `tango.Guard(...)`.
- Describe path, query, body and response fields with `doc:"..."`, and give limits and allowed values with `check:"min=1,max=100"` or `check:"oneof=a b"`.
- Give each path parameter a segment of its own. In `/{a}-{b}` a value that holds the separator may be refused.
- Return `*tango.Error` with a `Message` that tells the agent what to do next.
- Guard the route itself. Only `Authorization` reaches it, and context values from `Options.Middleware` do not.
- To see why a call failed, read its `tango.mcp.tool_call` log line: `status`, or `refused` and `argument`.
- Run `tango check`: it names every route that cannot be a tool.

## Don't

- Do not mark a route as a tool because it exists. Ask the maintainer before exposing a write.
- Do not write a second handler for agents, or call a View directly.
- Do not rely on `readOnlyHint` or on a description for access control.
- Do not forward cookies or put a cookie-session route behind a tool.
- Do not return unbounded lists: a response over 1 MiB is refused, and a model reads every byte.
- Do not mount a global `csrf.Protect` or rate limit without reading "What a call does to your middleware" in the guide.

## Check

- Test through a real client: `examples/mcp/main_test.go` shows one, with and without a token.
- Run `docs/agents/checklist.md` before stopping.
