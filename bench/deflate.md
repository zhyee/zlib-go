# Compression performance before and after optimization

[All levels](results/deflate/index.html) · [Level 6 rerun](results/deflate/recheck/index.html) · [Methodology](method.md)

**All 24 compression configurations improved in the full run, with a median
throughput gain of 37.1%.** The benchmark tested four inputs at levels 1,
6, and 9 with both new and reused writers. Both zlib-go builds matched
C zlib 1.4 byte for byte in every configuration. In the level 6 rerun with
a reused writer, the optimizations raised throughput on 1 MiB of JSON logs
from 102.6 to 139.6 MiB/s (+36.1%), close to the 35.0% gain in the full run.

The baseline included the [previous decompression optimizations](inflate.md).
Its benchmark executable had the same SHA-256 digest as the `local` entry
in the [previous environment record](results/inflate/environment.json).
All builds ran on the same Apple M6 using Go 1.26.4 with `GOMAXPROCS=1` and
`CGO_ENABLED=0`, and Apple Clang 21.0.0 with `-O3` for C zlib. The baseline
and optimized builds ran back to back, alternating which ran first.

All throughput figures are medians in MiB/s of uncompressed input.
Percentage changes use the unrounded measurements.

## Level 6 rerun

The rerun covered 64 configurations and 448 samples. Each configuration
ran for seven rounds of at least 200 ms each. The compressors used the
default strategy and zlib wrapper with preallocated input and output
buffers. **New** includes the cost of creating and closing a writer for
each operation. **Reset** reuses the writer's existing workspace.

| Input | Mode | Before | After | Gain | compress/zlib | C zlib 1.4 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 4 KiB JSON logs | New | 127.1 | 157.0 | **+23.5%** | 71.5 | 198.3 |
| 1 MiB JSON logs | New | 87.5 | 102.7 | **+17.3%** | 79.0 | 96.1 |
| zlib source | New | 53.6 | 71.3 | **+33.0%** | 60.8 | 61.7 |
| 1 MiB random bytes | New | 33.3 | 59.6 | **+78.9%** | 117.1 | 78.6 |
| 4 KiB JSON logs | Reset | 177.4 | 273.1 | **+53.9%** | 144.8 | 243.7 |
| 1 MiB JSON logs | Reset | 102.6 | 139.6 | **+36.1%** | 131.5 | 118.2 |
| zlib source | Reset | 42.8 | 54.5 | **+27.3%** | 61.2 | 62.9 |
| 1 MiB random bytes | Reset | 52.6 | 66.8 | **+27.0%** | 116.1 | 75.0 |

With a new writer, throughput on 1 MiB of logs improved by 42.6% in the
full run and by 17.3% in the rerun. On random bytes, baseline throughput
with a new writer varied from about 22 to 53 MiB/s across rerun rounds.
Input and reuse mode both matter when comparing implementations. On
random bytes, zlib-go still trailed the other two implementations.

In New mode, both builds allocated 262.24, 341.74, 409.74, and 277.01 KiB
on the Go heap per operation, in the input order shown above. The
corresponding allocation counts were 14, 23, 25, and 7. In Reset mode,
both builds had a median of zero allocations per compression. The
interactive charts show peak process RSS after the first operation.

## Isolating the effect of match search

An intermediate build replaced only `deflate.go` to separate the effects
of match search and scanning from those of bitstream writing. At level 6
with Reset, the benchmark ran all six possible orders of the three builds
twice, reversing the sequence on the second pass. This produced 144 samples.
Each sample ran in a separate process for at least 200 ms, and the benchmark
compared the output byte for byte with C zlib. Both gain columns use the
baseline in this table.

| Input | Before | Match search and scan only | Gain | All changes | Total gain |
| --- | ---: | ---: | ---: | ---: | ---: |
| 4 KiB JSON logs | 176.4 | 234.9 | +33.2% | 269.6 | +52.9% |
| 1 MiB JSON logs | 105.5 | 129.0 | +22.3% | 142.1 | +34.7% |
| zlib source | 56.6 | 70.0 | +23.8% | 75.4 | +33.3% |
| 1 MiB random bytes | 63.9 | 82.6 | +29.3% | 82.6 | +29.3% |

On 1 MiB of logs, match search and scanning alone improved throughput by
22.3%. Adding the bitstream changes brought the total gain to 34.7%. The
random input used mostly stored blocks, and both optimized builds achieved
nearly identical throughput on it.

## Compression throughput across all levels

The full run covered 192 configurations and 960 samples across compression
and decompression, both zlib-go builds, the Go standard library, and C zlib.
Each configuration ran for five rounds of at least 120 ms each. The table
shows **before → after (relative change)** for zlib-go. The decompression
code stayed the same.

