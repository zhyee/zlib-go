# zlib-go

参照 [madler/zlib v1.4](https://github.com/madler/zlib/releases/tag/v1.4) 实现的纯 Go 压缩库，适用于 Go 1.22 及以上版本。模块路径为 `github.com/zhyee/zlib-go`，包名为 `zlib`。库本身无需 cgo、系统 libz 或第三方模块。

## 快速使用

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

流式处理可以使用 `io.Copy`。写入完成后要检查 `Close` 的返回值，它会输出最后一个块和校验信息。两端的 `Close` 都不会关闭底层对象。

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
        Format: zlib.Auto,       // 识别 zlib 或 gzip
        MaxOutput: 64 << 20,     // 解压后最多 64 MiB
    })
    if err != nil {
        return err
    }
    defer r.Close()
    _, err = io.Copy(dst, r)
    return err
}
```

解压时要读到 `io.EOF` 才能确认校验通过。流式读取会先交付已解出的数据，后续读取仍可能返回错误。若业务要求校验成功后再交付，可使用 `UncompressWithOptions`，出错时它会丢弃结果。处理不可信数据应设置 `MaxOutput`，默认值 0 不限制输出。

## 接口

| 用途 | Go 接口 |
| --- | --- |
| 一次性压缩、解压 | `Compress`、`CompressLevel`、`Uncompress` |
| 解析带后续数据的输入 | `Uncompress2` 返回解压结果、已消费字节数和错误 |
| 自选格式与参数 | `CompressWithOptions`、`UncompressWithOptions` |
| 复用目标缓冲区 | `CompressTo`、`UncompressTo`，空间不足返回 `io.ErrShortBuffer` |
| 预估普通 zlib 压缩所需空间 | `CompressBound(uint64(len(src)))`，适用于默认窗口、内存参数、无字典和无中途刷新 |
| 流式写入 | `NewWriter`、`NewWriterLevel`、`NewWriterLevelDict`、`NewWriterOptions` |
| 流式读取 | `NewReader`、`NewReaderDict`、`NewReaderOptions` |
| Raw DEFLATE 分块解压 | `NewInflater`、`Inflater.Inflate`、`Inflater.Reset`、`Inflater.Close` |
| 校验与增量更新 | `Adler32`、`UpdateAdler32`、`CRC32`、`UpdateCRC32` |
| 合并两段数据的校验值 | `Adler32Combine`、`CRC32Combine`、`CRC32CombineGen`、`CRC32CombineOp` |

- `Format` 支持 `Zlib`（默认）、`Raw`（原始 DEFLATE）、`Gzip`。读取时还可选 `Auto`。Raw 没有格式头和数据校验，需显式指定。
- `Compress` 和 `NewWriter` 默认使用级别 6。显式构造 `WriterOptions` 时，`Level: 0` 表示仅存储，`Level: zlib.DefaultCompression` 表示默认级别。1–9 级从速度优先到压缩率优先。
- `Strategy` 可选 `DefaultStrategy`、`Filtered`、`HuffmanOnly`、`RLE` 和 `Fixed`。`WindowBits` 默认为 15，写入支持 9–15，zlib 模式下 8 会提升到 9。读取支持 8–15。`MemLevel` 为 1–9，默认 8。
- `Dict` 适用于 zlib 和 Raw。zlib 使用完整字典的 Adler-32 验证字典，匹配只保留窗口范围内的尾部。Raw 由调用方确保两端字典一致。
- `Flush()` 等价于 `FlushMode(zlib.SyncFlush)`，可让对端立即读到此前的数据。`FullFlush` 还会清空匹配历史。另支持 `NoFlush`、`PartialFlush`、`BlockFlush` 和 `Finish`。
- gzip 默认读取一个成员，`Multistream: true` 会连续读取多个成员，输出限额按总量计算。可用 `Writer.SetHeader` 和 `Reader.Header` 处理元数据。名称和注释各限制为 65535 个 ISO-8859-1 字节。
- 可用 `Reset` 复用读写器。写入端保留压缩参数和预设字典，清除自定义 gzip 头。读取端可用 `ResetOptions` 切换配置。一个读写器应由单个调用方顺序使用。
- 若要保留流后的数据，传入同时实现 `io.Reader` 和 `io.ByteReader` 的对象，如 `*bufio.Reader`，后续仍通过同一对象读取。

更多可运行示例见 [example_test.go](example_test.go)。

## 按 DEFLATE 块增量解压

[`Inflater`](inflater.go) 直接处理调用方提供的 Raw DEFLATE 字节，可用于合并压缩分片。zlib 和 gzip 的头、尾及校验和由调用方处理。需要自动处理封装时可用 `NewReaderOptions`。

- `NewInflater(windowBits)` 和 `Reset(windowBits)` 接受 8–15、原版 Raw 模式的 -8 至 -15，或默认值 0（15 位）。严格限制回溯距离，即使匹配源位于本次输出中也会检查。每个独立流开始前重置，块与块之间保留历史。
- `r, err := z.Inflate(dst, src, zlib.BlockFlush)` 对应 `inflate(..., Z_BLOCK)`。每次只前进 `r.Consumed` 个输入字节，输出为 `dst[:r.Produced]`。两个切片不可重叠，返回后可以重用。若要编辑原始压缩块，应先保留需要修改的字节。
- `zlib.NoFlush` 对应 `Z_NO_FLUSH`，可以连续解码多个块。如果正好用完输入且剩余位不足以读取下一块头，也可能返回 `BlockEnd`。其他刷新模式返回 `ErrOptions`。

成功调用时，下列四个状态恰有一个成立。

| 返回状态 | 调用方处理 |
| --- | --- |
| `NeedInput` | 补充输入后继续。底层源确认 EOF 后仍需输入表示截断，可返回 `io.ErrUnexpectedEOF`。 |
| `NeedOutput` | 处理已解出的数据，提供新的输出空间。即使没有新输入也可能还有待输出的匹配。 |
| `BlockEnd` | 本块的全部输出已交付，空块也会报告。读取 `LastBlock` 和 `UnusedBits` 后继续。 |
| `StreamEnd` | Raw 流已结束，剩余输入归调用方，例如 zlib 的 4 字节 Adler-32。 |

`LastBlock` 是当前或最近一块的 BFINAL。用 `BlockFlush` 时，最后一块先返回 `BlockEnd && LastBlock`，下次调用才返回 `StreamEnd`，这一步允许传入两个 nil 切片。输入和输出计数都为 0 也可能是正常状态，不能仅凭计数判定截断。数据错误返回 `ErrData`，之后需要重置才能继续。

块边界的位偏移为 `8 * 累计 Consumed - UnusedBits`，从 Raw 流开头按低位到高位计数。`UnusedBits` 是已消费字节中仍留在位缓冲区的位数，块边界上为 0–7，读取未完成的字段时可能大于 7。若边界上剩余 `k > 0` 位，下一块的 BFINAL 位于上一个输入字节的第 `8-k` 位（最低位为 0）。已缓存的位不会因调用方改写原始字节而改变。见[两个连续空块的示例](example_test.go)。

## 实现范围

这是一份改写后的 Go 实现，保留上游 [LICENSE](LICENSE)。[deflate.go](deflate.go) 实现滑动窗口、哈希链和延迟匹配，[trees.go](trees.go) 与 [block.go](block.go) 负责限长 Huffman 树和块选择，[inflate.go](inflate.go) 实现位流解析、解码表和历史回溯。CRC-32 更新使用 Go 的 `hash/crc32`。库代码不依赖 `compress/flate`、`compress/zlib` 或 `compress/gzip`。

接口按 Go 的 `io.Reader` 和 `io.Writer` 设计。未移植 C ABI、`gzFile` 文件定位接口、内存分配回调、位级 prime、运行中切换压缩参数、状态复制和 contrib/minizip。兼容目标是数据格式和互通，分块、刷新方式或平台字段变化时，压缩结果可能不同。

## 验证

```sh
CGO_ENABLED=0 go test ./...
go test -race ./...
go vet ./...
go test -run '^$' -fuzz '^FuzzInflate$' -fuzztime=30s
go test -run '^$' -fuzz '^FuzzInflateSteps$' -fuzztime=30s
go test -run '^$' -fuzz '^FuzzRoundTrip$' -fuzztime=30s
```

普通测试包含上游压缩样本、Go 标准库双向互通、异常输入、字典、缓冲区边界和流式操作。[匹配回归测试](deflate_match_test.go)还覆盖哈希碰撞、搜索上限、等长匹配的距离选择和分段写入。可选的 C 对照测试直接编译 [v1.4 源码](https://github.com/madler/zlib/tree/v1.4)，检查双向解码和压缩字节。以下命令在项目根目录用 Bash 执行，要求已解压指定版本的源码。

```bash
Z=/path/to/zlib-1.4
T=$(mktemp -d)
cc -O2 -I"$Z" testdata/reference.c \
    "$Z"/{adler32,crc32,deflate,trees,inflate,inftrees,inffast,zutil}.c \
    -o "$T/reference"
CGO_ENABLED=0 ZLIB14_REF="$T/reference" go test -count=1 -run '^Test(Reference|InflateStepsReference)$' -v
```

[逐次对照测试](inflater_reference_test.go)让 Go 和原版 C 在相同的输入长度、输出容量和刷新模式下解码，逐次比较消费量、输出长度与内容、返回状态及 `data_type` 中的位数、BFINAL 和块结束标志。测试包括空块、三种块类型、跨字节块头、长 Huffman 码、截断、错误码流和尾随字节。小窗口越界样本按 deflatejoin 的做法限制 C 每次输出 1 字节，以便校验窗口上限。Go 对正常的输入或输出不足使用可恢复的状态标志，测试按原版的进度规则核对 `Z_BUF_ERROR`。

## 性能对比

[压缩优化报告](bench/deflate.md)对比 LZ77 匹配和哈希链优化前后的吞吐量、压缩后大小和内存分配，另列出 Go 标准库 `compress/zlib` 和 C zlib 1.4 的结果。在浏览器打开[交互图表](bench/results/deflate/index.html)可切换数据、压缩级别及新建或复用模式。

另见[基准方法](bench/method.md)、[解压优化报告](bench/inflate.md)与[首次三方实测](bench/README.md)。
