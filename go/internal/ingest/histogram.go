package ingest

import (
	"fmt"
	"math"
)

const (
	histBucketNs = 100_000       // 0.1 ms
	histLimitNs  = 1_000_000_000 // values are clamped to +-1 s for bucketing
	histOffset   = 10_000        // bucket index of 0 ns
	histBuckets  = 20_001
)

var latencyEdgesNs = []int64{500000, 1000000, 2000000, 5000000, 10000000, 20000000, 50000000, 100000000, 250000000, 500000000, 1000000000}

var latencyEdgeLabels = []string{"0.0005", "0.001", "0.002", "0.005", "0.01", "0.02", "0.05", "0.1", "0.25", "0.5", "1"}

type histogram struct {
	counts [histBuckets]uint64
	n      uint64
	max    int64
	sum    float64
	over   uint64
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func (h *histogram) record(v int64) {
	c := v
	if c < -histLimitNs {
		c = -histLimitNs
	}
	if c > histLimitNs {
		c = histLimitNs
	}
	idx := floorDiv(c+histBucketNs/2, histBucketNs) + histOffset
	h.counts[idx]++
	h.n++
	h.sum += float64(v)
	if v > histLimitNs {
		h.over++
	}
	if h.n == 1 || v > h.max {
		h.max = v
	}
}

// quantile returns the nearest-rank quantile, rounded to the bucket. Only
// called with n > 0.
func (h *histogram) quantile(q float64) int64 {
	rank := int(math.Ceil(q * float64(h.n)))
	if rank < 1 {
		rank = 1
	}
	var run uint64
	for idx, c := range h.counts {
		run += c
		if run >= uint64(rank) {
			return int64(idx-histOffset) * histBucketNs
		}
	}
	return int64(histBuckets-1-histOffset) * histBucketNs
}

func (h *histogram) reset() {
	h.counts = [histBuckets]uint64{}
	h.n = 0
	h.max = 0
	h.sum = 0
	h.over = 0
}

// cumulative returns, for each edge (ascending), the number of recorded values
// whose bucket representative is <= the edge; for an edge >= histLimitNs the
// values above histLimitNs are subtracted.
func (h *histogram) cumulative(edgesNs []int64) []uint64 {
	out := make([]uint64, len(edgesNs))
	var run uint64
	e := 0
	for idx, c := range h.counts {
		rep := int64(idx-histOffset) * histBucketNs
		for e < len(edgesNs) && rep > edgesNs[e] {
			out[e] = run
			e++
		}
		if e == len(edgesNs) {
			break
		}
		run += c
	}
	for ; e < len(edgesNs); e++ {
		out[e] = run
	}
	for i, edge := range edgesNs {
		if edge >= histLimitNs {
			out[i] -= h.over
		}
	}
	return out
}

func msFormat(v int64) string { return fmt.Sprintf("%.1f", float64(v)/1e6) }

func (h *histogram) p50() string {
	if h.n == 0 {
		return "n/a"
	}
	return msFormat(h.quantile(0.5))
}

func (h *histogram) p99() string {
	if h.n == 0 {
		return "n/a"
	}
	return msFormat(h.quantile(0.99))
}

func (h *histogram) maxString() string {
	if h.n == 0 {
		return "n/a"
	}
	return msFormat(h.max)
}
