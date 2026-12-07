package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

type sdShelf struct {
	ID        int `tango:"pk"`
	Name      string
	DeletedAt time.Time `tango:"deleted"`
}

type sdBook struct {
	ID        int `tango:"pk"`
	ShelfID   int `tango:"fk=sdShelf,index"`
	Title     string
	DeletedAt time.Time `tango:"deleted"`
}

type sdChapter struct {
	ID        int `tango:"pk"`
	BookID    int `tango:"fk=sdBook,index"`
	Title     string
	DeletedAt time.Time `tango:"deleted"`
}

// bookmark has no deleted field, so its rows cannot be soft-deleted.
type sdBookmark struct {
	ID      int `tango:"pk"`
	ShelfID int `tango:"fk=sdShelf,index"`
	Note    string
}

type library struct {
	store   *db.Store
	clock   *ticker
	shelf   model.ModelMeta
	book    model.ModelMeta
	chapter model.ModelMeta
}

func newLibrary(t *testing.T, withModels bool, extra ...any) library {
	t.Helper()
	all := append([]any{sdShelf{}, sdBook{}, sdChapter{}}, extra...)
	sqlDB, dialect, registry := openTables(t, all...)
	store := db.NewStore(sqlDB, dialect)
	if withModels {
		store.UseModels(registry)
	}
	clock := &ticker{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}
	store.UseClock(clock.read)
	return library{
		store: store, clock: clock,
		shelf: metaFor(t, registry, sdShelf{}), book: metaFor(t, registry, sdBook{}), chapter: metaFor(t, registry, sdChapter{}),
	}
}

func (l library) create(t *testing.T, meta model.ModelMeta, dest any) {
	t.Helper()
	if err := l.store.Create(context.Background(), meta, dest); err != nil {
		t.Fatalf("Create %T: %v", dest, err)
	}
}

func (l library) live(t *testing.T, meta model.ModelMeta, mode db.DeletedMode, dest any) {
	t.Helper()
	if err := l.store.List(context.Background(), meta, db.Query{Deleted: mode, OrderBy: []string{"ID"}}, dest); err != nil {
		t.Fatalf("List: %v", err)
	}
}

func TestDeleteMarksTheRowAndRestoreBringsItBack(t *testing.T) {
	l := newLibrary(t, false)
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)

	if err := l.store.Delete(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	var rows []sdShelf
	l.live(t, l.shelf, db.ExcludeDeleted, &rows)
	if len(rows) != 0 {
		t.Fatalf("live rows after Delete = %v, want none", rows)
	}
	var all []sdShelf
	l.live(t, l.shelf, db.IncludeDeleted, &all)
	if len(all) != 1 || !all[0].DeletedAt.Equal(l.clock.now) {
		t.Fatalf("rows including deleted = %+v, want the row marked at %v", all, l.clock.now)
	}
	if err := l.store.Delete(ctx, l.shelf, s.ID); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("second Delete error = %v, want ErrNotFound", err)
	}

	if err := l.store.Restore(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Restore error = %v", err)
	}
	l.live(t, l.shelf, db.ExcludeDeleted, &rows)
	if len(rows) != 1 || !rows[0].DeletedAt.IsZero() {
		t.Fatalf("live rows after Restore = %+v, want the row unmarked", rows)
	}
	if err := l.store.Restore(ctx, l.shelf, s.ID); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Restore of a live row error = %v, want ErrNotFound", err)
	}
	if err := l.store.Delete(ctx, l.shelf, 999); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Delete of a missing row error = %v, want ErrNotFound", err)
	}
}

func TestUntaggedModelKeepsHardDeleteAndRefusesTheNewCalls(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, plainNote{})
	store := db.NewStore(sqlDB, dialect)
	meta := metaFor(t, registry, plainNote{})
	ctx := context.Background()
	n := plainNote{Title: "x"}
	if err := store.Create(ctx, meta, &n); err != nil {
		t.Fatalf("Create: %v", err)
	}
	for name, call := range map[string]func() error{
		"HardDelete": func() error { return store.HardDelete(ctx, meta, n.ID) },
		"Restore":    func() error { return store.Restore(ctx, meta, n.ID) },
	} {
		err := call()
		if err == nil || errors.Is(err, db.ErrNotFound) || !strings.Contains(err.Error(), "deleted") {
			t.Errorf("%s on an untagged model error = %v, want a refusal that names the deleted field", name, err)
		}
	}
	if err := store.Delete(ctx, meta, n.ID); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	if count, _ := store.Count(ctx, meta, db.Query{}); count != 0 {
		t.Errorf("rows after Delete on an untagged model = %d, want 0 (a real delete)", count)
	}
}

