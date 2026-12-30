// Package staticasset serves a package's embedded files at URLs that carry a
// hash of their bytes, for the surfaces that ship their own scripts and
// styles (accounts and the admin).
package staticasset

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/angvp/tango"
)

// Asset is one embedded file. Its URL carries a hash of its exact bytes, so
// a cached copy can never be stale and the response can be cached immutably.
type Asset struct {
	// URL is the prefix New was given and the file's hashed name, e.g.
	// /accounts/_assets/accounts.<hash>.css.
	URL         string
	ContentType string
	Body        []byte
}

// New reads source from files and names it prefix + name.<hash><ext>, where
// hash is the first 16 hex digits of the SHA-256 of its bytes. It panics when
// the file is missing: the caller names a file it embeds.
func New(files fs.FS, prefix, source, contentType string) Asset {
	body, err := fs.ReadFile(files, source)
	if err != nil {
		panic(fmt.Sprintf("tango: embedded asset %s for %s: %v", source, prefix, err))
	}
	sum := sha256.Sum256(body)
	ext := path.Ext(source)
	name := strings.TrimSuffix(path.Base(source), ext)
	return Asset{
		URL:         prefix + name + "." + hex.EncodeToString(sum[:8]) + ext,
		ContentType: contentType,
		Body:        body,
	}
}

// Serve answers with the asset's bytes.
func (a Asset) Serve(ctx *tango.Context) error {
	w := ctx.ResponseWriter()
	w.Header().Set("Content-Type", a.ContentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, err := w.Write(a.Body)
	return err
}
