package admin

import "github.com/angvp/tango"

// ContentSecurityPolicy returns the policy the admin's own pages satisfy. The
// admin sends no policy by default. A host opts in by composing it into the
// admin tier:
//
//	admin.New(store, admin.WithMiddleware(
//		tango.SecurityHeaders(tango.WithContentSecurityPolicy(admin.ContentSecurityPolicy())),
//	))
//
// Scripts and styles may come from the admin's own origin or carry the
// response's nonce. The admin's own pages use no nonce; it is there so an
// Admin page can carry a small inline script or style block, such as htmx
// configuration, with the value of tango.CSPNonce. A nonce never allows an
// inline style attribute or event handler.
//
// A host whose branding names a logo on another origin adds that origin to
// ImgSrc before composing the policy. Each call returns a new value, so such
// a change does not reach other callers.
func ContentSecurityPolicy() tango.CSP {
	return tango.CSP{
		DefaultSrc:     []tango.Source{tango.Self()},
		ScriptSrc:      []tango.Source{tango.Self(), tango.NonceSource()},
		StyleSrc:       []tango.Source{tango.Self(), tango.NonceSource()},
		ImgSrc:         []tango.Source{tango.Self()},
		FormAction:     []tango.Source{tango.Self()},
		ObjectSrc:      []tango.Source{tango.None()},
		BaseURI:        []tango.Source{tango.Self()},
		FrameAncestors: []tango.Source{tango.None()},
	}
}
