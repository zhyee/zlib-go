// Go adaptation of zlib 1.4, inflate.c. See LICENSE.

package zlib

import (
	"bytes"
	"io"
)

// InflateResult describes one call to [Inflater.Inflate]. Consumed and
// Produced are byte counts for this call, including on a data error.
type InflateResult struct {
	Consumed int
	Produced int

	// BlockEnd reports a complete block, after all its output has been
	// delivered. LastBlock is BFINAL of the current or most recent block.
	// With BlockFlush, the final BlockEnd precedes StreamEnd by one call.
	BlockEnd  bool
	LastBlock bool
	StreamEnd bool

	// UnusedBits counts bits held from already consumed input bytes.
	// At BlockEnd it is 0..7, and the bit offset of the next block is
	// 8 * totalConsumed - UnusedBits. A partial field can hold more bits.
	UnusedBits uint8

	// NeedInput and NeedOutput indicate what prevented further progress.
	// They are resumable conditions, including when both counts are zero.
	NeedInput  bool
	NeedOutput bool
}

// Inflater incrementally decodes raw DEFLATE from caller-supplied buffers.
// It does not parse a zlib/gzip wrapper or verify its checksum. Create one
// with [NewInflater] or call Reset on the zero value. Do not copy an
// initialized Inflater or call its methods concurrently.
type Inflater struct {
	dec    inflater
	header dynamicHeader
	input  bytes.Buffer
}

// NewInflater creates a raw DEFLATE decoder. windowBits is the log2 of
// the maximum match distance, 8..15 (0 defaults to 15). The negative
// raw-window convention of zlib's inflateInit2, -8..-15, is also accepted.
// The distance limit applies even to matches within the current output.
func NewInflater(windowBits int) (*Inflater, error) {
	s := new(Inflater)
	if err := s.Reset(windowBits); err != nil {
		return nil, err
	}
	return s, nil
}

// Reset starts a new raw stream, discarding any pending bits, output,
// error and history. It reuses the window allocation when possible.
func (s *Inflater) Reset(windowBits int) error {
	if windowBits == 0 {
		windowBits = 15
	} else if windowBits >= -15 && windowBits <= -8 {
		windowBits = -windowBits
	}
	if windowBits < 8 || windowBits > 15 {
		return ErrOptions
	}
	s.dec.reset(&s.input, windowBits, nil)
	return nil
}

// Inflate decodes src into dst. The slices must not overlap. Neither
// slice is retained after return. Advance src by Consumed and use only
// dst[:Produced]. A call can consume input with no available output space
// or produce output without consuming input.
//
// NoFlush (Z_NO_FLUSH) continues across blocks, reporting BlockEnd only
// if input runs out before the next header can start. BlockFlush (Z_BLOCK)
// stops at each block end, including empty blocks, before consuming the
// next block header or discarding final padding. The next call after a
// final boundary can use nil buffers to obtain StreamEnd. Bytes following
// the raw stream are never consumed. Other flush modes return ErrOptions.
//
// On success exactly one of BlockEnd, StreamEnd, NeedInput or NeedOutput
// is set. If the source has reached EOF and NeedInput is set, the stream
// is truncated. ErrData persists until Reset or Close.
func (s *Inflater) Inflate(dst, src []byte, flush FlushMode) (InflateResult, error) {
	var r InflateResult
	z := &s.dec
	if z.size == 0 {
		return r, ErrClosed
	}
	if flush != NoFlush && flush != BlockFlush {
		return r, ErrOptions
	}
	if z.err != nil {
		r.LastBlock, r.UnusedBits = z.last, z.count
		return r, z.err
	}

	// The bytes.Buffer fast path decodes directly from src and advances
	// only past the consumed bytes. It never asks the caller for a refill.
	s.input = *bytes.NewBuffer(src)
	for {
		p := dst[r.Produced:]
		n, err := z.readBlock(p, &s.header)
		r.Produced += n
		if n != 0 && (!z.last || z.mode != blockHeader) {
			z.remember(p[:n])
		}
		switch {
		case err == io.ErrUnexpectedEOF:
			// Only this slice ran out. Keep the partial field in hold.
			z.err = nil
			r.NeedInput = true
		case err == io.EOF:
			r.StreamEnd = true
		case err != nil:
			z.err = err
		case z.mode != blockHeader:
			r.NeedOutput = true
		case flush == BlockFlush || (!z.last && s.input.Len() == 0 && z.count < 3):
			r.BlockEnd = true
		default:
			continue
		}
		break
	}
	r.Consumed = len(src) - s.input.Len()
	r.LastBlock, r.UnusedBits = z.last, z.count
	s.input = bytes.Buffer{}
	return r, z.err
}

// Close releases the decoder's buffers. It is idempotent. Reset can be
// used to start another stream after Close.
func (s *Inflater) Close() error {
	*s = Inflater{}
	return nil
}
