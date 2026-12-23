# zlib-go

A pure Go port of [madler/zlib 1.4](https://github.com/madler/zlib/releases/tag/v1.4)
for zlib, gzip, and raw DEFLATE streams. Compress and decompress byte slices,
stream data with `io.Reader` and `io.Writer`, or decode individual DEFLATE
blocks and track their exact bit boundaries.

The library requires Go 1.22 or later and uses only the standard library.
It builds without cgo, a system copy of libz, or third-party modules.

## Quick start

Add the module to your project with `go get`. The package name is `zlib`.

```sh
go get github.com/zhyee/zlib-go
```

### Compress and decompress a byte slice

```go
package main

import (
	"fmt"

	zlib "github.com/zhyee/zlib-go"
)

func main() {
	encoded, err := zlib.Compress([]byte("hello world"))
	if err != nil {
		panic(err)
	}
	decoded, err := zlib.Uncompress(encoded)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(decoded))
}
```

### Stream data with `io.Copy`

The encoder writes a zlib stream. The decoder accepts either zlib or gzip
and limits the decompressed output to 64 MiB.

```go
func encode(dst io.Writer, src io.Reader) error {
	w := zlib.NewWriter(dst)
	if _, err := io.Copy(w, src); err != nil {
		return err
	}
	return w.Close()
}

func decode(dst io.Writer, src io.Reader) error {
	r, err := zlib.NewReaderOptions(src, zlib.ReaderOptions{
		Format:    zlib.Auto, // Detect zlib or gzip.
		MaxOutput: 64 << 20,  // Limit output to 64 MiB.
	})
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = io.Copy(dst, r)
	return err
}
```

Always check the error from `Writer.Close`. It writes the final block and
the stream trailer. Closing a reader or writer leaves the underlying source
or destination open.

Read through `io.EOF` to verify the checksum. A streaming reader can return
data before it detects a checksum error. If you need to verify the entire
stream before using any output, use `UncompressWithOptions`. It discards the
decoded data on error.

Set `MaxOutput` for untrusted input. The default (`0`) allows unlimited output.

See [example_test.go](example_test.go) for more runnable examples.

## API overview

| Task | API |
| --- | --- |
| Compress or decompress a byte slice | `Compress`, `CompressLevel`, `Uncompress` |
| Decode a zlib stream followed by other data | `Uncompress2` returns the decoded bytes, the number of input bytes consumed, and an error |
| Choose a format and options | `CompressWithOptions`, `UncompressWithOptions` |
| Write into a caller-provided buffer | `CompressTo`, `UncompressTo` return `io.ErrShortBuffer` if the destination is too small |
| Size a buffer for zlib compression | `CompressBound(uint64(len(src)))` assumes the default window and memory settings, no dictionary, and no intermediate flushes |
| Write a stream | `NewWriter`, `NewWriterLevel`, `NewWriterLevelDict`, `NewWriterOptions` |
| Read a stream | `NewReader`, `NewReaderDict`, `NewReaderOptions` |
| Decode raw DEFLATE one block at a time | `NewInflater`, `Inflater.Inflate`, `Inflater.Reset`, `Inflater.Close` |
| Compute or update a checksum | `Adler32`, `UpdateAdler32`, `CRC32`, `UpdateCRC32` |
| Combine checksums for two consecutive data segments | `Adler32Combine`, `CRC32Combine`, `CRC32CombineGen`, `CRC32CombineOp` |

### Formats and compression settings

- **Format** defaults to `Zlib`. Both readers and writers also support `Gzip`
  and `Raw`. Readers can use `Auto` to detect zlib or gzip. Select `Raw`
  explicitly for raw DEFLATE, which has no wrapper header or checksum.
- **Compression level** defaults to 6 for `Compress` and `NewWriter`. When
  constructing `WriterOptions`, use `Level: zlib.DefaultCompression` for
  the same behavior. The zero value (`Level: 0`) stores data without
  compression. Levels 1 through 9 range from fastest to best compression.
- **Strategy** accepts `DefaultStrategy`, `Filtered`, `HuffmanOnly`, `RLE`,
  and `Fixed`.
- **WindowBits** defaults to 15. Readers accept 8–15 and writers accept
  9–15. In zlib mode, writers round 8 up to 9.
- **MemLevel** ranges from 1 to 9 and defaults to 8.
- **Dict** supplies a preset dictionary for zlib or raw DEFLATE. A zlib
  stream identifies the dictionary by the Adler-32 checksum of the entire
  dictionary. Only the trailing bytes that fit in the window are available
  for matches. For raw DEFLATE, the caller must supply the same dictionary
  at both ends.

### Streaming behavior

- `w.Flush()` is equivalent to `w.FlushMode(zlib.SyncFlush)`.
  It makes all preceding data available to the reader. `FullFlush` also
  clears the match history. Writers also support `NoFlush`, `PartialFlush`,
  `BlockFlush`, and `Finish`.
- A gzip reader stops after one member by default. Set `Multistream: true`
  to read concatenated members. `MaxOutput` applies to their combined output.
  Use `Writer.SetHeader` and `Reader.Header` for gzip metadata. `Name` and
  `Comment` each accept up to 65,535 ISO-8859-1 bytes.
- Use `Reset` to reuse a reader or writer. `Writer.Reset` keeps the compression
  settings and preset dictionary and clears the custom gzip header.
  `Reader.ResetOptions` lets you change settings between streams. Use each
  reader or writer from one goroutine at a time.
- To preserve trailing data, pass a source that implements both `io.Reader`
  and `io.ByteReader`, such as a `*bufio.Reader`. Continue reading from that
  same source after the compressed stream ends.

## Incremental DEFLATE decoding

[`Inflater`](inflater.go) decodes raw DEFLATE from caller-provided buffers.
It can stop at each block boundary, which is useful when joining compressed
fragments. The caller handles zlib and gzip headers, trailers, and checksums.
Use `NewReaderOptions` to have the library handle those wrappers.

### Start a stream

`NewInflater(windowBits)` and `Reset(windowBits)` accept values from 8 to 15,
the equivalent negative values (`-8` through `-15`) used by zlib for raw
DEFLATE, or `0` for the default of 15. The decoder enforces the maximum match
distance even when a match refers to bytes produced in the current call.

Call `Reset` before reusing an inflater for an independent stream. Keep the
same state across blocks within a stream so that later blocks can refer to
earlier output.

### Decode a block

`r, err := z.Inflate(dst, src, zlib.BlockFlush)` corresponds to zlib's
`inflate(..., Z_BLOCK)`. Advance the input by `r.Consumed` bytes and process
`dst[:r.Produced]` on each call. The two slices must not overlap. You can
reuse them after the call returns. If you plan to edit the compressed blocks,
save the bytes you need before reusing the input buffer.

Use `zlib.NoFlush` (`Z_NO_FLUSH`) to decode across block boundaries. It can
still report `BlockEnd` if the input runs out with too few buffered bits to
start the next block header. Other flush modes return `ErrOptions`.

Each successful call sets exactly one of the following flags.

| Flag | What to do next |
| --- | --- |
| `NeedInput` | Supply more input. If the source has reached EOF, the stream is truncated and you can return `io.ErrUnexpectedEOF`. |
| `NeedOutput` | Process the output and provide more space. The decoder may still have a pending match to emit even without new input. |
| `BlockEnd` | All output for this block has been delivered. Check `LastBlock` and `UnusedBits` before continuing. Empty blocks also trigger this flag. |
| `StreamEnd` | The raw stream has ended. Any remaining input belongs to the caller, such as the four-byte Adler-32 trailer of a zlib stream. |

`LastBlock` reflects the `BFINAL` bit of the current or most recent block.
With `BlockFlush`, the final block first reports `BlockEnd && LastBlock`.
The next call reports `StreamEnd`, even if you pass `nil` for both buffers.

A call can legitimately consume and produce zero bytes. Use the flags to
decide how to proceed. After `ErrData`, reset the inflater before using it
again.

### Locate the next block in the bitstream

At `BlockEnd`, let `totalConsumed` be the sum of `r.Consumed` across all
calls for this raw stream. The bit offset immediately after the block is
`8 * totalConsumed - int(r.UnusedBits)`, measured from the start of the
raw stream. Bits within each byte are numbered from 0 at the least
significant bit.

`UnusedBits` counts bits still buffered from input bytes the decoder has
already consumed. It ranges from 0 to 7 at a block boundary and can exceed
7 while the decoder is reading a partial field. If another block follows
and `k = r.UnusedBits` is positive, its `BFINAL` flag is at bit `8 - k` of
the last consumed byte. Editing that byte leaves the decoder's buffered
bits unchanged.

The [two-block example](example_test.go) locates the ends of two consecutive
empty blocks at bit offsets 10 and 20 and leaves the trailing bytes untouched.

## Implementation and compatibility

This is an independent Go adaptation of zlib 1.4 distributed under the
[upstream license](LICENSE). The API follows Go's `io.Reader` and `io.Writer`
conventions. The library targets stream compatibility with zlib. Differences
in block boundaries, flush patterns, or platform-specific header fields can
change the exact compressed bytes.

- [deflate.go](deflate.go) implements the sliding window, hash chains, and lazy matching.
- [trees.go](trees.go) and [block.go](block.go) build length-limited Huffman trees and select block types.
- [inflate.go](inflate.go) parses the bitstream, builds decoding tables, and resolves back-references.

The library uses Go's `hash/crc32` for CRC-32 updates. It has no dependency
on `compress/flate`, `compress/zlib`, or `compress/gzip`.

The port omits the C ABI, `gzFile` seeking APIs, custom memory allocation
callbacks, bit-level priming, midstream compression parameter changes,
stream state copying, and `contrib/minizip`.

## Testing

The test suite covers upstream compression samples, interoperability in both
directions with the Go standard library, malformed input, dictionaries,
buffer boundaries, and streaming. The [match regression tests](deflate_match_test.go)
also cover hash collisions, search limits, distance selection for equal-length
matches, and writes split across calls.

```sh
CGO_ENABLED=0 go test ./...
go test -race ./...
go vet ./...
go test -run '^$' -fuzz '^FuzzInflate$' -fuzztime=30s
go test -run '^$' -fuzz '^FuzzInflateSteps$' -fuzztime=30s
go test -run '^$' -fuzz '^FuzzRoundTrip$' -fuzztime=30s
```

### Compare against zlib 1.4

The optional C reference tests compare compressed streams byte for byte
and check that each implementation can decode the other's output. Extract the
[zlib 1.4 source](https://github.com/madler/zlib/tree/v1.4), set `Z` to its
directory, and run these commands from the repository root in Bash.

```bash
Z=/path/to/zlib-1.4
T=$(mktemp -d)
cc -O2 -I"$Z" testdata/reference.c \
    "$Z"/{adler32,crc32,deflate,trees,inflate,inftrees,inffast,zutil}.c \
    -o "$T/reference"
CGO_ENABLED=0 ZLIB14_REF="$T/reference" go test -count=1 -run '^Test(Reference|InflateStepsReference)$' -v
```

The [incremental decoding tests](inflater_reference_test.go) give the Go and
C decoders identical input lengths, output capacities, and flush modes.
After each call, they compare input consumption, output length and contents,
return status, and the unused bit count, `BFINAL` flag, and block boundary
flag in `data_type`.

The cases cover empty blocks, all three DEFLATE block types, headers that
cross byte boundaries, long Huffman codes, truncated streams, malformed
input, and trailing bytes. For matches that exceed a small window, the tests
follow `deflatejoin` and limit the C decoder to one output byte per call to
enforce the window limit. The Go API uses resumable flags when it needs input
or output space. The tests apply zlib's progress rules to check `Z_BUF_ERROR`.

## Benchmarks

The [compression report](bench/deflate.md) compares throughput, compressed
size, and memory allocations before and after the LZ77 match search and hash
chain optimizations. It includes results for Go's `compress/zlib` and C
zlib 1.4. Open the [interactive charts](bench/results/deflate/index.html)
locally in a browser to select a dataset and compression level, then compare
creating a new reader or writer for each operation with reusing one via `Reset`.

See the [benchmark methodology](bench/method.md) for reproduction steps,
the [decompression report](bench/inflate.md) for decoder performance, and
the [initial three-way comparison](bench/README.md) for the original results.
