package ingest

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func metricsConfig() Config {
	cfg := testConfig()
	cfg.MetricsAddr = "127.0.0.1:0"
	return cfg
}

func fetch(url string) (status int, contentType, body string, err error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 0, "", "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, "", "", err
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(b), nil
}

func get(t *testing.T, url string) (int, string, string) {
	t.Helper()
	status, ct, body, err := fetch(url)
	if err != nil {
		t.Fatal(err)
	}
	return status, ct, body
}

var (
	helpRe   = regexp.MustCompile(`^# HELP ([a-zA-Z_:][a-zA-Z0-9_:]*) (.*)$`)
	typeRe   = regexp.MustCompile(`^# TYPE ([a-zA-Z_:][a-zA-Z0-9_:]*) (counter|gauge|histogram)$`)
	sampleRe = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{[a-zA-Z_][a-zA-Z0-9_]*="(?:[^"\\]|\\.)*"(?:,[a-zA-Z_][a-zA-Z0-9_]*="(?:[^"\\]|\\.)*")*\})? (\S+)$`)
	leRe     = regexp.MustCompile(`,le="([^"]*)"\}$`)
)

type bucketSeries struct {
	vals []float64
	les  []string
}

func parseExposition(body string) (map[string]float64, error) {
	if !strings.HasSuffix(body, "\n") {
		return nil, fmt.Errorf("body does not end with a newline")
	}
	types := map[string]string{}
	out := map[string]float64{}
	buckets := map[string]*bucketSeries{} // key: family + base labels
	var bucketOrder []string
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if m := helpRe.FindStringSubmatch(line); m != nil {
			continue
		}
		if m := typeRe.FindStringSubmatch(line); m != nil {
			if _, dup := types[m[1]]; dup {
				return nil, fmt.Errorf("two TYPE lines for %s", m[1])
			}
			types[m[1]] = m[2]
			continue
		}
		m := sampleRe.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("bad line %q", line)
		}
		name, labels := m[1], m[2]
		val, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			return nil, fmt.Errorf("bad value in %q: %v", line, err)
		}
		family := name
		for _, suf := range []string{"_bucket", "_sum", "_count"} {
			if base := strings.TrimSuffix(name, suf); base != name && types[base] == "histogram" {
				family = base
			}
		}
		if _, ok := types[family]; !ok {
			return nil, fmt.Errorf("sample %q has no earlier TYPE", line)
		}
		key := name + labels
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("series %s appears twice", key)
		}
		out[key] = val
		if family != name && strings.HasSuffix(name, "_bucket") {
			lm := leRe.FindStringSubmatch(labels)
			if lm == nil {
				return nil, fmt.Errorf("bucket without le: %q", line)
			}
			base := family + leRe.ReplaceAllString(labels, "}")
			bs := buckets[base]
			if bs == nil {
				bs = &bucketSeries{}
				buckets[base] = bs
				bucketOrder = append(bucketOrder, base)
			}
			bs.vals = append(bs.vals, val)
			bs.les = append(bs.les, lm[1])
		}
	}
	for _, base := range bucketOrder {
		bs := buckets[base]
		for i := 1; i < len(bs.vals); i++ {
			if bs.vals[i] < bs.vals[i-1] {
				return nil, fmt.Errorf("buckets of %s decrease", base)
			}
		}
		if bs.les[len(bs.les)-1] != "+Inf" {
			return nil, fmt.Errorf("last bucket of %s is not +Inf", base)
		}
		i := strings.Index(base, "{")
		cnt, ok := out[base[:i]+"_count"+base[i:]]
		if !ok || cnt != bs.vals[len(bs.vals)-1] {
			return nil, fmt.Errorf("+Inf bucket of %s does not equal _count", base)
		}
	}
	return out, nil
}

func mustParse(t *testing.T, body string) map[string]float64 {
	t.Helper()
	m, err := parseExposition(body)
	if err != nil {
		t.Fatalf("%v\n%s", err, body)
	}
	return m
}

func metricsURL(rs *runningServer, path string) string {
	return "http://" + rs.srv.MetricsAddr() + path
}

func TestHealthz(t *testing.T) {
	rs := startServer(t, metricsConfig())
	status, ct, body := get(t, metricsURL(rs, "/healthz"))
	if status != 200 || ct != "text/plain; charset=utf-8" || body != "ok\n" {
		t.Fatalf("got %d %q %q", status, ct, body)
	}
}

func TestMetricsNoStreams(t *testing.T) {
	rs := startServer(t, metricsConfig())
	status, _, body := get(t, metricsURL(rs, "/metrics"))
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	m := mustParse(t, body)
	if !strings.Contains(body, "# TYPE eegpipe_stream_ingest_latency_seconds histogram") {
		t.Error("histogram TYPE line missing")
	}
	if v, ok := m[`eegpipe_streams{state="live"}`]; !ok || v != 0 {
		t.Errorf("live streams = %v, %v", v, ok)
	}
}

