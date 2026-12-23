//go:build darwin || linux

// One benchmark worker per implementation, operation and configuration.
// Invoked by bench/run.py. The timed loop has no filesystem I/O.
package main

import (
	"bytes"
	std "compress/zlib"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"syscall"
	"time"

	local "github.com/zhyee/zlib-go"
)

type encoder interface {
	io.WriteCloser
	Reset(io.Writer)
}
type decoder interface {
	io.ReadCloser
	std.Resetter
}

type worker struct {
	standard, encode, reuse bool
	level                   int
	src, dst                []byte
	in                      bytes.Reader
	out                     bytes.Buffer
	w                       encoder
	r                       decoder
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func (b *worker) run() int {
	if b.encode {
		b.out.Reset()
		if b.reuse && b.w != nil {
			b.w.Reset(&b.out)
		} else {
			var err error
			if b.standard {
				b.w, err = std.NewWriterLevel(&b.out, b.level)
			} else {
				b.w, err = local.NewWriterLevel(&b.out, b.level)
			}
			must(err)
		}
		n, err := b.w.Write(b.src)
		must(err)
		if n != len(b.src) {
			panic(io.ErrShortWrite)
		}
		must(b.w.Close())
		if b.out.Cap() != len(b.dst) {
			panic("output buffer grew")
		}
		return b.out.Len()
	}
	b.in.Reset(b.src)
	if b.reuse && b.r != nil {
		must(b.r.Reset(&b.in, nil))
	} else if b.standard {
		r, err := std.NewReader(&b.in)
		must(err)
		b.r = r.(decoder)
	} else {
		var err error
		b.r, err = local.NewReader(&b.in)
		must(err)
	}
	used := 0
	for {
		if used == len(b.dst) {
			panic(io.ErrShortBuffer)
		}
		n, err := b.r.Read(b.dst[used:])
		used += n
		if err == io.EOF {
			break
		}
		must(err)
		if n == 0 {
			panic(io.ErrNoProgress)
		}
	}
	must(b.r.Close())
	if b.in.Len() != 0 {
		panic("trailing input")
	}
	return used
}

func number(i int) int {
	n, err := strconv.Atoi(os.Args[i])
	must(err)
	return n
}

func main() {
	runtime.GOMAXPROCS(1)
	src, err := os.ReadFile(os.Args[6])
	must(err)
	b := worker{standard: os.Args[1] == "stdlib", encode: os.Args[2] == "encode", level: number(3),
		reuse: os.Args[4] == "reset", src: src, dst: make([]byte, number(5))}
	for i := range b.dst {
		b.dst[i] = 0x55
	}
	b.out = *bytes.NewBuffer(b.dst[:0])
	target := time.Duration(number(8)) * time.Millisecond
	rounds := number(9)
	runtime.GC()
	size := b.run()
	// Sample high-water RSS after just one full operation, before GC churn.
	var usage syscall.Rusage
	must(syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	rss := int64(usage.Maxrss)
	if runtime.GOOS == "linux" {
		rss *= 1024
	}
	// Calibrate small batches to about 2 ms to amortize timer overhead.
	batch := 1
	for {
		start := time.Now()
		for i := 0; i < batch; i++ {
			b.run()
		}
		if time.Since(start) >= time.Millisecond || batch >= 65536 {
			break
		}
		batch *= 2
	}
	var startMem, endMem runtime.MemStats
	for round := 0; round < rounds; round++ {
		runtime.GC()
		runtime.ReadMemStats(&startMem)
		start := time.Now()
		ops := 0
		var elapsed time.Duration
		for elapsed < target {
			for j := 0; j < batch; j++ {
				if b.run() != size {
					panic("size changed")
				}
			}
			ops += batch
			elapsed = time.Since(start)
		}
		runtime.ReadMemStats(&endMem)
		fmt.Println(ops, elapsed.Nanoseconds(), size, endMem.TotalAlloc-startMem.TotalAlloc, endMem.Mallocs-startMem.Mallocs, rss)
	}
	must(os.WriteFile(os.Args[7], b.dst[:size], 0600))
}
