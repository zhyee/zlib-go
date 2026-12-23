// Go adaptation of zlib 1.4, inffast.c. See LICENSE.

package zlib

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"math/bits"
)

// fast uses only bytes already available without blocking. Advance the
// source by exactly the bytes consumed, even if a word included the trailer
// or another stream. Arbitrary ByteReaders keep the exact-read path.
func (z *inflater) fast(p []byte, n int) (int, bool) {
	switch src := z.src.(type) {
	case *bytes.Reader:
		if src.Len() < 8 {
			return n, false
		}
		return z.fastReader(src, p, n), true
	case *bytes.Buffer:
		end, used := z.fastCodes(src.Bytes(), p, n)
		src.Next(used)
		return end, src.Len() >= 8
	case *bufio.Reader:
		if src.Buffered() < 8 {
			return n, true
		}
		buf, _ := src.Peek(src.Buffered())
		end, used := z.fastCodes(buf, p, n)
		src.Discard(used)
		return end, true
	default:
		return n, false
	}
}

// bytes.Reader does not expose its slice. A bounded stack buffer lets
// ReadAt look ahead without advancing the stream or allocating per block.
func (z *inflater) fastReader(src *bytes.Reader, p []byte, n int) int {
	var buf [4096]byte
	size, _ := src.ReadAt(buf[:], src.Size()-int64(src.Len()))
	end, used := z.fastCodes(buf[:size], p, n)
	src.Seek(int64(used), io.SeekCurrent)
	return end
}

// longCode resolves codes not covered by the nine-bit primary table.
// The caller already has all 15 possible bits available.
func (d *decoder) longCode(hold uint64) uint16 {
	prefix := bits.Reverse16(uint16(hold))
	for width := uint8(lookupBits + 1); width <= d.longest; width++ {
		v := int(prefix>>(16-width)) - d.first[width]
		if v >= 0 && v < d.count[width] {
			return d.symbols[d.offset[width]+v]<<4 | uint16(width)
		}
	}
	return 0
}

// fastCodes starts and stops on symbol boundaries. A DEFLATE token needs
// at most 15+5+15+13 input bits and emits at most 258 bytes. Leave end
// markers, malformed tokens and short tails to codes for precise errors.
func (z *inflater) fastCodes(src, p []byte, n int) (end, used int) {
	lit, dist := z.lit, z.dist
	hold, available := uint64(z.hold), z.count
	i := 0
	for len(p)-n >= maxMatch {
		if available < 48 {
			if len(src)-i < 8 {
				break
			}
			// Count only complete bytes. The partial high byte, if any,
			// will be read again with identical bits on the next refill.
			hold |= binary.LittleEndian.Uint64(src[i:]) << available
			add := (64 - available) >> 3
			available += add * 8
			i += int(add)
		}
		entry := lit.lookup[hold&(1<<lookupBits-1)]
		if entry == 0 {
			entry = lit.longCode(hold)
			if entry == 0 {
				break
			}
		}
		width := uint8(entry & 15)
		sym := entry >> 4
		if sym < 256 {
			p[n] = byte(sym)
			n++
			hold >>= width
			available -= width
			continue
		}
		if sym == 256 || sym > 285 {
			break
		}
		li := sym - 257
		extra := lengthExtra[li]
		length := lengthBase[li] + int((hold>>width)&((1<<extra)-1))
		width += extra
		entry = dist.lookup[(hold>>width)&(1<<lookupBits-1)]
		if entry == 0 {
			entry = dist.longCode(hold >> width)
			if entry == 0 {
				break
			}
		}
		di := entry >> 4
		if di >= 30 {
			break
		}
		width += uint8(entry & 15)
		extra = distanceExtra[di]
		distance := distanceBase[di] + int((hold>>width)&((1<<extra)-1))
		if distance > z.size || distance-n > z.have {
			break
		}
		width += extra
		hold >>= width
		available -= width
		if distance >= length && distance <= n {
			copy(p[n:n+length], p[n-distance:n-distance+length])
		} else {
			z.copyMatch(p, n, n+length, distance)
		}
		n += length
	}
	// Put back every whole unused byte. At most seven low bits remain.
	z.count = available & 7
	z.hold = uint32(hold) & ((1 << z.count) - 1)
	return n, i - int(available>>3)
}
