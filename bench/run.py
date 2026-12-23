"""Reproducible zlib benchmark for macOS and Linux. No Python dependencies."""
import argparse
import csv
import hashlib
import itertools
import json
import os
from pathlib import Path
import platform
import random
import statistics
import subprocess
import sys
import tempfile
import zlib

ROOT = Path(__file__).resolve().parents[1]
LIBS = ("local", "stdlib", "c")
LEVELS = (1, 6, 9)
FIELDS = "dataset level mode operation library raw_bytes compressed_bytes".split()
METRICS = "mib_s percent bytes_op allocs_op peak_rss_mib".split()
MIB = 1 << 20


def corpus(z):
    rng = random.Random(140)
    logs = bytearray()
    while len(logs) < MIB:
        row = dict(ts=1700000000000 + len(logs) // 20,
                   service=rng.choice(["frontend", "billing", "api", "worker"]),
                   path=rng.choice(["/v1/query", "/v1/write", "/health", "/v1/status"]),
                   status=rng.choice([200] * 17 + [403, 429, 500]),
                   duration_us=rng.randrange(100000),
                   host=f"pod-{rng.randrange(128):03d}",
                   trace=f"{rng.getrandbits(128):032x}",
                   message="request completed")
        logs.extend((json.dumps(row, separators=(",", ":")) + "\n").encode())
    sources = b"".join(p.read_bytes() for p in sorted(z.glob("*.c")))
    if not sources:
        raise RuntimeError("expected the extracted zlib 1.4 source directory")
    return {"logs4k": bytes(logs[:4096]), "logs1m": bytes(logs[:MIB]),
            "sources": sources, "random1m": rng.randbytes(MIB)}


def build(z, tmp):
    go, c = tmp / "go-worker", tmp / "c-worker"
    subprocess.run(["go", "build", "-o", go, "./bench/go"], cwd=ROOT,
                   env={**os.environ, "CGO_ENABLED": "0"}, check=True)
    files = "adler32 crc32 deflate trees inflate inftrees inffast zutil".split()
    subprocess.run(["cc", "-O3", "-I", z, ROOT / "bench/native/main.c",
                    *(z / (name + ".c") for name in files), "-o", c], check=True)
    return {"local": go, "stdlib": go, "c": c}


def version(*args):
    return subprocess.check_output(args, text=True).strip().splitlines()[0]


def run(z, out, tmp, ms, rounds, levels, baseline=None):
    executables = build(z, tmp)
    if baseline:
        executables["before"] = baseline.resolve(strict=True)
    data = corpus(z)
    info = {"go": version("go", "version"), "cc": version("cc", "--version"),
            "platform": platform.platform(), "python": platform.python_version(),
            "zlib": "1.4", "flags": "-O3", "rounds": rounds, "target_ms": ms, "levels": levels,
            "data": {k: [len(v), hashlib.sha256(v).hexdigest()] for k, v in data.items()}}
    if baseline:
        info["workers_sha256"] = {k: hashlib.sha256(v.read_bytes()).hexdigest()
                                  for k, v in executables.items()}
    (out / "environment.json").write_text(json.dumps(info, indent=2) + "\n")
    print(info, flush=True)

    def invoke(name, level, mode, op, lib, prepare=False):
        encode = op == "encode"
        raw = data[name]
        canonical = tmp / f"{name}-{level}.z"
        src = tmp / name if encode else canonical
        dst = canonical if prepare else tmp / "result"
        capacity = len(raw) + (len(raw) // 8 + 1024 if encode else 1)
        worker_lib = "local" if lib == "before" else lib
        cmd = [executables[lib], worker_lib, op, str(level), mode, str(capacity), src, dst,
               str(1 if prepare else ms), str(1 if prepare else rounds)]
        lines = subprocess.check_output(cmd, text=True).splitlines()
        result = dst.read_bytes()
        if encode:
            d = zlib.decompressobj()
            if d.decompress(result) != raw or not d.eof or d.unused_data:
                raise RuntimeError(f"bad compressed output: {cmd}")
        elif result != raw:
            raise RuntimeError(f"decode mismatch: {cmd}")
        if prepare:
            return
        if len(lines) != rounds:
            raise RuntimeError(f"missing samples: {cmd}")
        compact = result if encode else canonical.read_bytes()
        match = int(compact == canonical.read_bytes()) if encode else ""
        for i, line in enumerate(lines):
            ops, ns, size, allocated, count, rss = map(int, line.split())
            if size != len(result) or ops <= 0 or ns < ms * 1_000_000 or rss <= 0:
                raise RuntimeError(f"bad counters: {line}")
            yield [name, level, mode, op, lib, len(raw), len(compact), i+1, ops, ns,
                   allocated, count, rss, match, len(raw)*ops*1e9/ns/MIB,
                   100*len(compact)/len(raw), allocated/ops, count/ops, rss/MIB]

    for name, raw in data.items():
        (tmp / name).write_bytes(raw)
        for level in levels:
            list(invoke(name, level, "new", "encode", "c", True))

    jobs = list(itertools.product(data, levels, ("new", "reset"), ("encode", "decode"), LIBS))
    random.Random(14).shuffle(jobs)
    if baseline:
        # Keep the two versions adjacent and alternate their order to limit drift.
        paired = []
        before_first = True
        for job in jobs:
            if job[-1] == "local":
                old = job[:-1] + ("before",)
                paired.extend((old, job) if before_first else (job, old))
                before_first = not before_first
            else:
                paired.append(job)
        jobs = paired
    results = []
    with (out / "samples.csv").open("w", newline="") as f:
        writer = csv.writer(f)
        writer.writerow(FIELDS + "round ops ns total_bytes total_allocs rss_bytes matches_c".split() + METRICS)
        for i, job in enumerate(jobs):
            samples = list(invoke(*job))
            writer.writerows(samples)
            f.flush()
            medians = [statistics.median(col) for col in list(zip(*samples))[-len(METRICS):]]
            speeds = [row[-len(METRICS)] for row in samples]
            results.append(samples[0][:len(FIELDS)] + medians +
                           [min(speeds), max(speeds), samples[0][-len(METRICS)-1]])
            if i % 12 == 11:
                print(f"{i+1}/{len(jobs)} verified", flush=True)
    with (out / "summary.csv").open("w", newline="") as f:
        writer = csv.writer(f)
        writer.writerow(FIELDS + METRICS + ["min_mib_s", "max_mib_s", "matches_c"])
        writer.writerows(sorted(results))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("zlib_source", type=Path)
    parser.add_argument("--out", type=Path, default=ROOT / "bench/results")
    parser.add_argument("--ms", type=int, default=120)
    parser.add_argument("--rounds", type=int, default=5)
    parser.add_argument("--levels", type=int, nargs="+", default=LEVELS, choices=range(10))
    parser.add_argument("--baseline", type=Path, help="previously built ./bench/go executable")
    args = parser.parse_args()
    if min(args.ms, args.rounds) <= 0 or sys.platform not in ("darwin", "linux"):
        parser.error("use macOS/Linux and positive --ms and --rounds")
    args.out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as folder:
        run(args.zlib_source.resolve(), args.out, Path(folder), args.ms, args.rounds,
            list(dict.fromkeys(args.levels)), args.baseline)
