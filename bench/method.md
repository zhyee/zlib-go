# Benchmark methodology

The benchmark runs one process at a time on a single machine. The runner
shuffles the configurations with a fixed seed. Each process measures one
implementation, operation, input, compression level, and reuse mode. Both Go
implementations share a single executable and the same read and write loops.
The runner compiles the C worker directly from the upstream zlib source.
The worker checks `zlibVersion()` at startup. Python schedules the runs,
verifies the results, and computes the statistics.

## Reproduce the benchmarks

Use macOS or Linux with Go 1.22 or later, Python 3.9 or later, a C compiler,
and the extracted [madler/zlib 1.4 source](https://github.com/madler/zlib/releases/tag/v1.4).
Set `Z` to the source directory and run these commands from the repository
root. The commands create a fresh output directory to preserve earlier runs.

```sh
Z=/path/to/zlib-1.4
OUT=$(mktemp -d)
python3 bench/run.py "$Z" --out "$OUT"
python3 bench/report.py "$OUT"
python3 bench/run.py "$Z" --out "$OUT/recheck" --levels 6 --rounds 7 --ms 200
python3 bench/report.py "$OUT/recheck"
echo "$OUT"
```

Each run produces four files.

- `environment.json` records software versions, benchmark parameters, and
  the size and SHA-256 digest of each input.
- `samples.csv` stores the raw counters for each round, including operation
  count, elapsed time, total bytes allocated, and allocation count. For C,
  a separate probe measures allocation requests per operation. The worker
  multiplies those figures by the operation count for the round.
- `summary.csv` lists the medians and throughput range for each configuration.
  A `matches_c` value of `1` means that the compressed output matches C zlib
  byte for byte. For decompression rows, `compressed_bytes` is the size of
  the shared input stream produced by C zlib.
- `index.html` is a self-contained report you can open in a local browser.
  The report generator checks the sample count, compressed size, minimum
  duration, and metrics recomputed from the raw counters for each configuration.

### Compare two builds on the same machine

Save a copy of the Go benchmark executable before changing the code.
After making the changes, run the remaining commands in the same shell
with the same Go toolchain and zlib source. Use only a trusted baseline
executable you built yourself.

```sh
T=$(mktemp -d)
CGO_ENABLED=0 go build -o "$T/baseline" ./bench/go

# After making the changes
python3 bench/run.py "$Z" --baseline "$T/baseline" --out "$T/comparison"
python3 bench/report.py "$T/comparison"
```

With `--baseline`, the two builds run back to back for each combination
of input, level, operation, and mode. The order alternates between pairs.
The saved executable is `before` and the newly built one is `local`. The
charts divide the median throughput of `local` by that of `before`.
The `environment.json` file also records each executable's SHA-256 digest.

## Inputs and settings

- **Synthetic JSON logs.** A pseudorandom generator seeded with 140 creates
  one JSON object per line. Fields include the timestamp, service, request
  path, status code, duration, host, and random trace ID. The two inputs
  are the first 4,096 and 1,048,576 bytes of the same log. Either input
  can end partway through a line.
- **zlib source.** The benchmark concatenates all `.c` files in the root
  of the zlib 1.4 source directory in filename order.
- **Random bytes.** The same generator continues from its state after
  producing the logs to generate 1 MiB of pseudorandom bytes.

All three implementations use the zlib wrapper, default strategy, no preset
dictionary, and no intermediate flushes. Each receives the same numeric
levels (1, 6, and 9). The algorithms at a given level can differ between
libraries. The Go worker uses `GOMAXPROCS=1` and `CGO_ENABLED=0`. The C
worker runs in its own process and is compiled with `cc -O3`.

## What each operation measures

Each compression writes the entire input and finishes the stream. For
decompression, every implementation reads the same stream produced by C
zlib at the selected level. The workers verify the end of the stream and
its checksum and check for trailing input. The output buffer is large enough
for C zlib to finish in one `inflate(Z_FINISH)` call. This usually avoids
allocating a separate sliding window. Reading in chunks can change memory use.

The timed loop excludes process startup, compilation, disk I/O, input
generation, final output verification, and input and output buffer
allocation. Go reuses preallocated `bytes.Buffer` and `bytes.Reader` values.
C uses preallocated contiguous buffers.

- **New** includes initialization and closing or freeing the reader or
  writer for every operation.
- **Reset** includes resetting an existing reader or writer and processing
  a complete stream.

Both modes warm up before timing starts. The Go worker forces a garbage
collection before each round and allows normal garbage collection during
the round. Workers calibrate batch size by doubling it based on elapsed
time, then run each round for at least the specified duration.

## Metrics and validation

- **Throughput** in MiB/s is the uncompressed byte count times the number
  of operations, divided by elapsed wall-clock seconds and by 1,048,576.
- **Compressed size** as a percentage of the input is the compressed byte
  count divided by the original byte count, multiplied by 100. Lower is
  better. For each configuration, the runner verifies the final compressed
  stream by decoding it with Python's `zlib` module. For decompression, it
  compares the output byte for byte with the original input.
- **Allocations** in Go come from changes in `TotalAlloc` and `Mallocs`
  reported by `runtime.ReadMemStats`, divided by the operation count.
  Small runtime allocations can contribute to these totals. The C probe
  counts bytes and calls requested through `zalloc`. Timed C operations
  use the default allocator. Go measures heap allocations as recorded by
  its allocator, and C measures requests. Neither measures resident memory.
- **Peak RSS** comes from `getrusage(RUSAGE_SELF).ru_maxrss`. Each fresh
  process records it once after the first complete operation and before
  repeated measurements. Every sample for that configuration carries the
  same reading. The high-water mark includes the runtime, executable,
  touched input and output buffers, and codec state. It cannot isolate the
  algorithm's memory use. Reset retains the window and workspace allocated
  during initialization.

These benchmarks measure single-threaded, in-memory throughput on repeated
input. Data distribution, concurrency, stream chunk sizes, CPU scheduling,
and temperature can all affect application performance.
