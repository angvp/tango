package accounts

import (
	"embed"
	"net/http"

	"github.com/angvp/tango"
	"github.com/angvp/tango/internal/staticasset"
)

// assetRoutePrefix is where accounts serves its own static files. Each URL
// carries a hash of the file's exact bytes, so the response can be cached
// immutably and a cached copy can never be stale.
const assetRoutePrefix = "/accounts/_assets/"

//go:embed assets/accounts.css
var assetFiles embed.FS

// accountsStylesheet styles the error paragraph of the account pages. The
// pages reference it instead of carrying an inline style, so a strict
// Content-Security-Policy keeps the error's colour.
var accountsStylesheet = staticasset.New(assetFiles, assetRoutePrefix, "assets/accounts.css", "text/css; charset=utf-8")

// stylesheetLinkTag links the accounts stylesheet from every account page.
var stylesheetLinkTag = `<link rel="stylesheet" href="` + accountsStylesheet.URL + `">`

// assetRoute serves the accounts stylesheet at its hashed URL. It is public,
// since it contains no data.
func assetRoute() tango.Route {
	return tango.Path(http.MethodGet, accountsStylesheet.URL, accountsStylesheet.Serve, hiddenPage)
}
