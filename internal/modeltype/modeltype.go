// Package modeltype holds the reflect types of tanGO's own model value types,
// so the packages that branch on them share one definition.
package modeltype

import (
	"reflect"

	"github.com/angvp/tango/model"
)

// Date is the Go type of model.Date. Date and time.Time are both structs, so
// code that treats a struct kind as a relation must tell them apart by type.
var Date = reflect.TypeFor[model.Date]()
