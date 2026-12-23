package zlib

import (
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"testing"
)

func rawStream(t testing.TB, p []byte, level int, strategy Strategy) []byte {
	t.Helper()
	raw, err := CompressWithOptions(p, WriterOptions{Format: Raw, Level: level, Strategy: strategy})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A fixed block with k nine-bit literals occupies 3+9*k+7 bits.
// This lets us place BFINAL and EOB at every bit offset independently
// of how the compressor would divide the uncompressed input.
func fixedBlocks(lengths ...int) (raw, plain []byte) {
	var w bitWriter
	for i, n := range lengths {
		header := 2
		if i == len(lengths)-1 {
			header++
		}
		w.put(header, 3)
		for j := 0; j < n; j++ {
			v := byte(144 + j%112)
			w.send(fixedLit[v])
			plain = append(plain, v)
		}
		w.send(fixedLit[256])
	}
	if w.count != 0 {
		// Nonzero padding must be ignored but still counted.
		w.put((1<<(8-w.count))-1, 8-w.count)
	}
	return w.buf, plain
}

func windowMatch(distance int) []byte {
	var w bitWriter
	w.stored(sample(distance, 256), 0)
	w.put(3, 3)
	w.send(fixedLit[285]) // 258-byte match
	di := distanceIndex(distance)
	w.send(fixedDist[di])
	w.put(distance-distanceBase[di], distanceExtra[di])
	w.send(fixedLit[256])
	w.align()
	return w.buf
}

// Use 15-bit literal/length, distance and end codes to exercise the
// long-code fallback both with full buffers and mid-symbol pauses.
func longCodeBlock() []byte {
	var lit [285]code
	var dist [16]code
	var meta [19]code
	for i := range dist {
		meta[i].length = 4
		dist[i].length = uint8(min(i+1, 15))
		if i < 14 {
			lit[i].length = uint8(i + 1)
		}
	}
	lit[256].length, lit[284].length = 15, 15
	canonical(meta[:])
	canonical(lit[:])
	canonical(dist[:])
	var w bitWriter
	w.stored(sample(256, 256), 0)
	w.put(5, 3) // last, dynamic
	w.put(len(lit)-257, 5)
	w.put(len(dist)-1, 5)
	w.put(len(meta)-4, 4)
	for _, i := range codeOrder {
		w.put(int(meta[i].length), 3)
	}
	for _, tree := range [][]code{lit[:], dist[:]} {
		for _, c := range tree {
			w.send(meta[c.length])
		}
	}
	w.send(lit[284])
	w.put(30, 5) // length 257
	w.send(dist[15])
	w.put(63, 6) // distance 256
	w.send(lit[13])
	w.send(lit[256])
	w.align()
	return w.buf
}

func TestInflaterBoundaryBits(t *testing.T) {
	var z Inflater
	// Seven-bit and eight-bit transitions include block headers that
	// straddle two input bytes. End with every possible padding width.
	for first := 0; first < 8; first++ {
		for last := 0; last < 8; last++ {
			if err := z.Reset(15); err != nil {
				t.Fatal(err)
			}
			raw, plain := fixedBlocks(first, last)
			src := append(bytes.Clone(raw), 0xde, 0xad, 0xbe, 0xef)
			dst := make([]byte, len(plain))
			in, out, bits := 0, 0, 0
			for i, n := range []int{first, last} {
				// Output fits exactly, even for an empty block.
				got, err := z.Inflate(dst[out:out+n], src[in:], BlockFlush)
				bits += 10 + 9*n
				next := (bits + 7) / 8
				want := InflateResult{Consumed: next - in, Produced: n, BlockEnd: true, LastBlock: i == 1, UnusedBits: uint8(8*next - bits)}
				if err != nil || got != want {
					t.Fatalf("lengths %d/%d, block %d: %+v %v, want %+v", first, last, i, got, err, want)
				}
				in, out = next, out+n
			}
			if !bytes.Equal(dst, plain) || in != len(raw) {
				t.Fatalf("decoded %x consumed %d of %d", dst, in, len(raw))
			}
			for _, tail := range [][]byte{src[in:], nil} {
				got, err := z.Inflate(nil, tail, BlockFlush)
				if err != nil || got != (InflateResult{LastBlock: true, StreamEnd: true}) {
					t.Fatalf("end consumed trailer: %+v %v", got, err)
				}
			}
		}
	}
}

func TestInflaterJoinBlocks(t *testing.T) {
	// Locate the last block, clear its BFINAL in the original compressed
	// bytes, replace its padding and append another block. No recompression.
	var z Inflater
	for k := 0; k < 8; k++ {
		raw, plain := fixedBlocks(k, 2*k)
		if err := z.Reset(15); err != nil {
			t.Fatal(err)
		}
		dst := make([]byte, 32)
		first, err := z.Inflate(dst, raw, BlockFlush)
		if err != nil || !first.BlockEnd || first.LastBlock {
			t.Fatalf("first block: %+v %v", first, err)
		}
		last, err := z.Inflate(dst, raw[first.Consumed:], BlockFlush)
		if err != nil || !last.BlockEnd || !last.LastBlock {
			t.Fatalf("last block: %+v %v", last, err)
		}
		start := 8*first.Consumed - int(first.UnusedBits)
		raw[start/8] &^= 1 << (start % 8)
		end := 8*(first.Consumed+last.Consumed) - int(last.UnusedBits)
		w := bitWriter{buf: raw[:end/8], count: uint8(end % 8)}
		if w.count > 0 {
			w.pending = uint32(raw[end/8]) & ((1 << w.count) - 1)
		}
		w.stored([]byte("joined"), 1)
		r := flate.NewReader(bytes.NewReader(w.buf))
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Equal(got, append(plain, "joined"...)) {
			t.Fatalf("start bit %d, end bit %d: got %x, %v", start, end, got, err)
		}
	}
}

func TestInflaterPause(t *testing.T) {
	z, err := NewInflater(-15)
	if err != nil {
		t.Fatal(err)
	}
	check := func(dst, src []byte, flush FlushMode, want InflateResult) {
		t.Helper()
		got, err := z.Inflate(dst, src, flush)
		if got != want || err != nil {
			t.Fatalf("got %+v %v, want %+v", got, err, want)
		}
	}
	check(nil, nil, BlockFlush, InflateResult{NeedInput: true})
	check(nil, []byte{0x01, 3, 0, 252}, BlockFlush, InflateResult{Consumed: 4, UnusedBits: 24, LastBlock: true, NeedInput: true})
	check(nil, []byte{255, 'a'}, BlockFlush, InflateResult{Consumed: 1, LastBlock: true, NeedOutput: true})
	p := make([]byte, 3)
	check(p, []byte("ab"), BlockFlush, InflateResult{Consumed: 2, Produced: 2, LastBlock: true, NeedInput: true})
	check(p[2:], []byte("c!"), BlockFlush, InflateResult{Consumed: 1, Produced: 1, LastBlock: true, BlockEnd: true})
	if string(p) != "abc" {
		t.Fatal(p)
	}
	check(nil, nil, NoFlush, InflateResult{LastBlock: true, StreamEnd: true})

	// A pending literal may be decoded before output becomes available.
	if err = z.Reset(0); err != nil {
		t.Fatal(err)
	}
	raw, plain := fixedBlocks(1)
	check(nil, raw, BlockFlush, InflateResult{Consumed: 2, LastBlock: true, NeedOutput: true, UnusedBits: 4})
	check(nil, nil, BlockFlush, InflateResult{LastBlock: true, NeedOutput: true, UnusedBits: 4})
	check(p[:1], raw[2:], BlockFlush, InflateResult{Consumed: 1, Produced: 1, LastBlock: true, BlockEnd: true, UnusedBits: 5})
	if p[0] != plain[0] {
		t.Fatal(p)
	}
}

func TestInflaterResetAndErrors(t *testing.T) {
	var z Inflater
	check := func(src []byte, mode FlushMode, want error) {
		t.Helper()
		if _, err := z.Inflate(make([]byte, 512), src, mode); err != want {
			t.Fatalf("%x mode %d: %v, want %v", src, mode, err, want)
		}
	}
	check(nil, BlockFlush, ErrClosed)
	for _, w := range []int{-16, -7, 1, 7, 16, 31} {
		if _, err := NewInflater(w); err != ErrOptions {
			t.Fatalf("accepted width %d", w)
		}
	}
	if err := z.Reset(8); err != nil {
		t.Fatal(err)
	}
	check([]byte{3}, BlockFlush, nil)
	if err := z.Reset(16); err != ErrOptions {
		t.Fatal(err)
	}
	check([]byte{7}, SyncFlush, ErrOptions)
	if r, err := z.Inflate(nil, []byte{0}, BlockFlush); err != nil || !r.BlockEnd {
		t.Fatalf("lost pending bits: %+v %v", r, err)
	}
	for _, bad := range [][]byte{{7}, {1, 0, 0, 0, 0}, {3, 2, 0}, {0x1b, 0x03}} {
		if err := z.Reset(15); err != nil {
			t.Fatal(err)
		}
		check(bad, BlockFlush, ErrData)
		check([]byte{3, 0}, BlockFlush, ErrData)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	check(nil, BlockFlush, ErrClosed)
	if err := z.Reset(-8); err != nil {
		t.Fatal(err)
	}
	check([]byte{3, 0}, NoFlush, nil)
}

func TestInflateLookupReuse(t *testing.T) {
	// Rebuild the same table with complete, long, empty, and one-symbol
	// trees. Every prefix must match the canonical codes or the slow path.
	d := fixedLitDecoder
	for _, width := range []int{5, 1, 9, 15, 0, 8, 2, 7, 10, 3, 4, 6, -1} {
		var tree []code
		if width < 0 {
			tree = []code{{length: 1}}
		} else if width > 0 {
			tree = make([]code, width+1)
			for i := range tree {
				tree[i].length = uint8(min(i+1, width))
			}
		}
		canonical(tree)
		if err := d.build(tree, false); err != nil {
			t.Fatal(width, err)
		}
		var want [1 << lookupBits]uint16
		for sym, c := range tree {
			if c.length <= lookupBits {
				for j := int(c.value); j < len(want); j += 1 << c.length {
					want[j] = uint16(sym<<4) | uint16(c.length)
				}
			}
		}
		if d.lookup != want {
			t.Fatalf("incorrect lookup after rebuilding with width %d", width)
		}
	}
}

func TestInflaterReuseTables(t *testing.T) {
	dynamic := bytes.Repeat([]byte("a short repeated phrase with spaces "), 1000)
	raw := rawStream(t, dynamic, 6, DefaultStrategy)
	if raw[0]>>1&3 != 2 {
		t.Fatal("expected dynamic block")
	}
	var z Inflater
	buf := make([]byte, len(dynamic))
	// Abandon the stream inside its header and again after building the
	// tables. A later stream may use different tables and window sizes.
	for _, cut := range []int{3, len(raw) - 1} {
		if err := z.Reset(15); err != nil {
			t.Fatal(err)
		}
		if r, err := z.Inflate(buf, raw[:cut], NoFlush); err != nil || !r.NeedInput {
			t.Fatalf("partial stream: %+v %v", r, err)
		}
		if err := z.Reset(8); err != nil {
			t.Fatal(err)
		}
		// A match at the start of a new stream must not find old history.
		if _, err := z.Inflate(buf, []byte{3, 2, 0}, NoFlush); err != ErrData {
			t.Fatalf("old history after reset: %v", err)
		}
		if err := z.Reset(15); err != nil {
			t.Fatal(err)
		}
		clear(buf)
		r, err := z.Inflate(buf, raw, NoFlush)
		if err != nil || !r.StreamEnd || r.Produced != len(dynamic) || !bytes.Equal(buf, dynamic) {
			t.Fatalf("after reset: %+v %v", r, err)
		}
	}
}

func BenchmarkInflaterResetSmall(b *testing.B) {
	for _, tc := range []struct {
		name     string
		plain    []byte
		strategy Strategy
	}{
		{"fixed", bytes.Repeat([]byte{'x'}, 64), Fixed},
		{"dynamic", sample(256, 16), DefaultStrategy},
	} {
		b.Run(tc.name, func(b *testing.B) {
			src := rawStream(b, tc.plain, 6, tc.strategy)
			dst := make([]byte, len(tc.plain))
			var z Inflater
			b.ReportAllocs()
			b.SetBytes(int64(len(dst)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := z.Reset(15); err != nil {
					b.Fatal(err)
				}
				r, err := z.Inflate(dst, src, NoFlush)
				if err != nil || !r.StreamEnd || r.Produced != len(dst) {
					b.Fatalf("decode: %+v %v", r, err)
				}
			}
		})
	}
}

func TestInflaterStrictWindow(t *testing.T) {
	var z Inflater
	for w := 15; w >= 8; w-- {
		for _, distance := range []int{1 << w, (1 << w) + 1} {
			if distance > 32768 {
				continue
			}
			for _, chunk := range []int{13, 65536} {
				if err := z.Reset(w); err != nil {
					t.Fatal(err)
				}
				raw := windowMatch(distance)
				buf := make([]byte, chunk)
				var got []byte
				for {
					r, err := z.Inflate(buf, raw, NoFlush)
					got = append(got, buf[:r.Produced]...)
					raw = raw[r.Consumed:]
					if distance > 1<<w && err == ErrData && len(got) == distance {
						break
					}
					if err != nil || r.NeedInput {
						t.Fatalf("width %d distance %d: %+v %v", w, distance, r, err)
					}
					if r.StreamEnd {
						want := sample(distance, 256)
						for i := 0; i < 258; i++ {
							want = append(want, want[i])
						}
						if distance > 1<<w || !bytes.Equal(got, want) || len(raw) != 0 {
							t.Fatalf("width %d distance %d: wrong match", w, distance)
						}
						break
					}
				}
			}
		}
	}
}

func TestInflaterFragments(t *testing.T) {
	plain := append(sample(35000, 13), bytes.Repeat([]byte("0123456789"), 9000)...)
	plain = append(plain, plain[len(plain)-32500:]...)
	for _, tc := range []struct {
		name     string
		level    int
		strategy Strategy
		kind     byte
	}{
		{"stored", 0, DefaultStrategy, 0}, {"fixed", 6, Fixed, 1}, {"dynamic", 6, DefaultStrategy, 2},
	} {
		raw := rawStream(t, plain, tc.level, tc.strategy)
		if raw[0]>>1&3 != tc.kind {
			t.Fatalf("wrong %s fixture", tc.name)
		}
		for _, width := range []int{1, 7, 257, 258, 32768} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, width), func(t *testing.T) {
				var z Inflater
				if err := z.Reset(15); err != nil {
					t.Fatal(err)
				}
				src, dst := make([]byte, width), make([]byte, width)
				in, out := 0, 0
				for i := 0; ; i++ {
					avail := copy(src, raw[in:])
					mode := BlockFlush
					if i%3 == 1 {
						mode = NoFlush
					}
					r, err := z.Inflate(dst, src[:avail], mode)
					if err != nil || r.Consumed > avail || (r.Consumed == 0 && r.Produced == 0 && !r.BlockEnd && !r.StreamEnd) {
						t.Fatalf("step %d at %d/%d: %+v %v", i, in, out, r, err)
					}
					if !bytes.Equal(src[:avail], raw[in:in+avail]) || out+r.Produced > len(plain) || !bytes.Equal(dst[:r.Produced], plain[out:out+r.Produced]) {
						t.Fatalf("step %d at %d/%d: changed input or wrong output", i, in, out)
					}
					in += r.Consumed
					out += r.Produced
					clear(src)
					clear(dst)
					if r.StreamEnd {
						break
					}
				}
				if in != len(raw) || out != len(plain) {
					t.Fatalf("in %d out %d", in, out)
				}
			})
		}
	}
}
