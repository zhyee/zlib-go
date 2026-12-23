// Go adaptation of zlib 1.4, inflate.c and inftrees.c. See LICENSE.

package zlib

import (
	"io"
	"math/bits"
)

// Read only the bytes required for each code. In particular, a short
// end-of-block code may fit in the final byte of a raw stream.
type bitReader struct {
	src   compressedInput
	hold  uint32
	count uint8
	err   error
}

func (b *bitReader) pull() {
	v, err := b.src.ReadByte()
	if err != nil {
		b.err = unexpected(err)
		return
	}
	b.hold |= uint32(v) << b.count
	b.count += 8
}

func (b *bitReader) need(n uint8) bool {
	for b.count < n && b.err == nil {
		b.pull()
	}
	return b.err == nil
}

func (b *bitReader) take(n uint8) int {
	if !b.need(n) {
		return 0
	}
	v := b.hold & ((1 << n) - 1)
	b.hold >>= n
	b.count -= n
	return int(v)
}

func (b *bitReader) align() { b.hold, b.count = 0, 0 }

const lookupBits = 9

type decoder struct {
	lookup               [1 << lookupBits]uint16 // symbol << 4 | width, zero for long codes
	first, offset, count [16]int
	symbols              [288]uint16
	longest              uint8
}

var fixedLitDecoder, fixedDistDecoder decoder

// build rejects over-subscribed and incomplete trees. A single one-bit
// literal/distance code or an unused distance alphabet is permitted.
func (d *decoder) build(tree []code, meta bool) error {
	clear(d.count[:])
	d.longest = 0
	for _, c := range tree {
		if c.length != 0 {
			d.count[c.length]++
			d.longest = max(d.longest, c.length)
		}
	}
	left := 1
	for n := 1; n <= 15; n++ {
		left = 2*left - d.count[n]
		if left < 0 {
			return ErrData
		}
		d.first[n] = 2 * (d.first[n-1] + d.count[n-1])
		d.offset[n] = d.offset[n-1] + d.count[n-1]
	}
	if left != 0 && (meta || d.longest > 1) {
		return ErrData
	}
	// Short alphabets repeat the same lookup entries for all high bits.
	// Build one period, then copy it instead of filling all 512 slots
	// individually. A complete short tree overwrites every entry.
	size := 1 << min(d.longest, lookupBits)
	table := d.lookup[:size]
	if left != 0 || d.longest > lookupBits {
		clear(table)
	}
	next := d.offset
	for i, c := range tree {
		n := c.length
		if n == 0 {
			continue
		}
		index := next[n]
		next[n]++
		d.symbols[index] = uint16(i)
		if n <= lookupBits {
			v := d.first[n] + index - d.offset[n]
			start := int(bits.Reverse16(uint16(v)) >> (16 - n))
			for j := start; j < size; j += 1 << n {
				table[j] = uint16(i<<4) | uint16(n)
			}
		}
	}
	for size < len(d.lookup) {
		copy(d.lookup[size:2*size], d.lookup[:size])
		size *= 2
	}
	return nil
}

// peekShort leaves the code in hold. In a dynamic header a repeat code
// and its extra bits are consumed together, even across input slices.
func (d *decoder) peekShort(b *bitReader) uint16 {
	for b.err == nil {
		entry := d.lookup[b.hold&(1<<lookupBits-1)]
		if n := uint8(entry & 15); n != 0 && n <= b.count {
			return entry
		}
		if b.count >= lookupBits || b.count >= d.longest {
			break
		}
		b.pull()
	}
	return 0
}

func (d *decoder) symbol(b *bitReader) int {
	if entry := d.peekShort(b); entry != 0 {
		n := uint8(entry & 15)
		b.hold >>= n
		b.count -= n
		return int(entry >> 4)
	}
	for n := uint8(lookupBits + 1); n <= d.longest && b.err == nil; n++ {
		if b.count < n {
			b.pull()
			if b.err != nil {
				break
			}
		}
		v := int(bits.Reverse16(uint16(b.hold))>>(16-n)) - d.first[n]
		if v >= 0 && v < d.count[n] {
			b.hold >>= n
			b.count -= n
			return int(d.symbols[d.offset[n]+v])
		}
	}
	if b.err == nil && d.longest <= 1 {
		// Empty and single-symbol alphabets have a one-bit invalid code.
		b.take(1)
	}
	if b.err == nil {
		b.err = ErrData
	}
	return 0
}

type inflateMode uint8

const (
	blockHeader inflateMode = iota
	storedLength
	tableSizes
	metaLengths
	codeLengths
	storedBytes
	readCode
	writeLiteral
	lengthBits
	readDistance
	distanceBits
	writeMatch
)

