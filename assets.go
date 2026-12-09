package tango

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const (
	defaultAssetBaseURL = "/static/"
	defaultAssetMount   = "/static/"
)

// AssetOption configures NewAssets.
type AssetOption func(*assetsConfig)

type assetsConfig struct {
	baseURL string
	mount   string
}

// AssetBaseURL sets the URL prefix prepended by Assets.URL (default "/static/").
// It may be a path prefix ("/assets/") or an origin ("https://cdn.example.com/assets/").
func AssetBaseURL(base string) AssetOption {
	return func(c *assetsConfig) { c.baseURL = base }
}

// AssetMount sets the path prefix Assets.Handler strips from a request, which
// is where the host mounts the handler. Without it the mount is BaseURL's path
// when BaseURL is a path, and "/static/" when BaseURL is a full URL such as a
// CDN's, since that says where templates point, not where this server serves.
func AssetMount(prefix string) AssetOption {
	return func(c *assetsConfig) { c.mount = prefix }
}

type assetEntry struct {
	logical   string
	hashed    string
	hashHex   string
	integrity string
}

// Assets holds an immutable Static asset manifest built at startup from an
// fs.FS, serving both content-hashed URLs (with immutable caching) and
// original paths (for relative references).
type Assets struct {
	fsys       fs.FS
	baseURL    string
	pathPrefix string
	byLogical  map[string]assetEntry
	byHashed   map[string]assetEntry
}

// NewAssets walks fsys once, hashing every regular file to build a Static asset
// manifest.
func NewAssets(fsys fs.FS, opts ...AssetOption) (*Assets, error) {
	if fsys == nil {
		return nil, fmt.Errorf("tango: NewAssets requires a non-nil fs.FS")
	}
	cfg := assetsConfig{baseURL: defaultAssetBaseURL}
	for _, opt := range opts {
		opt(&cfg)
	}
	baseURL := normalizeBaseURL(cfg.baseURL)
	pathPrefix := defaultAssetMount
	if cfg.mount != "" {
		pathPrefix = normalizeBaseURL(cfg.mount)
	} else if strings.HasPrefix(baseURL, "/") {
		pathPrefix = baseURL
	}

	a := &Assets{
		fsys:       fsys,
		baseURL:    baseURL,
		pathPrefix: pathPrefix,
		byLogical:  make(map[string]assetEntry),
		byHashed:   make(map[string]assetEntry),
	}

	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		shortHash := hex.EncodeToString(sum[:6])
		integrity := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
		hashed := insertHash(p, shortHash)
		entry := assetEntry{
			logical:   p,
			hashed:    hashed,
			hashHex:   shortHash,
			integrity: integrity,
		}
		a.byLogical[p] = entry
		a.byHashed[hashed] = entry
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("tango: NewAssets: %w", err)
	}
	return a, nil
}

func normalizeBaseURL(raw string) string {
	if raw == "" {
		return "/"
	}
	if !strings.HasSuffix(raw, "/") {
		return raw + "/"
	}
	return raw
}

func insertHash(name, hash string) string {
	ext := path.Ext(name)
	if ext == "" {
		return name + "." + hash
	}
	stem := strings.TrimSuffix(name, ext)
	return stem + "." + hash + ext
}

func cleanAssetName(name string) string {
	cleaned := path.Clean("/" + name)
	return strings.TrimPrefix(cleaned, "/")
}

// URL returns the content-hashed URL for name, or an error if name is not in
// the manifest.
func (a *Assets) URL(name string) (string, error) {
	entry, ok := a.byLogical[cleanAssetName(name)]
	if !ok {
		return "", fmt.Errorf("tango: unknown asset %q", name)
	}
	return a.baseURL + entry.hashed, nil
}

// HashedName returns the relative hashed path for name, useful when syncing
// assets to an object store or CDN.
func (a *Assets) HashedName(name string) (string, error) {
	entry, ok := a.byLogical[cleanAssetName(name)]
	if !ok {
		return "", fmt.Errorf("tango: unknown asset %q", name)
	}
	return entry.hashed, nil
}

// Integrity returns the Subresource Integrity digest ("sha256-...") for name,
// or an error if name is not in the manifest.
func (a *Assets) Integrity(name string) (string, error) {
	entry, ok := a.byLogical[cleanAssetName(name)]
	if !ok {
		return "", fmt.Errorf("tango: unknown asset %q", name)
	}
	return entry.integrity, nil
}

// FuncMap returns template functions "asset_url" and "asset_integrity". Both
// fail rendering if the named asset does not exist in the manifest.
func (a *Assets) FuncMap() template.FuncMap {
	return template.FuncMap{
		"asset_url":       a.URL,
		"asset_integrity": a.Integrity,
	}
}

// Handler returns an http.Handler serving hashed paths (with immutable caching)
// and original paths (without immutable caching).
func (a *Assets) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, a.pathPrefix)
		rel = cleanAssetName(rel)
		if rel == "" {
			http.NotFound(w, r)
			return
		}
		if entry, ok := a.byHashed[rel]; ok {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			w.Header().Set("ETag", `"`+entry.hashHex+`"`)
			http.ServeFileFS(w, r, a.fsys, entry.logical)
			return
		}
		if entry, ok := a.byLogical[rel]; ok {
			w.Header().Set("ETag", `"`+entry.hashHex+`"`)
			http.ServeFileFS(w, r, a.fsys, entry.logical)
			return
		}
		http.NotFound(w, r)
	})
}

// View returns a View that serves the static asset manifest.
func (a *Assets) View() View {
	handler := a.Handler()
	return func(ctx *Context) error {
		handler.ServeHTTP(ctx.ResponseWriter(), ctx.Request())
		return nil
	}
}
