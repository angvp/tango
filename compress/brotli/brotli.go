// Package brotli adds the brotli encoding to tango.Compress:
//
//	tango.Compress(tango.Encoders(brotli.Encoder()))
//
// It is its own module, so projects that do not use brotli do not download
// it.
package brotli

import (
	"fmt"
	"io"

	"github.com/andybalholm/brotli"
	"github.com/angvp/tango"
)

// DefaultLevel is the level Encoder uses without Level: a fast level that
// still beats gzip's default on text.
const DefaultLevel = 4

// Option configures Encoder.
type Option func(*encoder)

// Level sets the brotli level, 0 (fastest) to 11 (smallest). It panics
// outside that range.
func Level(level int) Option {
	if level < brotli.BestSpeed || level > brotli.BestCompression {
		panic(fmt.Sprintf("brotli: Level(%d): brotli levels are 0 to 11", level))
	}
	return func(e *encoder) { e.level = level }
}

// Encoder returns the brotli encoding, "br", for tango.Encoders.
func Encoder(opts ...Option) tango.Encoder {
	e := encoder{level: DefaultLevel}
	for _, opt := range opts {
		opt(&e)
	}
	return e
}

type encoder struct{ level int }

func (encoder) Encoding() string { return "br" }

func (e encoder) NewWriter(w io.Writer) tango.EncodeWriter {
	return brotli.NewWriterLevel(w, e.level)
}
