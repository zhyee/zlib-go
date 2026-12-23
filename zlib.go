// Package zlib implements zlib, raw DEFLATE and gzip streams (RFC 1950–1952).
// This is an independent Go adaptation of madler/zlib 1.4. See LICENSE.
package zlib

import (
	"bytes"
	"errors"
	"io"
)

// Version identifies the upstream source used for this port.
const Version = "1.4"

const (
	DefaultCompression = -1 // equivalent to level 6
	NoCompression      = 0
	BestSpeed          = 1
	BestCompression    = 9
)

// Format selects a wire format.
type Format uint8

const (
	Zlib Format = iota
	Raw
	Gzip
	Auto // readers only: detect zlib or gzip
)

// Strategy controls how the encoder searches for matches and codes them.
type Strategy uint8

const (
	DefaultStrategy Strategy = iota
	Filtered
	HuffmanOnly
	RLE
	Fixed
)

// WriterOptions configures a compressor. Level zero selects stored blocks.
type WriterOptions struct {
	Format     Format
	Level      int // -1 or 0 through 9
	Strategy   Strategy
	WindowBits int    // 9..15, zero defaults to 15. Zlib rounds 8 up to 9.
	MemLevel   int    // 1..9, zero defaults to 8
	Dict       []byte // optional preset dictionary for Zlib or Raw
}

// ReaderOptions configures a decompressor.
type ReaderOptions struct {
	Format      Format
	WindowBits  int    // maximum allowed history, 8..15, zero defaults to 15
	Dict        []byte // optional preset dictionary for Zlib or Raw
	Multistream bool   // read concatenated gzip members
	MaxOutput   int64  // maximum total decompressed bytes, zero means unlimited
}

var (
	ErrHeader     = errors.New("zlib: invalid header")
	ErrDictionary = errors.New("zlib: missing or incorrect dictionary")
	ErrChecksum   = errors.New("zlib: checksum or size mismatch")
	ErrData       = errors.New("zlib: invalid deflate data")
	ErrOptions    = errors.New("zlib: invalid options")
	ErrLimit      = errors.New("zlib: output limit exceeded")
	ErrClosed     = errors.New("zlib: stream closed")
)

// CompressBound returns the zlib 1.4 bound on Compress or CompressLevel
// output, saturating at the largest uint64.
func CompressBound(n uint64) uint64 {
	bound := n + (n >> 12) + (n >> 14) + (n >> 25) + 13
	if bound < n {
		return ^uint64(0)
	}
	return bound
}

// Compress encodes src as a zlib stream at the default compression level.
func Compress(src []byte) ([]byte, error) { return CompressLevel(src, DefaultCompression) }

// CompressLevel is the equivalent of zlib's compress2.
func CompressLevel(src []byte, level int) ([]byte, error) {
	return CompressWithOptions(src, WriterOptions{Level: level})
}

// CompressWithOptions encodes src as a single stream.
func CompressWithOptions(src []byte, opts WriterOptions) ([]byte, error) {
	var buf bytes.Buffer
	w, err := NewWriterOptions(&buf, opts)
	if err != nil {
		return nil, err
	}
	if _, err = w.Write(src); err != nil {
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Uncompress decodes the first zlib stream in src.
func Uncompress(src []byte) ([]byte, error) {
	data, _, err := Uncompress2(src)
	return data, err
}

// Uncompress2 also reports the number of compressed bytes consumed.
func Uncompress2(src []byte) ([]byte, int, error) {
	return UncompressWithOptions(src, ReaderOptions{})
}

// UncompressWithOptions decodes src and returns the input byte count.
// On failure decoded data is discarded. Use MaxOutput for untrusted input.
func UncompressWithOptions(src []byte, opts ReaderOptions) ([]byte, int, error) {
	in := bytes.NewReader(src)
	r, err := NewReaderOptions(in, opts)
	var data []byte
	if err == nil {
		data, err = io.ReadAll(r)
	}
	if err != nil {
		data = nil
	}
	return data, len(src) - in.Len(), err
}
