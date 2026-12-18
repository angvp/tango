package admin

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

// maxFilterChoices caps how many related rows a foreign key filter offers.
// Beyond it the filter explains itself and offers nothing, rather than
// rendering an unbounded select.
const maxFilterChoices = 100

// filterChoice is one related row a foreign key filter can select: its
// primary key as a query value, and its display text.
type filterChoice struct {
	Value string
	Text  string
}

// loadFilterChoices lists the related model target in primary key order, the
// same order as the foreign key select, in one query. It reports overCap, and
// no choices, when the model has more than maxFilterChoices rows.
func (s site) loadFilterChoices(ctx context.Context, target string) ([]filterChoice, bool, error) {
	relatedMeta, ok := s.models.Get(target)
	if !ok {
		return nil, false, fmt.Errorf("tango admin: filter target %q is not a registered model", target)
	}
	pkField, err := primaryKeyField(relatedMeta)
	if err != nil {
		return nil, false, err
	}

	destPtr := reflect.New(reflect.SliceOf(relatedMeta.Type))
	query := db.Query{OrderBy: []string{pkField.Name}, Limit: maxFilterChoices + 1}
	if err := s.store.List(ctx, relatedMeta, query, destPtr.Interface()); err != nil {
		return nil, false, fmt.Errorf("tango admin: list %s filter choices: %w", target, err)
	}

	rows := destPtr.Elem()
	if rows.Len() > maxFilterChoices {
		return nil, true, nil
	}

	labelField := labelFieldFor(s.reg, target)
	choices := make([]filterChoice, rows.Len())
	for i := range choices {
		row := rows.Index(i)
		value := rowKeyText(row.FieldByName(pkField.Name))
		choices[i] = filterChoice{Value: value, Text: relatedChoiceText(row, labelField, value)}
	}
	return choices, false, nil
}

// loadFilterChoice looks up the one related row a bookmarked URL names, for a
// foreign key filter too large to list. It reports false, without error, for
// a value that is malformed or names no row, so a stale URL still renders.
func (s site) loadFilterChoice(ctx context.Context, target, raw string) (filterChoice, bool, error) {
	relatedMeta, ok := s.models.Get(target)
	if !ok {
		return filterChoice{}, false, fmt.Errorf("tango admin: filter target %q is not a registered model", target)
	}
	pkField, err := primaryKeyField(relatedMeta)
	if err != nil {
		return filterChoice{}, false, err
	}
	key, ok := parseRowKey(pkField.Type, raw)
	if !ok {
		return filterChoice{}, false, nil // malformed: ignored
	}

	destPtr := reflect.New(relatedMeta.Type)
	// The predicate is the related model's primary key, so at most one row
	// matches and First's default ordering cannot change the result.
	query := db.Query{Where: []db.Condition{{Field: pkField.Name, Op: db.OpEq, Value: key.typed()}}}
	if err := s.store.First(ctx, relatedMeta, query, destPtr.Interface()); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return filterChoice{}, false, nil
		}
		return filterChoice{}, false, fmt.Errorf("tango admin: look up %s filter value: %w", target, err)
	}
	row := destPtr.Elem()
	value := rowKeyText(row.FieldByName(pkField.Name))
	return filterChoice{Value: value, Text: relatedChoiceText(row, labelFieldFor(s.reg, target), value)}, true, nil
}

// foreignKeyValue converts a related primary key, as it appears in a query
// value, to the Go value the foreign key field stores.
func foreignKeyValue(field model.FieldMeta, raw string) (any, error) {
	key, ok := parseRowKey(field.Type, raw)
	if !ok {
		return nil, fmt.Errorf("tango admin: filter value %q for %s is not a %s key", raw, field.Name, field.Type)
	}
	return key.typed(), nil
}
