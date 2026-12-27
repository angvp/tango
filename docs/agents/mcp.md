# Agent Recipe: Routes as Agent Tools (MCP)

Use this when AI agents should call an app's routes over the Model Context Protocol. Experimental.

Canonical example: `examples/mcp`. Human guide: `docs/guides/mcp.md`.

## Build

- Add the module `github.com/angvp/tango/mcp` and install `mcp.New(mcp.Options{Name, Version})` in `InstalledApps`. It serves `POST /mcp`.
- Mark a route with `tango.Doc(tango.RouteDoc{Tool: "get_order", Summary: "..."})`. Prefer `tango.JSONPath`, which fills the body and response types. Wrapping a View in a guard such as `jwt.Require` needs `tango.Path` with `tango.JSONView`, and then set `Body` and `Responses` yourself.
- Describe body, query and response fields with `doc:"..."`. A path parameter has no description: say what it looks like in `Summary`.
- Return `*tango.Error` with a `Message` that tells the agent what to do next.
- Guard the route itself. Only `Authorization` reaches it, and context values from `Options.Middleware` do not.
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
