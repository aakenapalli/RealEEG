# Benchmarks

Measured with `.venv/bin/python -m eegpipe.bench matrix --write-doc`. Each run sends full-scale
streams (1,024 channels at 30 kHz, 123 MB/s each) for 10 s from `eegload` to one `eegpipe`
process with `GOMAXPROCS` set as shown (a thread limit, not pinned cores), while `/metrics` is
scraped once a second. `eegload` runs on the same machine.

**Machine:** Apple M4, 10 cores (4 performance, 6 efficiency), 16 GB, macOS 27.0.1, go1.27.3 darwin/arm64.

| Streams | GOMAXPROCS | MB/s | Lost | Overruns | Late % | Ingest p99 ms | Proc p50 ms | Proc p99 ms | Proc max ms | CPU s | Load CPU s | Peak RSS MB | GC cycles | GC pause max ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 2 | 122.9 | 0 | 0 | 0.0 | 2.3 | 5.5 | 13.7 | 14.1 | 5.8 | 0.6 | 272 | 2 | 0.0 |
| 1 | 4 | 122.9 | 0 | 0 | 0.0 | 2.8 | 4.5 | 10.1 | 10.4 | 7.8 | 0.7 | 274 | 2 | 0.0 |
| 1 | 10 | 122.8 | 0 | 0 | 0.0 | 4.1 | 3.4 | 7.7 | 10.9 | 8.3 | 1.3 | 279 | 2 | 0.0 |
| 2 | 2 | 245.7 | 0 | 0 | 0.0 | 14.7 | 7.2 | 25.1 | 55.4 | 8.4 | 0.8 | 529 | 3 | 0.0 |
| 2 | 4 | 245.7 | 0 | 0 | 0.0 | 4.3 | 4.9 | 13.7 | 15.6 | 10.8 | 1.0 | 529 | 3 | 0.0 |
| 2 | 10 | 245.7 | 0 | 0 | 0.0 | 5.4 | 3.7 | 9.0 | 10.9 | 13.7 | 1.4 | 539 | 3 | 0.1 |
| 4 | 2 | 491.4 | 0 | 0 | 0.1 | 50.3 | 6.7 | 65.5 | 113.3 | 15.3 | 2.1 | 1040 | 4 | 0.1 |
| 4 | 4 | 491.4 | 0 | 0 | 0.0 | 6.7 | 7.0 | 20.3 | 35.3 | 17.3 | 2.2 | 1048 | 4 | 0.0 |
| 4 | 10 | 491.4 | 0 | 0 | 0.0 | 4.2 | 4.9 | 14.0 | 23.9 | 24.2 | 2.4 | 1060 | 4 | 0.2 |

- **Lost** is frames sent by `eegload` minus frames accepted. `eegload` writes on blocking sockets, so a server that falls behind shows as **Late %** (sends starting more than 20 ms after their deadline), not as loss. **Overruns** counts times processing fell behind ([PROCESSING.md](PROCESSING.md)).
- **Ingest p99** is the worst stream's frame-end-to-ingest latency; **Proc p99** is ingest-to-processed latency over all streams; **Proc p50** and **Proc max** are the worst stream's.
- **CPU s** and **Load CPU s** are user plus system time of `eegpipe` and of `eegload` for the whole run.
- Results at low `GOMAXPROCS` vary between runs, because the scheduler may place the threads on performance or efficiency cores.
- The real-time budget is one 20 ms frame. `.venv/bin/python -m eegpipe.bench check` fails if, for one stream at full `GOMAXPROCS`, processing p99 reaches it, a frame is lost, missing, unprocessed or overrun, or more than 1 % of frames are sent late.
