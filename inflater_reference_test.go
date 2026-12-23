package zlib

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

// Both decoders receive exactly the same buffer sizes and flush modes,
// including calls with no available input or no available output.
type stepBuffers struct {
	in, out int
	flush   FlushMode
}

func compareInflateSteps(t *testing.T, path string, z *Inflater, width int, src []byte, plan []stepBuffers) int {
	t.Helper()
	args := []string{"steps", strconv.Itoa(width)}
	maxOut := 0
	for _, p := range plan {
		args = append(args, fmt.Sprintf("%d,%d,%d", p.in, p.out, p.flush))
		maxOut = max(maxOut, p.out)
	}
	cmd := exec.Command(path, args...)
	cmd.Stdin = bytes.NewReader(src)
	trace, err := cmd.Output()
	if err != nil {
		t.Fatalf("zlib 1.4 steps: %v", err)
	}
	if err := z.Reset(width); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, maxOut)
	pos, steps := 0, 0
	for len(trace) > 0 {
		if len(trace) < 16 {
			t.Fatal("truncated reference record")
		}
		record := binary.LittleEndian
		used, made := int(record.Uint32(trace)), int(record.Uint32(trace[4:]))
		dataType, status := int(record.Uint32(trace[8:])), int(int32(record.Uint32(trace[12:])))
		trace = trace[16:]
		p := plan[steps%len(plan)]
		if made > len(trace) || made > p.out || used > min(p.in, len(src)-pos) {
			t.Fatal("invalid counters from reference")
		}
		r, err := z.Inflate(buf[:p.out], src[pos:min(pos+p.in, len(src))], p.flush)
		gotType := int(r.UnusedBits)
		if r.LastBlock {
			gotType |= 64
		}
		if r.BlockEnd {
			gotType |= 128
		}
		gotStatus := 0 // Z_OK
		switch {
		case err == ErrData:
			gotStatus = -3 // Z_DATA_ERROR
		case err != nil:
			t.Fatalf("unexpected error: %v", err)
		case r.StreamEnd:
			gotStatus = 1 // Z_STREAM_END
		case r.Consumed == 0 && r.Produced == 0:
			gotStatus = -5 // Z_BUF_ERROR
		}
		if r.Consumed != used || r.Produced != made || gotType != dataType || gotStatus != status || !bytes.Equal(buf[:r.Produced], trace[:made]) {
			t.Fatalf("step %d at input %d, %+v: Go %+v err=%v data_type=%d status=%d; C consumed=%d produced=%d data_type=%d status=%d", steps, pos, p, r, err, gotType, gotStatus, used, made, dataType, status)
		}
		stops := 0
		for _, flag := range []bool{r.NeedInput, r.NeedOutput, r.BlockEnd, r.StreamEnd} {
			if flag {
				stops++
			}
		}
		if (err == nil && stops != 1) || (err != nil && stops != 0) || (r.NeedInput && r.Consumed != min(p.in, len(src)-pos)) || (r.NeedOutput && r.Produced != p.out) {
			t.Fatalf("step %d: inconsistent stop %+v for %+v, err=%v", steps, r, p, err)
		}
		pos += used
		trace = trace[made:]
		steps++
	}
	if steps == 0 {
		t.Fatal("empty reference trace")
	}
	return steps
}

