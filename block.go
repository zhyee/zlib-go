// Go adaptation of zlib 1.4, trees.c. See LICENSE.

package zlib

import (
	"encoding/binary"
	"io"
)

type bitWriter struct {
	dst     io.Writer
	buf     []byte
	pending uint32
	count   uint8
	err     error
}

func (b *bitWriter) put(v int, n uint8) {
	b.pending |= uint32(v) << b.count
	b.count += n
	for b.count >= 8 {
		b.buf = append(b.buf, byte(b.pending))
		b.pending >>= 8
		b.count -= 8
	}
}

func (b *bitWriter) send(c code) { b.put(int(c.value), c.length) }

func (b *bitWriter) align() {
	if b.count != 0 {
		b.put(0, 8-b.count)
	}
}

func (b *bitWriter) drain() {
	if len(b.buf) == 0 || b.err != nil {
		return
	}
	n, err := b.dst.Write(b.buf)
	if err == nil && n != len(b.buf) {
		err = io.ErrShortWrite
	}
	b.err = err
	b.buf = b.buf[:0]
}

func (b *bitWriter) stored(p []byte, final int) {
	b.put(final, 3)
	b.align()
	b.buf = binary.LittleEndian.AppendUint16(b.buf, uint16(len(p)))
	b.buf = binary.LittleEndian.AppendUint16(b.buf, ^uint16(len(p)))
	b.buf = append(b.buf, p...)
}

// A zero distance marks a literal. Otherwise value is a match length.
type token struct {
	value, distance uint16
}

type block struct {
	tokens    []token
	litFreq   [286]int
	distFreq  [30]int
	extraBits int
}

func (b *block) reset() {
	*b = block{tokens: b.tokens[:0]}
	b.litFreq[256] = 1 // end-of-block
}

func (b *block) literal(v byte) {
	b.tokens = append(b.tokens, token{value: uint16(v)})
	b.litFreq[v]++
}

func (b *block) match(length, distance int) {
	b.tokens = append(b.tokens, token{uint16(length), uint16(distance)})
	li, di := int(lengthIndex[length]), distanceIndex(distance)
	b.litFreq[257+li]++
	b.distFreq[di]++
	b.extraBits += int(lengthExtra[li] + distanceExtra[di])
}

func cost(freq []int, tree []code) int {
	total := 0
	for i, f := range freq {
		total += f * int(tree[i].length)
	}
	return total
}

func (b *block) size(lit, dist []code, headerBits int) int {
	bits := 3 + headerBits + b.extraBits + cost(b.litFreq[:], lit) + cost(b.distFreq[:], dist)
	return (bits + 7) / 8
}

// emit compares whole-byte costs, preferring fixed trees on ties. A
// negative window offset means the original bytes have already slid out.
func (b *block) emit(out *bitWriter, raw []byte, final int, fixed bool) {
	var lit [286]code
	var dist [30]code
	var meta [19]code
	var metaFreq [19]int
	var storage [316]run
	var runs []run
	nl, nd, nc := 0, 0, 0
	size := b.size(fixedLit[:], fixedDist[:], 0)
	dynamic := false
	if !fixed && len(b.tokens) > 0 {
		nl = buildTree(lit[:], b.litFreq[:], 15)
		nd = buildTree(dist[:], b.distFreq[:], 15)
		runs = appendRuns(storage[:0], lit[:nl])
		runs = appendRuns(runs, dist[:nd])
		header := 5 + 5 + 4
		for _, r := range runs {
			metaFreq[r.symbol]++
			header += int(r.width)
		}
		buildTree(meta[:], metaFreq[:], 7)
		nc = len(codeOrder)
		for nc > 4 && meta[codeOrder[nc-1]].length == 0 {
			nc--
		}
		header += 3*nc + cost(metaFreq[:], meta[:])
		if candidate := b.size(lit[:], dist[:], header); candidate < size {
			dynamic = true
			size = candidate
		}
	}
	if raw != nil && len(raw) <= 65535 && len(raw)+4 <= size {
		out.stored(raw, final)
	} else if dynamic {
		out.put(4+final, 3)
		out.put(nl-257, 5)
		out.put(nd-1, 5)
		out.put(nc-4, 4)
		for _, i := range codeOrder[:nc] {
			out.put(int(meta[i].length), 3)
		}
		for _, r := range runs {
			out.send(meta[r.symbol])
			out.put(int(r.value), r.width)
		}
		b.encode(out, lit[:], dist[:])
	} else {
		out.put(2+final, 3)
		b.encode(out, fixedLit[:], fixedDist[:])
	}
	b.reset()
	out.drain()
}

// encode packs one complete LZ77 token at a time. The largest match
// occupies 15+5+15+13 = 48 bits, so keeping fewer than 16 pending bits
// between tokens leaves enough room for all four fields in a uint64.
func (b *block) encode(out *bitWriter, lit, dist []code) {
	buf, hold, count := out.buf, uint64(out.pending), out.count
	for _, t := range b.tokens {
		if t.distance == 0 {
			c := lit[t.value]
			hold |= uint64(c.value) << count
			count += c.length
		} else {
			li, di := int(lengthIndex[t.value]), distanceIndex(int(t.distance))
			l, d := lit[257+li], dist[di]
			hold |= uint64(l.value) << count
			count += l.length
			hold |= uint64(int(t.value)-lengthBase[li]) << count
			count += lengthExtra[li]
			hold |= uint64(d.value) << count
			count += d.length
			hold |= uint64(int(t.distance)-distanceBase[di]) << count
			count += distanceExtra[di]
			if count >= 32 {
				buf = binary.LittleEndian.AppendUint32(buf, uint32(hold))
				hold >>= 32
				count -= 32
			}
		}
		if count >= 16 {
			buf = binary.LittleEndian.AppendUint16(buf, uint16(hold))
			hold >>= 16
			count -= 16
		}
	}
	out.buf, out.pending, out.count = buf, uint32(hold), count
	out.send(lit[256])
}
