package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"unicode/utf8"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/modelmeta"
	"github.com/angvp/tango/model"
)

// historySegment, under the root, is the page of every change. A model's path never starts with an
// underscore, so it cannot collide with a model named History.
const (
	historySegment = "_history/"
	historyNavKey  = "_history"
)

// The general page's filter parameters.
const (
	historyModelParam   = "model"
	historyAccountParam = "account"
)

// historyRow is one Change record as a page shows it.
type historyRow struct {
	When string
	Who  string
	// Model and Label name the row, and Href is its own history page, empty
	// when it has none. The page of one row leaves them out.
	Model string
	Label string
	Href  string
	// Key is the row's key, set when the label is something else, because
	// several rows can share a label.
	Key    string
	Action string
	// Origin names the row whose delete or restore took this one along.
	Origin string
	// Changes are the fields, each with its values when they were kept.
	Changes []string
}

type historyPageData struct {
	chrome
	// Gone says that the row of a row's page no longer exists or is in the
	// trash.
	Gone string
	// All marks the page of every change, which has filters and names the row
	// of each record.
	All        bool
	Filters    []filterControl
	Filtered   bool
	BasePath   string
	Rows       []historyRow
	TotalPages int
	PageLinks  []pageLink
	HasPrev    bool
	HasNext    bool
	PrevHref   string
	NextHref   string
}

// historyPage reads the requested page of the records matching where, newest
// first, into data. params are the filters its page links carry.
func (s site) historyPage(ctx *tango.Context, data *historyPageData, where []db.Condition, params url.Values) ([]AdminChangeRecord, error) {
	query := db.Query{Where: where, OrderBy: []string{"-ID"}}
	total, err := s.store.Count(ctx.Context(), changeRecordMeta(), query)
	if err != nil {
		return nil, err
	}
	paged := tango.Paginate(parsePage(ctx.Query("page")), pageSize, total)
	query.Limit, query.Offset = paged.Limit, paged.Offset
	var records []AdminChangeRecord
	if err := s.store.List(ctx.Context(), changeRecordMeta(), query, &records); err != nil {
		return nil, err
	}
	data.Rows = make([]historyRow, len(records))
	for i, record := range records {
		if data.Rows[i], err = s.historyRowOf(ctx.Context(), record); err != nil {
			return nil, err
		}
	}
	data.TotalPages = paged.TotalPages
	data.PageLinks = withPageHrefs(pageLinks(paged), params)
	data.HasPrev, data.PrevHref = paged.HasPrev, pageHref(params, paged.PrevPage)
	data.HasNext, data.NextHref = paged.HasNext, pageHref(params, paged.NextPage)
	return records, nil
}

// rowHistoryView lists the Change records of one row, newest first. It answers
// for a row that is gone too, as long as there are records of it.
func rowHistoryView(s site, registration ModelRegistration) tango.View {
	meta, opts := registration.Model, registration.Options
	basePath := modelAdminPath(s.root, meta.Name)
	pageChrome := chrome{Nav: s.nav, Active: meta.Name, Brand: s.brand}

	return func(ctx *tango.Context) error {
		pkField, err := primaryKeyField(meta)
		if err != nil {
			return err
		}
		key, ok := parseRowKey(pkField.Type, ctx.Param("pk"))
		if !ok {
			return notFound(ctx)
		}
		title := i18n.T(ctx.Context(), "admin.history.title", "History")
		data := historyPageData{}
		records, err := s.historyPage(ctx, &data, []db.Condition{
			{Field: "Model", Op: db.OpEq, Value: meta.Name},
			{Field: "RowKey", Op: db.OpEq, Value: cutText(key.text(), maxHistoryText)},
		}, nil)
		if err != nil {
			return err
		}

		row := reflect.New(meta.Type)
		err = s.store.Get(ctx.Context(), meta, key.typed(), row.Interface())
		if err == nil {
			data.chrome, err = rowChrome(ctx, s.newListRenderer(ctx.Context(), meta, opts), pageChrome, sectionName(meta, opts),
				basePath, basePath+url.PathEscape(key.text())+"/", row.Elem(), crumb{Label: title})
			if err != nil {
				return err
			}
		} else if errors.Is(err, db.ErrNotFound) {
			label := key.text()
			if len(records) > 0 {
				label = records[0].Label
			} else if trashed, err := rowOf(ctx.Context(), s.store, meta, pkField, key.typed()); errors.Is(err, db.ErrNotFound) {
				return notFound(ctx)
			} else if err != nil {
				return err
			} else if label, err = s.newListRenderer(ctx.Context(), meta, opts).identityOf(trashed); err != nil {
				return err
			}
			data.Gone = i18n.T(ctx.Context(), "admin.history.gone", "This %s is deleted: %s", displayNoun(meta, opts), label)
			data.chrome = pageChrome.withContext(ctx.Context()).withCrumbs(crumb{Label: sectionName(meta, opts), Href: basePath}, crumb{Label: title})
		} else {
			return err
		}
		data.chrome = data.withPageTitle(title)
		return render(ctx, http.StatusOK, historyTemplate, data)
	}
}

