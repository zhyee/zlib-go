"""Validate the samples, then generate a portable HTML comparison."""
import csv
import itertools
import json
import math
import statistics
import sys
from html import escape
from pathlib import Path

OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).parent / "results"
env = json.loads((OUT / "environment.json").read_text())
libs = {"local": "zlib-go", "stdlib": "compress/zlib", "c": "C zlib 1.4"}
paired = "before" in env.get("workers_sha256", {})
if paired:
    libs = {"before": "优化前", **libs}
    libs["local"] = "优化后"
datasets = {"logs1m": "JSON 日志 · 1 MiB", "logs4k": "JSON 日志 · 4 KiB",
            "sources": "zlib 源码", "random1m": "随机字节 · 1 MiB"}
modes = {"new": "每次新建", "reset": "复用 Reset"}
levels = sorted(map(str, env.get("levels", [1, 6, 9])), key=lambda n: (n != "6", n))


def rows(file):
    with (OUT / file).open(newline="") as f:
        return list(csv.DictReader(f))


def key(row):
    return tuple(row[k] for k in ("dataset", "level", "mode", "operation", "library"))


summary = rows("summary.csv")
results = {key(r): r for r in summary}
groups = {k: [] for k in itertools.product(datasets, levels, modes, ("encode", "decode"), libs)}
assert len(summary) == len(groups) and results.keys() == groups.keys()
for row in rows("samples.csv"):
    groups[key(row)].append(row)
for k, samples in groups.items():
    s = results[k]
    assert len(samples) == env["rounds"]
    for r in samples:
        ops, ns, n = int(r["ops"]), int(r["ns"]), int(r["raw_bytes"])
        assert ns >= env["target_ms"] * 1000000 and n == env["data"][k[0]][0]
        assert math.isclose(float(r["mib_s"]), n * ops * 1e9 / ns / 2**20)
        assert math.isclose(float(r["percent"]), int(r["compressed_bytes"]) * 100 / n)
        assert math.isclose(float(r["bytes_op"]), int(r["total_bytes"]) / ops)
        assert math.isclose(float(r["allocs_op"]), int(r["total_allocs"]) / ops)
        assert math.isclose(float(r["peak_rss_mib"]), int(r["rss_bytes"]) / 2**20)
        assert r["compressed_bytes"] == s["compressed_bytes"]
        if k[3] == "decode":
            assert r["compressed_bytes"] == results[k[:2]+("new","encode","c")]["compressed_bytes"]
        else:
            assert r["compressed_bytes"] == results[k[:2]+("new","encode",k[4])]["compressed_bytes"]
            assert r["matches_c"] == s["matches_c"] and r["matches_c"] in ("0", "1")
            if r["matches_c"] == "1":
                assert r["compressed_bytes"] == results[k[:2]+("new","encode","c")]["compressed_bytes"]
    for field in ("mib_s", "bytes_op", "allocs_op", "peak_rss_mib", "percent"):
        assert math.isclose(float(s[field]), statistics.median(float(r[field]) for r in samples))

page = """<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>zlib 性能对比</title>
<style>
*{box-sizing:border-box}body{margin:0 auto;padding:32px 20px;max-width:1130px;color:#142d42;background:#f4f7fa;font:15px/1.55 -apple-system,BlinkMacSystemFont,sans-serif;font-variant-numeric:tabular-nums}
h1{font-size:30px;letter-spacing:-1px;margin:0}p{color:#476077;margin:6px 0 16px}nav{display:flex;flex-wrap:wrap;gap:14px;margin:24px 0}
select{font:inherit;color:inherit;background:white;padding:7px;border:1px solid #b3c6d5;border-radius:6px;margin-left:5px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(320px,100%),1fr));gap:14px;margin-bottom:14px}
article{padding:19px 20px;border:1px solid #dae3eb;border-radius:12px;background:white;overflow:auto}
h2{font-size:17px;margin:0 0 8px}small{font-weight:400;color:#547084;font-size:13px}
.line{display:grid;grid-template-columns:114px 1fr 69px;gap:8px;align-items:center;margin:13px 0}
.bar{height:13px;border-radius:3px;background:#eff3f7}i{display:block;height:100%;border-radius:3px;background:var(--ink)}
.local{--ink:#007c70}.before{--ink:#718699}.stdlib{--ink:#4467c4}.c{--ink:#b85a14}
strong{text-align:right}table{width:100%;border-collapse:collapse;white-space:nowrap}
td,th{padding:10px 9px;text-align:right;border-bottom:1px solid #edf1f6}td:first-child,th:first-child{text-align:left}td:first-child{color:var(--ink);font-weight:600}
th{font-size:13px;color:#49617b}footer{margin:15px 0;color:#476077;font-size:14px}
</style>
<h1>zlib 压缩与解压性能</h1>
"""
page += f'<p>{escape(env["go"])} · {escape(env["cc"].split(" (")[0])} -O3 · 每组 {env["rounds"]} 轮，每轮至少 {env["target_ms"]} ms，取中位数</p><nav>'
for name, options in [("数据", datasets), ("级别", {l:l for l in levels}), ("模式", modes)]:
    page += f'<label>{name}<select>' + "".join(f'<option value="{v}">{t}</option>' for v,t in options.items()) + '</select></label>'