| Input | Mode | Level 1 | Level 6 | Level 9 |
| --- | --- | ---: | ---: | ---: |
| 4 KiB JSON logs | New | 145.3 → 184.9 (+27.2%) | 141.2 → 195.6 (+38.5%) | 142.7 → 181.5 (+27.2%) |
| 1 MiB JSON logs | New | 243.6 → 355.8 (+46.0%) | 96.5 → 137.7 (+42.6%) | 29.4 → 44.7 (+51.9%) |
| zlib source | New | 175.2 → 266.7 (+52.2%) | 61.6 → 82.7 (+34.1%) | 13.2 → 17.7 (+34.3%) |
| 1 MiB random bytes | New | 63.7 → 84.2 (+32.2%) | 51.9 → 88.2 (+70.0%) | 72.6 → 92.1 (+26.9%) |
| 4 KiB JSON logs | Reset | 272.7 → 427.2 (+56.7%) | 132.7 → 192.3 (+45.0%) | 128.3 → 188.4 (+46.8%) |
| 1 MiB JSON logs | Reset | 125.7 → 219.0 (+74.2%) | 113.9 → 153.8 (+35.0%) | 45.7 → 67.1 (+46.8%) |
| zlib source | Reset | 179.1 → 291.3 (+62.6%) | 60.1 → 78.6 (+30.7%) | 14.1 → 17.3 (+22.4%) |
| 1 MiB random bytes | Reset | 67.2 → 91.2 (+35.7%) | 63.4 → 85.1 (+34.2%) | 63.5 → 84.4 (+33.0%) |

## Compressed size

Both zlib-go builds and C zlib 1.4 produced the same output in New and
Reset modes. Each cell shows the compressed byte count and its percentage
of the original size. Lower percentages indicate better compression.

The benchmark used a fixed seed to generate the JSON logs. The source input
contained 346,763 bytes. The random data grew by 326 bytes at all three
levels.

| Input | Level 1 | Level 6 | Level 9 |
| --- | ---: | ---: | ---: |
| 4 KiB JSON logs | 1,013 B (24.731%) | 924 B (22.559%) | 921 B (22.485%) |
| 1 MiB JSON logs | 233,250 B (22.244%) | 196,328 B (18.723%) | 189,288 B (18.052%) |
| zlib source | 100,768 B (29.060%) | 80,746 B (23.286%) | 79,934 B (23.051%) |
| 1 MiB random bytes | 1,048,902 B (100.031%) | 1,048,902 B (100.031%) | 1,048,902 B (100.031%) |

## Implementation and compatibility

- [Match search](../deflate.go) skips empty chains and chain heads outside
  the window. When the initial match length is 2, it compares the first
  two bytes to reject hash collisions. Once it finds a match, it checks
  four bytes covering the first position that could extend the match, then
  compares the common prefix eight bytes at a time. It checks the remaining
  bytes individually. The comparison stops at the end of the available
  input or at the DEFLATE limit of 258 bytes.
- The [scan loop](../deflate.go) updates hash chains with a rolling hash for
  consecutive positions and processes multiple literals or matches per
  iteration. It preserves the lazy match state when a block fills up, the
  window slides, or the input runs short. Each level retains its search
  limit, early exit threshold, and traversal order. Collisions still count
  toward the limit, and ties favor the nearer match.
- The [bitstream writer](../block.go) packs lengths, distances, and their
  extra bits into a 64-bit buffer. A match takes at most 48 bits, and the
  buffer holds at most 15 pending bits before the next token. Block
  selection, Huffman tree construction, stream wrappers, and decompression
  stayed the same.
- The [regression tests](../deflate_match_test.go) cover the first differing
  byte at every tail length, hash chain consistency across all nine memory
  levels, collisions, search limits, window boundaries, split writes, and
  the longest bit sequences. All 102 [C reference tests](../reference_test.go)
  passed, including five cases designed to trigger hash collisions. They
  check decoding in both directions and compare compressed bytes.

A separate test used a fixed seed to generate 1,152 combinations of inputs
and settings. Each case used split writes, then repeated the operation
after Reset with randomly placed flushes. The comparison covered 2,304
streams across dictionaries, window sizes, compression strategies, and all
three formats. Both versions recovered the original input, and every pair
of compressed streams matched byte for byte.

Byte-for-byte agreement applies to the tested inputs and settings. Changes
to input, flush positions, compression strategy, or wrapper headers can
change the output. These single-threaded benchmarks processed data in
memory. Actual throughput depends on the data distribution, chunk sizes,
and system load.

## Raw data and reproduction

[Full summary](results/deflate/summary.csv) · [Full samples](results/deflate/samples.csv) · [Level 6 summary](results/deflate/recheck/summary.csv) · [Level 6 samples](results/deflate/recheck/samples.csv) · [Intermediate build samples](results/deflate/stages.csv) · [Environment](results/deflate/environment.json)

The [optimization patch](results/deflate/changes.patch) covers only the
two compression implementation files. Run the following commands from
the repository root at the revision under test. They reverse the patch in
a temporary directory to build the baseline, then restore `deflate.go` to
build the intermediate version. See the [methodology](method.md) for
prerequisites and metric definitions.

```bash
set -e
Z=/path/to/zlib-1.4
T=$(mktemp -d)
mkdir -p "$T/base/bench/go"
cp *.go go.mod "$T/base/"
cp bench/go/*.go "$T/base/bench/go/"
patch -d "$T/base" -p1 -R < bench/results/deflate/changes.patch
(cd "$T/base" && CGO_ENABLED=0 go build -o "$T/before" ./bench/go)
cp deflate.go "$T/base/"
(cd "$T/base" && CGO_ENABLED=0 go build -o "$T/matcher" ./bench/go)

python3 bench/run.py "$Z" --baseline "$T/before" --out "$T/full" --rounds 5 --ms 120
python3 bench/report.py "$T/full"
python3 bench/run.py "$Z" --baseline "$T/before" --out "$T/recheck" --levels 6 --rounds 7 --ms 200
python3 bench/report.py "$T/recheck"
python3 -B bench/deflate_stages.py "$Z" --baseline "$T/before" --matcher "$T/matcher" --out "$T/stages.csv"
echo "$T"
```
