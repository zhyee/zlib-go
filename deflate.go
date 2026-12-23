// Go adaptation of zlib 1.4, deflate.c. See LICENSE.

package zlib

import (
	"encoding/binary"
	"math/bits"
)

const (
	minMatch     = 3
	maxMatch     = 258
	minLookahead = maxMatch + minMatch + 1
)

type tuning struct{ good, lazy, nice, chain int }

var levels = [...]tuning{
	{},
	{4, 4, 8, 4}, {4, 5, 16, 8}, {4, 6, 32, 32},
	{4, 4, 16, 16}, {8, 16, 32, 32}, {8, 16, 128, 128},
	{8, 32, 128, 256}, {32, 128, 258, 1024}, {32, 258, 258, 4096},
}

type deflater struct {
	window           []byte   // history followed by lookahead, twice the window size
	head             []uint16 // position of the latest string per hash
	prev             []uint16 // previous position in the hash chain
	shift            uint
	config           tuning
	pos, end, start  int  // scan position, end of input, start of current block
	insertFrom       int  // unfinished dictionary or flush boundary
	pending          bool // the slow path defers a literal or match by one position
	length, distance int
	block            block
	strategy         Strategy
	level            int
}

func (d *deflater) init(o WriterOptions) {
	d.level, d.strategy = o.Level, o.Strategy
	d.config = levels[o.Level]
	if d.level == 0 {
		d.window = make([]byte, 65535)
		return
	}
	d.window = make([]byte, 2<<o.WindowBits)
	if d.strategy != HuffmanOnly && d.strategy != RLE {
		d.head = make([]uint16, 1<<(o.MemLevel+7))
		d.prev = make([]uint16, 1<<o.WindowBits)
		d.shift = uint(o.MemLevel+9) / 3
	}
	d.block.tokens = make([]token, 0, (1<<(o.MemLevel+6))-1)
}

func (d *deflater) reset(dict []byte) {
	clear(d.head)
	d.block.reset()
	d.pending = false
	d.length, d.distance = 2, 0
	if d.level == 0 || d.strategy == HuffmanOnly {
		dict = nil
	}
	if n := len(d.window) / 2; len(dict) > n {
		dict = dict[len(dict)-n:]
	}
	d.pos = copy(d.window, dict)
	d.start, d.end = d.pos, d.pos
	d.insertFrom = 0
	d.completeHistory()
}

func (d *deflater) completeHistory() {
	if len(d.head) == 0 {
		return
	}
	if stop := min(d.pos, d.end-minMatch+1); d.insertFrom < stop {
		d.insertRange(d.insertFrom, stop)
		d.insertFrom = stop
	}
}

func (d *deflater) insert(pos int) int {
	p := d.window[pos : pos+3]
	shift := d.shift & 7
	h := (int(p[0])<<(2*shift) ^ int(p[1])<<shift ^ int(p[2])) & (len(d.head) - 1)
	old := d.head[h]
	d.prev[pos&(len(d.prev)-1)] = old
	d.head[h] = uint16(pos)
	return int(old)
}

// insertRange advances zlib's rolling hash across a matched run. Three
// shifts remove the preceding string, so each step needs only one new byte.
func (d *deflater) insertRange(start, stop int) {
	if start >= stop {
		return
	}
	head, prev := d.head, d.prev
	shift := d.shift & 7
	p := d.window[start : stop+2]
	h := int(p[0])<<shift ^ int(p[1])
	for i, v := range p[2:] {
		h = (h<<shift ^ int(v)) & (len(head) - 1)
		pos := start + i
		prev[pos&(len(prev)-1)] = head[h]
		head[h] = uint16(pos)
	}
}

func (d *deflater) slide() {
	w := len(d.window) / 2
	copy(d.window, d.window[w:d.end])
	d.pos -= w
	d.end -= w
	d.start -= w
	d.insertFrom = max(0, d.insertFrom-w)
	for _, table := range [][]uint16{d.head, d.prev} {
		for i, v := range table {
			table[i] = uint16(max(0, int(v)-w))
		}
	}
}

