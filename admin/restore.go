package admin

import (
	"errors"
	"net/http"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/model"
)

// trashParam is the changelist query parameter that lists a model's
// soft-deleted rows instead of its live ones.
const trashParam = "trash"

// deletedFieldOf returns the model's tango:"deleted" field, if it has one.
func deletedFieldOf(meta model.ModelMeta) (model.FieldMeta, bool) {
	for _, field := range meta.Fields {
		if field.Deleted {
			return field, true
		}
	}
	return model.FieldMeta{}, false
}

// restoreView unmarks a soft-deleted row and sends staff back to the trash. It
// is a POST only, with the same session CSRF check as every other write.
func restoreView(store *db.Store, registration ModelRegistration, nav []navItem, brand Branding) tango.View {
	meta := registration.Model
	basePath := "/admin/" + db.ColumnName(meta.Name) + "/"
	trashPath := basePath + "?" + trashParam + "=1"

	return func(ctx *tango.Context) error {
		pkField, err := primaryKeyField(meta)
		if err != nil {
			return err
		}
		key, ok := parseRowKey(pkField.Type, ctx.Param("pk"))
		if !ok {
			return notFound(ctx)
		}
		pkValue := key.typed()
		if ctx.Request().Method != http.MethodPost {
			return methodNotAllowed(ctx)
		}
		if err := ctx.Request().ParseForm(); err != nil {
			return err
		}
		if !verifySessionCSRF(ctx) {
			return forbiddenCSRF(ctx)
		}
		if err := store.Restore(ctx.Context(), meta, pkValue); err != nil {
			switch {
			case errors.Is(err, db.ErrNotFound):
				return notFound(ctx)
			case errors.Is(err, db.ErrInvalidForeignKey), isForeignKeyViolation(err):
				return restoreRefused(ctx, meta, registration.Options, basePath, nav, brand)
			}
			return err
		}
		setOutcome(ctx, "admin.outcome.restored", displayNoun(meta, registration.Options))
		return ctx.Redirect(trashPath)
	}
}

// restoreRefused answers a restore the store refused because the row's parent
// is still deleted. It is a 409 page with the reason, not an error.
func restoreRefused(ctx *tango.Context, meta model.ModelMeta, opts adminregistry.Options, basePath string, nav []navItem, brand Branding) error {
	noun := displayNoun(meta, opts)
	title := i18n.T(ctx.Context(), "admin.restore.title", "Restore this %s", noun)
	return render(ctx, http.StatusConflict, deleteTemplate, deletePageData{
		chrome:   chrome{Nav: nav, Active: meta.Name, Brand: brand}.withContext(ctx.Context()).withCrumbs(crumb{Label: sectionName(meta, opts), Href: basePath}, crumb{Label: title}).withPageTitle(title),
		Singular: noun,
		Error:    i18n.T(ctx.Context(), "admin.restore.refused", "This %s cannot be restored because a row it belongs to is still deleted. Restore that row first.", noun),
	})
}
