// Go adaptation of zlib 1.4, deflate.c. See LICENSE.

package zlib

import (
	"bytes"
	"encoding/binary"
	"io"
	"runtime"
	"strings"
)

// FlushMode controls block termination, with the same values as zlib.
// [Inflater.Inflate] accepts NoFlush (Z_NO_FLUSH) and BlockFlush (Z_BLOCK).
type FlushMode uint8

const (
	NoFlush      FlushMode = iota
	PartialFlush           // add an empty fixed block
	SyncFlush              // byte-align and make all preceding data readable
	FullFlush              // like SyncFlush, also discard the compression history
	Finish                 // complete the stream, equivalent to Close
	BlockFlush             // end a block without aligning it
)

// GzipHeader holds optional gzip metadata. Name and Comment contain raw
// ISO-8859-1 bytes and must not contain NUL. Time is Unix time in seconds.
type GzipHeader struct {
	Text, HeaderCRC bool
	Time            uint32
	OS              byte
	Extra           []byte
	Name, Comment   string
}

// Writer encodes one stream. Close it to emit the trailer.
type Writer struct {
	opts            WriterOptions
	out             bitWriter
	encoder         deflater
	dictID          uint32
	sum, size       uint32
	started, closed bool
	header          *GzipHeader
}

// NewWriter returns a zlib compressor at the default level.
func NewWriter(dst io.Writer) *Writer {
	w, err := NewWriterLevel(dst, DefaultCompression)
	if err != nil {
		panic(err)
	}
	return w
}

// NewWriterLevel returns a zlib compressor at the requested level.
func NewWriterLevel(dst io.Writer, level int) (*Writer, error) {
	return NewWriterLevelDict(dst, level, nil)
}

// NewWriterLevelDict returns a zlib compressor with a preset dictionary.
func NewWriterLevelDict(dst io.Writer, level int, dict []byte) (*Writer, error) {
	return NewWriterOptions(dst, WriterOptions{Level: level, Dict: dict})
}

// NewWriterOptions creates a compressor and copies its preset dictionary.
func NewWriterOptions(dst io.Writer, o WriterOptions) (*Writer, error) {
	if o.Level == DefaultCompression {
		o.Level = 6
	}
	if o.WindowBits == 0 {
		o.WindowBits = 15
	}
	if o.WindowBits == 8 && o.Format == Zlib {
		o.WindowBits = 9
	}
	if o.MemLevel == 0 {
		o.MemLevel = 8
	}
	if dst == nil || o.Level < 0 || o.Level > 9 || o.Format > Gzip || o.Strategy > Fixed ||
		o.WindowBits < 9 || o.WindowBits > 15 || o.MemLevel < 1 || o.MemLevel > 9 ||
		o.Format == Gzip && len(o.Dict) > 0 {
		return nil, ErrOptions
	}
	// DICTID covers the entire dictionary, but only its tail is reachable
	// from a match. Keep at most one window across resets.
	w := &Writer{}
	if o.Format == Zlib && len(o.Dict) != 0 {
		w.dictID = Adler32(o.Dict)
	}
	if n := 1 << o.WindowBits; len(o.Dict) > n {
		o.Dict = o.Dict[len(o.Dict)-n:]
	}
	o.Dict = bytes.Clone(o.Dict)
	w.opts = o
	w.encoder.init(o)
	w.Reset(dst)
	return w, nil
}

// Reset discards the current stream, retaining compression settings and
// dictionary. A custom gzip header must be set again, as in zlib 1.4.
func (w *Writer) Reset(dst io.Writer) {
	w.out = bitWriter{dst: dst, buf: w.out.buf[:0]}
	if dst == nil {
		w.out.err = ErrOptions
	}
	w.started, w.closed = false, false
	w.header = nil
	w.sum, w.size = 0, 0
	if w.opts.Format == Zlib {
		w.sum = 1
	}
	w.encoder.reset(w.opts.Dict)
}

// SetHeader sets the gzip header before the first Write, Flush or Close.
func (w *Writer) SetHeader(h GzipHeader) error {
	if w.started || w.closed || w.opts.Format != Gzip || len(h.Extra) > 65535 ||
		strings.IndexByte(h.Name, 0) >= 0 || strings.IndexByte(h.Comment, 0) >= 0 ||
		len(h.Name) > maxHeaderString || len(h.Comment) > maxHeaderString {
		return ErrOptions
	}
	h.Extra = bytes.Clone(h.Extra)
	w.header = &h
	return nil
}

