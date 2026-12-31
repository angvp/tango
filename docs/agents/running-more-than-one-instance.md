# Agent Recipe: Running More Than One Instance

Use this when advising on, or documenting, an app that runs on more than one server process (replicas, a balancer, an overlapping rolling deploy).

Canonical files: `internal/security/ratelimit.go`, `ratelimit/limiter.go`, `realtime/hub.go`, `accounts/outbox.go`, `accounts/mail.go`. Human guide: `docs/guides/running-more-than-one-instance.md`.

## Rule

- Database rows are shared across instances: admin and `accounts` sessions, accounts, and reset and verification tokens. A session or emailed link works on every instance.
- Durable Tasks (`tasks.md`) are database rows too: any instance or a separate `-worker` runs them, and two workers never hold one Task while its lease lasts. `accounts.WithTasks()` makes reset and verification mail survive an instance dying; the per-address cooldown stays per instance.
- Memory is per instance: the failed-login limiter (5 per minute per address, on admin login, `accounts` login and registration), the accounts created per address (10 an hour, `accounts.WithRegistrationLimit`), `ratelimit.Limiter` buckets, `realtime.Hub` rooms and the `accounts` mail outbox and five-minute cooldown. With N instances the limits weaken by up to N, rooms split, and a queued email is lost if its instance dies.
- Advise the workaround, not new code: rate-limit login, registration and mail paths at the proxy or CDN; route every connection for a realtime room to one instance by a stable room key; run `-migrate` once per deploy.
- Cache and uploaded files are separate concerns with their own answers: `cache/local` is per process and `cache/redis` or `cache/memcache` is shared by every instance; `storage/local` is one machine's disk and `storage/s3` is reachable from every instance (and so is `storage/gcs`, which is experimental). A shared cache or shared object storage fixes only that: neither makes the login limiter, `ratelimit` buckets, `realtime` rooms or the `accounts` mail outbox shared.
- The login limiter keys on the connection's remote address and reads no forwarded header unless told which proxies to trust: `admin.WithTrustedProxies` and `accounts.WithTrustedProxies` (opt-in; direct deployments need nothing). On a platform that sets a header such as `X-Real-IP` and publishes no networks (Railway), use `tango.ClientIPFromHeader("X-Real-IP")` in `Config.Middleware` instead; whoever reaches the app without the edge can forge it. Behind a proxy with neither, every user shares one bucket.

## Don't

- Do not add a shared-state layer for the login limiter, `ratelimit`, realtime rooms or the `accounts` outbox (a database- or Redis-backed limiter, hub or queue): it is deferred until one of the four triggers in the human guide is met.
- Do not present `cache/redis`, `cache/memcache` or `storage/s3` or `storage/gcs` as the fix for rate limits, rooms or mail state.
- Do not give vendor-specific proxy configuration as tested behaviour; tanGO does not test the edge layer.
- Do not state that realtime rooms work across instances.