func TestDeleteCascadesSoftlyWithOneInstantAndRestoreFollows(t *testing.T) {
	l := newLibrary(t, true)
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)
	early := sdBook{ShelfID: s.ID, Title: "deleted on its own"}
	kept := sdBook{ShelfID: s.ID, Title: "deleted with the shelf"}
	l.create(t, l.book, &early)
	l.create(t, l.book, &kept)
	ch := sdChapter{BookID: kept.ID, Title: "chapter one"}
	l.create(t, l.chapter, &ch)

	l.clock.now = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	if err := l.store.Delete(ctx, l.book, early.ID); err != nil {
		t.Fatalf("Delete early book: %v", err)
	}
	earlyAt := l.clock.now

	l.clock.now = time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)
	cascadeAt := l.clock.now
	if err := l.store.Delete(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Delete shelf error = %v", err)
	}

	var books []sdBook
	l.live(t, l.book, db.IncludeDeleted, &books)
	marks := map[string]time.Time{}
	for _, b := range books {
		marks[b.Title] = b.DeletedAt
	}
	if !marks["deleted with the shelf"].Equal(cascadeAt) || !marks["deleted on its own"].Equal(earlyAt) {
		t.Errorf("book marks = %v, want the cascade at %v and the earlier one at %v", marks, cascadeAt, earlyAt)
	}
	var chapters []sdChapter
	l.live(t, l.chapter, db.IncludeDeleted, &chapters)
	if len(chapters) != 1 || !chapters[0].DeletedAt.Equal(cascadeAt) {
		t.Errorf("chapters = %+v, want the grandchild marked at %v", chapters, cascadeAt)
	}

	l.clock.now = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	if err := l.store.Restore(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Restore shelf error = %v", err)
	}
	var live []sdBook
	l.live(t, l.book, db.ExcludeDeleted, &live)
	if len(live) != 1 || live[0].Title != "deleted with the shelf" {
		t.Errorf("live books after Restore = %+v, want only the cascaded one", live)
	}
	var liveChapters []sdChapter
	l.live(t, l.chapter, db.ExcludeDeleted, &liveChapters)
	if len(liveChapters) != 1 {
		t.Errorf("live chapters after Restore = %+v, want the grandchild back", liveChapters)
	}
}

func TestDeleteWithoutModelsDoesNotCascade(t *testing.T) {
	l := newLibrary(t, false)
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)
	b := sdBook{ShelfID: s.ID, Title: "stays"}
	l.create(t, l.book, &b)

	if err := l.store.Delete(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	var live []sdBook
	l.live(t, l.book, db.ExcludeDeleted, &live)
	if len(live) != 1 {
		t.Errorf("live books = %+v, want the child untouched without UseModels", live)
	}
}

func TestDeleteRefusedForALiveChildThatCannotBeSoftDeleted(t *testing.T) {
	l := newLibrary(t, true, sdBookmark{})
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)
	b := sdBook{ShelfID: s.ID, Title: "tagged child"}
	l.create(t, l.book, &b)
	mark := sdBookmark{ShelfID: s.ID, Note: "untagged child"}
	if err := l.store.Create(ctx, metaForStore(t, l, sdBookmark{}), &mark); err != nil {
		t.Fatalf("Create bookmark: %v", err)
	}

	err := l.store.Delete(ctx, l.shelf, s.ID)
	if !errors.Is(err, db.ErrHasDependents) || !strings.Contains(err.Error(), "sdBookmark") {
		t.Fatalf("Delete error = %v, want ErrHasDependents naming sdBookmark", err)
	}
	var shelves []sdShelf
	l.live(t, l.shelf, db.ExcludeDeleted, &shelves)
	var books []sdBook
	l.live(t, l.book, db.ExcludeDeleted, &books)
	if len(shelves) != 1 || len(books) != 1 {
		t.Errorf("after the refusal shelves = %v, books = %v; want nothing changed", shelves, books)
	}
}

func metaForStore(t *testing.T, l library, value any) model.ModelMeta {
	t.Helper()
	return metaFor(t, registerModels(t, value), value)
}