// historyView lists every Change record, newest first, filtered by model and
// by account. It is the way to the history of a row that is gone.
func historyView(s site, registrations []ModelRegistration) tango.View {
	return func(ctx *tango.Context) error {
		title := i18n.T(ctx.Context(), "admin.history.all_title", "Change history")
		data := historyPageData{All: true, BasePath: s.root + historySegment}
		data.chrome = chrome{Nav: s.nav, Active: historyNavKey, Brand: s.brand}.withContext(ctx.Context()).withPageTitle(title)

		models := filterControl{Key: historyModelParam, ID: "history-model", Label: i18n.T(ctx.Context(), "admin.history.model", "Model")}
		for _, registration := range registrations {
			if s.tracks(registration.Options) {
				models.Options = append(models.Options, filterOption{Value: registration.Model.Name, Text: sectionName(registration.Model, registration.Options)})
			}
		}
		accounts := filterControl{Key: historyAccountParam, ID: "history-account", Label: i18n.T(ctx.Context(), "admin.history.who", "Who")}
		accountMeta, ok := s.models.Get("AdminUser")
		if !ok {
			return errors.New("tango admin: the AdminUser model is not registered")
		}
		var users []AdminUser
		if err := s.store.List(ctx.Context(), accountMeta, db.Query{OrderBy: []string{"Username"}}, &users); err != nil {
			return err
		}
		for _, user := range users {
			accounts.Options = append(accounts.Options, filterOption{Value: strconv.FormatInt(user.ID, 10), Text: user.Username})
		}

		params := url.Values{}
		var where []db.Condition
		if name, ok := choose(ctx, &models); ok {
			params.Set(historyModelParam, name)
			where = append(where, db.Condition{Field: "Model", Op: db.OpEq, Value: name})
		}
		if raw, ok := choose(ctx, &accounts); ok {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return err
			}
			params.Set(historyAccountParam, raw)
			where = append(where, db.Condition{Field: "AccountID", Op: db.OpEq, Value: id})
		}
		data.Filters, data.Filtered = []filterControl{models, accounts}, len(where) > 0
		data.chrome = data.withReturnTo(changelistHref(s.root+historySegment, params))
		if _, err := s.historyPage(ctx, &data, where, params); err != nil {
			return err
		}
		return render(ctx, http.StatusOK, historyTemplate, data)
	}
}

// choose selects the option the request names in filter and puts "Any" ahead
// of the options. A value that is not an option is ignored.
func choose(ctx *tango.Context, filter *filterControl) (string, bool) {
	chosen, found := ctx.Query(filter.Key), false
	for i, option := range filter.Options {
		if option.Value == chosen {
			filter.Options[i].Selected, found = true, true
		}
	}
	everything := filterOption{Text: i18n.T(ctx.Context(), "admin.history.any", "Any"), Selected: !found}
	filter.Options = append([]filterOption{everything}, filter.Options...)
	return chosen, found
}

