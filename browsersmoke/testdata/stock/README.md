# Stock page fixture assets

Test data for `stock_page_test.go` only. tanGO ships neither library; nothing
outside the `browsersmoke` test module serves these files.

| File | Package | Version | License | Source |
| --- | --- | --- | --- | --- |
| `htmx-2.0.11.min.js` | `htmx.org` | 2.0.11 | 0BSD (`htmx-LICENSE`) | `dist/htmx.min.js` of https://registry.npmjs.org/htmx.org/-/htmx.org-2.0.11.tgz |
| `alpine-csp-3.17.6.min.js` | `@alpinejs/csp` | 3.17.6 | MIT | `dist/cdn.min.js` of https://registry.npmjs.org/@alpinejs/csp/-/csp-3.17.6.tgz |

Tarball integrity, as published by the npm registry and checked on download (2026-12-07):

- `htmx.org-2.0.11.tgz`: `sha512-Thx/WtpeOQqSrqBCw/A1cwGJGg4UrVa3+sW0GmrM3p4gJgO89ecH4qtbnyzDDWFvBTqjnIMCgELTNt636dtamA==`
- `csp-3.17.6.tgz`: `sha512-QK16UCE0RKyjeq2adGJkXsnDJ86hMensjw93+BybnEgcUz4dMy+e0lhucWjCZpNoKqfiyUBqYHckwVMOCanNuQ==`

SHA-256 of the copied files:

- `htmx-2.0.11.min.js`: `d6fdc75f204e6bdefa99b69bf1e6d4ac69b8a364f77929f45c13476b4000f717`
- `alpine-csp-3.17.6.min.js`: `4f1fac7f289fcd8ef4d00f8d0d99a002afe0bcc98c8807bc585b0992bf7fc892`

`stock.js` and `stock.css` are the fixture's own host code.
