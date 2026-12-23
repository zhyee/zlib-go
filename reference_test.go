package zlib

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

// Set ZLIB14_REF to the driver built as described in README.md.
// Keep this optional so normal tests work with CGO_ENABLED=0 and no C tools.
func TestReference(t *testing.T) {
	path := os.Getenv("ZLIB14_REF")
	if path == "" {
		t.Skip("set ZLIB14_REF to run against upstream zlib 1.4")
	}
	corpus := [][]byte{
		nil, []byte("hello world"), bytes.Repeat([]byte("a"), 65536),
		sample(98317, 256), sample(160000, 8),
		bytes.Repeat([]byte("the quick brown fox jumped over the lazy dog\n"), 5000),
	}
	run := func(name string, src []byte, o WriterOptions, exact bool) {
		t.Run(name, func(t *testing.T) {
			bits := 15
			if o.WindowBits != 0 {
				bits = o.WindowBits
			}
			if o.Format == Raw {
				bits = -bits
			} else if o.Format == Gzip {
				bits += 16
			}
			mem := o.MemLevel
			if mem == 0 {
				mem = 8
			}
			reference := func(mode string, p []byte) []byte {
				cmd := exec.Command(path, mode, strconv.Itoa(o.Level), strconv.Itoa(bits), strconv.Itoa(mem), strconv.Itoa(int(o.Strategy)), string(o.Dict))
				cmd.Stdin = bytes.NewReader(p)
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("C %s: %v", mode, err)
				}
				return out
			}
			encoded, err := CompressWithOptions(src, o)
			if err != nil {
				t.Fatal(err)
			}
			if got := reference("decode", encoded); !bytes.Equal(got, src) {
				t.Fatal("C output mismatch")
			}
			want := reference("encode", src)
			got, n, err := UncompressWithOptions(want, ReaderOptions{Format: o.Format, Dict: o.Dict})
			if err != nil || n != len(want) || !bytes.Equal(got, src) {
				t.Fatalf("Go decode: %d/%d %v", n, len(want), err)
			}
			if exact && !bytes.Equal(encoded, want) {
				i := 0
				for i < min(len(encoded), len(want)) && encoded[i] == want[i] {
					i++
				}
				t.Fatalf("first difference at %d: Go(%d) %x, C(%d) %x", i, len(encoded), encoded[i:min(i+16, len(encoded))], len(want), want[i:min(i+16, len(want))])
			}
		})
	}
	for level := -1; level <= 9; level++ {
		for i, src := range corpus {
			run(fmt.Sprintf("level%d/input%d", level, i), src, WriterOptions{Level: level}, true)
		}
	}
	chain := chainCorpus()
	for _, level := range []int{1, 3, 4, 6, 9} {
		run(fmt.Sprintf("chain/level%d", level), chain, WriterOptions{Level: level}, true)
	}
	for format := Zlib; format <= Gzip; format++ {
		for strategy := DefaultStrategy; strategy <= Fixed; strategy++ {
			o := WriterOptions{Level: 6, Format: format, Strategy: strategy}
			if format != Gzip {
				o.Dict = []byte("the quick brown fox jumped over the lazy dog")
			}
			run(fmt.Sprintf("format%d/strategy%d", format, strategy), corpus[5], o, true)
		}
	}
	for _, w := range []int{9, 11, 13, 15} {
		for _, m := range []int{1, 5, 8, 9} {
			run(fmt.Sprintf("window%d/mem%d", w, m), corpus[4], WriterOptions{Level: 7, WindowBits: w, MemLevel: m}, true)
		}
	}
}