// historyRowOf describes one record. Its model may have been renamed or left
// out since, and then it is named as it was written and links nowhere.
func (s site) historyRowOf(ctx context.Context, record AdminChangeRecord) (historyRow, error) {
	var changes []fieldChange
	if err := json.Unmarshal([]byte(record.Changes), &changes); err != nil {
		return historyRow{}, fmt.Errorf("tango admin: read change record %d: %w", record.ID, err)
	}
	row := historyRow{
		When:  record.CreatedAt.UTC().Format("2006-01-02 15:04:05 UTC"),
		Who:   record.Username,
		Model: record.Model,
		Label: record.Label,
	}
	if record.RowKey != record.Label {
		row.Key = record.RowKey
	}
	registration, known := s.reg.Get(record.Model)
	if known {
		row.Model = capitalizeFirst(displayNoun(registration.Model, registration.Options))
		// A key as long as the limit may have been cut, and then it names no row.
		if s.tracks(registration.Options) && utf8.RuneCountInString(record.RowKey) < maxHistoryText {
			row.Href = modelAdminPath(s.root, record.Model) + url.PathEscape(record.RowKey) + "/history/"
		}
	}
	switch record.Action {
	case changeCreated:
		row.Action = i18n.T(ctx, "admin.history.created", "Created")
	case changeEdited:
		row.Action = i18n.T(ctx, "admin.history.edited", "Edited")
	case changeDeleted:
		row.Action = i18n.T(ctx, "admin.history.deleted", "Deleted")
	case changeRestored:
		row.Action = i18n.T(ctx, "admin.history.restored", "Restored")
	default:
		row.Action = record.Action
	}
	if record.OriginModel != "" {
		noun, label := record.OriginModel, record.OriginLabel
		if origin, ok := s.reg.Get(record.OriginModel); ok {
			noun = displayNoun(origin.Model, origin.Options)
		}
		if label == "" {
			label = record.OriginKey
		}
		row.Origin = i18n.T(ctx, "admin.history.origin", "Together with %s: %s", noun, label)
	}
	for _, change := range changes {
		row.Changes = append(row.Changes, changeText(ctx, registration, change))
	}
	return row, nil
}

// changeText is one field of a record: its label, then its values if they were
// kept. registration is the zero value for a model that is not registered.
func changeText(ctx context.Context, registration ModelRegistration, change fieldChange) string {
	label := listHeader(change.Field, registration.Options)
	field, _ := modelmeta.Field(registration.Model, change.Field)
	switch {
	case change.Before != nil && change.After != nil:
		return i18n.T(ctx, "admin.history.changed_value", "%s: %s → %s", label,
			valueText(ctx, field, *change.Before, change.BeforeCut), valueText(ctx, field, *change.After, change.AfterCut))
	case change.Before != nil:
		return i18n.T(ctx, "admin.history.value", "%s: %s", label, valueText(ctx, field, *change.Before, change.BeforeCut))
	case change.After != nil:
		return i18n.T(ctx, "admin.history.value", "%s: %s", label, valueText(ctx, field, *change.After, change.AfterCut))
	}
	return label
}

func valueText(ctx context.Context, field model.FieldMeta, text string, cut bool) string {
	switch {
	case text == "":
		return emptyCellText
	case cut:
		return i18n.T(ctx, "admin.history.cut", "%s… (cut)", text)
	case field.Type != nil && field.Type.Kind() == reflect.Bool && text == "true":
		return i18n.T(ctx, "admin.boolean.yes", "Yes")
	case field.Type != nil && field.Type.Kind() == reflect.Bool && text == "false":
		return i18n.T(ctx, "admin.boolean.no", "No")
	}
	return text
}

