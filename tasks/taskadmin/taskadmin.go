// Package taskadmin adds one staff-only page to the admin that lists the
// Tasks given up on, and lets staff requeue or delete them.
//
// It is a separate package so that using tasks does not pull in the admin.
package taskadmin

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/tasks"
)

// Path is the page's path under the admin: /admin/tasks/, unless admin.WithPath
// moved the admin.
const Path = "tasks"

// rowLimit is how many rows each table shows.
const rowLimit = 100

// payloadLimit is how many bytes of a payload the page shows.
const payloadLimit = 1000

// New returns the app that adds the Tasks page to the admin, listed in the
// sidebar. Install it before admin.New, as admin.RegisterPage requires, and
// after the apps that declare task kinds, or the page will call their Tasks
// unhandled.
func New(store *db.Store) tango.App {
	return tango.NewApp("taskadmin", func(registry *tango.Registry) error {
		if store == nil {
			return errors.New("taskadmin: nil store")
		}
		return admin.RegisterPage(registry, admin.Page{
			Path:  Path,
			Title: "Tasks",
			Nav:   true,
			View:  view(registry, store),
		})
	})
}

// notices are the only messages a redirect can ask the page to show.
var notices = map[string]string{
	"requeued": "The Task is waiting to run again.",
	"deleted":  "The Task was deleted.",
	"missing":  "That Task is gone, or a worker holds it now.",
}

func view(registry *tango.Registry, store *db.Store) tango.View {
	return func(ctx *tango.Context) error {
		if ctx.Request().Method == http.MethodPost {
			return act(ctx, store)
		}
		return show(ctx, registry, store)
	}
}

// act does what a form asked and sends the browser back to the page.
func act(ctx *tango.Context, store *db.Store) error {
	request := ctx.Request()
	if err := request.ParseForm(); err != nil {
		return err
	}
	id, err := strconv.ParseInt(request.PostForm.Get("id"), 10, 64)
	if err != nil || id < 1 {
		return ctx.Redirect(redirectTo(ctx, "missing"))
	}
	var outcome string
	switch request.PostForm.Get("action") {
	case "requeue":
		err, outcome = tasks.Requeue(ctx.Context(), store, id), "requeued"
	case "delete":
		err, outcome = tasks.Delete(ctx.Context(), store, id), "deleted"
	default:
		return ctx.Redirect(redirectTo(ctx, "missing"))
	}
	if errors.Is(err, tasks.ErrNoSuchTask) {
		outcome, err = "missing", nil
	}
	if err != nil {
		return err
	}
	return ctx.Redirect(redirectTo(ctx, outcome))
}

func redirectTo(ctx *tango.Context, outcome string) string {
	return admin.URL(ctx.Context(), Path) + "?done=" + outcome
}

type row struct {
	ID        int64
	Kind      string
	Attempts  int
	When      string
	LastError string
	Payload   string
	// Action, CSRF and CanRequeue are what the row's buttons need.
	Action     string
	CSRF       string
	CanRequeue bool
}

type pageData struct {
	Notice    string
	Dead      []row
	Unhandled []row
	Limit     int
}

func show(ctx *tango.Context, registry *tango.Registry, store *db.Store) error {
	handled := make([]string, 0)
	for _, kind := range registry.TaskKinds() {
		handled = append(handled, kind.TaskName())
	}
	dead, err := tasks.Dead(ctx.Context(), store, rowLimit)
	if err != nil {
		return err
	}
	unhandled, err := tasks.Unhandled(ctx.Context(), store, handled, rowLimit)
	if err != nil {
		return err
	}
	action, csrf := admin.URL(ctx.Context(), Path), admin.CSRFToken(ctx)
	data := pageData{
		Notice:    notices[ctx.Request().URL.Query().Get("done")],
		Dead:      rows(dead, action, csrf, true, func(r tasks.TaskRecord) time.Time { return r.DeadAt }),
		Unhandled: rows(unhandled, action, csrf, false, func(r tasks.TaskRecord) time.Time { return r.RunAt }),
		Limit:     rowLimit,
	}
	var body bytes.Buffer
	if err := pageTemplate.Execute(&body, data); err != nil {
		return fmt.Errorf("taskadmin: render: %w", err)
	}
	return admin.RenderPage(ctx, "Tasks", template.HTML(body.String()))
}

func rows(records []tasks.TaskRecord, action, csrf string, canRequeue bool, when func(tasks.TaskRecord) time.Time) []row {
	out := make([]row, len(records))
	for i, record := range records {
		payload := record.Payload
		if len(payload) > payloadLimit {
			payload = payload[:payloadLimit] + "…"
		}
		out[i] = row{
			ID: record.ID, Kind: record.Kind, Attempts: record.Attempts,
			When: when(record).UTC().Format("2006-01-02 15:04:05 MST"), LastError: record.LastError, Payload: payload,
			Action: action, CSRF: csrf, CanRequeue: canRequeue,
		}
	}
	return out
}

// pageTemplate is html/template, so every payload and error is escaped.
var pageTemplate = template.Must(template.New("tasks").Parse(`
{{if .Notice}}<p role="status">{{.Notice}}</p>{{end}}
<h2>Given up on</h2>
{{if .Dead}}
<table class="table-admin table-comfortable">
  <thead><tr><th>Id</th><th>Kind</th><th>Attempts</th><th>Died</th><th>Last error</th><th></th></tr></thead>
  <tbody>
  {{range .Dead}}<tr>
    <td>{{.ID}}</td><td>{{.Kind}}</td><td>{{.Attempts}}</td><td>{{.When}}</td>
    <td>{{.LastError}}<details><summary>Payload</summary><pre>{{.Payload}}</pre></details></td>
    <td>{{template "actions" .}}</td>
  </tr>{{end}}
  </tbody>
</table>
{{else}}<p>No Task has been given up on.</p>{{end}}
<h2>Waiting, with no handler in this application</h2>
<p>Their kind is not declared here. Another process may run them; if none does, they wait for ever.</p>
{{if .Unhandled}}
<table class="table-admin table-comfortable">
  <thead><tr><th>Id</th><th>Kind</th><th>Attempts</th><th>Due</th><th>Payload</th><th></th></tr></thead>
  <tbody>
  {{range .Unhandled}}<tr>
    <td>{{.ID}}</td><td>{{.Kind}}</td><td>{{.Attempts}}</td><td>{{.When}}</td>
    <td><details><summary>Payload</summary><pre>{{.Payload}}</pre></details></td>
    <td>{{template "actions" .}}</td>
  </tr>{{end}}
  </tbody>
</table>
{{else}}<p>None.</p>{{end}}
<p>Each table shows at most {{.Limit}} Tasks.</p>
{{define "actions"}}
<form method="post" action="{{.Action}}" class="inline-row">
  <input type="hidden" name="csrf_token" value="{{.CSRF}}">
  <input type="hidden" name="id" value="{{.ID}}">
  {{if .CanRequeue}}<button type="submit" name="action" value="requeue" class="btn-secondary">Requeue</button>{{end}}
  <button type="submit" name="action" value="delete" class="btn-secondary">Delete</button>
</form>
{{end}}`))
