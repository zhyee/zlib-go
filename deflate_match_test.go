package zlib

import (
	"bytes"
	"slices"
	"testing"
)

func TestMatchLength(t *testing.T) {
	scan := sample(maxMatch, 256)
	match := bytes.Clone(scan)
	for end := 0; end <= maxMatch; end++ {
		if got := matchLength(scan[:end], match); got != end {
			t.Fatalf("lookahead %d: matched %d", end, got)
		}
		for i := 0; i < end; i++ {
			match[i] ^= 0x80
			if got := matchLength(scan[:end], match[:end]); got != i {
				t.Fatalf("lookahead %d: matched %d, want %d", end, got, i)
			}
			match[i] ^= 0x80
		}
	}
}

func TestRollingInsert(t *testing.T) {
	src := sample(65536, 64)
	for mem := 1; mem <= 9; mem++ {
		var single, batch deflater
		for _, d := range []*deflater{&single, &batch} {
			d.init(WriterOptions{Level: 6, WindowBits: 15, MemLevel: mem})
			copy(d.window, src)
		}
		for i := 0; i+minMatch <= len(src); i++ {
			single.insert(i)
		}
		for i := 0; i+minMatch <= len(src); {
			end := min(i+1+i%maxMatch, len(src)-minMatch+1)
			batch.insertRange(i, end)
			i = end
		}
		if !slices.Equal(single.head, batch.head) || !slices.Equal(single.prev, batch.prev) {
			t.Fatalf("different hash chains at MemLevel %d", mem)
		}
	}
}

func TestMatchChain(t *testing.T) {
	// Each pair is a distance and prefix length, oldest first. A zero
	// length denotes a different string hashing to the same bucket.
	type link struct{ distance, prefix int }
	for _, tc := range []struct {
		name        string
		level, best int
		links       []link
		want        link
	}{
		{"tie", 9, 2, []link{{160, 17}, {96, 17}, {32, 0}}, link{96, 17}},
		{"improve", 6, 3, []link{{160, 23}, {96, 8}, {32, 3}}, link{160, 23}},
		{"deferred", 6, 8, []link{{64, 8}, {32, 4}}, link{0, 2}},
		{"nice", 1, 2, []link{{64, 23}, {32, 8}}, link{32, 8}},
		{"budget", 1, 2, []link{{160, 11}, {128, 0}, {96, 0}, {64, 0}, {32, 0}}, link{0, 2}},
		{"last-link", 1, 2, []link{{128, 7}, {96, 0}, {64, 4}, {32, 0}}, link{128, 7}},
		{"good", 4, 4, []link{{160, 11}, {128, 4}, {96, 0}, {64, 5}, {32, 0}}, link{64, 5}},
		{"limit-head", 9, 2, []link{{250, 12}}, link{250, 12}},
		{"limit-next", 9, 2, []link{{250, 12}, {32, 0}}, link{0, 2}},
		{"expired", 9, 2, []link{{251, 12}}, link{0, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d deflater
			d.init(WriterOptions{Level: tc.level, WindowBits: 9, MemLevel: 8})
			const pos = 400
			d.end = pos + maxMatch
			scan := d.window[pos:d.end]
			copy(scan, sample(maxMatch, 256))
			last := 0
			for _, l := range tc.links {
				p := pos - l.distance
				if l.prefix == 0 {
					copy(d.window[p:], scan[:3])
					d.window[p+1] ^= 1
					d.window[p+2] ^= 1 << d.shift
				} else {
					copy(d.window[p:], scan[:l.prefix])
					d.window[p+l.prefix] = ^scan[l.prefix]
				}
				if d.insert(p) != last {
					t.Fatal("broken test chain")
				}
				last = p
			}
			head := d.insert(pos)
			if head != last {
				t.Fatal("missing test head")
			}
			got := link{0, 2}
			if d.searchable(pos, head) {
				got.prefix, got.distance = d.longest(pos, head, tc.best)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// At MemLevel 8, each group starts with one of eight colliding strings.
// Vary the common prefix and cross several window slides.
func chainCorpus() []byte {
	var src []byte
	for i, b := range sample(8192, 256) {
		v := b & 7
		src = append(src, 'x', 'y'^v, 'z'^(v<<5))
		src = append(src, "abcdefghijklmnopqrstuvwxyz"[:b%27]...)
		src = append(src, byte(i), b)
	}
	return src
}

func TestMatchSplitWrites(t *testing.T) {
	src := chainCorpus()
	sizes := []int{1, 2, 257, 261, 262, 263, 32767, 1, 32769}
	for _, level := range []int{1, 3, 4, 6, 9} {
		o := WriterOptions{Level: level}
		want, err := CompressWithOptions(src, o)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		w, err := NewWriterOptions(&buf, o)
		if err != nil {
			t.Fatal(err)
		}
		for i, pos := 0, 0; pos < len(src); i++ {
			end := min(len(src), pos+sizes[i%len(sizes)])
			if _, err := w.Write(src[pos:end]); err != nil {
				t.Fatal(err)
			}
			pos = end
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(buf.Bytes(), want) {
			t.Fatalf("level %d: output changed with split writes", level)
		}
	}
}

func TestPackedTokens(t *testing.T) {
	// One 15-bit literal followed by a 48-bit match exercises the
	// maximum number of bits held before a write.
	var lit [286]code
	var dist [30]code
	lit[42], lit[284], lit[256] = code{0x4567, 15}, code{0x7654, 15}, code{0x4321, 15}
	dist[29] = code{0x6789, 15}
	var b block
	b.literal(42)
	b.match(257, 32506)
	for pad := uint8(0); pad < 8; pad++ {
		var got, want bitWriter
		got.put(1<<pad-1, pad)
		want.put(1<<pad-1, pad)
		b.encode(&got, lit[:], dist[:])
		want.send(lit[42])
		want.send(lit[284])
		want.put(257-227, 5)
		want.send(dist[29])
		want.put(32506-24577, 13)
		want.send(lit[256])
		if !bytes.Equal(got.buf, want.buf) || got.count != want.count || got.pending != want.pending {
			t.Fatalf("incorrect packed token at bit offset %d", pad)
		}
	}
}
