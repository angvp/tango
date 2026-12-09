# Guide: app checks

An `App` may optionally implement one extra method to contribute checks enforced by `tango check`, without changing the required `App` interface (`Name() string`, `Register(*Registry) error`) at all:

```go
type Checker interface {
	Checks() []AppCheck
}

type AppCheck struct {
	Description string
	Err         error // nil means the check passed
	Level       CheckLevel // Failure (the zero value) or Warning
}
```

```go
func (a App) Checks() []tango.AppCheck {
	return []tango.AppCheck{
		{Description: "at least one post exists", Err: a.validateHasPosts()},
	}
}
```

After `RunRegistration` completes, `Registry.Checks()` aggregates every installed app's `Checks()` result (apps that don't implement `Checker` are skipped, not an error) in `InstalledApps` order:

```go
checks := registry.Checks()
for _, c := range checks {
	if c.Err != nil {
		fmt.Println("FAIL:", c.Description, c.Err)
	}
}
```

`Level` says what a non-nil `Err` means. The zero value, `tango.Failure`, fails the check as it always has. `tango.Warning` is printed by `tango check` as `warning: <Description>: <error>` and leaves the exit status alone: use it for advice a deployment may knowingly ignore.

### The production audit

When `Config.Environment` is `"production"` (any case), `tango check` also audits the config itself:

| Finding | Level |
|---|---|
| `SecretKey` is not set | Warning |
| `SecretKey` is set and shorter than 32 bytes | Failure |
| `Addr` is a loopback address (`127.0.0.1`, `localhost`, `[::1]`) | Warning |

The `Addr` warning is a warning because a server behind a proxy on the same host is legitimately on loopback. The key's value is never printed, only its length. Any other `Environment` runs no audit; `tango check` prints which tier it read, so a misspelt name shows.

`tango.Check(config)` and the generated `-check` flag both enforce app checks automatically. If any check returns a non-nil `Err`, `tango.Check` returns one aggregated error listing every failing check's `Description`; passing checks and apps that don't implement `Checker` do not affect the result. This means `tango check` validates registration, route compilation, and installed-app checks in one pass.
