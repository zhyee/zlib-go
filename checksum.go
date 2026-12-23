// Go adaptation of zlib 1.4, adler32.c and crc32.c. See LICENSE.

package zlib

import "hash/crc32"

const adlerBase = 65521

// Adler32 returns the Adler-32 checksum of p.
func Adler32(p []byte) uint32 { return UpdateAdler32(1, p) }

// UpdateAdler32 appends p to a running checksum. Start with 1.
func UpdateAdler32(sum uint32, p []byte) uint32 {
	a, b := sum&0xffff, sum>>16
	// 5552 bytes is the largest chunk that cannot overflow the second sum.
	for len(p) > 0 {
		n := min(5552, len(p))
		chunk := p[:n]
		if n >= 32 {
			// In a group of eight, the incoming a contributes eight
			// times to b, then the new bytes contribute 8,7,...,1
			// times. Accumulate columns independently across groups.
			var s0, s1, s2, s3, s4, s5, s6, s7, prefix uint32
			for len(chunk) >= 8 {
				prefix += a + s0 + s1 + s2 + s3 + s4 + s5 + s6 + s7
				s0 += uint32(chunk[0])
				s1 += uint32(chunk[1])
				s2 += uint32(chunk[2])
				s3 += uint32(chunk[3])
				s4 += uint32(chunk[4])
				s5 += uint32(chunk[5])
				s6 += uint32(chunk[6])
				s7 += uint32(chunk[7])
				chunk = chunk[8:]
			}
			b += 8*prefix + 8*s0 + 7*s1 + 6*s2 + 5*s3 + 4*s4 + 3*s5 + 2*s6 + s7
			a += s0 + s1 + s2 + s3 + s4 + s5 + s6 + s7
		}
		for _, v := range chunk {
			a += uint32(v)
			b += a
		}
		a %= adlerBase
		b %= adlerBase
		p = p[n:]
	}
	return b<<16 | a
}

// Adler32Combine returns the checksum of two concatenated inputs.
// n is the length of the second input. Negative n returns 0xffffffff.
func Adler32Combine(first, second uint32, n int64) uint32 {
	if n < 0 {
		return 0xffffffff
	}
	a := (first & 0xffff) + adlerBase - 1
	b := (first >> 16) + (second >> 16) + uint32(n%adlerBase)*(a%adlerBase)
	a += second & 0xffff
	return (b%adlerBase)<<16 | (a % adlerBase)
}

// CRC32 returns the IEEE CRC-32 checksum used by gzip.
func CRC32(p []byte) uint32 { return crc32.ChecksumIEEE(p) }

// UpdateCRC32 appends p to a running CRC-32. Start with 0.
func UpdateCRC32(sum uint32, p []byte) uint32 {
	return crc32.Update(sum, crc32.IEEETable, p)
}

// The reflected representation has the coefficient of x^0 in the high bit.
func multiplyCRC(a, b uint32) uint32 {
	var product uint32
	for a != 0 {
		if a>>31 != 0 {
			product ^= b
		}
		a <<= 1
		if b&1 != 0 {
			b = b>>1 ^ crc32.IEEE
		} else {
			b >>= 1
		}
	}
	return product
}

// CRC32CombineGen returns the reusable operator for a suffix of n bytes.
// A negative length yields the invalid operator 0.
func CRC32CombineGen(n int64) uint32 {
	if n < 0 {
		return 0
	}
	op, factor := uint32(1<<31), uint32(1<<23) // 1 and x^8
	for ; n > 0; n >>= 1 {
		if n&1 != 0 {
			op = multiplyCRC(factor, op)
		}
		factor = multiplyCRC(factor, factor)
	}
	return op
}

// CRC32CombineOp combines checksums using an operator from CRC32CombineGen.
func CRC32CombineOp(first, second, op uint32) uint32 {
	if op == 0 {
		return 0
	}
	return multiplyCRC(op, first) ^ second
}

// CRC32Combine returns the CRC-32 of two concatenated inputs.
// n is the length of the second input. Negative n returns 0.
func CRC32Combine(first, second uint32, n int64) uint32 {
	return CRC32CombineOp(first, second, CRC32CombineGen(n))
}
