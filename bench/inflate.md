# Decompression performance before and after optimization

[All levels](results/inflate/index.html) · [Level 6 rerun](results/inflate/recheck/index.html) · [Methodology](method.md)

**Decompression throughput for 1 MiB of JSON logs rose to about 2.9 times
the baseline in both runs with a new reader per operation.** Throughput
rose from 361.9 to 1050.5 MiB/s in the full run and from 249.3 to 718.6 MiB/s
in the rerun. On this input in the rerun, zlib-go outperformed C zlib with a
new reader and trailed it with Reset. The random data consisted mostly of
stored blocks, so its larger speedups are a poor predictor of log performance.

The benchmark used a baseline executable saved before the changes, the
optimized build, Go 1.26.4's `compress/zlib`, and C zlib 1.4 compiled with
Apple Clang 21.0.0 (`-O3`). All four ran on the same Apple M6. The two
zlib-go builds ran back to back, alternating which ran first. Each decoder
read the same stream produced by C zlib, and the benchmark checked its
output byte for byte against the original input.

Throughput is in MiB/s of uncompressed data. Speedup is the optimized
build's median throughput divided by the baseline median.

## Level 6 rerun

The rerun covered 64 configurations across four inputs, two modes, two
operations (compression and decompression), and four implementations.
Each configuration ran for seven rounds of at least 200 ms each. The
benchmark used a fixed seed to generate the JSON logs. The source input
contained 346,763 bytes of C code from zlib 1.4.

The table shows decompression throughput. **New** creates a reader for
each operation. **Reset** reuses it.

| Input | Mode | Before | After | Speedup | compress/zlib | C zlib 1.4 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 4 KiB JSON logs | New | 252.1 | 688.5 | **2.73×** | 406.4 | 701.8 |
| 1 MiB JSON logs | New | 249.3 | 718.6 | **2.88×** | 479.4 | 676.4 |
| zlib source | New | 274.0 | 621.2 | **2.27×** | 358.7 | 780.4 |
| 1 MiB random bytes | New | 422.2 | 6633.5 | **15.71×** | 3126.6 | 3791.1 |
| 4 KiB JSON logs | Reset | 352.4 | 823.5 | **2.34×** | 440.1 | 793.5 |
| 1 MiB JSON logs | Reset | 349.9 | 678.5 | **1.94×** | 471.3 | 935.0 |
| zlib source | Reset | 225.3 | 684.3 | **3.04×** | 350.6 | 769.1 |
| 1 MiB random bytes | Reset | 308.9 | 3783.3 | **12.25×** | 3600.3 | 3755.1 |

## Memory use and compressed output

These figures come from the level 6 rerun in New mode. Arrows show the
baseline and optimized values. Allocations measure Go heap bytes allocated
per decompression. Peak RSS is the process high-water mark after the first
decompression, including the runtime and the input and output buffers.
Compressed size is also shown as a percentage of the original size.

| Input | Allocated (KiB/op) | Peak RSS (MiB) | Compression (MiB/s) | Compressed bytes | % of input |
| --- | ---: | ---: | ---: | ---: | ---: |
| 4 KiB JSON logs | 36.75 → 4.75 | 4.52 → 4.67 | 137.2 → 123.5 | 924 | 22.559% |
| 1 MiB JSON logs | 36.75 → 36.75 | 6.17 → 6.14 | 114.0 → 114.1 | 196,328 | 18.723% |
| zlib source | 36.75 → 36.75 | 4.92 → 5.22 | 55.3 → 59.2 | 80,746 | 23.286% |
| 1 MiB random bytes | 36.75 → 36.75 | 6.86 → 6.69 | 47.8 → 63.8 | 1,048,902 | 100.031% |

For 4 KiB logs, heap allocations fell by 32 KiB per decompression while
peak RSS remained roughly the same. The changes optimized the Adler-32
checksum shared by compression and decompression. The compressor's match
search and encoding logic stayed the same. Compression of 4 KiB logs slowed
by about 10% in the rerun, but the full run showed little change
(144.0 → 144.7 MiB/s). The two runs showed no consistent trend.

## Full run

The full run covered 192 configurations, each with five rounds of at least
120 ms. The table shows decompression speedups with a new reader for each
operation. In all 24 compression configurations, zlib-go matched C zlib
byte for byte.

| Input | Level 1 | Level 6 | Level 9 |
| --- | ---: | ---: | ---: |
| 4 KiB JSON logs | 2.39× | 2.44× | 2.68× |
| 1 MiB JSON logs | 2.66× | 2.90× | 2.61× |
| zlib source | 3.13× | 3.24× | 3.43× |
| 1 MiB random bytes | 15.81× | 15.69× | 15.72× |

The [full summary](results/inflate/summary.csv), [full samples](results/inflate/samples.csv),
[rerun summary](results/inflate/recheck/summary.csv), and [rerun samples](results/inflate/recheck/samples.csv)
include the aggregate results and per-round counters and timings.
The [environment record](results/inflate/environment.json) includes SHA-256
digests for the inputs and benchmark executables.

## Implementation and scope

- [inflate.go](../inflate.go) reads stored blocks in bulk and resolves
  back-references directly from the current output. Between calls, it
  retains only the portion of the history window that later matches can
  still reach. For overlapping matches, it repeatedly extends the output
  using the prefix it has already decoded.
- [inffast.go](../inffast.go) decodes Huffman symbols using a 64-bit buffer
  and advances the input by exactly the number of bytes consumed. The fast
  path supports `bytes.Reader`, `bytes.Buffer`, and `bufio.Reader`. The
  bit-by-bit path handles short input, fewer than 258 bytes of remaining
  output space, and other byte readers.
- [checksum.go](../checksum.go) accumulates eight byte columns in parallel
  and preserves the Adler-32 modular reduction intervals. The CRC-32
  implementation stayed the same.
- The benchmark used `bytes.Reader` and large, preallocated output buffers.
  Measure network input, frequent small reads, and fragmented input with
  the read patterns your application uses.