// matchLength returns the common prefix length within the actual lookahead.
// Little endian places the earliest differing byte in the low bits, including
// on big-endian machines. Do not read beyond the last complete word.
func matchLength(scan, match []byte) int {
	n := 0
	for n+8 <= len(scan) {
		diff := binary.LittleEndian.Uint64(scan[n:]) ^ binary.LittleEndian.Uint64(match[n:])
		if diff != 0 {
			return n + bits.TrailingZeros64(diff)/8
		}
		n += 8
	}
	for n < len(scan) && scan[n] == match[n] {
		n++
	}
	return n
}

// searchable filters empty buckets and expired heads before entering longest.
func (d *deflater) searchable(pos, candidate int) bool {
	return candidate != 0 && pos-candidate <= len(d.prev)-minLookahead
}

// longest searches newest first and retains the closer match on ties.
// zlib permits the maximum distance at the head only, not later in the chain.
func (d *deflater) longest(pos, candidate, best int) (int, int) {
	prev := d.prev
	limit := max(0, pos-(len(prev)-minLookahead))
	end := min(d.end-pos, maxMatch)
	if best >= end {
		return 2, 0
	}
	t := d.config
	chain := t.chain
	if best >= t.good {
		chain >>= 2
	}
	nice := min(t.nice, end)
	distance := 0
	window := d.window[:pos+end]
	scan := window[pos:]
	mask := len(prev) - 1
	// A common hash and equal first two bytes imply an equal third byte:
	// all eight bits of the last byte enter the hash. Skip collisions
	// before looking for improvements, charging them to the same budget.
	if best == minMatch-1 {
		first := binary.LittleEndian.Uint16(scan)
		for binary.LittleEndian.Uint16(window[candidate:]) != first {
			candidate = int(prev[candidate&mask])
			chain--
			if candidate <= limit || chain == 0 {
				return 2, 0
			}
		}
		best = matchLength(scan, window[candidate:])
		distance = pos - candidate
		if best >= nice || chain == 1 {
			return best, distance
		}
		candidate = int(prev[candidate&mask])
		if candidate <= limit {
			return best, distance
		}
		chain--
	}
	// Now best is at least three. Filter on four bytes ending at the
	// first position that would improve the match.
	probe := binary.LittleEndian.Uint32(scan[best-3:])
	for {
		// Read the next link before touching the candidate bytes.
		next := int(prev[candidate&mask])
		if binary.LittleEndian.Uint32(window[candidate+best-3:]) == probe {
			n := matchLength(scan, window[candidate:])
			if n > best {
				best, distance = n, pos-candidate
				if n >= nice {
					return best, distance
				}
				probe = binary.LittleEndian.Uint32(scan[best-3:])
			}
		}
		chain--
		if next <= limit || chain == 0 {
			break
		}
		candidate = next
	}
	if distance == 0 {
		return 2, 0
	}
	return best, distance
}

// Scan a batch until the window needs refilling or a block fills. Keep
// the scan position local across literals instead of dispatching per byte.
func (d *deflater) fast(until int) {
	pos := d.pos
	for pos < until && len(d.block.tokens) < cap(d.block.tokens) {
		if d.end-pos >= minMatch {
			if candidate := d.insert(pos); d.searchable(pos, candidate) {
				length, distance := d.longest(pos, candidate, 2)
				if length >= minMatch {
					d.block.match(length, distance)
					if length <= d.config.lazy && d.end-pos-length >= minMatch {
						d.insertRange(pos+1, pos+length)
					}
					pos += length
					continue
				}
			}
		}
		d.block.literal(d.window[pos])
		pos++
	}
	d.pos = pos
}