type inflater struct {
	inflateState
	// Dynamic tables are scratch space. decoder.build initializes each table
	// before use, so a reset need not touch them for fixed or stored blocks.
	literalTree, distanceTree decoder
}

type inflateState struct {
	bitReader
	window              []byte
	pos, have, size     int
	lit, dist           *decoder
	mode                inflateMode
	last                bool
	extra, literal      uint8
	remaining, distance int
}

func (z *inflater) reset(src compressedInput, width int, dict []byte) {
	// A stream decoded into a single output slice needs no separate history.
	z.inflateState = inflateState{bitReader: bitReader{src: src}, window: z.window[:0], size: 1 << width}
	z.remember(dict)
}

// Only the slice API must keep a partial dynamic header between calls.
// Reader can build the same header on the stack.
type dynamicHeader struct {
	nl, nd, nc, have int
	tree             [286 + 30]code
}

func (z *inflater) dynamic(h *dynamicHeader) error {
	incremental := h != nil
	if !incremental {
		h = &dynamicHeader{}
	}
	if z.mode == tableSizes {
		v := z.take(14)
		if z.err != nil {
			return z.err
		}
		*h = dynamicHeader{
			nl: 257 + (v & 31),
			nd: 1 + ((v >> 5) & 31),
			nc: 4 + (v >> 10),
		}
		if h.nl > 286 || h.nd > 30 {
			return ErrData
		}
		z.mode = metaLengths
	}
	// The code-length alphabet fits in the short lookup table. Reuse
	// its storage for the literal/length alphabet once the tree is built.
	d := &z.literalTree
	if z.mode == metaLengths {
		for h.have < h.nc {
			width := z.take(3)
			if z.err != nil {
				return z.err
			}
			h.tree[codeOrder[h.have]].length = uint8(width)
			h.have++
		}
		if err := d.build(h.tree[:19], true); err != nil {
			if !incremental || d.longest != 0 {
				return err
			}
			// For an empty alphabet zlib 1.4 installs two one-bit
			// placeholders. CODELENS reads them as zero lengths, then
			// rejects the missing EOB. Match that error position for
			// Inflate, while Reader can still reject it immediately.
			d.longest = 1
			for i := range d.lookup {
				d.lookup[i] = 1 // symbol 0, width 1
			}
		}
		h.have = 0
		z.mode = codeLengths
	}
	for h.have < h.nl+h.nd {
		entry := d.peekShort(&z.bitReader)
		if z.err != nil {
			return z.err
		}
		if entry == 0 {
			return ErrData
		}
		sym, width := uint8(entry>>4), uint8(entry&15)
		length, n := sym, 1
		if sym < 16 {
			z.take(width)
		} else {
			extra := [...]uint8{2, 3, 7}[sym-16]
			if !z.need(width + extra) {
				return z.err
			}
			z.take(width)
			length = 0
			if sym == 16 {
				if h.have == 0 {
					return ErrData
				}
				length = h.tree[h.have-1].length
			}
			n = 3 + z.take(extra)
			if sym == 18 {
				n += 8
			}
		}
		if h.have+n > h.nl+h.nd {
			return ErrData
		}
		for ; n > 0; n-- {
			h.tree[h.have].length = length
			h.have++
		}
	}
	if h.tree[256].length == 0 {
		return ErrData
	}
	z.lit, z.dist = &z.literalTree, &z.distanceTree
	if err := z.lit.build(h.tree[:h.nl], false); err != nil {
		return err
	}
	if err := z.dist.build(h.tree[h.nl:h.nl+h.nd], false); err != nil {
		return err
	}
	z.mode = readCode
	return nil
}

func (z *inflater) begin(h *dynamicHeader) error {
	if z.mode == blockHeader {
		if z.last {
			z.align()
			return io.EOF
		}
		header := z.take(3)
		if z.err != nil {
			return z.err
		}
		z.last = header&1 != 0
		switch header >> 1 {
		case 0:
			z.align()
			z.mode = storedLength
		case 1:
			z.lit, z.dist = &fixedLitDecoder, &fixedDistDecoder
			z.mode = readCode
			return nil
		case 2:
			z.mode = tableSizes
		default:
			return ErrData
		}
	}
	if z.mode == storedLength {
		// zlib keeps both LEN and NLEN in the bit accumulator until
		// all four bytes are available and the complement is checked.
		if !z.need(32) {
			return z.err
		}
		if uint16(z.hold) != ^uint16(z.hold>>16) {
			return ErrData
		}
		z.remaining = int(uint16(z.hold))
		z.align()
		z.mode = storedBytes
		return nil
	}
	return z.dynamic(h)
}

