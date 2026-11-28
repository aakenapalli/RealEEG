package ingest

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/pprof"
	"runtime/metrics"
	"sort"
	"strconv"
	"strings"
)

// handler returns the metrics listener's HTTP handler.
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		s.writeMetrics(&buf)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write(buf.Bytes())
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return v
}

func fmtFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// streamRec is everything gathered for one stream in a scrape.
type streamRec struct {
	id                           uint64
	accepted, missing, dup, stal uint64
	icum                         []uint64
	icount                       uint64
	isumNs                       float64
	iok                          bool
	lag                          uint64
	lagOK                        bool
	pm                           procMetrics
	pok                          bool
}

var runtimeSampleNames = []string{
	"/sched/goroutines:goroutines",
	"/memory/classes/heap/objects:bytes",
	"/gc/cycles/total:gc-cycles",
	"/sched/pauses/total/gc:seconds",
}

type mw struct {
	w io.Writer
}

func (m mw) head(name, typ, help string) {
	fmt.Fprintf(m.w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}

func (m mw) sample(name, labels string, val string) {
	if labels == "" {
		fmt.Fprintf(m.w, "%s %s\n", name, val)
		return
	}
	fmt.Fprintf(m.w, "%s{%s} %s\n", name, labels, val)
}

func (m mw) simple(name, typ, help string, v uint64) {
	m.head(name, typ, help)
	m.sample(name, "", strconv.FormatUint(v, 10))
}

func (s *Server) writeMetrics(w io.Writer) {
	// Gather.
	sum := s.counters()
	s.connsMu.Lock()
	activeN := len(s.active)
	s.connsMu.Unlock()
	inUse, budget := s.reg.bytesInUse()
	streams := s.reg.Streams()
	recs := make([]streamRec, len(streams))
	for i, st := range streams {
		r := &recs[i]
		r.id = st.id
		r.accepted, r.missing, r.dup, r.stal = st.counts()
		r.icum, r.icount, r.isumNs, r.iok = st.ingestLatency(latencyEdgesNs)
		r.lag, r.lagOK = st.procLag()
		r.pm, r.pok = s.proc.streamMetrics(st.id, latencyEdgesNs)
	}
	samples := make([]metrics.Sample, len(runtimeSampleNames))
	for i, n := range runtimeSampleNames {
		samples[i].Name = n
	}
	metrics.Read(samples)

	// Print.
	m := mw{w}
	m.simple("eegpipe_connections_total", "counter", "Accepted TCP connections, including rejected ones.", sum.Connections)
	m.simple("eegpipe_rejected_connections_total", "counter", "Connections closed at once because max_conns was reached.", sum.RejectedConns)
	m.simple("eegpipe_accept_errors_total", "counter", "Errors from accept.", sum.AcceptErrors)
	m.simple("eegpipe_received_bytes_total", "counter", "Bytes received from devices.", sum.Bytes)

	m.head("eegpipe_closes_total", "counter", "Connections closed by the server, by reason.")
	for _, c := range []struct {
		reason string
		v      uint64
	}{{"eof", sum.EOFCloses}, {"truncated", sum.Truncated}, {"idle", sum.IdleCloses}, {"hello_timeout", sum.HelloTimeouts}, {"conn_error", sum.ConnErrors}, {"superseded", sum.Superseded}} {
		m.sample("eegpipe_closes_total", `reason="`+c.reason+`"`, strconv.FormatUint(c.v, 10))
	}

	m.head("eegpipe_errors_total", "counter", "Protocol errors and rejected HELLOs, by type.")
	names := make([]string, 0, len(sum.Errors))
	for k := range sum.Errors {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		m.sample("eegpipe_errors_total", `type="`+escapeLabel(k)+`"`, strconv.FormatUint(sum.Errors[k], 10))
	}

	m.head("eegpipe_active_connections", "gauge", "Connections being served now.")
	m.sample("eegpipe_active_connections", "", strconv.Itoa(activeN))
	m.head("eegpipe_streams", "gauge", "Streams known to the registry, by state.")
	m.sample("eegpipe_streams", `state="live"`, strconv.Itoa(sum.Streams-sum.Evicted))
	m.sample("eegpipe_streams", `state="evicted"`, strconv.Itoa(sum.Evicted))
	m.head("eegpipe_budget_bytes", "gauge", "Memory budget for stream rings and state.")
	m.sample("eegpipe_budget_bytes", "", strconv.FormatInt(budget, 10))
	m.head("eegpipe_budget_bytes_in_use", "gauge", "Memory charged to the budget now.")
	m.sample("eegpipe_budget_bytes_in_use", "", strconv.FormatInt(inUse, 10))

	label := func(id uint64) string { return fmt.Sprintf(`stream_id="%016x"`, id) }
	counter := func(name, help string, get func(r *streamRec) (uint64, bool)) {
		m.head(name, "counter", help)
		for i := range recs {
			if v, ok := get(&recs[i]); ok {
				m.sample(name, label(recs[i].id), strconv.FormatUint(v, 10))
			}
		}
	}
	counter("eegpipe_stream_frames_accepted_total", "Frames accepted.", func(r *streamRec) (uint64, bool) { return r.accepted, true })
	counter("eegpipe_stream_frames_missing_total", "Frames missing (sequence gaps).", func(r *streamRec) (uint64, bool) { return r.missing, true })
	counter("eegpipe_stream_frames_duplicate_total", "Duplicate frames discarded.", func(r *streamRec) (uint64, bool) { return r.dup, true })
	counter("eegpipe_stream_frames_stale_total", "Stale frames discarded.", func(r *streamRec) (uint64, bool) { return r.stal, true })
	counter("eegpipe_stream_processed_frames_total", "Frames processed.", func(r *streamRec) (uint64, bool) { return r.pm.frames, r.pok })
	counter("eegpipe_stream_processing_gaps_total", "Gaps that reset the filters.", func(r *streamRec) (uint64, bool) { return r.pm.gaps, r.pok })
	counter("eegpipe_stream_processing_overruns_total", "Times processing fell behind and skipped ahead.", func(r *streamRec) (uint64, bool) { return r.pm.overruns, r.pok })
	counter("eegpipe_stream_features_total", "Band-power vectors written.", func(r *streamRec) (uint64, bool) { return r.pm.features, r.pok })

	m.head("eegpipe_stream_processing_lag_frames", "gauge", "Frames ingested but not yet processed.")
	for i := range recs {
		if recs[i].lagOK {
			m.sample("eegpipe_stream_processing_lag_frames", label(recs[i].id), strconv.FormatUint(recs[i].lag, 10))
		}
	}

	hist := func(name, help string, get func(r *streamRec) (cum []uint64, count uint64, sumNs float64, ok bool)) {
		m.head(name, "histogram", help)
		for i := range recs {
			cum, count, sumNs, ok := get(&recs[i])
			if !ok {
				continue
			}
			l := label(recs[i].id)
			for j, lab := range latencyEdgeLabels {
				m.sample(name+"_bucket", l+`,le="`+lab+`"`, strconv.FormatUint(cum[j], 10))
			}
			m.sample(name+"_bucket", l+`,le="+Inf"`, strconv.FormatUint(count, 10))
			m.sample(name+"_sum", l, fmtFloat(sumNs/1e9))
			m.sample(name+"_count", l, strconv.FormatUint(count, 10))
		}
	}
	hist("eegpipe_stream_ingest_latency_seconds", "Frame end (device timestamp plus frame duration) to ingest receipt.",
		func(r *streamRec) ([]uint64, uint64, float64, bool) { return r.icum, r.icount, r.isumNs, r.iok })
	hist("eegpipe_stream_processing_latency_seconds", "Ingest receipt to processed output written.",
		func(r *streamRec) ([]uint64, uint64, float64, bool) { return r.pm.cum, r.pm.count, r.pm.sumNs, r.pok })

	// Go runtime.
	u64 := func(name, typ, help string, smp metrics.Sample) {
		m.head(name, typ, help)
		if smp.Value.Kind() == metrics.KindUint64 {
			m.sample(name, "", strconv.FormatUint(smp.Value.Uint64(), 10))
		}
	}
	u64("eegpipe_go_goroutines", "gauge", "Goroutines.", samples[0])
	u64("eegpipe_go_heap_object_bytes", "gauge", "Bytes of heap memory occupied by objects.", samples[1])
	u64("eegpipe_go_gc_cycles_total", "counter", "Completed GC cycles.", samples[2])

	var pauseTotal, pauseMax float64
	havePause := samples[3].Value.Kind() == metrics.KindFloat64Histogram
	if havePause {
		fh := samples[3].Value.Float64Histogram()
		for i, c := range fh.Counts {
			lo, hi := fh.Buckets[i], fh.Buckets[i+1]
			var mid float64
			switch {
			case math.IsInf(lo, 0):
				mid = hi
			case math.IsInf(hi, 0):
				mid = lo
			default:
				mid = (lo + hi) / 2
			}
			pauseTotal += float64(c) * mid
			if c > 0 {
				if math.IsInf(hi, 1) {
					pauseMax = lo
				} else {
					pauseMax = hi
				}
			}
		}
	}
	m.head("eegpipe_go_gc_pause_seconds_total", "counter", "Estimated total GC stop-the-world pause time.")
	if havePause {
		m.sample("eegpipe_go_gc_pause_seconds_total", "", fmtFloat(pauseTotal))
	}
	m.head("eegpipe_go_gc_pause_max_seconds", "gauge", "Upper edge (lower edge if unbounded) of the largest GC pause bucket observed.")
	if havePause {
		m.sample("eegpipe_go_gc_pause_max_seconds", "", fmtFloat(pauseMax))
	}
}
