package admin

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/model"
)

func editView(s site, registration ModelRegistration, files *fileFields) tango.View {
	meta := registration.Model
	basePath := "/admin/" + db.ColumnName(meta.Name) + "/"
	pageChrome := chrome{Nav: s.nav, Active: meta.Name, Brand: s.brand}

	return func(ctx *tango.Context) error {
		title := i18n.T(ctx.Context(), "admin.edit.title", "Edit %s", displayNoun(meta, registration.Options))
		pkField, err := primaryKeyField(meta)
		if err != nil {
			return err
		}

		key, ok := parseRowKey(pkField.Type, ctx.Param("pk"))
		if !ok {
			return notFound(ctx)
		}
		pkValue := key.typed()

		switch ctx.Request().Method {
		case http.MethodGet, http.MethodHead:
			instancePtr := reflect.New(meta.Type)
			if err := s.store.Get(ctx.Context(), meta, pkValue, instancePtr.Interface()); err != nil {
				if errors.Is(err, db.ErrNotFound) {
					return notFound(ctx)
				}
				return err
			}

			rc, err := rowChrome(ctx, s.newListRenderer(ctx.Context(), meta, registration.Options), pageChrome, sectionName(meta, registration.Options), basePath, "", instancePtr.Elem())
			if err != nil {
				return err
			}
			fields := s.buildFormFields(ctx.Context(), meta, registration.Options, instancePtr.Elem(), formOptionsFromRequest(ctx, files))
			return render(ctx, http.StatusOK, formTemplate, s.editPage(ctx.Context(), rc, title, meta, registration.Options, fields, "", csrfTokenFromRequest(ctx.Request())))

		case http.MethodPost:
			existingPtr := reflect.New(meta.Type)
			if err := s.store.Get(ctx.Context(), meta, pkValue, existingPtr.Interface()); err != nil {
				if errors.Is(err, db.ErrNotFound) {
					return notFound(ctx)
				}
				return err
			}

			sub, subErr := readSubmission(ctx, files)
			if errors.Is(subErr, errSubmissionCSRF) {
				return forbiddenCSRF(ctx)
			}

			rc, err := rowChrome(ctx, s.newListRenderer(ctx.Context(), meta, registration.Options), pageChrome, sectionName(meta, registration.Options), basePath, "", existingPtr.Elem())
			if err != nil {
				return err
			}
			if subErr != nil {
				fieldErrors, formError, handled := sub.problem(ctx.Context(), subErr)
				if !handled {
					return subErr
				}
				formOpts := formOptionsFromRequest(ctx, files)
				formOpts.FieldErrors = fieldErrors
				formOpts.Submitted = sub.values
				fields := s.buildFormFields(ctx.Context(), meta, registration.Options, existingPtr.Elem(), formOpts)
				return render(ctx, http.StatusUnprocessableEntity, formTemplate, s.editPage(ctx.Context(), rc, title, meta, registration.Options, fields, formError, csrfTokenFromRequest(ctx.Request())))
			}
			instancePtr := reflect.New(meta.Type)
			if err := s.populateFromForm(ctx.Context(), instancePtr.Elem(), meta, registration.Options, sub.form, existingPtr.Elem()); err != nil {
				sub.discard(ctx)
				files.restore(instancePtr.Elem(), existingPtr.Elem())
				var refused *formFieldErrors
				if !errors.As(err, &refused) {
					return err
				}
				formOpts := formOptionsFromRequest(ctx, files)
				formOpts.FieldErrors = refused.messages
				formOpts.Submitted = sub.values
				fields := s.buildFormFields(ctx.Context(), meta, registration.Options, instancePtr.Elem(), formOpts)
				return render(ctx, http.StatusUnprocessableEntity, formTemplate, s.editPage(ctx.Context(), rc, title, meta, registration.Options, fields, "", csrfTokenFromRequest(ctx.Request())))
			}

			instancePtr.Elem().FieldByName(pkField.Name).Set(key.reflected())

			if err := s.saveEdit(ctx.Context(), meta, registration.Options, key, instancePtr.Elem()); err != nil {
				sub.discard(ctx)
				files.restore(instancePtr.Elem(), existingPtr.Elem())
				if unrecorded := (historyError{}); errors.As(err, &unrecorded) {
					return err
				}
				if errors.Is(err, db.ErrNotFound) {
					return notFound(ctx)
				}
				fieldErrors, formError, refused := storeFailure(ctx.Context(), err, meta, registration.Options)
				if !refused {
					return err
				}
				formOpts := formOptionsFromRequest(ctx, files)
				formOpts.FieldErrors = fieldErrors
				fields := s.buildFormFields(ctx.Context(), meta, registration.Options, instancePtr.Elem(), formOpts)
				return render(ctx, http.StatusUnprocessableEntity, formTemplate, s.editPage(ctx.Context(), rc, title, meta, registration.Options, fields, formError, csrfTokenFromRequest(ctx.Request())))
			}

			files.retire(ctx, existingPtr.Elem(), instancePtr.Elem())
			setOutcome(ctx, "admin.outcome.saved", displayNoun(meta, registration.Options))
			return ctx.Redirect(basePath)

		default:
			return methodNotAllowed(ctx)
		}
	}
}

// rowChrome is the page chrome for a row's pages: the model, the row's label
// and then any tail steps. The label is a link to rowHref unless that is
// empty, which makes it the current step when no tail follows.
func rowChrome(ctx *tango.Context, cells listRenderer, base chrome, section, basePath, rowHref string, row reflect.Value, tail ...crumb) (chrome, error) {
	label, err := cells.identityOf(row)
	if err != nil {
		return chrome{}, err
	}
	trail := append([]crumb{{Label: section, Href: basePath}, {Label: label, Href: rowHref}}, tail...)
	return base.withContext(ctx.Context()).withCrumbs(trail...), nil
}

// editPage is the form page of an existing row, which links to its history
// when the admin keeps one.
func (s site) editPage(ctx context.Context, page chrome, title string, meta model.ModelMeta, opts adminregistry.Options, fields []formField, formError, csrfToken string) formPageData {
	data := formPage(ctx, page, title, meta, opts, fields, formError, csrfToken)
	data.HasHistory = s.tracks(opts)
	return data
}
