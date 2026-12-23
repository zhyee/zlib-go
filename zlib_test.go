package zlib

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	std "compress/zlib"
	"fmt"
	"hash/adler32"
	"hash/crc32"
	"io"
	"math/rand"
	"testing"
)

func sample(n, alphabet int) []byte {
	gen := rand.New(rand.NewSource(140))
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(gen.Intn(alphabet))
	}
	return p
}

func TestChecksums(t *testing.T) {
	p := sample(200000, 256)
	for _, n := range []int{0, 1, 5551, 5552, 5553, 65521, 131041, len(p)} {
		a, b := p[:n], p[n:]
		if Adler32(a) != adler32.Checksum(a) || UpdateAdler32(Adler32(a), b) != adler32.Checksum(p) ||
			Adler32Combine(Adler32(a), Adler32(b), int64(len(b))) != adler32.Checksum(p) {
			t.Fatalf("Adler32 split %d", n)
		}
		if CRC32(a) != crc32.ChecksumIEEE(a) || UpdateCRC32(CRC32(a), b) != CRC32(p) ||
			CRC32Combine(CRC32(a), CRC32(b), int64(len(b))) != CRC32(p) {
			t.Fatalf("CRC32 split %d", n)
		}
	}
	if CRC32Combine(1, 2, -1) != 0 || Adler32Combine(1, 2, -1) != 0xffffffff {
		t.Fatal("negative suffix length")
	}
	if CompressBound(^uint64(0)) != ^uint64(0) || CompressBound(0) != 13 {
		t.Fatal("bound")
	}
}

func TestInterop(t *testing.T) {
	corpus := [][]byte{nil, []byte("abc"), sample(131071, 256), sample(140000, 8), bytes.Repeat([]byte("abcXXXXXXab"), 13000)}
	for level := -1; level <= 9; level++ {
		for i, src := range corpus {
			t.Run(fmt.Sprintf("%d/%d", level, i), func(t *testing.T) {
				enc, err := CompressLevel(src, level)
				if err != nil {
					t.Fatal(err)
				}
				if uint64(len(enc)) > CompressBound(uint64(len(src))) {
					t.Fatal("bound exceeded")
				}
				r, err := std.NewReader(bytes.NewReader(enc))
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(r)
				if err != nil || !bytes.Equal(got, src) {
					t.Fatalf("standard decode: %d %v", len(got), err)
				}
				var b bytes.Buffer
				w, err := std.NewWriterLevel(&b, level)
				if err != nil {
					t.Fatal(err)
				}
				w.Write(src)
				w.Close()
				for _, stream := range [][]byte{enc, b.Bytes()} {
					got, n, err := Uncompress2(append(stream, 0xde, 0xad))
					if err != nil || !bytes.Equal(got, src) || n != len(stream) {
						t.Fatalf("decode: %d %d/%d %v", len(got), n, len(stream), err)
					}
				}
			})
		}
	}
}