func TestMetricsContent(t *testing.T) {
	cfg := metricsConfig()
	cfg.IdleTimeout = 5 * time.Second
	rs := startServer(t, cfg)
	c := dial(t, rs.srv.Port())
	sendHello(t, c, procHello(1))
	sendSine(t, c, 0, 99)
	c.Close()
	waitFor(t, "processing", func() bool {
		s := counts(rs)
		return s.EOFCloses == 1 && s.Processed == 100 && activeCount(rs) == 0
	})
	status, ct, body := get(t, metricsURL(rs, "/metrics"))
	if status != 200 || ct != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("got %d %q", status, ct)
	}
	m := mustParse(t, body)
	want := map[string]float64{
		`eegpipe_connections_total`:                                              1,
		`eegpipe_closes_total{reason="eof"}`:                                     1,
		`eegpipe_closes_total{reason="truncated"}`:                               0,
		`eegpipe_closes_total{reason="idle"}`:                                    0,
		`eegpipe_closes_total{reason="hello_timeout"}`:                           0,
		`eegpipe_closes_total{reason="conn_error"}`:                              0,
		`eegpipe_closes_total{reason="superseded"}`:                              0,
		`eegpipe_streams{state="live"}`:                                          1,
		`eegpipe_budget_bytes`:                                                   1073741824,
		`eegpipe_budget_bytes_in_use`:                                            293488,
		`eegpipe_active_connections`:                                             0,
		`eegpipe_stream_frames_accepted_total{stream_id="0000000000000001"}`:     100,
		`eegpipe_stream_frames_missing_total{stream_id="0000000000000001"}`:      0,
		`eegpipe_stream_processed_frames_total{stream_id="0000000000000001"}`:    100,
		`eegpipe_stream_processing_gaps_total{stream_id="0000000000000001"}`:     0,
		`eegpipe_stream_processing_overruns_total{stream_id="0000000000000001"}`: 0,
		`eegpipe_stream_features_total{stream_id="0000000000000001"}`:            5,
		`eegpipe_stream_processing_lag_frames{stream_id="0000000000000001"}`:     0,
	}
	for k, v := range want {
		if got, ok := m[k]; !ok || got != v {
			t.Errorf("%s = %v (present %v), want %v", k, got, ok, v)
		}
	}
	for _, fam := range []string{"eegpipe_stream_ingest_latency_seconds", "eegpipe_stream_processing_latency_seconds"} {
		for _, lab := range append(append([]string{}, latencyEdgeLabels...), "+Inf") {
			k := fam + `_bucket{stream_id="0000000000000001",le="` + lab + `"}`
			if _, ok := m[k]; !ok {
				t.Errorf("missing %s", k)
			}
		}
		if got := m[fam+`_count{stream_id="0000000000000001"}`]; got != 100 {
			t.Errorf("%s count = %v", fam, got)
		}
		if got := m[fam+`_bucket{stream_id="0000000000000001",le="1"}`]; got != 100 {
			t.Errorf("%s le=1 = %v", fam, got)
		}
	}
	if m[`eegpipe_stream_processing_latency_seconds_sum{stream_id="0000000000000001"}`] <= 0 {
		t.Error("processing sum not positive")
	}
	if m[`eegpipe_go_goroutines`] <= 0 {
		t.Error("goroutines not positive")
	}
}

