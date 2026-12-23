// Go adaptation of zlib 1.4, trees.c and inftrees.c. See LICENSE.

package zlib

import "math/bits"

// RFC 1951 sections 3.2.5–3.2.7. The last length code is a special
// representation of 258, which has no extra bits.
var lengthBase = [...]int{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
var lengthExtra = [...]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
var distanceBase = [...]int{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
var distanceExtra = [...]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
var codeOrder = [...]int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

type code struct {
	value  uint16
	length uint8
}

var fixedLit [288]code
var fixedDist [32]code
var lengthIndex [259]uint8

func init() {
	for i := range fixedLit {
		switch {
		case i < 144:
			fixedLit[i].length = 8
		case i < 256:
			fixedLit[i].length = 9
		case i < 280:
			fixedLit[i].length = 7
		default:
			fixedLit[i].length = 8
		}
	}
	for i := range fixedDist {
		fixedDist[i].length = 5
	}
	canonical(fixedLit[:])
	canonical(fixedDist[:])
	for i, n := range lengthBase {
		for j := n; j < len(lengthIndex); j++ {
			lengthIndex[j] = uint8(i)
		}
	}
	fixedLitDecoder.build(fixedLit[:], false)
	fixedDistDecoder.build(fixedDist[:], false)
}

func distanceIndex(d int) int {
	if d <= 4 {
		return d - 1
	}
	x := d - 1
	shift := bits.Len(uint(x)) - 2
	return (shift << 1) + (x >> shift)
}

// DEFLATE packs bits low to high, but sends Huffman codes high bit first.
func canonical(codes []code) {
	var next [16]uint16
	var v uint16
	for _, c := range codes {
		if c.length > 0 {
			next[c.length]++
		}
	}
	for i := 1; i <= 15; i++ {
		count := next[i]
		next[i] = v
		v = (v + count) << 1
	}
	for i, c := range codes {
		if c.length != 0 {
			codes[i].value = bits.Reverse16(next[c.length]) >> (16 - c.length)
			next[c.length]++
		}
	}
}

// Reproduce zlib's depth tie-breaker, including its preference for the
// right child on ties. The resulting lengths determine the wire image.
type treeHeap struct {
	freq  [572]int
	depth [572]uint8
	heap  [287]int // one-based
	size  int
}

func (h *treeHeap) smaller(a, b int) bool {
	return h.freq[a] < h.freq[b] || h.freq[a] == h.freq[b] && h.depth[a] <= h.depth[b]
}

func (h *treeHeap) down(k int) {
	v := h.heap[k]
	for 2*k <= h.size {
		j := k * 2
		if j < h.size && h.smaller(h.heap[j+1], h.heap[j]) {
			j++
		}
		if h.smaller(v, h.heap[j]) {
			break
		}
		h.heap[k] = h.heap[j]
		k = j
	}
	h.heap[k] = v
}

// buildTree returns the number of codes to transmit. Removed nodes are
// recorded in frequency order, so parents can be visited before children.
func buildTree(out []code, freq []int, limit int) int {
	var h treeHeap
	var parent, order [572]int
	var lengths [572]uint8
	var count [16]int
	copy(h.freq[:], freq)
	last := -1
	for i, f := range freq {
		if f > 0 {
			h.size++
			h.heap[h.size] = i
			last = i
		}
	}
	for h.size < 2 {
		i := 0
		if last < 2 {
			last++
			i = last
		}
		h.freq[i] = 1
		h.size++
		h.heap[h.size] = i
	}
	for i := h.size / 2; i > 0; i-- {
		h.down(i)
	}
	n := 0
	for node := len(freq); h.size > 1; node++ {
		a := h.heap[1]
		h.heap[1] = h.heap[h.size]
		h.size--
		h.down(1)
		b := h.heap[1]
		order[n], order[n+1] = a, b
		n += 2
		parent[a], parent[b] = node, node
		h.freq[node] = h.freq[a] + h.freq[b]
		h.depth[node] = max(h.depth[a], h.depth[b]) + 1
		h.heap[1] = node
		h.down(1)
	}
	overflow := 0
	for i := n - 1; i >= 0; i-- {
		node := order[i]
		width := int(lengths[parent[node]]) + 1
		if width > limit {
			width = limit
			overflow++
		}
		lengths[node] = uint8(width)
		if node <= last {
			count[width]++
		}
	}
	if overflow > 0 {
		// Split a shorter leaf and remove a leaf at the depth limit
		// until the tree fits. Give the longest codes to the rarest leaves.
		for ; overflow > 0; overflow -= 2 {
			k := limit - 1
			for count[k] == 0 {
				k--
			}
			count[k]--
			count[k+1] += 2
			count[limit]--
		}
		k := limit
		for _, node := range order[:n] {
			if node > last {
				continue
			}
			for count[k] == 0 {
				k--
			}
			lengths[node] = uint8(k)
			count[k]--
		}
	}
	for i := range out {
		out[i].length = lengths[i]
	}
	canonical(out[:last+1])
	return last + 1
}

type run struct {
	symbol, value, width uint8
}

// The literal and distance trees are run-length encoded independently.
func appendRuns(runs []run, tree []code) []run {
	for len(tree) > 0 {
		l := tree[0].length
		n := 1
		for n < len(tree) && tree[n].length == l {
			n++
		}
		tree = tree[n:]
		if l != 0 {
			runs = append(runs, run{symbol: l})
			n--
		}
		for n >= 3 {
			switch {
			case l != 0:
				size := min(6, n)
				runs = append(runs, run{16, uint8(size - 3), 2})
				n -= size
			case n <= 10:
				runs = append(runs, run{17, uint8(n - 3), 3})
				n = 0
			default:
				size := min(138, n)
				runs = append(runs, run{18, uint8(size - 11), 7})
				n -= size
			}
		}
		for ; n > 0; n-- {
			runs = append(runs, run{symbol: l})
		}
	}
	return runs
}
