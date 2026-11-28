# Benchmarks

Measured with `.venv/bin/python -m eegpipe.bench matrix --write-doc`. Each run sends full-scale
streams (1,024 channels at 30 kHz, 123 MB/s each) for 10 s from `eegload` to one `eegpipe`
process with `GOMAXPROCS` set as shown (a thread limit, not pinned cores), while `/metrics` is
scraped once a second. `eegload` runs on the same machine.

**Machine:** Apple M4, 10 cores (4 performance, 6 efficiency), 16 GB, macOS 27.0.1, go1.27.3 darwin/arm64.

| Streams | GOMAXPROCS | MB/s | Lost | Overruns | Late % | Ingest p99 ms | Proc p50 ms | Proc p99 ms | Proc max ms | CPU s | Load CPU s | Peak RSS MB | GC cycles | GC pause max ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 2 | 122.9 | 0 | 0 | 0.0 | 2.2 | 5.0 | 12.9 | 13.3 | 5.2 | 0.5 | 300 | 2 | 0.0 |
| 1 | 4 | 122.9 | 0 | 0 | 0.0 | 2.4 | 4.3 | 9.5 | 9.8 | 7.4 | 0.6 | 330 | 2 | 0.0 |
| 1 | 10 | 122.8 | 0 | 0 | 0.0 | 3.8 | 3.1 | 6.8 | 10.8 | 7.9 | 0.9 | 419 | 2 | 0.0 |
| 2 | 2 | 245.7 | 0 | 0 | 0.0 | 3.3 | 7.0 | 18.4 | 19.0 | 8.2 | 0.8 | 585 | 3 | 0.0 |
| 2 | 4 | 245.7 | 0 | 0 | 0.0 | 3.4 | 4.8 | 12.6 | 13.0 | 10.9 | 0.9 | 644 | 3 | 0.0 |
| 2 | 10 | 245.7 | 0 | 0 | 0.0 | 4.3 | 3.7 | 8.5 | 9.5 | 14.9 | 1.3 | 821 | 3 | 0.0 |
| 4 | 2 | 491.4 | 0 | 0 | 0.0 | 18.5 | 6.0 | 28.1 | 31.5 | 14.2 | 1.9 | 1156 | 4 | 0.0 |
| 4 | 4 | 491.4 | 0 | 0 | 0.0 | 3.5 | 7.0 | 18.2 | 18.4 | 16.9 | 2.0 | 1272 | 4 | 0.1 |
| 4 | 10 | 491.4 | 0 | 0 | 0.0 | 3.9 | 4.6 | 11.8 | 12.2 | 24.7 | 2.3 | 1623 | 4 | 0.1 |

- **Lost** is frames sent by `eegload` minus frames accepted. `eegload` writes on blocking sockets, so a server that falls behind shows as **Late %** (sends starting more than 20 ms after their deadline), not as loss. **Overruns** counts times processing fell behind ([PROCESSING.md](PROCESSING.md)).
- **Ingest p99** is the worst stream's frame-end-to-ingest latency; **Proc p99** is ingest-to-processed latency over all streams; **Proc p50** and **Proc max** are the worst stream's.
- **CPU s** and **Load CPU s** are user plus system time of `eegpipe` and of `eegload` for the whole run.
- Results at low `GOMAXPROCS` vary between runs, because the scheduler may place the threads on performance or efficiency cores.
- The real-time budget is one 20 ms frame. `.venv/bin/python -m eegpipe.bench check` fails if, for one stream at full `GOMAXPROCS`, processing p99 reaches it, a frame is lost, missing, unprocessed or overrun, or more than 1 % of frames are sent late.