var historyTemplate = cloneWithContent(`{{define "content"}}
<header class="topbar">
  <div class="inline-row">
    {{template "menuBtn" .}}
    <div>{{template "breadcrumbs" .}}<h1 class="topbar-title">{{.PageTitle}}</h1></div>
  </div>
</header>
<div class="content-body">
  <div class="card changelist-card">
    <div class="card-header">
      {{if .All}}<form method="get" class="flex flex-wrap items-end gap-3 w-full">
        {{range .Filters}}<div class="flex flex-col gap-1">
          <label for="{{.ID}}" class="field-caption">{{.Label}}</label>
          <select id="{{.ID}}" name="{{.Key}}" class="input">{{range .Options}}<option value="{{.Value}}"{{if .Selected}} selected{{end}}>{{.Text}}</option>{{end}}</select>
        </div>{{end}}
        <button type="submit" class="btn-secondary shrink-0">{{.T "admin.history.filter" "Filter"}}</button>
        {{if .Filtered}}<a href="{{.BasePath}}" class="btn-ghost mb-1">{{.T "admin.list.clear_filters" "Clear filters"}}</a>{{end}}
      </form>{{end}}
      {{with .Gone}}<p class="history-cell text-sm font-medium text-ink">{{.}}</p>{{end}}
      <p class="mt-3 text-sm text-ink-muted">{{.T "admin.history.scope" "Changes made from the admin. Changes made in other ways are not listed."}}</p>
    </div>
    {{if .Rows}}
    <div class="table-wrap history-table">
      <table class="table-admin table-comfortable">
        <caption class="sr-only">{{.PageTitle}}</caption>
        {{$when := .T "admin.history.when" "When"}}{{$who := .T "admin.history.who" "Who"}}{{$model := .T "admin.history.model" "Model"}}{{$row := .T "admin.history.row" "Row"}}{{$action := .T "admin.history.action" "Action"}}{{$fields := .T "admin.history.fields" "Changed"}}
        <thead><tr><th scope="col">{{$when}}</th><th scope="col">{{$who}}</th>{{if .All}}<th scope="col">{{$model}}</th><th scope="col">{{$row}}</th>{{end}}<th scope="col">{{$action}}</th><th scope="col">{{$fields}}</th></tr></thead>
        <tbody>
        {{range .Rows}}<tr>
          <td><span class="cell-label">{{$when}}</span>{{.When}}</td>
          <td><span class="cell-label">{{$who}}</span>{{.Who}}</td>
          {{if $.All}}<td><span class="cell-label">{{$model}}</span>{{.Model}}</td>
          <td><span class="cell-label">{{$row}}</span><div class="history-cell">{{if .Href}}<a href="{{.Href}}" class="underline">{{.Label}}</a>{{else}}{{.Label}}{{end}}{{with .Key}}<p class="hint-small">{{$.T "admin.history.key" "Key: %s" .}}</p>{{end}}</div></td>{{end}}
          <td><span class="cell-label">{{$action}}</span><div class="history-cell">{{.Action}}{{with .Origin}}<p class="hint-small">{{.}}</p>{{end}}</div></td>
          <td><span class="cell-label">{{$fields}}</span><div class="history-cell">{{range .Changes}}<div>{{.}}</div>{{end}}</div></td>
        </tr>{{end}}
        </tbody>
      </table>
    </div>
    {{if gt .TotalPages 1}}<div class="pagination">
      <nav class="pagination-pages" aria-label="{{.T "admin.pagination.label" "Pagination"}}">
        {{if .HasPrev}}<a href="{{.PrevHref}}" class="page-link" aria-label="{{.T "admin.pagination.previous" "Previous page"}}">&larr;</a>{{end}}
        {{range .PageLinks}}{{if .Ellipsis}}<span class="page-ellipsis">&hellip;</span>{{else if .Current}}<span class="page-link page-link-current" aria-current="page">{{.Number}}</span>{{else}}<a href="{{.Href}}" class="page-link">{{.Number}}</a>{{end}}{{end}}
        {{if .HasNext}}<a href="{{.NextHref}}" class="page-link" aria-label="{{.T "admin.pagination.next" "Next page"}}">&rarr;</a>{{end}}
      </nav>
    </div>{{end}}
    {{else}}
    <div class="empty-state"><p class="empty-state-title">{{if .Filtered}}{{.T "admin.history.no_match" "No changes match the selected filters."}}{{else}}{{.T "admin.history.empty" "No changes yet."}}{{end}}</p></div>
    {{end}}
  </div>
</div>
{{end}}`)
