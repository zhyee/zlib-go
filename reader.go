// Go adaptation of zlib 1.4, inflate.c. See LICENSE.

package zlib

import (
	"bufio"
	"encoding/binary"
	"io"
)

type compressedInput interface {
	io.Reader
	io.ByteReader
}

// Reader decodes a stream. Read through io.EOF to verify its trailer.
// If the source implements io.ByteReader it remains positioned immediately
// after the stream. Other sources are buffered and may be read ahead.
type Reader struct {
	Header    GzipHeader // metadata of the current gzip member
	opts      ReaderOptions
	format    Format
	decoder   inflater
	src       compressedInput
	total     int64
	sum, size uint32
	err       error
	closed    bool
}

// NewReader opens a zlib stream.
func NewReader(src io.Reader) (*Reader, error) { return NewReaderDict(src, nil) }

// NewReaderDict opens a zlib stream with an optional preset dictionary.
func NewReaderDict(src io.Reader, dict []byte) (*Reader, error) {
	return NewReaderOptions(src, ReaderOptions{Dict: dict})
}

// NewReaderOptions reads the wrapper header and prepares the decoder.
func NewReaderOptions(src io.Reader, opts ReaderOptions) (*Reader, error) {
	r := new(Reader)
	if err := r.ResetOptions(src, opts); err != nil {
		return nil, err
	}
	return r, nil
}

// Reset opens a new stream using the existing settings and the given dictionary.
func (r *Reader) Reset(src io.Reader, dict []byte) error {
	opts := r.opts
	opts.Dict = dict
	return r.ResetOptions(src, opts)
}

// ResetOptions discards the previous stream and reuses its history buffer.
func (r *Reader) ResetOptions(src io.Reader, o ReaderOptions) error {
	if o.WindowBits == 0 {
		o.WindowBits = 15
	}
	if src == nil || o.Format > Auto || o.WindowBits < 8 || o.WindowBits > 15 ||
		o.MaxOutput < 0 || o.Format == Gzip && len(o.Dict) > 0 {
		return ErrOptions
	}
	r.opts = o
	r.opts.Dict = nil
	r.src, _ = src.(compressedInput)
	if r.src == nil {
		r.src = bufio.NewReader(src)
	}
	r.closed = false
	r.total = 0
	r.format = o.Format
	r.err = r.begin(o.Dict, false)
	return r.err
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (r *Reader) readBytes(p []byte) error {
	for i := range p {
		b, err := r.src.ReadByte()
		if err != nil {
			return unexpected(err)
		}
		p[i] = b
	}
	return nil
}

func (r *Reader) begin(dict []byte, next bool) error {
	width := r.opts.WindowBits
	r.sum, r.size = 0, 0
	if r.format == Raw {
		r.Header = GzipHeader{}
		r.decoder.reset(r.src, width, dict)
		return nil
	}
	var buf [4]byte
	first, err := r.src.ReadByte()
	if err != nil {
		if next && err == io.EOF {
			return io.EOF
		}
		return unexpected(err)
	}
	buf[0] = first
	if err = r.readBytes(buf[1:2]); err != nil {
		return err
	}
	r.Header = GzipHeader{}
	header := binary.BigEndian.Uint16(buf[:])
	if r.format == Auto {
		r.format = Zlib
		if header == 0x1f8b {
			r.format = Gzip
		}
	}
	if r.format == Gzip {
		if header != 0x1f8b {
			return ErrHeader
		}
		if err = r.gzipHeader(); err != nil {
			return err
		}
		dict = nil
	} else {
		bits := 8 + int(first>>4)
		if first&15 != 8 || bits > width || header%31 != 0 {
			return ErrHeader
		}
		width = bits
		if header&32 != 0 {
			if err = r.readBytes(buf[:]); err != nil {
				return err
			}
			if dict == nil || binary.BigEndian.Uint32(buf[:]) != Adler32(dict) {
				return ErrDictionary
			}
		} else {
			dict = nil
		}
		r.sum = 1
	}
	r.decoder.reset(r.src, width, dict)
	return nil
}

func (r *Reader) gzipHeader() error {
	buf := []byte{31, 139, 0, 0, 0, 0, 0, 0, 0, 0}
	if err := r.readBytes(buf[2:]); err != nil {
		return err
	}
	flags := buf[3]
	if buf[2] != 8 || flags&0xe0 != 0 {
		return ErrHeader
	}
	h := &r.Header
	h.Time = binary.LittleEndian.Uint32(buf[4:])
	h.OS = buf[9]
	h.Text, h.HeaderCRC = flags&1 != 0, flags&2 != 0
	var field [2]byte
	if flags&4 != 0 {
		if err := r.readBytes(field[:]); err != nil {
			return err
		}
		h.Extra = make([]byte, int(binary.LittleEndian.Uint16(field[:])))
		if err := r.readBytes(h.Extra); err != nil {
			return err
		}
		buf = append(buf, field[:]...)
		buf = append(buf, h.Extra...)
	}
	for i, target := range []*string{&h.Name, &h.Comment} {
		if flags&(8<<i) == 0 {
			continue
		}
		start := len(buf)
		for {
			v, err := r.src.ReadByte()
			if err != nil {
				return unexpected(err)
			}
			buf = append(buf, v)
			if v == 0 {
				break
			}
			if len(buf)-start > maxHeaderString {
				return ErrHeader
			}
		}
		*target = string(buf[start : len(buf)-1])
	}
	if h.HeaderCRC {
		if err := r.readBytes(field[:]); err != nil {
			return err
		}
		if binary.LittleEndian.Uint16(field[:]) != uint16(CRC32(buf)) {
			return ErrChecksum
		}
	}
	return nil
}

func (r *Reader) trailer() error {
	var buf [8]byte
	switch r.format {
	case Zlib:
		if err := r.readBytes(buf[:4]); err != nil {
			return err
		}
		if binary.BigEndian.Uint32(buf[:]) != r.sum {
			return ErrChecksum
		}
	case Gzip:
		if err := r.readBytes(buf[:]); err != nil {
			return err
		}
		if binary.LittleEndian.Uint32(buf[:]) != r.sum ||
			binary.LittleEndian.Uint32(buf[4:]) != r.size {
			return ErrChecksum
		}
		if r.opts.Multistream {
			return r.begin(nil, true)
		}
	}
	return io.EOF
}

// Read returns decoded bytes before reporting a pending error.
func (r *Reader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, ErrClosed
	}
	if r.err != nil {
		return 0, r.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	atLimit := false
	if r.opts.MaxOutput > 0 {
		left := r.opts.MaxOutput - r.total
		if left == 0 {
			// Probe for end-of-stream without exposing a byte past the limit.
			atLimit = true
			p = make([]byte, 1)
		} else if int64(len(p)) > left {
			p = p[:left]
		}
	}
	for {
		n, err := r.decoder.read(p)
		if n != 0 {
			if atLimit {
				r.err = ErrLimit
				return 0, r.err
			}
			r.total += int64(n)
			r.size += uint32(n)
			switch r.format {
			case Zlib:
				r.sum = UpdateAdler32(r.sum, p[:n])
			case Gzip:
				r.sum = UpdateCRC32(r.sum, p[:n])
			}
			r.err = err
			return n, nil
		}
		if err == io.EOF {
			err = r.trailer()
		}
		if err != nil {
			r.err = err
			return 0, err
		}
	}
}

// Close does not read the rest of the stream or close the underlying reader.
func (r *Reader) Close() error {
	r.closed = true
	if r.err == io.EOF {
		return nil
	}
	return r.err
}
