package zlib

import (
	"bytes"
	"io"
)

type outputBuffer struct {
	dst  []byte
	used int
}

func (b *outputBuffer) Write(p []byte) (int, error) {
	n := copy(b.dst[b.used:], p)
	b.used += n
	if n < len(p) {
		return n, io.ErrShortBuffer
	}
	return n, nil
}

// CompressTo writes one zlib stream into dst at the given level. It returns
// the number of bytes written and io.ErrShortBuffer if dst was too small.
// Allocate CompressBound(uint64(len(src))) bytes to guarantee a fit.
// The source and destination must not overlap.
func CompressTo(dst, src []byte, level int) (int, error) {
	b := outputBuffer{dst: dst}
	w, err := NewWriterLevel(&b, level)
	if err != nil {
		return 0, err
	}
	if _, err = w.Write(src); err == nil {
		err = w.Close()
	}
	return b.used, err
}

// UncompressTo decodes one zlib stream into dst, returning the output
// length and input bytes consumed. It returns io.ErrShortBuffer for a
// destination smaller than the decoded data, including a zero-length dst.
// The source and destination must not overlap.
func UncompressTo(dst, src []byte) (written, consumed int, err error) {
	in := bytes.NewReader(src)
	r, err := NewReader(in)
	if err != nil {
		return 0, len(src) - in.Len(), err
	}
	for written < len(dst) {
		var n int
		n, err = r.Read(dst[written:])
		written += n
		if err != nil {
			break
		}
	}
	if err == nil {
		// Exactly filling dst is a success only if the trailer also verifies.
		var probe [1]byte
		if n, e := r.Read(probe[:]); n > 0 {
			err = io.ErrShortBuffer
		} else {
			err = e
		}
	}
	if err == io.EOF {
		err = nil
	}
	return written, len(src) - in.Len(), err
}