// At levels 4-9 a match is deferred until we know whether the next
// position has a longer one. Preserve the deferred decision across batches.
func (d *deflater) slow(until int) {
	pos, pending := d.pos, d.pending
	length, distance := d.length, d.distance
	for pos < until && len(d.block.tokens) < cap(d.block.tokens) {
		prev, dist := length, distance
		length, distance = 2, 0
		if d.end-pos >= minMatch {
			candidate := d.insert(pos)
			if prev < d.config.lazy && d.searchable(pos, candidate) {
				length, distance = d.longest(pos, candidate, prev)
				if length <= 5 && d.strategy == Filtered || length == 3 && distance > 4096 {
					length = 2
				}
			}
		}
		if prev >= minMatch && length <= prev {
			d.block.match(prev, dist)
			stop := pos - 1 + prev
			d.insertRange(pos+1, min(stop, d.end-minMatch+1))
			pos = stop
			length, pending = 2, false
			continue
		}
		if pending {
			d.block.literal(d.window[pos-1])
		}
		pending = true
		pos++
	}
	d.pos, d.pending = pos, pending
	d.length, d.distance = length, distance
}

func (d *deflater) runLength() {
	if d.pos > 0 {
		p := d.window[d.pos:min(d.end, d.pos+maxMatch)]
		n := 0
		for n < len(p) && p[n] == d.window[d.pos-1] {
			n++
		}
		if n >= minMatch {
			d.block.match(n, 1)
			d.pos += n
			return
		}
	}
	d.block.literal(d.window[d.pos])
	d.pos++
}

func (d *deflater) flushBlock(out *bitWriter, final int) {
	end := d.pos
	if d.pending {
		end--
	}
	var raw []byte
	if d.start >= 0 {
		raw = d.window[d.start:end]
	}
	d.block.emit(out, raw, final, d.strategy == Fixed)
	d.start = end
}

// write keeps enough lookahead for the next match, even when input arrives
// one byte at a time. NoFlush means that more input may follow.
func (d *deflater) write(out *bitWriter, p []byte, mode FlushMode) int {
	original := len(p)
	final := 0
	if mode == Finish {
		final = 1
	}
	if d.level == 0 {
		for len(p) > 0 && out.err == nil {
			if d.end == len(d.window) {
				out.stored(d.window, 0)
				out.drain()
				d.end = 0
				continue
			}
			n := copy(d.window[d.end:], p)
			d.end += n
			p = p[n:]
		}
		if mode != NoFlush && (d.end > 0 || final != 0) {
			out.stored(d.window[:d.end], final)
			d.end = 0
		}
		return original - len(p)
	}
	for out.err == nil {
		if d.end-d.pos < minLookahead {
			if d.pos >= len(d.window)-minLookahead {
				d.slide()
			}
			if len(p) > 0 {
				n := copy(d.window[d.end:], p)
				d.end += n
				p = p[n:]
				d.completeHistory()
			}
			if d.pos == d.end || d.end-d.pos < minLookahead && mode == NoFlush {
				break
			}
		}
		until := d.end - minLookahead + 1
		if until <= d.pos {
			// A flush may consume the tail, but still has to slide at
			// the usual boundary before examining the next position.
			until = min(d.end, len(d.window)-minLookahead)
		}
		switch {
		case d.strategy == HuffmanOnly:
			d.block.literal(d.window[d.pos])
			d.pos++
		case d.strategy == RLE:
			d.runLength()
		case d.level <= 3:
			d.fast(until)
		default:
			d.slow(until)
		}
		d.insertFrom = d.pos
		if len(d.block.tokens) == cap(d.block.tokens) {
			d.flushBlock(out, 0)
		}
	}
	if mode != NoFlush && out.err == nil {
		if d.pending {
			d.block.literal(d.window[d.pos-1])
			d.pending = false
		}
		if len(d.block.tokens) > 0 || final != 0 {
			d.flushBlock(out, final)
		}
		d.insertFrom = max(0, d.pos-2)
	}
	return original - len(p)
}
