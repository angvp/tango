package db

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/angvp/tango/model"
)

// attachPreloadQueries puts each entry of a Query's PreloadQuery on the read
// it narrows, after checking it in full, so a bad entry is refused before any
// SQL and whether or not any parent row comes back.
func (s *Store) attachPreloadQueries(meta model.ModelMeta, tree preloadTree, queries map[string]Query) error {
	for _, path := range slices.Sorted(maps.Keys(queries)) {
		invalid := func(reason string) error {
			return &QueryError{Model: meta.Name, Field: path, Reason: fmt.Sprintf("PreloadQuery %q: %s", path, reason)}
		}
		node := tree.find(path)
		if node == nil {
			return invalid("Preload does not load that relation")
		}
		if node.relation.Direction != "has_many" {
			return invalid("only a has_many relation can be narrowed; a filtered-out parent would look like a missing one")
		}
		query := queries[path]
		switch {
		case query.Limit != 0 || query.Offset != 0:
			return invalid("Limit and Offset are not supported: they would cut across parents")
		case len(query.Preload) != 0 || len(query.PreloadQuery) != 0:
			return invalid("Preload and PreloadQuery are not supported: name a dotted path in the outer Preload")
		case query.Deleted != ExcludeDeleted:
			return invalid("Deleted is not supported: preloaded relations always leave soft-deleted rows out")
		}
		_, args, err := s.selectSQL(node.target, query)
		if err != nil {
			return err
		}
		// The read adds up to MaxInValues parent keys. Refusing here keeps a
		// query from passing with few parents and failing with many.
		if total := len(args) + MaxInValues; total > MaxQueryArgs {
			return &QueryLimitError{Limit: limitBindValues, Max: MaxQueryArgs, Got: total}
		}
		node.query = query
	}
	return nil
}

// find returns the read a dotted path names, or nil when the request does not
// load it.
func (tree preloadTree) find(path string) *preloadNode {
	nodes := tree.roots
	var node *preloadNode
	for _, segment := range strings.Split(path, ".") {
		if node = findPreloadNode(nodes, segment); node == nil {
			return nil
		}
		nodes = node.children
	}
	return node
}