// remember saves only the suffix reachable by the next Read. The current
// call uses the caller's output directly, without a per-byte window update.
func (z *inflater) remember(p []byte) {
	if len(p) == 0 {
		return
	}
	if cap(z.window) < z.size {
		z.window = make([]byte, z.size)
	}
	z.window = z.window[:z.size]
	if len(p) >= z.size {
		copy(z.window, p[len(p)-z.size:])
		z.pos, z.have = 0, z.size
		return
	}
	n := copy(z.window[z.pos:], p)
	copy(z.window, p[n:])
	z.pos = (z.pos + len(p)) & (z.size - 1)
	z.have = min(z.have+len(p), z.size)
}

// copyMatch copies one already validated match into p[start:end]. When it
// starts in the previous Read, first copy the prefix from the ring. For
// overlap, repeatedly double the available prefix (memmove alone would
// copy bytes that have not yet been decoded).
func (z *inflater) copyMatch(p []byte, start, end, distance int) {
	if back := distance - start; back > 0 {
		at := (z.pos - back) & (z.size - 1)
		n := min(back, end-start)
		first := copy(p[start:start+n], z.window[at:])
		copy(p[start+first:start+n], z.window)
		start += n
		if start == end {
			return
		}
	}
	from := start - distance
	for start < end {
		start += copy(p[start:end], p[from:start])
	}
}

// Stop at block boundaries so a sync flush does not wait for another
// block. io.EOF here means the wrapper trailer is ready to read.
func (z *inflater) read(p []byte) (int, error) {
	for {
		n, err := z.readBlock(p, nil)
		if n != 0 || err != nil {
			if err == nil && (!z.last || z.mode != blockHeader) {
				z.remember(p[:n])
			}
			return n, err
		}
	}
}

// readBlock returns at every block end, including empty blocks. A non-nil
// header supplies persistent scratch space for the incremental slice API.
func (z *inflater) readBlock(p []byte, h *dynamicHeader) (int, error) {
	if z.mode <= codeLengths {
		if err := z.begin(h); err != nil {
			return 0, err
		}
	}
	if z.mode == storedBytes {
		n, err := io.ReadFull(z.src, p[:min(z.remaining, len(p))])
		z.remaining -= n
		if z.remaining == 0 {
			z.mode = blockHeader
		}
		return n, unexpected(err)
	}
	return z.codes(p, h != nil)
}

// Like inflate(), the slice API may decode the next symbol when the
// output has just filled. It can report an end marker immediately, or
// save a pending literal/match. Reader must not block for that lookahead.
func (z *inflater) codes(p []byte, incremental bool) (int, error) {
	n := 0
	tryFast := true
	for n < len(p) || incremental {
		switch z.mode {
		case readCode:
			if tryFast && len(p)-n >= maxMatch && z.count < 8 {
				n, tryFast = z.fast(p, n)
				if n == len(p) && !incremental {
					return n, nil
				}
			}
			sym := z.lit.symbol(&z.bitReader)
			if z.err != nil {
				return n, z.err
			}
			switch {
			case sym < 256:
				if n == len(p) {
					z.literal = byte(sym)
					z.mode = writeLiteral
					return n, nil
				}
				p[n] = byte(sym)
				n++
				continue
			case sym == 256:
				z.mode = blockHeader
				return n, nil
			case sym <= 285:
				i := sym - 257
				z.remaining, z.extra = lengthBase[i], lengthExtra[i]
				z.mode = lengthBits
			default:
				return n, ErrData
			}
			fallthrough
		case lengthBits:
			z.remaining += z.take(z.extra)
			if z.err != nil {
				return n, z.err
			}
			z.mode = readDistance
			fallthrough
		case readDistance:
			di := z.dist.symbol(&z.bitReader)
			if z.err != nil {
				return n, z.err
			}
			if di >= 30 {
				return n, ErrData
			}
			z.distance, z.extra = distanceBase[di], distanceExtra[di]
			z.mode = distanceBits
			fallthrough
		case distanceBits:
			z.distance += z.take(z.extra)
			if z.err != nil {
				return n, z.err
			}
			z.mode = writeMatch
			fallthrough
		case writeMatch:
			if n == len(p) {
				return n, nil
			}
			if z.distance > z.size || z.distance-n > z.have {
				return n, ErrData
			}
			length := min(len(p)-n, z.remaining)
			z.copyMatch(p, n, n+length, z.distance)
			n += length
			z.remaining -= length
			if z.remaining != 0 {
				return n, nil
			}
			z.mode = readCode
		case writeLiteral:
			if n == len(p) {
				return n, nil
			}
			p[n] = z.literal
			n++
			z.mode = readCode
		}
	}
	return n, nil
}
