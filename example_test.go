package zlib_test

import (
	"bytes"
	"fmt"
	"io"

	zlib "github.com/zhyee/zlib-go"
)

func ExampleCompress() {
	compressed, err := zlib.Compress([]byte("hello world"))
	if err != nil {
		panic(err)
	}
	p, err := zlib.Uncompress(compressed)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(p))
	// Output: hello world
}

func ExampleWriter() {
	var dst bytes.Buffer
	w := zlib.NewWriter(&dst)
	if _, err := io.WriteString(w, "first"); err != nil {
		panic(err)
	}
	if err := w.Flush(); err != nil {
		panic(err)
	}
	if _, err := io.WriteString(w, " second"); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}

	r, err := zlib.NewReader(&dst)
	if err != nil {
		panic(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(data))
	// Output: first second
}

func ExampleUncompressWithOptions() {
	compressed, err := zlib.CompressWithOptions([]byte("message"), zlib.WriterOptions{
		Format: zlib.Gzip, Level: zlib.BestSpeed,
	})
	if err != nil {
		panic(err)
	}
	p, _, err := zlib.UncompressWithOptions(compressed, zlib.ReaderOptions{
		Format: zlib.Auto, MaxOutput: 1 << 20,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(string(p))
	// Output: message
}

func ExampleInflater_Inflate() {
	// Two empty fixed blocks, followed by bytes owned by the caller.
	src := []byte{0x02, 0x0c, 0x00, 0xde, 0xad}
	z, err := zlib.NewInflater(15)
	if err != nil {
		panic(err)
	}
	defer z.Close()
	dst := make([]byte, 32768)
	consumed := 0
	for {
		r, err := z.Inflate(dst, src[consumed:], zlib.BlockFlush)
		consumed += r.Consumed
		if err != nil {
			panic(err)
		}
		// Process dst[:r.Produced] before reusing dst.
		if r.BlockEnd {
			fmt.Println("end bit", 8*consumed-int(r.UnusedBits), "final", r.LastBlock)
		}
		if r.StreamEnd {
			fmt.Printf("tail %x\n", src[consumed:])
			break
		}
		if r.NeedInput {
			// This example already supplied all input.
			panic(io.ErrUnexpectedEOF)
		}
	}
	// Output:
	// end bit 10 final false
	// end bit 20 final true
	// tail dead
}
