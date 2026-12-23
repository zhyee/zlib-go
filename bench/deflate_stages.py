"""Isolate the matcher's contribution to level-6 compression with Reset."""
import argparse
import csv
import hashlib
import itertools
from pathlib import Path
import statistics
import subprocess
import tempfile
import zlib

from run import build, corpus, MIB


def compare(args, tmp):
    z = args.zlib_source.resolve()
    workers = build(z, tmp)
    stages = {"before": args.baseline.resolve(), "matcher": args.matcher.resolve(),
              "local": workers["local"]}
    hashes = {name: hashlib.sha256(path.read_bytes()).hexdigest() for name, path in stages.items()}
    src, dst = tmp / "input", tmp / "output"
    with args.out.open("w", newline="") as file:
        writer = csv.writer(file)
        writer.writerow("dataset round order stage raw_bytes compressed_bytes ops ns mib_s matches_c worker_sha256".split())
        for dataset, raw in corpus(z).items():
            src.write_bytes(raw)
            cmd = ["encode", "6", "reset", str(len(raw) + len(raw)//8 + 1024), src, dst]
            subprocess.check_output([workers["c"], "c", *cmd, "1", "1"])
            expected = dst.read_bytes()
            if zlib.decompress(expected) != raw:
                raise ValueError("invalid C reference")
            speeds = {name: [] for name in stages}
            # Balance order and run the sequence in reverse on the second pass.
            orders = list(itertools.permutations(stages))
            for i, order in enumerate(orders + orders[::-1], 1):
                for j, name in enumerate(order, 1):
                    line = subprocess.check_output([stages[name], "local", *cmd, "200", "1"])
                    ops, ns, size, _, _, _ = map(int, line.split())
                    if ops <= 0 or ns < 200_000_000 or size != len(expected) or dst.read_bytes() != expected:
                        raise ValueError(f"bad result for {dataset} {name}")
                    speed = len(raw) * ops * 1e9 / ns / MIB
                    speeds[name].append(speed)
                    writer.writerow([dataset, i, j, name, len(raw), size, ops, ns, speed, 1, hashes[name]])
            print(dataset, {name: round(statistics.median(v), 2) for name, v in speeds.items()}, flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("zlib_source", type=Path)
    parser.add_argument("--baseline", type=Path, required=True, help="original ./bench/go worker")
    parser.add_argument("--matcher", type=Path, required=True, help="worker built with only deflate.go changed")
    parser.add_argument("--out", type=Path, required=True, help="output CSV")
    with tempfile.TemporaryDirectory() as folder:
        compare(parser.parse_args(), Path(folder))
