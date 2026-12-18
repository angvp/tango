# Realtime chat example

This example shows a broadcast chat room built on tanGO's `realtime` and
`realtime/websocket` packages, authenticated with `auth/jwt`.
It demonstrates:

- one `realtime.Hub` serving one room type (`chatLogic`), mounted at
  `GET /rooms/{id}/ws`;
- `realtime.RoomContext.Broadcast`/`BroadcastExcept` for chat messages and
  join/leave notices;
- `realtime.RoomContext.ResetTimer` for a per-user idle notice;
- `auth/jwt.QueryToken` for authentication, since a browser WebSocket
  handshake cannot set a custom `Authorization` header the way an ordinary
  HTTP client can — this is the concrete transport `QueryToken` exists for
  (see the `docs/limitations.md` note on query-token logging exposure);
- sequenced frames: `chatLogic` also implements `realtime.Framer`, so every
  message a member receives starts with its per-connection sequence as a
  decimal line (`1\nwelcome alice`, then 2, 3 and so on). A client that sees
  a gap knows it missed a frame, and a reconnect restarts at 1. tanGO fixes
  no wire format; `Frame` in `main.go` is this example's choice (see the
  [realtime guide](../../docs/guides/realtime-websockets.md));
- reconnecting within the room's reconnect window restores membership and
  delivers a fresh `Logic.Snapshot`;
- graceful shutdown: `hub.Close` is registered as a `tango.Lifecycle`
  (`registry.RegisterLifecycle(tango.Lifecycle{Name: "chat-hub", Stop: hub.Close})`),
  and `main` builds its context with `signal.NotifyContext` and calls
  `tango.ServeContext` instead of `tango.Serve` — Ctrl-C or SIGTERM now
  drains in-flight connections before closing the hub, instead of the
  process exiting mid-request. See the
  [application lifecycle guide](../../docs/guides/application-lifecycle.md).

- **mail for what a member missed**, sent by [durable tasks](../../docs/guides/tasks.md) (experimental). Messages are kept in the database, each member has a read marker per room, and a Task tells a member who was not in the room about what they missed:
  - a **mention** (`@bob`) or a **direct message** (a room named `dm:alice:bob`) is urgent: one mail a minute later;
  - any other message in a room the member has joined is a **digest**: one mail ten minutes later;
  - messages that arrive while a notice is waiting ride in the same mail (one pending Task per member and room, through `tasks.Unique`), and an urgent notice never waits behind a digest, because they have different keys;
  - a Task holds only the member, the room and the urgency. When it runs it mails only what the member has not read, and not what an earlier mail already carried, so nothing is sent for a message the member saw live or caught up with by joining;
  - the mail and the marker that says it was mailed are written in one transaction, with `tasks.EnqueueMail`, so a retry never mails the same messages twice;
- a database: `TANGO_DB_DSN`, `sqlite://app.db` by default, on SQLite, PostgreSQL or MySQL, with the migrations in `migrations/`.

Its hardcoded JWT secret and `-issue-token` flag are development-only
tools, not a production credential or authentication endpoint — same
convention as `examples/jwt-api`.

```sh
git clone https://github.com/angvp/tango
cd tango/examples/realtime-chat
go run . -migrate
go run . -add-member alice=alice@example.com
go run . -add-member bob=bob@example.com
go run . -issue-token alice
go run .
# in another terminal, using any WebSocket client:
#   connect to ws://localhost:8000/rooms/demo/ws?token=<token>
#   (each message begins with its sequence number and a newline)
```

A notice is printed to the terminal, not sent: the example passes `mail.WriterSender(os.Stdout)`, where a real deployment passes `mail.SMTPSenderFromEnv()`. To see one, join the room as `alice` and `bob`, close `bob`'s connection, and have `alice` say `hi @bob`: a minute later the mail appears.

`-migrate`, `-check` and `-worker` are tanGO's flags; `-issue-token` and `-add-member` are the example's and are read first. With `-worker` a second process runs the Tasks and serves no HTTP, and `TANGO_TASKS_WORKER=off` keeps the web process from running them (see [durable tasks](../../docs/guides/tasks.md#a-separate-worker-process)). The room keeps who is connected in memory, so run one web process.

`go test` runs on the dialect `TANGO_TEST_DSN` names (SQLite by default).

The address is `TANGO_ADDR`, else the `PORT` hosting platforms set, else `:8000`.

Deliberately out of scope for this example (and for `realtime` itself):
no distributed/multi-process rooms, and no chat history replay on join:
`Logic.Snapshot` here is a static welcome message, not a message backlog,
so joining a room counts as having read it. Who may join a direct-message
room is not checked, and a mention reaches only a member who has joined the
room. The room's goroutine waits for the database on each message, which a
real chat would move off the room's path.