func (w *Writer) start() {
	if w.started || w.out.err != nil {
		return
	}
	w.started = true
	o := w.opts
	fast := o.Strategy >= HuffmanOnly || o.Level < 2
	switch o.Format {
	case Zlib:
		header := uint16((o.WindowBits-8)<<4|8) << 8
		switch {
		case fast:
		case o.Level < 6:
			header |= 1 << 6
		case o.Level == 6:
			header |= 2 << 6
		default:
			header |= 3 << 6
		}
		if len(o.Dict) != 0 {
			header |= 32
		}
		header += 31 - header%31
		w.out.buf = binary.BigEndian.AppendUint16(w.out.buf, header)
		if len(o.Dict) != 0 {
			w.out.buf = binary.BigEndian.AppendUint32(w.out.buf, w.dictID)
		}
	case Gzip:
		var xfl byte
		if o.Level == 9 {
			xfl = 2
		} else if fast {
			xfl = 4
		}
		w.out.buf = appendGzipHeader(w.out.buf, w.header, xfl)
	}
	w.out.drain()
}

const maxHeaderString = 65535

func appendGzipHeader(buf []byte, h *GzipHeader, xfl byte) []byte {
	if h == nil {
		h = &GzipHeader{OS: 3}
		switch runtime.GOOS {
		case "darwin":
			h.OS = 19
		case "windows":
			h.OS = 10
		}
	}
	flags := byte(0)
	if h.Text {
		flags |= 1
	}
	if h.HeaderCRC {
		flags |= 2
	}
	if h.Extra != nil {
		flags |= 4
	}
	if h.Name != "" {
		flags |= 8
	}
	if h.Comment != "" {
		flags |= 16
	}
	buf = append(buf, 31, 139, 8, flags)
	buf = binary.LittleEndian.AppendUint32(buf, h.Time)
	buf = append(buf, xfl, h.OS)
	if h.Extra != nil {
		buf = binary.LittleEndian.AppendUint16(buf, uint16(len(h.Extra)))
		buf = append(buf, h.Extra...)
	}
	for _, s := range []string{h.Name, h.Comment} {
		if s != "" {
			buf = append(buf, s...)
			buf = append(buf, 0)
		}
	}
	if h.HeaderCRC {
		buf = binary.LittleEndian.AppendUint16(buf, uint16(CRC32(buf)))
	}
	return buf
}

// Write accepts uncompressed bytes. Output may be buffered until Flush or Close.
func (w *Writer) Write(p []byte) (int, error) {
	if w.closed {
		return 0, ErrClosed
	}
	w.start()
	if w.out.err != nil {
		return 0, w.out.err
	}
	n := w.encoder.write(&w.out, p, NoFlush)
	w.size += uint32(n)
	switch w.opts.Format {
	case Zlib:
		w.sum = UpdateAdler32(w.sum, p[:n])
	case Gzip:
		w.sum = UpdateCRC32(w.sum, p[:n])
	}
	return n, w.out.err
}

// Flush performs a synchronous flush while retaining the history.
func (w *Writer) Flush() error { return w.FlushMode(SyncFlush) }

// FlushMode terminates the current block as specified by mode.
func (w *Writer) FlushMode(mode FlushMode) error {
	if mode > BlockFlush {
		return ErrOptions
	}
	if w.closed {
		if mode == Finish {
			return w.out.err
		}
		return ErrClosed
	}
	if mode == NoFlush {
		return w.out.err
	}
	w.start()
	if w.out.err != nil {
		return w.out.err
	}
	w.encoder.write(&w.out, nil, mode)
	if w.out.err != nil {
		return w.out.err
	}
	switch mode {
	case PartialFlush:
		w.out.put(2, 3)
		w.out.send(fixedLit[256])
	case SyncFlush, FullFlush:
		w.out.stored(nil, 0)
		if mode == FullFlush {
			w.encoder.reset(nil)
		}
	case Finish:
		w.out.align()
		switch w.opts.Format {
		case Zlib:
			w.out.buf = binary.BigEndian.AppendUint32(w.out.buf, w.sum)
		case Gzip:
			w.out.buf = binary.LittleEndian.AppendUint32(w.out.buf, w.sum)
			w.out.buf = binary.LittleEndian.AppendUint32(w.out.buf, w.size)
		}
		w.closed = true
	}
	w.out.drain()
	return w.out.err
}

// Close finishes the stream without closing its underlying writer.
func (w *Writer) Close() error { return w.FlushMode(Finish) }
