package admin

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/internal/lifecycle"
	"github.com/angvp/tango/internal/originguard"
	"github.com/angvp/tango/internal/security"
)

// Options controls how a model appears in the admin.
type Options = adminregistry.Options

// ModelRegistration is the admin metadata for a registered model.
type ModelRegistration = adminregistry.ModelRegistration

// Registry stores admin registrations by model name.
type Registry = adminregistry.Registry

// NewRegistry returns an empty, ready-to-use admin Registry.
var NewRegistry = adminregistry.NewRegistry

// New constructs the admin application. Authentication is session-cookie
// based, against Admin accounts managed by the "tango admin" CLI family
// (create/resetpassword/deactivate) — there is no static credential value
// to pass in here. opts configures optional admin-wide behavior, currently
// WithBranding and WithMiddleware; admin.New(store) with no options is
// unchanged from before Option existed.
func New(store *db.Store, opts ...Option) tango.App {
	cfg := adminConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}

	state := &installState{}
	inner := tango.NewApp("admin", func(registry *tango.Registry) error {
		state.registry = registry
		root, err := cleanRoot(cfg.path)
		if err != nil {
			return err
		}
		state.root, state.pathSet, state.pathEmpty = root, cfg.pathSet, cfg.path == ""
		registry.SetStore(store)

		if err := registry.Models().Register(AdminUser{}); err != nil {
			return err
		}
		if err := registry.Models().Register(AdminSession{}); err != nil {
			return err
		}
		if cfg.history {
			if err := registerChangeRecord(registry.Models()); err != nil {
				return err
			}
		}

		registrations := registry.Admin().Registrations()
		sort.Slice(registrations, func(i, j int) bool {
			return registrations[i].Model.Name < registrations[j].Model.Name
		})
		state.installed = make(map[string]struct{}, len(registrations))
		for _, registration := range registrations {
			state.installed[registration.Model.Name] = struct{}{}
		}

		nav := make([]navItem, len(registrations))
		for i, registration := range registrations {
			nav[i] = navItem{
				Name:  registration.Model.Name,
				Label: sectionName(registration.Model, registration.Options),
				Path:  modelAdminPath(root, registration.Model.Name),
			}
		}

		pages, err := checkedPages(root, registry.Admin().Pages(), registrations)
		if err != nil {
			return err
		}
		state.pagePaths = make(map[string]struct{}, len(pages))
		for _, mounted := range pages {
			state.pagePaths[mounted.entry.Path] = struct{}{}
			if mounted.entry.Nav {
				nav = append(nav, navItem{Name: pageNavKey(mounted.entry.Path), Label: mounted.entry.Title, Path: pagePath(root, mounted.entry.Path)})
			}
		}

		if cfg.history {
			nav = append(nav, navItem{Name: historyNavKey, Label: "Change history", LabelKey: "admin.history.all_title", Path: root + historySegment})
		}

		fallback := newFallbackStore()
		files := make(map[string]*fileFields, len(registrations))
		for _, registration := range registrations {
			fields, err := resolveFileFields(registry, registration, fallback)
			if err != nil {
				return err
			}
			files[registration.Model.Name] = fields
		}
		lookups := make(map[string]lookupFields, len(registrations))
		for _, registration := range registrations {
			fields, err := resolveLookups(registry.Admin(), registration)
			if err != nil {
				return err
			}
			lookups[registration.Model.Name] = fields
		}
		state.fallbackDir = fallback.dir
		state.fallbackFields = fallback.fields

		limiter := security.NewRateLimiter(loginRateLimitAttempts, loginRateLimitWindow)
		clientKey := security.ClientKey(cfg.trustedProxies)
		landing := indexView(nav, cfg.branding)
		if cfg.dashboard.enabled() {
			landing = dashboardView(nav, cfg.branding, cfg.dashboard)
		}
		// Failures before sign-in show the brand alone; the navigation lists the
		// models and is installed by requireSession once the account is staff.
		brand := chrome{Brand: cfg.branding}
		page := chrome{Nav: nav, Brand: cfg.branding}
		index := htmlPage(brand, requireSession(store, page, landing))
		routes := tango.URLs{
			tango.Path(http.MethodGet, root, index, tango.Name("index"), hiddenPage),
			// Also match the root without its trailing slash directly, rather than
			// relying on a redirect: chi treats the two as distinct routes,
			// and Include's own slash-normalization only applies to prefixes
			// passed to Include, not to a literal pattern like this one.
			tango.Path(http.MethodGet, strings.TrimSuffix(root, "/"), index, hiddenPage),
			tango.Path(http.MethodGet, root+"login/", htmlPage(brand, loginView(store, limiter, clientKey)), tango.Name("login"), hiddenPage),
			tango.Path(http.MethodPost, root+"login/", htmlPage(brand, loginView(store, limiter, clientKey)), hiddenPage),
			tango.Path(http.MethodPost, root+"logout/", htmlPage(brand, logoutView(store)), tango.Name("logout"), hiddenPage),
			tango.Path(http.MethodPost, root+"theme/", htmlPage(brand, requireSession(store, page, themeView())), hiddenPage),
			tango.Path(http.MethodPost, root+"messages/dismiss/", htmlPage(brand, requireSession(store, page, dismissView())), hiddenPage),
			tango.Path(http.MethodPost, root+densitySegment, htmlPage(brand, requireSession(store, page, densityView())), hiddenPage),
		}
		routes = append(routes, unhandledMethodRoutes(root, cfg.branding, http.MethodGet)...)
		routes = append(routes, unhandledMethodRoutes(strings.TrimSuffix(root, "/"), cfg.branding, http.MethodGet)...)
		routes = append(routes, unhandledMethodRoutes(root+"login/", cfg.branding, http.MethodGet, http.MethodPost)...)
		routes = append(routes, unhandledMethodRoutes(root+"logout/", cfg.branding, http.MethodPost)...)
		routes = append(routes, unhandledMethodRoutes(root+"theme/", cfg.branding, http.MethodPost)...)
		routes = append(routes, unhandledMethodRoutes(root+"messages/dismiss/", cfg.branding, http.MethodPost)...)
		routes = append(routes, unhandledMethodRoutes(root+densitySegment, cfg.branding, http.MethodPost)...)
		routes = append(routes, assetRoutes(root)...)
		for _, mounted := range pages {
			routes = append(routes, pageRoutes(root, mounted, store, page, brand, cfg.branding)...)
		}
		pageSite := site{store: store, models: registry.Models(), reg: registry.Admin(), root: root, nav: nav, brand: cfg.branding, history: cfg.history}
		if cfg.history {
			routes = append(routes, tango.Path(http.MethodGet, root+historySegment, htmlPage(brand, requireSession(store, page, historyView(pageSite, registrations))), hiddenPage))
			routes = append(routes, unhandledMethodRoutes(root+historySegment, cfg.branding, http.MethodGet)...)
		}
		for _, registration := range registrations {
			modelPath := modelAdminPath(root, registration.Model.Name)
			routes = append(routes, modelRoutes(modelPath, pageSite, registration, files[registration.Model.Name], lookups[registration.Model.Name])...)
		}

		middleware := append([]tango.Middleware{withThemeState}, cfg.middleware...)
		if key := registry.SecretKey(); key.Len() > 0 {
			middleware = append([]tango.Middleware{security.KeyMiddleware(security.DeriveKey(key.Bytes(), "admin-login"))}, middleware...)
		}
		if cfg.originCheck {
			guard, err := originguard.New(cfg.trustedOrigins)
			if err != nil {
				return fmt.Errorf("admin: WithOriginCheck: %w", err)
			}
			middleware = append([]tango.Middleware{guard}, middleware...)
		}
		middleware = append([]tango.Middleware{withRoot(root)}, middleware...)
		state.firstRoute = len(registry.Routes().IncludedPatterns())
		if err := registry.Routes().Include("/", routes, tango.WithMiddleware(middleware...)); err != nil {
			return err
		}
		state.endRoute = len(registry.Routes().IncludedPatterns())
		return nil
	})
	return checkedApp{App: inner, state: state}
}

