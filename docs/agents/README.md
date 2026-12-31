# tanGO agent context pack

Read `AGENTS.md` first. Then choose only the recipes needed for the task; this keeps local context small while preserving tanGO's non-negotiable conventions.

## New application or local feature

Read in this order:

1. `project-shape.md` — choose Small, Medium, or Hexagonal only when earned.
2. `routing.md` — connect Views to named URLs.
3. `models.md` and `migrations.md` — only when persistent data is needed.
4. `admin-registration.md` — only when the model belongs in admin.
5. `checklist.md` — before declaring work complete.

## Add only the capability needed

- Authentication: `auth-and-accounts.md`; use `jwt-auth.md` for stateless API/WebSocket tokens.
- Outgoing email: `mail.md`.
- File uploads and durable storage: `storage.md`.
- Caching recomputable reads: `cache.md`.
- Relationships, reading a list with its related rows, or filtering by a related row: `relationships.md`.
- Reusable package: `reusable-apps.md`.
- Request cross-cutting concern: `middleware.md`; use `ratelimit.md` for quotas and `observability.md` for logs/metrics.
- Security headers, a Content-Security-Policy, or inline script and style under a nonce, including the admin under a policy: `content-security-policy.md`; pair with `middleware.md`.
- Reading, checking and drawing a host-owned HTML form (experimental): `forms.md`.
- A host-owned HTML form that needs CSRF protection, with or without login: see `middleware.md` ("CSRF For Host Forms") and `docs/guides/csrf.md`.
- `sitemap.xml`, `robots.txt`, hreflang alternates or JSON-LD: `seo.md`.
- An operational overview at `/admin/` (database and migration status, recent request and job activity): `admin-dashboard.md`; pair with `observability.md`.
- Publishing or exporting an OpenAPI document or Swagger UI for the routes: `openapi.md`.
- Letting AI agents call routes as tools over MCP (experimental): `mcp.md`; pair with `jwt-auth.md` for who may call them.
- Locale-aware text: `i18n.md`.
- Live rooms/WebSockets: `realtime.md`; pair with `application-lifecycle.md` for graceful shutdown.
- Work that must survive a restart and be retried, or mail that must not be lost (experimental): `tasks.md`; pair with `mail.md` for the sender.
- Recurring work: `jobs.md`; pair with `application-lifecycle.md` because Jobs run only through `ServeContext`.
- Startup, addresses, production defaults and containers: `configuration-and-deployment.md`.
- Tests on both databases: `testing.md`.
- The `tango tui` dashboard (changing or documenting it): `tui.md`.
- Looking at or changing data from a prompt, calling a project helper, or changing the `tango shell` console: `shell.md`.
- Running on more than one server process (replicas, a balancer): `running-more-than-one-instance.md`.

Guides without a recipe, read directly when needed:

- App checks for `-check`: `docs/guides/app-checks.md`.
- Hashed static assets, `url` in templates, or pagination of a public list: `docs/guides/public-page-helpers.md`.
- Compressing a route's responses with `tango.Compress()`, or deciding to leave it to a proxy: `docs/guides/compression.md`.
- Views, binding and HTML responses: `docs/guides/context-and-binding.md`.
- Persistence beyond models (`db.Store` CRUD, raw SQL): `docs/guides/persistence-crud-and-raw-sql.md`.
- SQLite, PostgreSQL and MySQL setup: `docs/guides/sqlite-and-postgresql-setup.md`.

## Escalate deliberately

Use the referenced human guide or runnable example when a recipe says the surface is intentionally limited, the task combines multiple capabilities, or the app needs behavior outside the documented public API. Never solve that by importing `internal/` packages or copying framework internals.