func TestFormats(t *testing.T) {
	src := sample(100000, 5)
	for _, format := range []Format{Zlib, Raw, Gzip} {
		for strategy := DefaultStrategy; strategy <= Fixed; strategy++ {
			dict := sample(50000, 5)
			if format == Gzip {
				dict = nil
			}
			o := WriterOptions{Format: format, Level: 6, Strategy: strategy, Dict: dict}
			enc, err := CompressWithOptions(src, o)
			if err != nil {
				t.Fatal(err)
			}
			var rd io.ReadCloser
			in := bytes.NewReader(enc)
			switch format {
			case Zlib:
				rd, err = std.NewReaderDict(in, dict)
			case Raw:
				rd = flate.NewReaderDict(in, dict)
			case Gzip:
				rd, err = gzip.NewReader(in)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, err := io.ReadAll(rd); err != nil || !bytes.Equal(got, src) {
				t.Fatalf("standard %d %d: %v", format, strategy, err)
			}
			readAs := Auto
			if format == Raw {
				readAs = Raw
			}
			got, n, err := UncompressWithOptions(append(enc, 1, 2, 3), ReaderOptions{Format: readAs, Dict: dict})
			if err != nil || n != len(enc) || !bytes.Equal(got, src) {
				t.Fatalf("decode %d %d: %d %v", format, strategy, n, err)
			}
		}
	}
}

func TestBuffers(t *testing.T) {
	for _, p := range [][]byte{nil, []byte("a"), sample(150000, 256), sample(65535, 5)} {
		dst := make([]byte, CompressBound(uint64(len(p))))
		n, err := CompressTo(dst, p, DefaultCompression)
		if err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{0, 1, n - 1, n} {
			buf := make([]byte, size)
			got, err := CompressTo(buf, p, DefaultCompression)
			if got != size || !bytes.Equal(dst[:size], buf) || size < n && err != io.ErrShortBuffer || size == n && err != nil {
				t.Fatalf("compress to %d: %d %v", size, got, err)
			}
		}
		for _, size := range []int{0, max(0, len(p)-1), len(p), len(p) + 1} {
			buf := make([]byte, size)
			got, consumed, err := UncompressTo(buf, dst)
			if size < len(p) {
				if got != size || err != io.ErrShortBuffer || !bytes.Equal(buf, p[:size]) {
					t.Fatalf("short buffer: %d %v", got, err)
				}
			} else if got != len(p) || consumed != n || err != nil || !bytes.Equal(buf[:got], p) {
				t.Fatalf("exact buffer: %d %d %v", got, consumed, err)
			}
		}
		dst[n-1] ^= 1
		if _, _, err := UncompressTo(make([]byte, len(p)), dst); err != ErrChecksum {
			t.Fatal(err)
		}
	}
}

func TestUpstreamVectors(t *testing.T) {
	// Produced by testdata/reference.c with zlib 1.4 and default settings.
	for _, tc := range []struct {
		data []byte
		want string
	}{
		{nil, "789c030000000001"},
		{[]byte("hello world"), "789ccb48cdc9c95728cf2fca4901001a0b045d"},
		{bytes.Repeat([]byte("the quick brown fox jumped over the lazy dog\n"), 100), "789cedcab91180301004419f28363540e24707aa135ff41004e6d8dd3e44ed656c6735d9cea4ce2e4d65dd62901d31cb3f5feae756b0be7232994c2693c96432994c2693c964f21ff905339c631f"},
	} {
		enc, err := Compress(tc.data)
		if err != nil || fmt.Sprintf("%x", enc) != tc.want {
			t.Fatalf("got %x: %v", enc, err)
		}
	}
}

func TestMissingEndOfBlock(t *testing.T) {
	// Start of the fuzz regression in testdata. Reject before returning data.
	data := []byte{0xed, 0xc1, 1, 13, 0, 0, 0, 0xc2, 0xa0, 0x1e, 0xef, 0x5f, 0xc2, 0xac, 0x0e, 0x58}
	r, err := NewReaderOptions(bytes.NewReader(data), ReaderOptions{Format: Raw})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.Read(make([]byte, 100)); n != 0 || err != ErrData {
		t.Fatalf("read %d: %v", n, err)
	}
}

func TestLimitedTree(t *testing.T) {
	// A Fibonacci distribution forces the unconstrained tree past 15 bits.
	var freq [19]int
	freq[0], freq[1] = 1, 1
	for i := 2; i < len(freq); i++ {
		freq[i] = freq[i-1] + freq[i-2]
	}
	for _, width := range []int{7, 15} {
		var codes [19]code
		buildTree(codes[:], freq[:], width)
		var d decoder
		if err := d.build(codes[:], true); err != nil || int(d.longest) != width {
			t.Fatalf("width %d, got %d: %v", width, d.longest, err)
		}
	}
}
