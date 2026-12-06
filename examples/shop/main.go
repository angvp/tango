package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"

	"shop/migrations"

	_ "modernc.org/sqlite"
)

// Product shows three things the framework does for you:
//
//   - Price is a model.Decimal, an exact fixed-point number stored as
//     NUMERIC(10,2) or DECIMAL(10,2). It never passes through a float.
//   - CreatedAt and UpdatedAt are filled by the Store on Create and Update.
//   - DeletedAt makes Delete a soft delete; the admin offers a trash view.
type Product struct {
	ID        int64         `tango:"pk"`
	Name      string        `tango:"varchar=120,notnull"`
	Price     model.Decimal `tango:"decimal=10:2,notnull,default=0"`
	Currency  string        `tango:"varchar=3,notnull,default=CAD"`
	CreatedAt time.Time     `tango:"created"`
	UpdatedAt time.Time     `tango:"updated"`
	DeletedAt time.Time     `tango:"deleted"`
}

// Catalog is the app: it registers Product and serves its JSON routes.
type Catalog struct {
	store *db.Store
	meta  model.ModelMeta
}

func (a *Catalog) Name() string { return "catalog" }

func (a *Catalog) Register(registry *tango.Registry) error {
	if err := registry.Models().Register(Product{}); err != nil {
		return err
	}
	meta, ok := registry.Models().Get("Product")
	if !ok {
		return errors.New("Product model is not registered")
	}
	a.meta = meta
	if err := registry.Admin().Register(Product{}, admin.Options{
		ListDisplay: []string{"Name", "Price", "Currency", "CreatedAt", "UpdatedAt"},
		Search:      []string{"Name"},
		Ordering:    []string{"Name"},
	}); err != nil {
		return err
	}
	return registry.Routes().Include("/api/products/", tango.URLs{
		tango.Path("GET", "/", a.list, tango.Name("list")),
		tango.Path("POST", "/", a.create, tango.Name("create")),
		tango.Path("GET", "/total/", a.total, tango.Name("total")),
	})
}

func (a *Catalog) list(ctx *tango.Context) error {
	var products []Product
	if err := a.store.List(ctx.Context(), a.meta, db.Query{Limit: 50, OrderBy: []string{"Name"}}, &products); err != nil {
		return err
	}
	return ctx.JSON(http.StatusOK, products)
}

// create reads {"Name": "...", "Price": "19.99"}. A Decimal is a JSON string,
// so no client rounds it. The Store stamps CreatedAt and UpdatedAt, and
// refuses a price the column cannot hold exactly (db.ErrDecimalOutOfRange).
func (a *Catalog) create(ctx *tango.Context) error {
	var product Product
	if err := ctx.Bind(&product); err != nil {
		return err
	}
	if err := a.store.Create(ctx.Context(), a.meta, &product); err != nil {
		if errors.Is(err, db.ErrDecimalOutOfRange) {
			return ctx.JSON(http.StatusUnprocessableEntity, map[string]string{"detail": err.Error()})
		}
		return err
	}
	return ctx.JSON(http.StatusCreated, product)
}

// total adds every live product's price exactly, in SQL.
func (a *Catalog) total(ctx *tango.Context) error {
	sum, err := a.store.SumDecimal(ctx.Context(), a.meta, "Price", db.Query{})
	if err != nil {
		return err
	}
	return ctx.JSON(http.StatusOK, map[string]model.Decimal{"total": sum})
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if err := tango.LoadEnvFile(".env"); err != nil {
		return err
	}
	dsn, err := tango.LoadDBConfigFromEnv()
	if err != nil {
		return err
	}
	sqlDB, err := sql.Open(dsn.Driver, dsn.Source)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	store := db.NewStore(sqlDB, dsn.Dialect)
	config := appConfig(store)

	if handled, err := admin.HandleCLI(context.Background(), store, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled || err != nil {
		return err
	}
	if handled, err := tango.DispatchFlags(config, sqlDB, dsn.Dialect, migrations.Migrations); handled || err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("listening on", config.Addr)
	return tango.ServeContext(ctx, config, sqlDB, dsn.Dialect)
}

func appConfig(store *db.Store) tango.Config {
	config := tango.LoadConfigFromEnv(tango.WithPortFromEnv())
	config.InstalledApps = []tango.App{
		&Catalog{store: store},
		admin.New(store),
	}
	return config
}

// buildHandler compiles config into a servable http.Handler the way
// tango.Serve does, so tests can use real routing without main's plumbing.
func buildHandler(config tango.Config, store *db.Store) (http.Handler, error) {
	registry, err := tango.BuildRegistry(config)
	if err != nil {
		return nil, err
	}
	if err := registry.RunRegistration(); err != nil {
		return nil, err
	}
	registry.SetStore(store)
	return registry.Routes().Handler()
}
