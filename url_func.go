package tango

import (
	"errors"
	"fmt"
	"html/template"
)

// URLFunc returns a template.FuncMap with a "url" function backed by
// reverser. Templates call {{url "route:name"}} or
// {{url "route:name" "param" .Value ...}}; parameter values are formatted with
// fmt.Sprint. An unknown route name, odd argument count, non-string key, or
// missing parameter returns an error so template rendering fails immediately.
func URLFunc(reverser Reverser) template.FuncMap {
	return template.FuncMap{
		"url": func(name string, kv ...any) (string, error) {
			if reverser == nil {
				return "", errors.New("tango: url helper requires a non-nil Reverser")
			}
			if len(kv)%2 != 0 {
				return "", fmt.Errorf("tango: url %q requires key-value pairs (got %d arguments)", name, len(kv))
			}
			var params Params
			if len(kv) > 0 {
				params = make(Params, len(kv)/2)
				for i := 0; i < len(kv); i += 2 {
					key, ok := kv[i].(string)
					if !ok {
						return "", fmt.Errorf("tango: url %q parameter key at index %d must be string, got %T", name, i, kv[i])
					}
					params[key] = fmt.Sprint(kv[i+1])
				}
			}
			return reverser.Reverse(name, params)
		},
	}
}
