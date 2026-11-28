# Observability

`eegpipe` serves its operational endpoints on a small HTTP listener, by default
on `127.0.0.1:7701` (localhost only). Change it with `--metrics-addr`, or turn it
off with `--metrics-addr ""`. The server's `start:` line shows the address
(`metrics=127.0.0.1:7701`, or `metrics=off`). A second `eegpipe` on the same
machine needs its own `--port` and `--metrics-addr`.

| Path | What it returns |
|---|---|
| `/metrics` | Prometheus metrics in the text format (version 0.0.4) |
| `/healthz` | `ok` while the service runs |
| `/debug/pprof/` | Go's standard profiling endpoints |

Anyone who can reach this port can read the metrics and profile the process, so
bind it beyond localhost only on a trusted network. An address without a host,
such as `:7701`, listens on every interface.

## Metrics

Metrics are read at scrape time from counters and histograms the pipeline
already keeps. The pipeline does no extra work per frame for them apart from
one addition and one comparison per latency value. A scrape briefly takes the
same locks as the summary, plus each stream's ring read locks to compute its
processing lag. Go runtime figures come from `runtime/metrics`, which does not
pause the program.

Latencies are histograms in seconds with buckets at 0.5, 1, 2, 5, 10, 20, 50,
100, 250, 500 and 1000 ms. They are built from the pipeline's internal 0.1 ms
histogram, so a value within 0.05 ms of a bucket edge may be counted on the
other side of it. Values above 1 s are counted only in the `+Inf` bucket.
Negative latencies (a device clock ahead of the server's) count in the lowest
buckets and lower `_sum`.

**Service**

| Metric | Type | Meaning |
|---|---|---|
| `eegpipe_connections_total` | counter | Accepted TCP connections, including rejected ones |
| `eegpipe_rejected_connections_total` | counter | Connections closed at once because `--max-conns` was reached |
| `eegpipe_accept_errors_total` | counter | Errors from accept |
| `eegpipe_received_bytes_total` | counter | Bytes received from devices |
| `eegpipe_closes_total{reason}` | counter | Connections closed by the server: `eof`, `truncated`, `idle`, `hello_timeout`, `conn_error`, `superseded` |
| `eegpipe_errors_total{type}` | counter | Protocol errors and rejected HELLOs, by type (for example `ChecksumError`) |
| `eegpipe_active_connections` | gauge | Connections being served now |
| `eegpipe_streams{state}` | gauge | Streams known to the service: `live` or `evicted` |
| `eegpipe_budget_bytes` | gauge | The memory budget (`--ring-budget-mb`) |
| `eegpipe_budget_bytes_in_use` | gauge | Memory charged to the budget now |

**Per stream** (label `stream_id`, 16 lowercase hex digits)

| Metric | Type | Meaning |
|---|---|---|
| `eegpipe_stream_frames_accepted_total` | counter | Frames accepted |
| `eegpipe_stream_frames_missing_total` | counter | Frames missing (sequence gaps) |
| `eegpipe_stream_frames_duplicate_total` | counter | Duplicate frames discarded |
| `eegpipe_stream_frames_stale_total` | counter | Stale frames discarded |
| `eegpipe_stream_processed_frames_total` | counter | Frames processed |
| `eegpipe_stream_processing_gaps_total` | counter | Gaps that reset the filters |
| `eegpipe_stream_processing_overruns_total` | counter | Times processing fell behind and skipped ahead |
| `eegpipe_stream_features_total` | counter | Band-power vectors written |
| `eegpipe_stream_processing_lag_frames` | gauge | Frames ingested but not yet processed |
| `eegpipe_stream_ingest_latency_seconds` | histogram | Frame end (device timestamp plus frame duration) to ingest receipt |
| `eegpipe_stream_processing_latency_seconds` | histogram | Ingest receipt to processed output written |

The processing series exist only for streams the processing stage supports
([PROCESSING.md](PROCESSING.md)). An evicted stream keeps its counters, but its
ingest latency histogram and processing lag are dropped until it comes back.

**Go runtime**

| Metric | Type | Meaning |
|---|---|---|
| `eegpipe_go_goroutines` | gauge | Goroutines |
| `eegpipe_go_heap_object_bytes` | gauge | Heap memory occupied by objects |
| `eegpipe_go_gc_cycles_total` | counter | Completed GC cycles |
| `eegpipe_go_gc_pause_seconds_total` | counter | Estimated total GC stop-the-world pause time |
| `eegpipe_go_gc_pause_max_seconds` | gauge | Upper edge of the largest GC pause bucket observed |

For example, each stream's processing p99 over the last minute, as a Prometheus
query:

```text
histogram_quantile(0.99, rate(eegpipe_stream_processing_latency_seconds_bucket[1m]))
```

## Profiling

The standard Go profiles are served under `/debug/pprof/`. With a stream
running, a 10-second CPU profile and the memory in use:

```bash
go tool pprof -top 'http://127.0.0.1:7701/debug/pprof/profile?seconds=10'
go tool pprof -top 'http://127.0.0.1:7701/debug/pprof/heap'
```

Mutex and block profiles are empty unless the server was started with
`--profile-contention`, which adds overhead.

## Benchmarks

`go/cmd/eegload` sends synthetic streams (up to 64 streams of up to 4,096
channels at up to 100 kHz) at real-time pace, and `eegpipe.bench` runs and
records benchmarks with it, from the repository root:

| Command | What it does |
|---|---|
| `.venv/bin/python -m eegpipe.bench check` | One full-scale stream; fails if processing p99 reaches 20 ms, a frame is lost, missing, unprocessed or overrun, or more than 1 % of frames are sent late |
| `.venv/bin/python -m eegpipe.bench matrix` | 1, 2 and 4 full-scale streams at `GOMAXPROCS` 2, 4 and all cores |
| `.venv/bin/python -m eegpipe.bench overhead` | Whether scraping `/metrics` once a second changes latency |
| `.venv/bin/python -m eegpipe.bench profile` | CPU, heap, mutex and block profiles at one and two full-scale streams |

Results are in [BENCHMARKS.md](BENCHMARKS.md), and what the profiles show is in
[PERFORMANCE.md](PERFORMANCE.md).
