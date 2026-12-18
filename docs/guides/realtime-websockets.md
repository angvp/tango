# Realtime rooms and WebSockets

`github.com/angvp/tango/realtime` is a transport-neutral, single-process room-coordination primitive: chat rooms, turn-based games, presence — anywhere multiple connected actors need ordered, shared state. `github.com/angvp/tango/realtime/websocket` is the optional HTTP WebSocket adapter for it. Neither package is coupled to `auth`, `auth/jwt`, or `accounts`; a host supplies its own authentication callback.

The runnable reference is [`examples/realtime-chat`](../../examples/realtime-chat). It demonstrates a `Hub`, a chat `Logic`, `auth/jwt`-based authentication over a WebSocket handshake, join/leave notices, and an idle timer.

## Constructing a Hub

One `Hub` serves one room type — one `Logic` implementation, constructed per room ID by a `Factory`:

```go
hub, err := realtime.NewHub(func(roomID string) realtime.Logic {
    return chatLogic{}
}, realtime.Options{})
```

A host running more than one kind of room (chat and a game, say) constructs more than one `Hub`. `Options{ReconnectWindow, PeerQueue, RoomQueue}` all default to sane values (`DefaultReconnectWindow` 30s, `DefaultPeerQueue` 16, `DefaultRoomQueue` 64) when left zero; a negative value is rejected by `NewHub` itself, at construction, not at first use. Set `Options.Recorder` to record bounded `join`/`leave`/`dispatch` success/error metrics; both `Dispatch` and the WebSocket adapter's `DispatchPeer` path count as `dispatch`. It defaults to no-op and must be safe for concurrent calls.

## The `Logic` contract

```go
type Logic interface {
    Handle(*RoomContext, Event) error
    Snapshot(*RoomContext, Principal) ([]byte, error)
}
```

`Handle` processes one `Event` at a time — `EventJoin`, `EventLeave`, `EventAction` (a dispatched client/bot action), or `EventTimer` (a fired `ResetTimer`). `Snapshot` returns the payload a `Principal` should receive immediately upon joining or reconnecting; `realtime` delivers it before any other room event reaches that peer.

`*RoomContext` is only valid inside one `Handle`/`Snapshot` call — never store it. Its methods:

```go
func (r *RoomContext) Broadcast(payload []byte) error
func (r *RoomContext) BroadcastExcept(userID string, payload []byte) error
func (r *RoomContext) SendUser(userID string, payload []byte) error
func (r *RoomContext) ResetTimer(name string, duration time.Duration) error
```

`Payload []byte` is opaque throughout `realtime` — never parsed or inspected by the framework, only by `Logic`. There is no built-in wire envelope; encoding is entirely the host's concern, the same split `db.Store`/`admin.Widget` already draw between mechanism and encoding elsewhere in tanGO.

One ordering detail worth knowing up front: `EventJoin` fires after membership is already installed, so a plain `Broadcast` on join notifies the joiner about their own join. Use `BroadcastExcept` there if that's not wanted. `EventLeave` doesn't have the same issue — membership is removed before `Handle` runs for it, so `Broadcast` already excludes the leaver.

## The single-owner room loop

Each active room is owned by exactly one goroutine, which alone applies `Join`/`Leave`/`Dispatch`, mutates membership, runs timers, and calls into `Logic`. In practice this means:

- **`Hub.Join`/`Leave`/`Dispatch`/`DispatchPeer` block the caller** until the room loop has actually applied the operation — not until any network I/O completes, just until room state reflects it. `Join`/`Leave` also wait for `Logic.Handle`'s corresponding `EventJoin`/`EventLeave` call and return its error (membership and any snapshot delivery already applied are never rolled back on that error — same no-rollback rule as `Dispatch`, below). A stale `Leave` (a `Peer` no longer current) is an idempotent no-op that never reaches `Logic.Handle` at all. `Dispatch`/`DispatchPeer` return `Logic.Handle`'s own error too, so a caller (including a bot's own scheduler) can observe domain rejection, not merely "enqueued OK."
- **Peer identity is validated once, at `Join`.** A nil `Peer` — including a typed-nil pointer hiding inside a non-nil `Peer` interface value, which is comparable and `!= nil` as an interface but can still panic if its methods are called — or one whose dynamic type is not comparable, is rejected there with `ErrInvalidPeer` before it can ever be admitted into membership. This is what makes every later identity comparison (a stale `Leave`, `DispatchPeer`'s generation check) safe regardless of what concrete `Peer` type a host passes.
- **Peer replacement is generation-safe.** Joining with a new `Peer` for a `(RoomID, Principal)` that already has a live one replaces it; the old `Peer`'s eventual `Leave` — its read loop finally noticing the close — is recognized as stale and is a no-op, never removing the replacement. The same generation check gates `DispatchPeer` (see below): a replaced or overflow-removed `Peer` gets `ErrStalePeer`, never reaching `Logic.Handle`.
- **A slow peer gets closed, not the room loop stalled.** Delivery goes through a bounded per-peer queue (`PeerQueue`); if it overflows, the Hub closes that one connection. The room and every other peer are unaffected. A failed `Peer.Send` (a broken connection, not just a full queue) is reported back to the room loop the same way and removes exactly that connection — never a peer that has since replaced it.
- **Outbound payloads are copied before queueing.** Delivery happens later, on a separate per-peer writer goroutine, so `Broadcast`/`SendUser`/`Dispatch`/`DispatchPeer` never retain a caller's own byte slice — mutating it right after a call returns is safe.
- **`ResetTimer` is generation-safe too.** Every call bumps that timer name's generation; the room loop discards an expiry whose generation is no longer current, so a timer callback that was blocked waiting for queue capacity can never fire after `Logic` already reset it.
- **There is no transactional rollback.** If `Handle` calls `Broadcast`/`SendUser`/etc. and then returns an error, those deliveries already happened. Validate before emitting, not emit-then-validate. This also applies to `Join` itself: an `EventJoin` handler error leaves the membership and snapshot delivery `Join` already applied in place — a transport adapter that gives up on a failed `Join` must still call `Leave` to clean that up, or a dead `Peer` stays registered indefinitely (see the WebSocket adapter section below).
- **Rooms are created and evicted implicitly.** A room springs into existence on a `Principal`'s first `Join` and is evicted once it has had zero live peers for longer than `ReconnectWindow` — eviction cancels pending timers and discards all in-memory state. A bot `Principal` (one that only ever calls `Dispatch`, never `Join`) never counts as a live peer and never keeps a room alive.

## Bots and transports: `Dispatch` vs `DispatchPeer`

A `Principal` can call `Hub.Dispatch` (as `EventAction`) against an already-existing room without ever calling `Join` — no `Peer`, no `Snapshot`, no membership entry. This is the bot/host-side path: unrestricted, membership-free, and deliberately *not* part of the `Coordinator` interface adapters depend on. `Dispatch` against a room that has never existed or has already been evicted returns `ErrRoomNotFound`.

A transport connection must instead use `Hub.DispatchPeer(ctx, event, peer)` — the method `Coordinator` actually exposes, and what `realtime/websocket.View` calls. It requires `peer` to be exactly the currently installed connection for `event.Principal` in that room; a stale, replaced, overflow-removed, or never-joined peer gets `ErrStalePeer` before `Logic.Handle` ever runs. This is what stops a connection that has already been superseded — by a reconnect, or by the Hub closing it after an outbound-queue overflow — from continuing to act as if it were still current.

tanGO does not add a `Principal.Bot`/`Kind` field: the Hub orders and delivers identically regardless of actor, so an app that needs to distinguish bot from human owns that convention itself.

## Shutting down

`Hub.Close(ctx)` is idempotent: it rejects further `Join`/`Dispatch`/`DispatchPeer` with `ErrClosed`, stops every room's pending timers, closes every live peer, and waits for every room loop to actually exit (or for `ctx` to be canceled, in which case it returns promptly with `ctx.Err()` while shutdown continues best-effort in the background). An operation already queued, or blocked trying to enqueue, at the moment `Close` began also resolves to `ErrClosed` — `ErrRoomNotFound` stays reserved for an actual room eviction, never Hub-wide shutdown.

`Hub.Close` integrates with `tango.ServeContext` by registering it as a `Lifecycle`'s `Stop`:

```go
registry.RegisterLifecycle(tango.Lifecycle{
    Name: "chat-hub",
    Stop: hub.Close,
})
```

then calling `tango.ServeContext` (not `tango.Serve`) with a caller-cancelable context, typically built with `signal.NotifyContext`. See [application lifecycle](application-lifecycle.md) and `examples/realtime-chat`, which wires this exact pattern.

## The WebSocket adapter

```go
func View(coordinator realtime.Coordinator, authenticate Authenticate, roomID func(*tango.Context) (string, error), opts ...ViewOption) tango.View
```

Mount it as an ordinary route:

```go
view := realtimews.View(hub, authenticate, func(ctx *tango.Context) (string, error) {
    return ctx.Param("id"), nil
})
registry.Routes().Include("/", tango.URLs{
    tango.Path(http.MethodGet, "/rooms/{id}/ws", view),
})
```

`authenticate` (`func(*http.Request) (realtime.Principal, error)`) runs on the plain HTTP request before any upgrade is attempted — a failure responds with an ordinary JSON 401, no partially-established socket. It may call `auth/jwt.Service.Verify` directly (not `Service.Middleware`, which targets ordinary HTTP routes), extracting the token with `jwt.BearerToken` or, since a browser WebSocket handshake cannot set a custom header, `jwt.QueryToken`. It may just as easily use a cookie session or anything else — `realtime`/`realtime/websocket` never import `auth`, `auth/jwt`, or `accounts`.

`View` calls `coordinator.Join` and blocks until it returns successfully before starting the read loop — a client message sent immediately after the socket opens can never race ahead of the room loop's own membership-apply, which is exactly why `Hub.Join` is synchronous in the first place. Every inbound message is then dispatched through `coordinator.DispatchPeer`, carrying the same `Peer` `View` registered at `Join` — never the unrestricted `Hub.Dispatch` — so a connection the Hub has already replaced or closed for a queue overflow can never keep dispatching as if it were still current. Inbound messages are capped at `DefaultMaxMessageSize` (32 KiB); an oversized frame closes the connection rather than being buffered.

### Origins

By default the upgrade accepts only a request whose `Origin` header matches the route's own host, and answers `403` to any other, even when `authenticate` would have accepted it. When the page that opens the socket is served from somewhere else (a frontend dev server on another port, another subdomain in production), say so:

```go
view := realtimews.View(hub, authenticate, roomID,
    realtimews.WithOriginPatterns("app.example.com", "https://*.example.com"))
```

A pattern is a host, optionally with a scheme, and `*` may stand in for part of a segment. Never pass `*` on its own. `realtimews.WithInsecureSkipVerify()` turns the origin check off entirely; it exists for deployments with no real origin to check, such as native clients, or infrastructure that already enforces one. A browser page can open a WebSocket to any host, and the `Origin` check is what stops a hostile page from using a visitor's cookies against yours, so prefer patterns and treat the insecure option as a deliberate decision.

`Leave` is called exactly once, with a fresh bounded background context, in both places the connection can end: after the read loop returns normally, and after a failed `Join`. The latter exists because `Join` has no rollback (see above) — an `EventJoin` handler error can leave membership installed even though `View` is about to close the socket, so `View` always calls `Leave` before closing it. If `Join` failed before membership existed (e.g. a `Snapshot` error), that `Leave` is simply a safe, idempotent no-op.

### Authenticating with the request's `Context`

`View` takes an `Authenticate` that sees only the `*http.Request`, which is enough for a token in a header or a query string. An identity that needs the rest of the request, such as an `accounts` session looked up with `accounts.CurrentAccount(ctx, store, cookieName)`, uses `ViewContext`, whose function receives the `*tango.Context`:

```go
view := realtimews.ViewContext(hub, func(ctx *tango.Context) (realtime.Principal, error) {
    account, ok, err := accounts.CurrentAccount(ctx, store, accounts.DefaultSessionCookieName)
    if err != nil || !ok {
        return realtime.Principal{}, errors.New("not signed in")
    }
    return realtime.Principal{UserID: strconv.FormatInt(account.ID, 10)}, nil
}, roomID)
```

It runs at the same point, before the upgrade, and any error answers 401. `View` is `ViewContext` over `ctx.Request()`.

### Connections that vanish: `WithPing`

A client that disappears without closing, a phone that lost its network or a dropped route, is not noticed until the operating system gives up on the TCP connection. Until then the room counts that person as connected, which matters to an app that decides from who is connected, such as one that mails what a person missed. `WithPing(interval, timeout)` pings each connection every `interval` and closes the ones that do not answer within `timeout`, so their `Leave` runs:

```go
realtimews.View(hub, authenticate, roomID, realtimews.WithPing(30*time.Second, 10*time.Second))
```

It is off by default. Both values must be positive with `timeout` shorter than `interval`, or both zero; otherwise `View` panics when the application starts. A client answers pings only while it is reading from the socket, which a browser always does and a Go client must keep a read loop for.

### Capping connections: `WithMaxConnections`

`WithMaxConnections(n)` refuses the connection past `n` with `503` and a `Retry-After` header before the upgrade, and frees a slot when a connection ends for any reason. Zero is no limit. The count belongs to that view in that process: two views, or two instances behind a balancer, each count their own, as the rooms do. Authentication runs first, so a visitor who may not connect still gets 401.

### Closing on shutdown

When `Hub.Close` shuts the rooms down, a `Peer` that also implements `realtime.GoingAwayer` (`GoingAway() error`) is closed through it, and the WebSocket adapter sends close code 1001 ("going away"). A `Peer` without the method is closed with `Close()` as before, and a close for a full queue or a normal leave never uses it. Whether a client treats 1001 differently from a normal close depends on the client.

## Sequenced frames

A `Logic` can opt its room in to per-connection sequence numbers by also implementing `Framer`:

```go
type Framer interface {
    Frame(to Principal, seq uint64, payload []byte) ([]byte, error)
}
```

`Frame` is an optional interface. A `Logic` that implements it is framed; one that does not is unchanged. The check happens once, when the room is created, so the choice is per `Logic` value and therefore per room: a `Factory` may return framed and unframed logics in one Hub. Every connection to a framed room is framed. There is no per-connection switch, so all members of a room agree on the envelope.

`Frame` returns raw bytes. tanGO defines no wire format and ships no default envelope; the host chooses how the sequence is written. A framed `Logic` for a chat room might look like this. The other `Logic` methods are omitted; they are unchanged by the framing.

```go
package chat

import (
    "strconv"

    "github.com/angvp/tango/realtime"
)

type chatLogic struct{}

// Frame writes the sequence as a decimal line followed by the payload. The
// capacity reserves room for the longest decimal uint64 (20 digits) plus the
// newline, so the buffer is allocated once per frame.
func (chatLogic) Frame(_ realtime.Principal, seq uint64, payload []byte) ([]byte, error) {
    framed := make([]byte, 0, len(payload)+21)
    framed = strconv.AppendUint(framed, seq, 10)
    framed = append(framed, '\n')
    framed = append(framed, payload...)
    return framed, nil
}
```

The client reads the decimal sequence up to the first newline and then the payload. Any other envelope works as well, such as a fixed-width header or a length prefix, as long as the client can recover the sequence from each frame.

The guarantee, which the Framer documentation states verbatim:

> On a connection whose Logic implements Framer, every payload admitted to the member's queue is passed through Frame with a sequence that starts at 1 for the join snapshot and increases by 1 for each later admitted payload, in queue order, with no gaps. The sequence is per member (per connection; reconnecting restarts at 1), not per room, and records admission to the outgoing queue, not delivery or acknowledgement by the peer. A payload that is not admitted (excluded or unknown member, empty encoder result, encoder error, queue overflow) uses no sequence; a socket write failure ends the member.

What this means in practice:

- **The join snapshot is sequence 1.** `Join` calls `Snapshot`, then frames the replacement snapshot as sequence 1 before it closes the existing connection for that user. Anything `Handle(EventJoin)` sends to the new member is sequence 2 or later. A send that `Snapshot` makes through `RoomContext` is admitted to the existing connection's queue as an ordinary frame with its next sequence only if `Frame` returns a non-empty result and the queue accepts it.
- **Reconnecting restarts at 1.** A reconnect is a new `Join` with a new `Peer`, and it starts a new counter.
- **A failed join does not close the existing connection or admit the new peer, with one exception.** If `Snapshot` fails, or `Frame` returns an error for the replacement snapshot, `Join` returns that error. If the framed snapshot is nil or empty, `Join` returns `ErrEmptyFrame`, because sequence 1 cannot be skipped. The failure itself does not close, rewind or skip the existing connection, and the new peer is not admitted. Sends that `Snapshot` made through `RoomContext` are not rolled back. An admitted send keeps its sequence. An empty `Frame` result is skipped and consumes no sequence. A `Frame` error or queue overflow closes the existing connection, and the rejected payload consumes no sequence. `RoomContext` reports no error for any send, so `Snapshot` does not see the closure. `Join` then still frames the replacement snapshot as sequence 1; if that framing fails, `Join` returns the error with the existing connection already closed.
- **An empty result sends nothing.** For a later payload, a nil or empty `Frame` result sends nothing to that member. No sequence is used and the member stays connected.
- **An encoder error ends the member.** A non-nil error from `Frame` closes that member, as queue overflow does. No sequence is used and nothing is logged or recorded, so the client must reconnect and will restart at 1.
- **Queue overflow ends the member.** A full outbound queue closes that member and uses no sequence.
- **Excluded and unknown members are never framed.** A payload addressed to a member that `BroadcastExcept` excludes, or to a user with no live connection, never reaches `Frame` and uses no sequence.
- **`Frame` runs on the room goroutine.** It is called from the same single-owner loop as `Handle` and `Snapshot`, so a slow encoder stalls the room. A panic in `Frame` is not recovered and crashes the process, as a panic in `Handle` or `Snapshot` does. Keep the encoder fast and total.
- **The bytes belong to the room after `Frame` returns.** `payload` is a copy made for that member, so `Frame` may inspect or change it without affecting other members or the caller. The slice `Frame` returns becomes the queued buffer and is owned by the room. Do not retain it or modify it after returning.

## Deliberate limits

- Single-process, in-memory only — no distributed pub/sub, no cross-instance presence; [running more than one instance](running-more-than-one-instance.md) covers routing a room to one process.
- No persistence or replay of room state across a restart or past a room's eviction.
- No automatic game rules, bot AI, or matchmaking — `Logic` is entirely host-written.
- No configurable backpressure policy beyond "close the slow peer."
- Presence is per process: `WithPing` keeps it honest about dead connections, but it cannot span instances.

See [limitations](../limitations.md) for the full list and the numeric defaults.
