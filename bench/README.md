# Benchmark results for zlib-go, Go's compress/zlib, and C zlib 1.4

This report records the initial comparison of all three implementations.
For later results, see the [decompression optimizations](inflate.md),
[compression optimizations](deflate.md), and [latest interactive charts](results/deflate/index.html).

[Interactive charts](results/index.html) · [Medians by configuration](results/summary.csv) · [Raw samples](results/samples.csv) · [Environment and inputs](results/environment.json) · [Methodology](method.md)

The benchmarks ran sequentially on an Apple M6 with 24 GiB of memory
running macOS on arm64. The builds used Go 1.26.4 and Apple Clang 21.0.0
(`-O3`). The initial run covered 144 configurations. Each configuration
ran for five rounds of at least 120 ms each.

The tables report medians. Throughput is in MiB/s of uncompressed data.
Compressed size is a percentage of the original size, so lower is better.
All decoders used the same stream produced by C zlib for each input and level.

## Level 6 results by input

Each operation created a new compressor or decompressor and reused the input
and output buffers. Each cell lists **zlib-go / compress/zlib / C zlib 1.4**
in that order. The JSON logs are synthetic.

| Input | Compression (MiB/s) | Decompression (MiB/s) | Compressed size |
| --- | ---: | ---: | ---: |
| 4 KiB JSON logs | 141.5 / 98.3 / 252.2 | 312.6 / 450.0 / 814.4 | 22.56% / 22.12% / 22.56% |
| 1 MiB JSON logs | 96.1 / 146.2 / 134.1 | 340.8 / 520.9 / 923.0 | 18.72% / 17.39% / 18.72% |
| zlib source (346,763 bytes) | 61.5 / 65.6 / 69.9 | 294.3 / 454.0 / 991.2 | 23.29% / 23.33% / 23.29% |
| 1 MiB random bytes | 70.6 / 137.5 / 86.1 | 460.3 / 3527.5 / 3947.0 | 100.031% / 100.032% / 100.031% |

On the 4 KiB logs, zlib-go compressed faster than `compress/zlib` with a
new writer per operation. On the 1 MiB logs, `compress/zlib` was faster
and produced a smaller stream. Random bytes showed the largest gap in
decompression throughput. The initial results pointed to byte-by-byte reads
of stored blocks and writes to the history window in [inflate.go](../inflate.go)
as candidates for CPU profiling.

## Choosing a compression level

These results use 1 MiB of synthetic JSON logs and a new compressor per
operation. Each cell shows throughput in MiB/s with the compressed size in
bytes in parentheses.

| Level | zlib-go | compress/zlib | C zlib 1.4 |
| --- | ---: | ---: | ---: |
| 1 | 237.4 (233,250) | 321.9 (218,213) | 400.1 (233,250) |
| 6 | 96.1 (196,328) | 146.2 (182,349) | 134.1 (196,328) |
| 9 | 45.9 (189,288) | 77.3 (175,737) | 57.3 (189,288) |

Moving from level 6 to level 9 saved 7,040 bytes per MiB in zlib-go and
reduced throughput by about 52%. Across all 24 compression configurations
(four inputs, three levels, and two reuse modes), zlib-go produced output
identical to C zlib byte for byte.

## Memory use and reuse

These results use 1 MiB of synthetic JSON logs at level 6. Each pair shows
**compression / decompression**. **New** creates a fresh reader or writer
for each operation. **Reset** reuses an existing one.

| Implementation | New (KiB/op) | New peak RSS (MiB) | Reset (KiB/op) | Reset (MiB/s) |
| --- | ---: | ---: | ---: | ---: |
| zlib-go | 341.74 / 36.75 | 7.45 / 6.05 | 0.00 / 0.00 | 113.1 / 360.5 |
| compress/zlib | 794.74 / 42.59 | 7.36 / 5.73 | 0.00 / 2.98 | 151.0 / 519.9 |
| C zlib 1.4 | 261.83 / 7.01 | 3.84 / 2.62 | 0.00 / 0.00 | 132.6 / 927.8 |

A new zlib-go compressor allocated about 57% fewer bytes than `compress/zlib`.
The two processes had similar peak resident set sizes (RSS). Go reports heap
allocations and C reports bytes requested from the allocator. The benchmark
records peak RSS after the first operation. It includes the runtime and
the input and output buffers.

C zlib decoded each stream into a single contiguous buffer large enough to
hold the full output, which usually avoids allocating a separate history
window. The Reset figures are rounded to two decimal places. A reused
compressor or decompressor still holds its existing workspace.

## Independent level 6 rerun

[Interactive charts](results/recheck/index.html) · [Summary](results/recheck/summary.csv) · [Raw samples](results/recheck/samples.csv)

Several configurations varied considerably in the initial run. The rerun
covered all 48 level 6 configurations, with seven rounds of at least 200 ms
each. Compressed sizes matched the initial run. Each pair below shows
median **compression / decompression** throughput in MiB/s with a fresh
reader or writer per operation.

| Input | zlib-go | compress/zlib | C zlib 1.4 |
| --- | ---: | ---: | ---: |
| 4 KiB JSON logs | 142.7 / 329.6 | 98.7 / 454.1 | 251.9 / 798.6 |
| 1 MiB JSON logs | 116.5 / 359.1 | 148.9 / 526.8 | 141.9 / 926.5 |
| zlib source | 60.3 / 306.1 | 67.4 / 438.2 | 66.2 / 848.6 |
| 1 MiB random bytes | 71.7 / 443.1 | 139.1 / 3645.4 | 91.1 / 4029.4 |

On the 1 MiB logs, zlib-go compression throughput with a new writer ranged
from 67.7 to 108.9 MiB/s in the initial run and from 114.4 to 117.1 MiB/s
in the rerun. The medians differed by about 21%. Both compression and
decompression were slower than the other two implementations in both runs
on this input.

In the rerun, peak process RSS for compression was 7.17 MiB for zlib-go,
7.41 MiB for `compress/zlib`, and 3.84 MiB for C zlib. The corresponding
decompression figures were 6.00, 6.08, and 2.62 MiB.

On the 4 KiB logs, zlib-go compressed about 45% faster than `compress/zlib`
with a new writer. With Reset, it reached 181.9 versus 154.9 MiB/s, a lead
of about 17%. Each compressed stream was 18 bytes larger than the standard
library's output. Across both runs, the most consistent benefit of reuse
was fewer allocations. Throughput gains on larger logs varied between runs.