// installState remembers what the admin saw when it was installed, so Checks
// can tell whether models were registered with it afterwards.
type installState struct {
	registry  *tango.Registry
	installed map[string]struct{}
	// pagePaths are the pages mounted when the admin was installed.
	pagePaths map[string]struct{}
	// fallbackFields names the file fields that use the local fallback
	// directory, and fallbackDir is that directory.
	fallbackFields []string
	fallbackDir    string
	// root is where the admin is served; pathSet and pathEmpty say whether
	// WithPath was given, and given empty.
	root               string
	pathSet, pathEmpty bool
	// firstRoute and endRoute bound the admin's own routes among the
	// registry's, so pathChecks can tell another app's apart.
	firstRoute, endRoute int
}

// checkedApp is the admin app plus the install-order check.
type checkedApp struct {
	tango.App
	state *installState
}

// Checks reports models registered with the admin after the admin was
// installed. The admin builds its routes and navigation when installed, so
// those models would be missing from it without any error.
func (a checkedApp) Checks() []tango.AppCheck {
	const description = "admin lists every model and page registered with it"
	if a.state.registry == nil {
		return nil
	}
	var late []string
	for _, registration := range a.state.registry.Admin().Registrations() {
		if _, ok := a.state.installed[registration.Model.Name]; !ok {
			late = append(late, registration.Model.Name)
		}
	}
	for _, entry := range a.state.registry.Admin().Pages() {
		if _, ok := a.state.pagePaths[entry.Path]; !ok {
			late = append(late, "page "+entry.Path)
		}
	}
	checks := append(a.pathChecks(), a.fallbackChecks()...)
	if len(late) == 0 {
		return append([]tango.AppCheck{{Description: description}}, checks...)
	}
	sort.Strings(late)
	return append([]tango.AppCheck{{Description: description, Err: fmt.Errorf(
		"%s registered after admin.New was installed and will not appear in the admin; list admin.New last in InstalledApps",
		strings.Join(late, ", "))}}, checks...)
}

