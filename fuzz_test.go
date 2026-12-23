package zlib

import (
	"bytes"
	"compress/flate"
	"io"
	"testing"
)

// FuzzInflate compares acceptance and output with an independent decoder.
// Stop at 64 KiB so a corpus entry cannot drive unbounded expansion.
func FuzzInflate(f *testing.F) {
	for _, p := range [][]byte{nil, []byte("hello world"), sample(2000, 8), sample(512, 256), bytes.Repeat([]byte("a"), 12345)} {
		b, err := CompressWithOptions(p, WriterOptions{Format: Raw, Level: 6})
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, p []byte) {
		if len(p) > 1<<16 {
			t.Skip()
		}
		const limit = 1 << 16
		got, n, err := UncompressWithOptions(p, ReaderOptions{Format: Raw, MaxOutput: limit})
		src := bytes.NewReader(p)
		r := flate.NewReader(src)
		defer r.Close()
		want, refErr := io.ReadAll(io.LimitReader(r, limit+1))
		if len(want) > limit {
			// The reference has not verified the stream yet. In particular,
			// flate can produce a prefix from a tree missing symbol 256,
			// which zlib rejects before it produces any bytes.
			if err == nil {
				t.Fatalf("accepted stream longer than the limit: %d bytes", len(got))
			}
			return
		}
		if (err == nil) != (refErr == nil) || err == nil && (!bytes.Equal(got, want) || n != len(p)-src.Len()) {
			t.Fatalf("Go: len=%d n=%d err=%v, flate: len=%d n=%d err=%v", len(got), n, err, len(want), len(p)-src.Len(), refErr)
		}
	})
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("a short input"), byte(0), byte(1), byte(9), byte(1))
	f.Add(sample(3000, 6), byte(6), byte(0), byte(0), byte(8))
	f.Fuzz(func(t *testing.T, p []byte, level, strategy, window, mem byte) {
		if len(p) > 1<<16 {
			t.Skip()
		}
		o := WriterOptions{Level: int(level % 10), Strategy: Strategy(strategy % 5), WindowBits: 9 + int(window%7), MemLevel: 1 + int(mem%9)}
		enc, err := CompressWithOptions(p, o)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Uncompress(enc)
		if err != nil || !bytes.Equal(got, p) {
			t.Fatalf("%+v: decoded %d of %d: %v", o, len(got), len(p), err)
		}
	})
}

// FuzzInflateSteps compares fragmented input/output with a single raw
// decode, including partial output and exact bit positions on bad inputs.
func FuzzInflateSteps(f *testing.F) {
	fixed, _ := fixedBlocks(1, 0, 7, 2)
	for _, p := range [][]byte{
		nil, {0x03, 0xfc}, {2, 12, 0}, {5, 0, 0, 0}, fixed, windowMatch(512), longCodeBlock(),
		rawStream(f, sample(2048, 7), 6, DefaultStrategy),
		rawStream(f, bytes.Repeat([]byte("abcde"), 300), 6, Fixed),
	} {
		f.Add(p, uint8(0), uint16(0))
		f.Add(p, uint8(11), uint16(258))
	}
	f.Fuzz(func(t *testing.T, src []byte, in uint8, out uint16) {
		const limit = 64 << 10
		if len(src) > 32<<10 {
			t.Skip()
		}
		var z Inflater
		if err := z.Reset(15); err != nil {
			t.Fatal(err)
		}
		want := make([]byte, limit+1)
		whole, wholeErr := z.Inflate(want, src, NoFlush)
		if whole.Produced > limit {
			t.Skip()
		}
		if err := z.Reset(15); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, limit+1)
		pos, n := 0, 0
		for step := 0; ; step++ {
			if step > 2*(len(src)+n)+4 || n > limit {
				t.Fatal("decoder made no progress or exceeded expected output")
			}
			mode := BlockFlush
			if step%3 == 1 {
				mode = NoFlush
			}
			r, err := z.Inflate(got[n:min(n+1+int(out), len(got))], src[pos:min(pos+1+int(in), len(src))], mode)
			pos += r.Consumed
			n += r.Produced
			if err == nil && !r.StreamEnd && !(r.NeedInput && pos == len(src)) {
				continue
			}
			if err != wholeErr || pos != whole.Consumed || n != whole.Produced ||
				r.StreamEnd != whole.StreamEnd || r.LastBlock != whole.LastBlock ||
				r.UnusedBits != whole.UnusedBits || !bytes.Equal(got[:n], want[:whole.Produced]) {
				t.Fatalf("whole %+v %v, step %d at %d/%d: %+v %v", whole, wholeErr, step, pos, n, r, err)
			}
			return
		}
	})
}