func TestHardDeleteRemovesRowsForGoodIncludingMarkedOnes(t *testing.T) {
	l := newLibrary(t, true)
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)
	b := sdBook{ShelfID: s.ID, Title: "child"}
	l.create(t, l.book, &b)
	if err := l.store.Delete(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if err := l.store.HardDelete(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("HardDelete of a marked row error = %v", err)
	}
	var shelves []sdShelf
	l.live(t, l.shelf, db.IncludeDeleted, &shelves)
	var books []sdBook
	l.live(t, l.book, db.IncludeDeleted, &books)
	if len(shelves) != 0 || len(books) != 0 {
		t.Errorf("rows left after HardDelete: shelves %v, books %v; want none", shelves, books)
	}
	if err := l.store.HardDelete(ctx, l.shelf, s.ID); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("HardDelete of a missing row error = %v, want ErrNotFound", err)
	}
}

type sdNode struct {
	ID        int `tango:"pk"`
	ParentID  int `tango:"fk=sdNode,index"`
	Name      string
	DeletedAt time.Time `tango:"deleted"`
}

func TestSelfReferencingCascadeTerminates(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, sdNode{})
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	meta := metaFor(t, registry, sdNode{})
	ctx := context.Background()
	root := sdNode{Name: "root"}
	if err := store.Create(ctx, meta, &root); err != nil {
		t.Fatalf("Create: %v", err)
	}
	child := sdNode{Name: "child", ParentID: root.ID}
	if err := store.Create(ctx, meta, &child); err != nil {
		t.Fatalf("Create: %v", err)
	}
	grand := sdNode{Name: "grand", ParentID: child.ID}
	if err := store.Create(ctx, meta, &grand); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := store.Delete(ctx, meta, root.ID); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	if n, _ := store.Count(ctx, meta, db.Query{}); n != 0 {
		t.Errorf("live nodes after the cascade = %d, want 0", n)
	}
	if err := store.Restore(ctx, meta, root.ID); err != nil {
		t.Fatalf("Restore error = %v", err)
	}
	if n, _ := store.Count(ctx, meta, db.Query{}); n != 3 {
		t.Errorf("live nodes after Restore = %d, want 3", n)
	}
}

func TestSoftDeleteInsideATransaction(t *testing.T) {
	l := newLibrary(t, true)
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)
	b := sdBook{ShelfID: s.ID, Title: "child"}
	l.create(t, l.book, &b)

	err := l.store.InTx(ctx, func(tx *db.Store) error { return tx.Delete(ctx, l.shelf, s.ID) })
	if err != nil {
		t.Fatalf("InTx Delete error = %v", err)
	}
	var books []sdBook
	l.live(t, l.book, db.ExcludeDeleted, &books)
	if len(books) != 0 {
		t.Errorf("live books = %v, want the cascade to have run inside the transaction", books)
	}

	rolled := errors.New("rollback")
	err = l.store.InTx(ctx, func(tx *db.Store) error {
		if err := tx.Restore(ctx, l.shelf, s.ID); err != nil {
			return err
		}
		return rolled
	})
	if !errors.Is(err, rolled) {
		t.Fatalf("InTx error = %v", err)
	}
	var shelves []sdShelf
	l.live(t, l.shelf, db.ExcludeDeleted, &shelves)
	if len(shelves) != 0 {
		t.Errorf("live shelves after a rolled-back Restore = %v, want none", shelves)
	}
}

// Update never writes the deleted mark: a copy loaded before the row was
// soft-deleted cannot bring it back, and a live row cannot be marked by
// setting the field. Only Delete and Restore move the mark.
func TestUpdateLeavesTheDeletedMarkAlone(t *testing.T) {
	l := newLibrary(t, false)
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)
	stale := s
	if err := l.store.Delete(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Delete error = %v", err)
	}

	stale.Name = "edited"
	if err := l.store.Update(ctx, l.shelf, &stale); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Update of a soft-deleted row error = %v, want ErrNotFound", err)
	}
	var all []sdShelf
	l.live(t, l.shelf, db.IncludeDeleted, &all)
	if len(all) != 1 || all[0].Name != "fiction" || all[0].DeletedAt.IsZero() {
		t.Fatalf("rows = %+v, want the row unchanged and still marked", all)
	}

	other := sdShelf{Name: "poetry"}
	l.create(t, l.shelf, &other)
	other.DeletedAt = l.clock.now
	if err := l.store.Update(ctx, l.shelf, &other); err != nil {
		t.Fatalf("Update error = %v", err)
	}
	var live []sdShelf
	l.live(t, l.shelf, db.ExcludeDeleted, &live)
	if len(live) != 1 || live[0].Name != "poetry" {
		t.Fatalf("live rows = %+v, want poetry still live", live)
	}
}
