package zlib

import (
	"bufio"
	"bytes"
	"hash/adler32"
	"io"
	"testing"
)

// Avoid the concrete input fast paths for a side-by-side reference.
type plainByteReader struct{ *bytes.Reader }

func TestInflateReadBoundaries(t *testing.T) {
	const tail = "unrelated bytes after end of stream"
	dict := sample(36000, 256)
	source := append(bytes.Clone(dict[3500:]), bytes.Repeat([]byte("0123456789abc"), 5300)...)
	source = append(source, sample(85000, 11)...)
	for _, opts := range []WriterOptions{
		{Format: Zlib, Level: 0},
		{Format: Zlib, Level: 6, Dict: dict},
		{Format: Raw, Level: 6, Strategy: Fixed},
		{Format: Gzip, Level: 9},
	} {
		stream, err := CompressWithOptions(source, opts)
		if err != nil {
			t.Fatal(err)
		}
		stream = append(stream, tail...)
		for _, size := range []int{17, 257, 258, 259, 4095, 32769, len(source) + 1} {
			for _, input := range []compressedInput{
				bytes.NewReader(stream), bytes.NewBuffer(stream),
				bufio.NewReaderSize(bytes.NewReader(stream), 127),
				plainByteReader{bytes.NewReader(stream)},
			} {
				r, err := NewReaderOptions(input, ReaderOptions{Format: opts.Format, Dict: opts.Dict})
				if err != nil {
					t.Fatal(err)
				}
				buf := make([]byte, size)
				pos := 0
				for {
					n, err := r.Read(buf)
					if pos+n > len(source) || !bytes.Equal(source[pos:pos+n], buf[:n]) {
						t.Fatalf("format=%d input=%T size=%d mismatch at %d", opts.Format, input, size, pos)
					}
					pos += n
					// A Reader must not retain any reference to this output.
					clear(buf[:n])
					if err == io.EOF {
						break
					}
					if err != nil || n == 0 {
						t.Fatalf("%T size=%d pos=%d: %v", input, size, pos, err)
					}
				}
				left, err := io.ReadAll(input)
				if err != nil || string(left) != tail || pos != len(source) {
					t.Fatalf("%T size=%d pos=%d trailing=%q err=%v", input, size, pos, left, err)
				}
			}
		}
	}
}

func TestInflateWindowLimitAndOverlap(t *testing.T) {
	// A full history plus an extra byte moves the ring's start. The first
	// match uses the maximum valid distance. Later ones overlap their output.
	raw := sample(32769, 256)
	var b bitWriter
	b.stored(raw[:32765], 0)
	b.stored(raw[32765:], 0)
	b.put(3, 3)
	for _, distance := range []int{32768, 32768, 1, 2, 3, 7, 17, 257} {
		b.send(fixedLit[285])
		i := distanceIndex(distance)
		b.send(fixedDist[i])
		b.put(distance-distanceBase[i], distanceExtra[i])
		for j := 0; j < 258; j++ {
			raw = append(raw, raw[len(raw)-distance])
		}
	}
	b.send(fixedLit[256])
	b.align()
	used := len(b.buf)
	stream := append(b.buf, make([]byte, 20)...)
	got, n, err := UncompressWithOptions(stream, ReaderOptions{Format: Raw})
	if err != nil || n != used || !bytes.Equal(raw, got) {
		t.Fatalf("read %d/%d: %v", n, used, err)
	}
	if _, _, err = UncompressWithOptions(stream, ReaderOptions{Format: Raw, WindowBits: 14}); err != ErrData {
		t.Fatalf("distance exceeds configured window: %v", err)
	}
}

func TestInflateFastInvalidToken(t *testing.T) {
	for _, sym := range []int{257, 286, 287} {
		var b bitWriter
		b.put(3, 3)
		for i := 0; i < 400; i++ {
			b.send(fixedLit['X'])
		}
		b.send(fixedLit[sym])
		if sym == 257 {
			b.send(fixedDist[31])
		}
		b.align()
		in := bytes.NewReader(append(b.buf, make([]byte, 32)...))
		r, err := NewReaderOptions(in, ReaderOptions{Format: Raw})
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 1024)
		n, err := r.Read(got)
		if err != nil || !bytes.Equal(got[:n], bytes.Repeat([]byte{'X'}, 400)) {
			t.Fatalf("symbol %d: got %d bytes, %v", sym, n, err)
		}
		if n, err = r.Read(got); n != 0 || err != ErrData {
			t.Fatalf("symbol %d: pending error = %v, n = %d", sym, err, n)
		}
	}
}

func TestInflateLongCodes(t *testing.T) {
	// A complete tree with all widths up to 15.
	var tree [16]code
	for i := range tree {
		tree[i].length = uint8(min(i+1, 15))
	}
	canonical(tree[:])
	var d decoder
	if err := d.build(tree[:], false); err != nil {
		t.Fatal(err)
	}
	for i, c := range tree {
		if c.length <= lookupBits {
			continue
		}
		for _, suffix := range []uint64{0, 0xffff} {
			got := d.longCode(uint64(c.value) | suffix<<c.length)
			if int(got>>4) != i || uint8(got&15) != c.length {
				t.Fatalf("width %d: %x", c.length, got)
			}
		}
	}
}

func TestAdlerGroups(t *testing.T) {
	for _, p := range [][]byte{sample(22000, 256), bytes.Repeat([]byte{255}, 22000)} {
		for _, offset := range []int{0, 1, 31, 5551, 5552} {
			seed := adler32.Checksum(p[:offset])
			for _, group := range []int{0, 24, 32, 5544, 5552, 11104} {
				for tail := 0; tail < 8; tail++ {
					end := offset + group + tail
					if UpdateAdler32(seed, p[offset:end]) != adler32.Checksum(p[:end]) {
						t.Fatalf("offset %d, length %d", offset, end-offset)
					}
				}
			}
		}
	}
}

// A corrupt or truncated token must report the same error and stop at
// the same byte even if fastCodes has inspected subsequent bytes.
func TestFastAndScalarCorruption(t *testing.T) {
	plain := append(bytes.Repeat([]byte("request id=0123456789 "), 500), sample(6000, 8)...)
	for _, strategy := range []Strategy{DefaultStrategy, Fixed} {
		encoded, err := CompressWithOptions(plain, WriterOptions{Level: 6, Strategy: strategy})
		if err != nil {
			t.Fatal(err)
		}
		var fast, scalar Reader
		a, b := make([]byte, 65536), make([]byte, 65536)
		for i := 2; i < len(encoded)-4; i += 13 {
			encoded[i] ^= 1 << (i % 8)
			for _, stream := range [][]byte{encoded, encoded[:i+1]} {
				x, y := bytes.NewReader(stream), bytes.NewReader(stream)
				if err := fast.Reset(x, nil); err != nil {
					t.Fatal(err)
				}
				if err := scalar.Reset(plainByteReader{y}, nil); err != nil {
					t.Fatal(err)
				}
				for {
					n, e := fast.Read(a)
					m, f := scalar.Read(b)
					if n != m || e != f || x.Len() != y.Len() || !bytes.Equal(a[:n], b[:m]) {
						t.Fatalf("strategy %d offset %d length %d: fast (%d,%v,%d), scalar (%d,%v,%d)",
							strategy, i, len(stream), n, e, x.Len(), m, f, y.Len())
					}
					if e != nil {
						break
					}
				}
			}
			encoded[i] ^= 1 << (i % 8)
		}
	}
}
