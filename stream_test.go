package zlib

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	std "compress/zlib"
	"io"
	"reflect"
	"testing"
	"testing/iotest"
)

func TestStreaming(t *testing.T) {
	p := sample(185000, 7)
	for _, level := range []int{0, 1, 3, 4, 6, 9} {
		var b bytes.Buffer
		w, err := NewWriterOptions(&b, WriterOptions{Level: level, WindowBits: 9, MemLevel: 1})
		if err != nil {
			t.Fatal(err)
		}
		sizes := []int{1, 2, 3, 260, 261, 262, 263, 512, 1024, 3000}
		for i, pos := 0, 0; pos < len(p); i++ {
			n := min(sizes[i%len(sizes)], len(p)-pos)
			if got, err := w.Write(p[pos : pos+n]); got != n || err != nil {
				t.Fatalf("write: %d %v", got, err)
			}
			pos += n
			if i%3 == 0 {
				mode := []FlushMode{NoFlush, PartialFlush, SyncFlush, BlockFlush, FullFlush}[i%5]
				if err := w.FlushMode(mode); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(p); err != ErrClosed {
			t.Fatal(err)
		}
		r, err := NewReader(iotest.OneByteReader(bytes.NewReader(b.Bytes())))
		if err != nil {
			t.Fatal(err)
		}
		if err := iotest.TestReader(r, p); err != nil {
			t.Fatalf("level %d: %v", level, err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Read(p); err != ErrClosed {
			t.Fatal(err)
		}
		in, err := std.NewReader(&b)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(in); err != nil || !bytes.Equal(got, p) {
			t.Fatalf("level %d: standard read %d: %v", level, len(got), err)
		}
		b.Reset()
		w.Reset(&b)
		w.Write([]byte("reset"))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := r.Reset(&b, nil); err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || string(got) != "reset" {
			t.Fatal(err)
		}
	}
}

func TestFlush(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	data := bytes.Repeat([]byte("abc"), 1000)
	w.Write(data)
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(b.Bytes(), []byte{0, 0, 255, 255}) {
		t.Fatal("missing sync marker")
	}
	r, err := NewReader(&b)
	if err != nil {
		t.Fatal(err)
	}
	tmp := make([]byte, len(data)+1)
	if n, err := r.Read(tmp); err != nil || !bytes.Equal(tmp[:n], data) {
		t.Fatalf("sync: %d %v", n, err)
	}
	w.Write(data)
	if err := w.FlushMode(FullFlush); err != nil {
		t.Fatal(err)
	}
	offset := b.Len()
	w.Write(data)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	suffix := flate.NewReader(bytes.NewReader(b.Bytes()[offset:]))
	if got, err := io.ReadAll(suffix); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("restart: %v", err)
	}
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, bytes.Repeat(data, 2)) {
		t.Fatalf("continued: %v", err)
	}
}

func TestDictionary(t *testing.T) {
	dict := sample(75000, 256)
	src := bytes.Clone(dict[len(dict)-8192:])
	var b bytes.Buffer
	w, err := NewWriterLevelDict(&b, 9, dict)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(src)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if b.Len() >= len(src)/2 {
		t.Fatal("dictionary did not compress")
	}
	for _, bad := range [][]byte{nil, dict[1:]} {
		if _, n, err := UncompressWithOptions(b.Bytes(), ReaderOptions{Dict: bad}); err != ErrDictionary || n != 6 {
			t.Fatalf("%d %v", n, err)
		}
	}
	r, err := NewReaderDict(&b, dict)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, src) {
		t.Fatal(err)
	}
}

func TestGzipHeaderAndMembers(t *testing.T) {
	var b bytes.Buffer
	w, err := NewWriterOptions(&b, WriterOptions{Format: Gzip, Level: 9})
	if err != nil {
		t.Fatal(err)
	}
	h := GzipHeader{Name: "data", Comment: "log", Extra: []byte{1, 2, 3}, Time: 123456789, OS: 3, Text: true, HeaderCRC: true}
	if err := w.SetHeader(h); err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("first"))
	if err := w.SetHeader(h); err != ErrOptions {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	split := b.Len()
	w.Reset(&b)
	w.Write([]byte("second"))
	w.Close()
	if b.Bytes()[split+3] != 0 {
		t.Fatal("gzip header persisted across reset")
	}
	r, err := NewReaderOptions(bytes.NewReader(b.Bytes()), ReaderOptions{Format: Auto, Multistream: true, MaxOutput: 11})
	if err != nil || !reflect.DeepEqual(h, r.Header) {
		t.Fatalf("header: %v, %v", r, err)
	}
	if got, err := io.ReadAll(r); err != nil || string(got) != "firstsecond" {
		t.Fatalf("%s %v", got, err)
	}
	stdReader, err := gzip.NewReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(stdReader); err != nil || string(got) != "firstsecond" {
		t.Fatal(err)
	}
	got, n, err := UncompressWithOptions(b.Bytes(), ReaderOptions{Format: Auto})
	if err != nil || string(got) != "first" || n != split {
		t.Fatalf("first member: %q %d %v", got, n, err)
	}
	b.Bytes()[5] ^= 1
	if _, err := NewReaderOptions(&b, ReaderOptions{Format: Gzip}); err != ErrChecksum {
		t.Fatal(err)
	}
}

func TestTruncationLimitsAndIntegrity(t *testing.T) {
	data := bytes.Repeat([]byte("a moderately long string"), 200)
	for _, format := range []Format{Raw, Zlib, Gzip} {
		enc, err := CompressWithOptions(data, WriterOptions{Format: format, Level: 6})
		if err != nil {
			t.Fatal(err)
		}
		o := ReaderOptions{Format: format}
		for i := 0; i < len(enc); i++ {
			if _, _, err := UncompressWithOptions(enc[:i], o); err != io.ErrUnexpectedEOF {
				t.Fatalf("format %d truncation at %d/%d: %v", format, i, len(enc), err)
			}
		}
		o.MaxOutput = int64(len(data) - 1)
		r, err := NewReaderOptions(bytes.NewReader(enc), o)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != ErrLimit || !bytes.Equal(got, data[:len(data)-1]) {
			t.Fatalf("limit: %d %v", len(got), err)
		}
		o.MaxOutput++
		if _, _, err := UncompressWithOptions(enc, o); err != nil {
			t.Fatal(err)
		}
		if format == Raw {
			continue
		}
		enc[len(enc)-1] ^= 1
		if err := r.ResetOptions(bytes.NewReader(enc), o); err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != ErrChecksum || !bytes.Equal(got, data) {
			t.Fatalf("corrupt trailer: %d %v", len(got), err)
		}
		if err := r.Close(); err != ErrChecksum {
			t.Fatal(err)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestFailures(t *testing.T) {
	for _, o := range []WriterOptions{{Level: 10}, {Level: -2}, {Format: Auto}, {Format: Gzip, Dict: []byte("abc")}, {WindowBits: 16}, {MemLevel: 10}, {Strategy: 5}} {
		if _, err := NewWriterOptions(io.Discard, o); err != ErrOptions {
			t.Fatalf("%+v %v", o, err)
		}
	}
	w := NewWriter(shortWriter{})
	if n, err := w.Write([]byte("abc")); n != 0 || err != io.ErrShortWrite {
		t.Fatal(n, err)
	}
	if w.Close() != io.ErrShortWrite {
		t.Fatal("lost write error")
	}
	if _, err := Uncompress([]byte{0x88, 0x1c}); err != ErrHeader {
		t.Fatal(err)
	}
	for _, p := range [][]byte{{7}, {1, 0, 0, 0, 0}, {3, 2, 0}, {5, 0, 0, 0, 0}} {
		if _, _, err := UncompressWithOptions(p, ReaderOptions{Format: Raw}); err != ErrData {
			t.Fatalf("bad block %x: %v", p, err)
		}
	}
}