// fallbackChecks reports the file fields that would write to the local
// fallback directory, which a deployed site should not rely on.
func (a checkedApp) fallbackChecks() []tango.AppCheck {
	if len(a.state.fallbackFields) == 0 {
		return nil
	}
	return []tango.AppCheck{{
		Description: "admin file fields have an object store",
		Err: fmt.Errorf("%s have no store and use the local directory %q; call Registry.SetStorage or set FileOptions.Store",
			strings.Join(a.state.fallbackFields, ", "), a.state.fallbackDir),
	}}
}

func modelRoutes(modelPath string, s site, registration ModelRegistration, files *fileFields, lookups lookupFields) tango.URLs {
	brandOnly := chrome{Brand: s.brand}
	page := chrome{Nav: s.nav, Brand: s.brand}
	list := htmlPage(brandOnly, requireSession(s.store, page, listView(s, registration)))
	create := htmlPage(brandOnly, requireSession(s.store, page, createView(s, registration, files)))
	edit := htmlPage(brandOnly, requireSession(s.store, page, editView(s, registration, files)))
	del := htmlPage(brandOnly, requireSession(s.store, page, deleteView(s, registration)))
	_, softDeletes := lifecycle.Deleted(registration.Model)

	urls := tango.URLs{
		tango.Path(http.MethodGet, modelPath, list, hiddenPage),
		tango.Path(http.MethodGet, modelPath+"new/", create, hiddenPage),
		tango.Path(http.MethodPost, modelPath+"new/", create, hiddenPage),
		tango.Path(http.MethodGet, modelPath+"{pk}/", edit, hiddenPage),
		tango.Path(http.MethodPost, modelPath+"{pk}/", edit, hiddenPage),
		tango.Path(http.MethodGet, modelPath+"{pk}/delete/", del, hiddenPage),
		tango.Path(http.MethodPost, modelPath+"{pk}/delete/", del, hiddenPage),
	}
	if softDeletes {
		restore := htmlPage(brandOnly, requireSession(s.store, page, restoreView(s, registration)))
		urls = append(urls, tango.Path(http.MethodPost, modelPath+"{pk}/restore/", restore, hiddenPage))
		urls = append(urls, unhandledMethodRoutes(modelPath+"{pk}/restore/", s.brand, http.MethodPost)...)
	}
	if s.tracks(registration.Options) {
		history := htmlPage(brandOnly, requireSession(s.store, page, rowHistoryView(s, registration)))
		urls = append(urls, tango.Path(http.MethodGet, modelPath+"{pk}/history/", history, hiddenPage))
		urls = append(urls, unhandledMethodRoutes(modelPath+"{pk}/history/", s.brand, http.MethodGet)...)
	}
	if registration.Options.BulkDelete {
		bulk := htmlPage(brandOnly, requireSession(s.store, page, bulkDeleteView(s, registration)))
		urls = append(urls, tango.Path(http.MethodPost, modelPath+"delete-selected/", bulk, hiddenPage))
		urls = append(urls, unhandledMethodRoutes(modelPath+"delete-selected/", s.brand, http.MethodPost)...)
	}
	urls = append(urls, unhandledMethodRoutes(modelPath, s.brand, http.MethodGet)...)
	urls = append(urls, unhandledMethodRoutes(modelPath+"new/", s.brand, http.MethodGet, http.MethodPost)...)
	urls = append(urls, unhandledMethodRoutes(modelPath+"{pk}/", s.brand, http.MethodGet, http.MethodPost)...)
	urls = append(urls, unhandledMethodRoutes(modelPath+"{pk}/delete/", s.brand, http.MethodGet, http.MethodPost)...)
	urls = append(urls, previewRoutes(modelPath, s.store, registration)...)
	return append(urls, lookupRoutes(modelPath, s.store, s.brand, lookups)...)
}
