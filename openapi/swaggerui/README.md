# Vendored Swagger UI

`assets/` holds three files from the `swagger-ui-dist` npm package, release
**5.36.0** (Apache-2.0; `LICENSE` and `NOTICE` are kept beside them):

| file | sha256 |
|---|---|
| `swagger-ui-bundle.js` | `b164c5a22535e40dae08c00271674a67e437ec195098c55fcedf8ffac7ac3c88` |
| `swagger-ui.css` | `7eb9f5a125e4bc9b3f0b71869b66d1a3d7c501f972f53d44ef91c2ae6c5bda5e` |

Only the bundle and the stylesheet are used; the package's `index.html`,
standalone preset and source maps are left out.

## Updating

1. In an empty directory outside the repository: `npm pack swagger-ui-dist@<version>` (npm checks the tarball's integrity), then extract it.
2. Copy `swagger-ui-bundle.js`, `swagger-ui.css`, `LICENSE` and `NOTICE` into `assets/`.
3. Update `Version` in `swaggerui.go` and the table above (`shasum -a 256`).
4. Run `go test ./openapi/...` and open `/docs/` in a browser against an app with a documented route.
5. Record the version in the changelog.

## Under a Content-Security-Policy

`WithContentSecurityPolicy` serves the page under the application's policy with the three changes Swagger UI needs: `style-src` allows `'unsafe-inline'`, `img-src` allows `data:`, and `connect-src` allows `'self'`. The changes apply to the UI page's route only. See the [content security policy guide](../../docs/guides/content-security-policy.md#swagger-ui).
