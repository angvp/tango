package admin

import (
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/model"
)

// site is what every admin page and helper needs to answer a request: the
// store, the models and their admin registrations, and the navigation and
// branding fixed when the admin was installed. It is built once in New and
// passed whole, so a helper that labels a related row or loads the choices
// of a foreign key takes one value, and the rules for finding a model's
// options live on it.
type site struct {
	store  *db.Store
	models *model.Registry
	reg    *adminregistry.Registry
	// root is the path the admin is served at (see WithPath).
	root  string
	nav   []navItem
	brand Branding
	// history records each change in the row's history (see WithHistory).
	history bool
}
