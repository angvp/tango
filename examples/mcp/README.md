# MCP example

Three JSON routes over orders kept in memory, served to HTTP clients under `/orders/` and to AI agents as tools at `/mcp`: `list_orders`, `get_order`, and `add_order_note`, which needs a token on both paths. Its hardcoded key and `-issue-token` flag are development-only tools, not a production credential or authentication endpoint.

```sh
git clone https://github.com/angvp/tango
cd tango/examples/mcp
go run . -check
go run .
```

As an HTTP client, in another terminal:

```sh
curl http://localhost:8000/orders/A101/
```

As an agent. This is the request an MCP client sends to call a tool:

```sh
curl http://localhost:8000/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_order","arguments":{"order_id":"A101"}}}'
```

To connect a real one, give it the URL `http://localhost:8000/mcp`. With Claude Code:

```sh
claude mcp add --transport http orders http://localhost:8000/mcp \
  --header "Authorization: Bearer $(go run . -issue-token ana)"
```

Leave `--header` out to see `add_order_note` refused. The token lasts an hour.

The address is `TANGO_ADDR`, else the `PORT` hosting platforms set, else `:8000`. Ctrl-C or `SIGTERM` shuts the server down gracefully.

The [guide](../../docs/guides/mcp.md) explains each part.