// Set ZLIB14_REF to the reference.c executable built from zlib 1.4.
func TestInflateStepsReference(t *testing.T) {
	path := os.Getenv("ZLIB14_REF")
	if path == "" {
		t.Skip("set ZLIB14_REF to run against upstream zlib 1.4")
	}
	var z Inflater
	total, cases := 0, 0
	run := func(name string, width int, data []byte, plan ...stepBuffers) {
		t.Run(name, func(t *testing.T) {
			total += compareInflateSteps(t, path, &z, width, data, plan)
			cases++
		})
	}

	bulk := stepBuffers{32768, 32768, BlockFlush}
	bytewise := stepBuffers{1, 1, BlockFlush}
	plans := []struct {
		name  string
		steps []stepBuffers
	}{
		{"bulk", []stepBuffers{bulk}},
		{"byte", []stepBuffers{bytewise}},
		{"tiny", []stepBuffers{{1, 0, BlockFlush}, {0, 1, BlockFlush}, {3, 2, BlockFlush}, {9, 5, BlockFlush}}},
		{"mixed", []stepBuffers{{0, 0, BlockFlush}, {6, 258, NoFlush}, {1, 0, BlockFlush}, {4096, 257, BlockFlush}, {258, 259, NoFlush}, {0, 32, NoFlush}, {12, 1, BlockFlush}}},
		{"no-flush", []stepBuffers{{1, 17, NoFlush}, {13, 258, NoFlush}, {257, 32768, NoFlush}}},
	}
	withTail := func(p []byte) []byte { return append(bytes.Clone(p), 0x12, 0x34, 0x56, 0x78, 0xde, 0xad, 0xbe, 0xef) }
	corpus := append(sample(23000, 9), bytes.Repeat([]byte("abcde0123"), 11000)...)
	dynamic := rawStream(t, corpus, 6, DefaultStrategy)
	streams := []struct {
		name string
		data []byte
	}{
		{"empty", []byte{0x03, 0xfc}},
		{"consecutive-empty", []byte{2, 12, 0}},
		{"stored-empty", []byte{1, 0, 0, 255, 255}},
		{"stored", rawStream(t, sample(131072, 256), 0, DefaultStrategy)},
		{"fixed", rawStream(t, corpus, 6, Fixed)},
		{"dynamic", dynamic},
		{"long-distance", windowMatch(32768)},
		{"long-codes", longCodeBlock()},
	}
	for _, tc := range streams {
		for _, plan := range plans {
			run(tc.name+"-"+plan.name, 15, withTail(tc.data), plan.steps...)
		}
	}
	for n := 0; n < 8; n++ {
		p, _ := fixedBlocks(n, 0, 1, 2, 3, 4, 5, 6, 7)
		run(fmt.Sprintf("padding%d", n), 15, withTail(p), bulk)
	}
	// Exercise native-compressed streams at different compression levels.
	for _, level := range []int{0, 1, 6, 9} {
		cmd := exec.Command(path, "encode", strconv.Itoa(level), "-15", "8", "0", "")
		cmd.Stdin = bytes.NewReader(append(bytes.Clone(corpus), sample(32768, 256)...))
		raw, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		run(fmt.Sprintf("native%d", level), 15, withTail(raw), stepBuffers{17, 258, BlockFlush}, stepBuffers{7, 0, BlockFlush}, bulk)
	}
	for w := 8; w <= 15; w++ {
		run(fmt.Sprintf("window%d", w), w, withTail(windowMatch(1<<w)), bulk)
		if w < 15 {
			// deflatejoin uses one output byte per native call to enforce
			// small windows even for distances within the same call.
			run(fmt.Sprintf("too-far%d", w), w, windowMatch((1<<w)+1), stepBuffers{32768, 1, BlockFlush})
		}
	}
	for i, raw := range [][]byte{
		nil, {3}, {2, 12}, {0, 0, 0, 255, 255}, {1, 0, 0, 0, 0}, {1, 9, 0, 246, 255, 1, 2},
		{7}, {3, 2, 0}, {0x1b, 3}, {0xfd, 0xff, 0xff},
		{5, 0, 0, 0}, append([]byte{5}, make([]byte, 50)...),
		dynamic[:11], dynamic[:len(dynamic)-1],
	} {
		run(fmt.Sprintf("invalid-or-short%d", i), 15, raw, bytewise)
		run(fmt.Sprintf("invalid-or-short-bulk%d", i), 15, raw, stepBuffers{32768, 32768, NoFlush})
	}
	t.Logf("compared %d inflate calls across %d traces with zlib 1.4", total, cases)
}
