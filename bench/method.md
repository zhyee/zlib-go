# 基准测试方法

测试使用同一台机器，按固定随机顺序串行启动独立进程。每个进程只测一种实现、一种操作、一份输入、一种压缩级别和一种生命周期。两套 Go 实现编入同一个可执行文件，使用相同的读写循环。原版 C zlib 由源码直接编译，启动时检查 `zlibVersion()`。Python 负责任务调度、校验和统计。

## 如何复现

使用 macOS 或 Linux、Go 1.22 及以上版本、Python 3.9 及以上版本、C 编译器和解压后的 [madler/zlib v1.4](https://github.com/madler/zlib/releases/tag/v1.4)。从项目根目录运行下列命令。建议选一个新目录存放结果，以保留历史数据。

```sh
Z=/path/to/zlib-1.4
OUT=$(mktemp -d)
python3 bench/run.py "$Z" --out "$OUT"
python3 bench/report.py "$OUT"
python3 bench/run.py "$Z" --out "$OUT/recheck" --levels 6 --rounds 7 --ms 200
python3 bench/report.py "$OUT/recheck"
echo "$OUT"
```

每次运行会生成以下文件。

- `environment.json` 记录软件版本、测试参数和每份输入的长度及 SHA-256。
- `samples.csv` 保存每轮操作数、实际耗时、总分配字节数和分配次数等原始读数。C 的分配统计由独立探针测量每次请求量，再乘该轮操作次数。
- `summary.csv` 汇总每个配置的中位数与吞吐范围。`matches_c` 为 1 表示压缩结果与 C 版逐字节相同。解压行的 `compressed_bytes` 是统一 C 流的大小。
- `index.html` 可直接在本地浏览器打开，无外部资源。报告生成程序会核对每组样本数、压缩大小、计时下限，以及从原始计数器重新算出的各项指标。

### 同机比较两个版本

在改动代码之前先保存一次 Go 基准程序。改动后用同一个终端、相同的 Go 工具链和相同的原版 zlib 源码运行下半部分。只传入自己构建并信任的基准程序。

```sh
T=$(mktemp -d)
CGO_ENABLED=0 go build -o "$T/baseline" ./bench/go

# 完成改动后
python3 bench/run.py "$Z" --baseline "$T/baseline" --out "$T/comparison"
python3 bench/report.py "$T/comparison"
```

启用 `--baseline` 后，同一数据、级别、操作与模式下的两个版本相邻执行，每对交替前后顺序。`before` 为保存的程序，`local` 为本次构建。每个版本的吞吐分别取中位数，图表用后者除以前者计算倍数。`environment.json` 另存各程序的 SHA-256。

## 输入和口径

1. 使用固定种子 140 生成包含时间戳、服务、请求路径、状态码、耗时、主机和随机 trace ID 的 JSON 行，取同一段日志前 4096 和 1048576 字节。两种长度都允许末行截断。源码样本按文件名排序，拼接 zlib 1.4 根目录的所有 `.c` 文件。随机样本使用同一个生成器继续生成 1 MiB 伪随机字节。
2. 三方均采用 zlib 封装、默认策略、无预设字典、不做中途 Flush。级别 1、6、9 使用相同的整数参数，各库内部算法可能不同。Go 设为 `GOMAXPROCS=1`、`CGO_ENABLED=0`，C 由 `cc -O3` 编译。没有将 C 加入 Go 的调用链。
3. 每次压缩写入一个完整输入并结束流。每次解压都读完同一份由原版 C 对应级别生成的压缩流，检查流结束、校验信息和剩余输入。输出容量充足，C 可一次 `inflate(Z_FINISH)` 完成，通常不需要分配额外的滑动窗口。分块读取时其内存开销可能不同。
4. 进程创建、编译、磁盘读写、数据生成、结果校验和输入输出缓冲区分配都在计时外。Go 用预分配的 `bytes.Buffer` 和 `bytes.Reader`，C 使用预分配的连续缓冲区。每次新建包含初始化与关闭或释放，复用模式计入 Reset 和完成一个流的开销。两种模式都在预热后开始计时。Go 每轮前手动 GC，轮内允许正常 GC。
5. 批大小按实测耗时翻倍校准，每轮运行到指定的最短时长。吞吐按未压缩字节数乘操作次数，除以墙钟秒数和 1048576，单位 MiB/s。压缩后占比等于压缩字节数除以原始字节数，越小越好。每组校验最终输出，压缩结果由 Python zlib 解码验证，解压结果与原文逐字节比对。
6. Go 用 `runtime.ReadMemStats` 的 `TotalAlloc` 与 `Mallocs` 差值计算每次操作的平均堆分配，包含运行时可能产生的少量分配。C 通过 `zalloc` 统计申请字节和次数，计时期间使用默认分配器。Go 的堆分配按分配器实际统计，C 记录请求量。两者都不等同于常驻内存。
7. 每个新进程在首次完整操作后、重复测量前采集一次 `getrusage(RUSAGE_SELF).ru_maxrss`。此值包含运行时、程序本身、已触及的输入输出缓冲和编解码器，重复记录到各样本行。它反映首次操作期间的进程高水位，无法单独归因给算法。Reset 仍需保留首次建立的窗口和工作区。

本测试衡量单线程、内存内、重复处理相同数据的吞吐。实际业务的输入分布、并发、流式分块大小、CPU 调度及温度都可能改变结果。