func TestMetricsErrorsSorted(t *testing.T) {
	rs := startServer(t, metricsConfig())
	a := dial(t, rs.srv.Port())
	sendHello(t, a, H1)
	b, err := frameBytes(0, now(), 2, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 0xff
	a.Write(b)
	d := dial(t, rs.srv.Port())
	sendFrame(t, d, 0, now(), 2, 4, 0)
	waitClosed(t, a)
	waitClosed(t, d)
	waitFor(t, "two errors", func() bool { return errTotal(rs) == 2 })
	_, _, body := get(t, metricsURL(rs, "/metrics"))
	m := mustParse(t, body)
	if m[`eegpipe_errors_total{type="ChecksumError"}`] != 1 || m[`eegpipe_errors_total{type="MessageOrderError"}`] != 1 {
		t.Errorf("errors: %v", m)
	}
	i := strings.Index(body, `eegpipe_errors_total{type="ChecksumError"}`)
	j := strings.Index(body, `eegpipe_errors_total{type="MessageOrderError"}`)
	if i < 0 || j < 0 || i > j {
		t.Errorf("not sorted: %d %d", i, j)
	}
}

func TestMetricsEvictedStream(t *testing.T) {
	cfg := revivalConfig()
	cfg.MetricsAddr = "127.0.0.1:0"
	rs := startServer(t, cfg)
	port := rs.srv.Port()
	send := func(id uint64, from, to uint64) {
		c := dial(t, port)
		sendHello(t, c, procHello(id))
		sendSine(t, c, from, to)
		c.Close()
	}
	send(1, 0, 9)
	waitFor(t, "A", func() bool { c := counts(rs); return c.Processed == 10 && c.EOFCloses == 1 && activeCount(rs) == 0 })
	send(2, 0, 9)
	waitFor(t, "B", func() bool { c := counts(rs); return c.Processed == 20 && c.EOFCloses == 2 && activeCount(rs) == 0 })
	_, _, body := get(t, metricsURL(rs, "/metrics"))
	m := mustParse(t, body)
	if m[`eegpipe_stream_frames_accepted_total{stream_id="0000000000000001"}`] != 10 ||
		m[`eegpipe_stream_processed_frames_total{stream_id="0000000000000001"}`] != 10 {
		t.Errorf("stream 1 counters wrong")
	}
	for k := range m {
		if strings.Contains(k, `stream_id="0000000000000001"`) &&
			(strings.HasPrefix(k, "eegpipe_stream_ingest_latency_seconds") || strings.HasPrefix(k, "eegpipe_stream_processing_lag_frames")) {
			t.Errorf("unexpected series %s", k)
		}
	}
	if m[`eegpipe_streams{state="evicted"}`] != 1 {
		t.Errorf("evicted = %v", m[`eegpipe_streams{state="evicted"}`])
	}
}

func TestPprof(t *testing.T) {
	rs := startServer(t, metricsConfig())
	status, _, body := get(t, metricsURL(rs, "/debug/pprof/"))
	if status != 200 || !strings.Contains(body, "goroutine") {
		t.Errorf("index: %d", status)
	}
	status, _, _ = get(t, metricsURL(rs, "/debug/pprof/heap?debug=1"))
	if status != 200 {
		t.Errorf("heap: %d", status)
	}
}

func TestMetricsDisabled(t *testing.T) {
	rs := startServer(t, testConfig())
	if rs.srv.MetricsAddr() != "" {
		t.Errorf("MetricsAddr = %q", rs.srv.MetricsAddr())
	}
	_, out := rs.stop()
	first := strings.SplitN(out, "\n", 2)[0]
	if !strings.HasSuffix(first, " metrics=off") {
		t.Errorf("start line %q", first)
	}
}

func TestMetricsAddrInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg := metricsConfig()
	cfg.MetricsAddr = ln.Addr().String()
	srv, err := Listen(cfg)
	if err == nil || srv != nil {
		t.Fatalf("Listen = %v, %v", srv, err)
	}
}

func TestScrapeDuringLoad(t *testing.T) {
	cfg := metricsConfig()
	cfg.IdleTimeout = 5 * time.Second
	cfg.RingSeconds = 5
	rs := startServer(t, cfg)
	var conns []net.Conn
	for k := 0; k < 4; k++ {
		conns = append(conns, dial(t, rs.srv.Port()))
	}
	var mu sync.Mutex
	var errs []error
	record := func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	}
	var writers sync.WaitGroup
	for k := 0; k < 4; k++ {
		writers.Add(1)
		go func(k int) {
			defer writers.Done()
			c := conns[k]
			if err := writeHello(c, procHello(uint64(k+1))); err != nil {
				record(err)
				return
			}
			for q := uint64(0); q < 200; q++ {
				if err := writeFrameData(c, q, now()-20*int64(time.Millisecond), 2, 20, sineFrame(q)); err != nil {
					record(err)
					return
				}
			}
			c.Close()
		}(k)
	}
	stopScrape := make(chan struct{})
	scraped := make(chan struct{})
	go func() {
		defer close(scraped)
		url := metricsURL(rs, "/metrics")
		for {
			select {
			case <-stopScrape:
				return
			default:
			}
			status, _, body, err := fetch(url)
			if err != nil {
				record(err)
				return
			}
			if status != 200 {
				record(fmt.Errorf("status %d", status))
				return
			}
			if _, err := parseExposition(body); err != nil {
				record(err)
				return
			}
		}
	}()
	writers.Wait()
	close(stopScrape)
	<-scraped
	mu.Lock()
	for _, err := range errs {
		t.Error(err)
	}
	mu.Unlock()
	waitFor(t, "processing", func() bool { return counts(rs).Processed == 800 })
}

func TestEscapeLabel(t *testing.T) {
	if got := escapeLabel("a\"b\\c\nd"); got != `a\"b\\c\nd` {
		t.Fatalf("got %q", got)
	}
}