page += '</nav>'


def chart(title, unit, values, digits):
    top = max(values)
    result = f'<article><h2>{title} <small>{unit}</small></h2>'
    for (lib, label), v in zip(libs.items(), values):
        width = 100*v/top if top else 0
        result += f'<div class="line {lib}"><span>{label}</span><div class="bar"><i style="width:{width:.3f}%"></i></div><strong>{v:.{digits}f}</strong></div>'
    return result + '</article>'


for i, k in enumerate(itertools.product(datasets, levels, modes)):
    enc = [results[k+("encode", x)] for x in libs]
    dec = [results[k+("decode", x)] for x in libs]
    page += f'<section id="{"-".join(k)}" {"" if i == 0 else "hidden"}>'
    if paired:
        old, new = enc[:2]
        encode_ratio = float(new["mib_s"]) / float(old["mib_s"])
        decode_ratio = float(dec[1]["mib_s"]) / float(dec[0]["mib_s"])
        delta = int(new["compressed_bytes"]) - int(old["compressed_bytes"])
        same = old["matches_c"] == new["matches_c"] == "1"
        output = "两版输出均与 C zlib 1.4 逐字节一致" if same else f"压缩大小变化 {delta:+,} B"
        page += (f'<p>压缩吞吐为优化前的 <b>{encode_ratio:.2f} 倍</b> · '
                 f'解压吞吐为优化前的 <b>{decode_ratio:.2f} 倍</b> · '
                 f'压缩后占比 {float(old["percent"]):.3f}% → {float(new["percent"]):.3f}% · {output}</p>')
    page += '<div class="grid">'
    for title, data, field, unit, digits in [
            ("压缩吞吐", enc, "mib_s", "MiB/s ↑", 1),
            ("解压吞吐", dec, "mib_s", "MiB/s ↑", 1),
            ("压缩后占原始大小", enc, "percent", "% ↓", 3)]:
        page += chart(title, unit, [float(r[field]) for r in data], digits)
    page += '</div><article><h2>内存与输出大小 <small>压缩 / 解压</small></h2><table><thead><tr><th>实现</th><th>压缩后 B</th><th>分配 KiB/op</th><th>分配次数/op</th><th>首轮峰值 RSS MiB</th></tr></thead><tbody>'
    for lib, e, d in zip(libs, enc, dec):
        page += f'<tr class="{lib}"><td>{libs[lib]}</td><td>{int(e["compressed_bytes"]):,}</td>'
        for field, scale in [("bytes_op",1024), ("allocs_op",1), ("peak_rss_mib",1)]:
            page += '<td>'+" / ".join(f'{float(r[field])/scale:.2f}' for r in [e,d])+'</td>'
        page += '</tr>'
    page += '</tbody></table></article></section>'
page += """<footer>所有解码器使用相同级别的 C 版压缩流。速度按未压缩字节数计算，每张图各自从零起算。<br>
预分配输入输出缓冲区。Go 统计堆分配，C 统计 zalloc 请求。Reset 复用已有内存，0.00 表示按两位小数显示。<br>
RSS 是新进程首次处理完成时的高水位，包含运行时和输入输出缓冲区。每个配置只测一次。</footer>
<script>
const controls = Array.from(document.querySelectorAll('select'));
function refresh(){
  const id=controls.map(x=>x.value).join('-');
  for(const s of document.querySelectorAll('section')) s.hidden=s.id!==id;
}
controls.forEach(x=>x.addEventListener('change',refresh));
refresh();
</script></html>"""
(OUT / "index.html").write_text(page, encoding="utf-8")
print(f"Validated {len(groups)} configurations, {sum(map(len,groups.values()))} samples")
