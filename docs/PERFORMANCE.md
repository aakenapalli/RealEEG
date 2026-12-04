# Performance

What the profiles say about `eegpipe` at full scale (1,024 channels at 30 kHz),
measured on Apple M4, 10 cores (4 performance, 6 efficiency), 16 GB, macOS 27.0.1, go1.27.3 darwin/arm64.
Profiles were taken with `.venv/bin/python -m eegpipe.bench profile`: 5 s CPU
profiles during 10 s runs of one and two full-scale streams, with
`--profile-contention` and without scraping `/metrics`. The sections up to Recommendations describe the code before Plan 07; the
recommendations at the end are candidates for a later plan.

## Where the CPU goes

One stream: Duration: 5.13s, Total samples = 3.23s (62.96%).

```text
File: eegpipe
Type: cpu
Time: 2026-11-27 20:09:08 EST
Duration: 5.13s, Total samples = 3.23s (62.96%)
Showing nodes accounting for 3.21s, 99.38% of 3.23s total
Dropped 14 nodes (cum <= 0.02s)
Showing top 30 nodes out of 67
      flat  flat%   sum%        cum   cum%
     0.66s 20.43% 20.43%      0.66s 20.43%  runtime.madvise
     0.62s 19.20% 39.63%      0.62s 19.20%  runtime.pthread_cond_wait
     0.51s 15.79% 55.42%      0.51s 15.79%  runtime.pthread_cond_signal
     0.40s 12.38% 67.80%      0.40s 12.38%  github.com/aakenapalli/RealEEG/go/internal/dsp.(*Cascade).Run
     0.29s  8.98% 76.78%      0.30s  9.29%  github.com/aakenapalli/RealEEG/go/internal/protocol.Frame.DecodeSamples
     0.24s  7.43% 84.21%      0.24s  7.43%  syscall.rawsyscalln
     0.18s  5.57% 89.78%      0.18s  5.57%  runtime.memclrNoHeapPointers
     0.14s  4.33% 94.12%      0.14s  4.33%  github.com/aakenapalli/RealEEG/go/internal/dsp.(*BandPower).Compute
     0.05s  1.55% 95.67%      0.05s  1.55%  runtime.kevent
     0.04s  1.24% 96.90%      0.78s 24.15%  github.com/aakenapalli/RealEEG/go/internal/dsp.(*Processor).Channels
```

```text
File: eegpipe
Type: cpu
Time: 2026-11-27 20:09:08 EST
Duration: 5.13s, Total samples = 3.23s (62.96%)
Showing nodes accounting for 3.19s, 98.76% of 3.23s total
Dropped 14 nodes (cum <= 0.02s)
Showing top 60 nodes out of 67
      flat  flat%   sum%        cum   cum%
         0     0%     0%      1.19s 36.84%  runtime.systemstack
     0.04s  1.24%  1.24%      0.78s 24.15%  github.com/aakenapalli/RealEEG/go/internal/dsp.(*Processor).Channels
         0     0%  1.24%      0.78s 24.15%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).handleFrame.func1
         0     0%  1.24%      0.72s 22.29%  runtime.findRunnable
         0     0%  1.24%      0.72s 22.29%  runtime.mcall
         0     0%  1.24%      0.72s 22.29%  runtime.schedule
         0     0%  1.24%      0.68s 21.05%  runtime.(*mheap).alloc.func1
         0     0%  1.24%      0.68s 21.05%  runtime.(*mheap).allocSpan
         0     0%  1.24%      0.66s 20.43%  runtime.goexit0
     0.66s 20.43% 21.67%      0.66s 20.43%  runtime.madvise
         0     0% 21.67%      0.66s 20.43%  runtime.sysUsed (inline)
         0     0% 21.67%      0.66s 20.43%  runtime.sysUsedOS (inline)
         0     0% 21.67%      0.63s 19.50%  runtime.stopm
         0     0% 21.67%      0.62s 19.20%  runtime.mPark (inline)
         0     0% 21.67%      0.62s 19.20%  runtime.notesleep
```

Two streams: Duration: 5.13s, Total samples = 6.39s (124.64%).

```text
File: eegpipe
Type: cpu
Time: 2026-11-27 20:09:21 EST
Duration: 5.13s, Total samples = 6.39s (124.64%)
Showing nodes accounting for 6.29s, 98.44% of 6.39s total
Dropped 28 nodes (cum <= 0.03s)
Showing top 30 nodes out of 57
      flat  flat%   sum%        cum   cum%
     2.61s 40.85% 40.85%      2.61s 40.85%  runtime.madvise
     0.77s 12.05% 52.90%      0.77s 12.05%  runtime.pthread_cond_wait
     0.73s 11.42% 64.32%      0.73s 11.42%  github.com/aakenapalli/RealEEG/go/internal/dsp.(*Cascade).Run
     0.71s 11.11% 75.43%      0.71s 11.11%  runtime.memclrNoHeapPointers
     0.41s  6.42% 81.85%      0.41s  6.42%  runtime.pthread_cond_signal
     0.32s  5.01% 86.85%      0.32s  5.01%  syscall.rawsyscalln
     0.22s  3.44% 90.30%      0.24s  3.76%  github.com/aakenapalli/RealEEG/go/internal/protocol.Frame.DecodeSamples
     0.17s  2.66% 92.96%      0.17s  2.66%  github.com/aakenapalli/RealEEG/go/internal/dsp.(*BandPower).Compute
     0.16s  2.50% 95.46%      1.81s 28.33%  github.com/aakenapalli/RealEEG/go/internal/dsp.(*Processor).Channels
     0.15s  2.35% 97.81%      0.15s  2.35%  runtime.kevent
```

Shares are given as flat % (from the `-top` lists) and cumulative % (from the `-cum` lists), one stream then two streams. Filtering (`dsp.(*Cascade).Run`) is 12.38 % flat and 12.38 % cumulative at one stream, and 11.42 % flat and 11.42 % cumulative at two. Band power (`dsp.(*BandPower).Compute`) is 4.33 % and 4.33 % at one stream, and 2.66 % and 2.66 % at two. Sample decoding (`protocol.Frame.DecodeSamples`) is 8.98 % flat and 9.29 % cumulative at one stream, and 3.44 % flat and 3.76 % cumulative at two. Ring copies: `ring.(*Ring).WriteStamped` is 0 % flat and 9.29 % cumulative at one stream, and 0 % flat and 4.07 % cumulative at two; `ring.(*Ring).ReadStamped` is not listed in either `-cum` list (below 0.62 % cumulative at one stream, below 0.63 % at two) or either `-top` list (below 0 % flat). Socket reads: `internal/poll.(*FD).Read` is 0 % flat and 7.12 % cumulative at one stream and 0 % flat and 5.16 % cumulative at two, and `syscall.read` is 7.12 % cumulative at one stream and 5.01 % at two (below 0 % flat in both). CRC: `hash/crc32.ieeeUpdate` is 0.62 % flat and 0.62 % cumulative at one stream, and the `hash/crc32` functions are not listed at two streams (below 0 % flat, below 0.63 % cumulative). GC: `runtime.gcBgMarkWorker` and the other `runtime.gc*` functions are not listed in any of the four lists (below 0.62 % cumulative at one stream, below 0.63 % at two, below 0 % flat). The largest single entries are not in the pipeline's own code: `runtime.madvise` is 20.43 % flat at one stream and 40.85 % at two, reached through `runtime.(*mheap).allocSpan` (21.05 % and 41.63 % cumulative) and `runtime.makeslice` (6.19 % and 11.74 % cumulative), and `runtime.pthread_cond_wait` (19.20 % and 12.05 % flat) and `runtime.pthread_cond_signal` (15.79 % and 6.42 % flat) are the scheduler parking and waking threads.

## The ring lock (D-048)

```text
File: eegpipe
Type: delay
Time: 2026-11-27 20:09:13 EST
Showing nodes accounting for 0, 0% of 0 total
      flat  flat%   sum%        cum   cum%


File: eegpipe
Type: delay
Time: 2026-11-27 20:09:27 EST
Showing nodes accounting for 946.44us, 100% of 946.44us total
Dropped 4 nodes (cum <= 4.73us)
Showing top 30 nodes out of 43
      flat  flat%   sum%        cum   cum%
  946.44us   100%   100%   946.44us   100%  runtime.unlock (inline)
         0     0%   100%     8.12us  0.86%  encoding/json.Unmarshal (inline)
         0     0%   100%     8.12us  0.86%  encoding/json/v2.Unmarshal
         0     0%   100%     8.12us  0.86%  encoding/json/v2.makeSliceArshaler.func3
         0     0%   100%     8.12us  0.86%  encoding/json/v2.unmarshalDecode
         0     0%   100%    33.96us  3.59%  github.com/aakenapalli/RealEEG/go/internal/dsp.NewProcessor
         0     0%   100%     8.12us  0.86%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*Server).serve
         0     0%   100%    33.96us  3.59%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).process
         0     0%   100%     8.12us  0.86%  github.com/aakenapalli/RealEEG/go/internal/protocol.DecodeMessage
         0     0%   100%     8.12us  0.86%  github.com/aakenapalli/RealEEG/go/internal/protocol.decodeHelloBody
```

```text
File: eegpipe
Type: delay
Time: 2026-11-27 20:09:13 EST
Showing nodes accounting for 19.09s, 100% of 19.09s total
      flat  flat%   sum%        cum   cum%
    18.39s 96.31% 96.31%     18.39s 96.31%  runtime.selectgo
     0.57s  3.00% 99.32%      0.57s  3.00%  sync.(*WaitGroup).Wait
     0.13s  0.68%   100%      0.13s  0.68%  runtime.chanrecv1
         0     0%   100%         7s 36.66%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*Server).Run
         0     0%   100%      6.96s 36.45%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).ensure.gowrap1
         0     0%   100%      0.57s  3.00%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).handleFrame
         0     0%   100%      6.96s 36.45%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).process
         0     0%   100%      6.39s 33.45%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).process.func3
         0     0%   100%         7s 36.66%  main.main
         0     0%   100%         7s 36.66%  main.run

File: eegpipe
Type: delay
Time: 2026-11-27 20:09:27 EST
Showing nodes accounting for 26.10s, 99.52% of 26.23s total
Dropped 2 nodes (cum <= 0.13s)
      flat  flat%   sum%        cum   cum%
    24.52s 93.51% 93.51%     24.52s 93.51%  runtime.selectgo
     1.58s  6.01% 99.52%      1.58s  6.01%  sync.(*WaitGroup).Wait
         0     0% 99.52%         7s 26.69%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*Server).Run
         0     0% 99.52%     14.10s 53.76%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).ensure.gowrap1
         0     0% 99.52%      1.58s  6.01%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).handleFrame
         0     0% 99.52%     14.10s 53.76%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).process
         0     0% 99.52%     12.52s 47.75%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*procStage).process.func3
         0     0% 99.52%         7s 26.69%  main.main
         0     0% 99.52%         7s 26.69%  main.run
         0     0% 99.52%      5.13s 19.55%  net/http.(*ServeMux).ServeHTTP
```

At one stream no contention was recorded (the mutex profile has no entries), and at two streams the whole mutex profile is 946.44us, all in `runtime.unlock (inline)` with no ring or stream lock among the entries; the block profiles total 19.09s and 26.23s, almost all in `runtime.selectgo` (96.31 % and 93.51 % flat), which is goroutines waiting for work rather than waiting for a lock. Copying a 2.4 MB frame under the ring lock therefore does not show up as contention in these runs, and `ring.(*Ring).WriteStamped` is 9.29 % and 4.07 % cumulative of the CPU.

## Sample decoding (D-052)

`protocol.Frame.DecodeSamples` is 9.29 % cumulative at one stream and 3.76 % at two. `BenchmarkFramePath` (decode, `DecodeSamples` and the ring write) takes 534589 ns/op, and `BenchmarkDecodeMessage` (CRC and parsing only) runs at 11686.77 MB/s. Replacing the decode loop could save at most 9.29 % of the CPU samples at one stream and at most 3.76 % at two, which is a small share, so it is not worth doing on these numbers alone.

## Garbage collection

From `docs/BENCHMARKS.md` at full `GOMAXPROCS` (10): one stream had 2 GC cycles and a longest pause of 0.0 ms, two streams had 3 cycles and 0.0 ms, and four streams had 4 cycles and 0.1 ms.

```text
File: eegpipe
Type: inuse_space
Time: 2026-11-27 20:09:13 EST
Showing nodes accounting for 2797.55kB, 100% of 2797.55kB total
      flat  flat%   sum%        cum   cum%
 1025.05kB 36.64% 36.64%  1025.05kB 36.64%  runtime.mallocgc
  655.29kB 23.42% 60.06%  1176.34kB 42.05%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*Server).serve
  596.16kB 21.31% 81.37%   596.16kB 21.31%  github.com/aakenapalli/RealEEG/go/internal/ingest.newProcStage (inline)
  521.05kB 18.63%   100%   521.05kB 18.63%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*Registry).Attach
         0     0%   100%   521.05kB 18.63%  github.com/aakenapalli/RealEEG/go/internal/ingest.(*Server).serve.func3 (inline)
         0     0%   100%   596.16kB 21.31%  github.com/aakenapalli/RealEEG/go/internal/ingest.Listen
         0     0%   100%   596.16kB 21.31%  main.main
         0     0%   100%   596.16kB 21.31%  main.run
         0     0%   100%   512.05kB 18.30%  runtime.(*scavengerState).init
         0     0%   100%      513kB 18.34%  runtime.allocm
```

GC is not visible in the CPU profiles (no `runtime.gc*` function is listed, below 0.62 % cumulative at one stream and below 0.63 % at two) and the longest pause is at most 0.1 ms, so GC is not a cost here; the memory-allocation cost that does show up is the `runtime.madvise` and `runtime.makeslice` path in the CPU profiles above, not collection.

## Processing latency under load

Proc p99 from `docs/BENCHMARKS.md` in ms, by streams and `GOMAXPROCS`: 1 stream: 12.9 (2), 9.5 (4), 6.8 (10); 2 streams: 18.4 (2), 12.6 (4), 8.5 (10); 4 streams: 28.1 (2), 18.2 (4), 11.8 (10). `BenchmarkProcessorFeatureFrame` takes 14981719 ns/op and `BenchmarkProcessorFullScale` takes 5741672 ns/op. Only one row is at or above 20 ms: 4 streams at `GOMAXPROCS` 2 (28.1 ms); the rows for 2 streams at 2 (18.4) and 4 streams at 4 (18.2) come close. Proc p99 falls as `GOMAXPROCS` rises in every group, which fits the work being CPU-bound: four streams on two threads leave little headroom, and a frame that completes a feature costs more than twice the average frame (14981719 ns/op against 5741672 ns/op), so those frames are the ones that arrive late when the threads are busy. No row had an overrun or a lost frame.

## Recommendations

1. Find and remove the per-frame allocation that reaches `runtime.makeslice` (6.19 % and 11.74 % cumulative) and `runtime.madvise` (20.43 % and 40.85 % flat, via `runtime.(*mheap).allocSpan` at 21.05 % and 41.63 % cumulative). The files here do not name the allocating call site (the heap profile shows memory in use, not allocations); the `allocs` profile would. Expected effect: at most the 41.63 % cumulative share at two streams, and lower processing p99 at low `GOMAXPROCS`. It changes no public behaviour.
2. Reduce the scheduler traffic of the per-frame fan-out in `handleFrame` (`runtime.pthread_cond_signal` 15.79 % and 6.42 % flat, `runtime.pthread_cond_wait` 19.20 % and 12.05 % flat, and the 4 streams at `GOMAXPROCS` 2 row at 28.1 ms). Expected effect: at most those shares, probably much less because much of `pthread_cond_wait` is idle threads. It changes no public behaviour.
3. Speed up the filter cascade (`dsp.(*Cascade).Run`, 12.38 % and 11.42 % flat, and `BenchmarkProcessorFeatureFrame` at 14981719 ns/op). Expected effect: at most 12.38 % of the CPU at one stream, and a shorter worst frame. Results may differ in the last bits if the arithmetic order changes, which is a public behaviour change for the output values.
4. Replace the sample-decode loop (`protocol.Frame.DecodeSamples`, 9.29 % and 3.76 % cumulative; `BenchmarkFramePath` 534589 ns/op). Expected effect: at most 9.29 % at one stream. It changes no public behaviour. This is the weakest of the four.

The ring lock (no contention recorded at one stream, 946.44us at two) and GC (longest pause 0.1 ms) are not supported by these numbers as targets. No change has been made.

## After Plan 07: reusable scratch buffers

Plan 07 made `Processor.ChannelsScratch` reuse its working buffers instead of
allocating two slices on every call. Each stream keeps one set of buffers per
channel-group goroutine, and both frame benchmarks now report 0 B/op and
0 allocs/op. The arithmetic is unchanged: the golden-file tests pass unchanged,
and tests show the scratch-reusing path matches the original output bit for
bit. A second change, a pool of long-lived workers replacing the per-frame
goroutines, was tried and removed: it brought no measurable benefit, and added
about 11 % of CPU samples in `runtime.usleep` (idle threads spinning).

Profiles use the same method as above (5 s CPU profiles during 10 s runs, no
scraping):

| Two full-scale streams, `GOMAXPROCS` 10 | Plan 06 | Plan 07 |
|---|---|---|
| `runtime.madvise` flat | 40.85 % | 0.80 % |
| `runtime.(*mheap).allocSpan` cum | 41.63 % | 0.80 % |
| `runtime.makeslice` cum | 11.74 % | not listed (below 0.60 %, the `Dropped` bound) |
| `dsp.(*Cascade).Run` flat | 0.73s (11.42 %) | 2.15s (42.91 %) |
| Total CPU samples in the 5 s profile | 6.39s | 5.01s |

The matrix (`docs/BENCHMARKS.md`), compared with a matrix run on the unchanged
code in the same session:

| `GOMAXPROCS` 10 | CPU s before | CPU s after | Proc p99 ms before | Proc p99 ms after | Peak RSS MB before | Peak RSS MB after |
|---|---|---|---|---|---|---|
| 1 stream | 8.4 | 8.3 | 7.1 | 7.7 | 420 | 279 |
| 2 streams | 14.6 | 13.7 | 9.3 | 9.0 | 660 | 539 |
| 4 streams | 24.6 | 24.2 | 12.9 | 14.0 | 1335 | 1060 |

What this shows:

- **Peak memory fell by 18 to 34 %**, because frames no longer allocate fresh
  buffers that the heap then has to hold.
- **Total CPU time did not fall.** The 2-stream run is 6 % lower, within the
  run-to-run variation seen elsewhere in these benchmarks. The plan's goal of
  20 % less CPU was not met.
- **The profiles and the totals disagree.** The allocator entries vanished from
  the profile and its total samples fell by 22 %, yet the process's CPU time
  (from `/usr/bin/time`) is unchanged, and `dsp.(*Cascade).Run`, whose code did
  not change, now takes three times the profile samples. On macOS, CPU profile
  samples appear not to be a reliable measure of where absolute CPU time goes;
  the 40 % "allocator cost" may have been partly misattributed. An execution
  trace, or profiling on Linux, is needed before any further CPU optimization.
- Results at `GOMAXPROCS` 2 and 4 are noisy in this run (for example 65.5 ms
  proc p99 for 4 streams at 2, against 28.1 ms in the Plan 06 run), as noted in
  `docs/BENCHMARKS.md`.

No further change has been made.

## Where the CPU actually goes

To explain why total CPU did not fall, three measurements were taken after Plan 07
(two full-scale streams unless stated; 10 s runs; no scraping).

**1. The processing work itself.** `BenchmarkProcessorFullScale` takes about 6.0 ms of
one core per full-scale frame, or about 3 s per stream for a 10 s run, plus about 0.3 s
for ingest (`BenchmarkFramePath`). With `GOMAXPROCS` 1, which processes every frame
inline on one thread, the server used 4.3 s for one stream and 6.8 s for two: close to
that estimate.

**2. Threads.** The same load with more threads:

| `GOMAXPROCS` | 1 | 2 | 4 | 6 | 8 | 10 |
|---|---|---|---|---|---|---|
| 1 stream, CPU s | 4.3 | 5.8 | 7.8 | 8.2 | 8.3 | 8.4 |
| 1 stream, proc p99 ms | 19.3 | 14.0 | 9.8 | 8.0 | 6.8 | 8.4 |
| 2 streams, CPU s | 6.8 | 8.4 | 11.3 | 13.2 | 13.7 | 14.0 |
| 2 streams, proc p99 ms | 30.1 | 18.6 | 13.0 | 11.1 | 9.5 | 17.7 |

Spreading a frame across threads roughly halves its latency, and roughly doubles the
CPU it costs.

**3. What the extra CPU is.** An experimental build (not committed) that set the number
of channel groups per frame, at `GOMAXPROCS` 10:

| Groups per frame | inline | 2 | 5 | 10 | 40 (current) |
|---|---|---|---|---|---|
| 2 streams, CPU s | 8.5 | 10.7 | 13.4 | 14.0 | 14.3 |
| 2 streams, proc p99 ms | 57.8 | 13.2 | 11.9 | 9.9 | 9.5 |
| 4 streams, CPU s | 17.0 | 20.3 | 23.1 | 23.0 | 23.8 |
| 4 streams, proc p99 ms | 18.4 | 45.5 | 13.1 | 18.7 | 13.3 |

And `BenchmarkProcessorFullScale` run as N single-threaded copies at once took 6.0 ms
per frame for one copy, 6.6 ms for four, 7.7 ms for six and about 9.3 ms for ten.

Together these say:

- **The goroutine count is not the cost.** 10 and 40 groups per frame differ by
  0.3 s; what matters is how many threads are busy at once.
- **About 1.7 s is the Go runtime with 10 threads and no fan-out** (8.5 s inline at
  `GOMAXPROCS` 10 against 6.8 s at 1): idle threads woken by network and timer events.
- **The rest is parallel execution on this machine.** Once more than four threads
  work, the same code runs up to about 55 % slower per frame (6.0 ms to 9.3 ms in the
  concurrent-copies test), consistent with work spilling onto the M4's six efficiency
  cores and onto shared memory bandwidth. The remainder is the scheduler parking and
  waking threads between frames.
- **This explains the profile disagreement.** `dsp.(*Cascade).Run` takes more CPU
  time when it runs on slower cores, and on macOS the CPU profiler appears to charge
  samples to idle threads as well (`pthread_cond_wait`), so profile shares here show where
  time is sampled, not reliably where work could be saved.
- **There is a direct CPU-for-latency trade-off.** Two groups per frame at two streams
  used 10.7 s (24 % less than today's 14.0 s) with p99 13.2 ms, inside the 20 ms
  budget; but at four streams two groups gave 45.5 ms. The right number of groups
  depends on how many streams share the machine.

**Candidate change (not made):** choose the number of channel groups per frame from the
load, for example about `GOMAXPROCS` divided by the number of active streams, with a
floor of 1, instead of a fixed `4 × GOMAXPROCS`. It would need its own plan, measured
against both CPU and p99 at 1, 2 and 4 streams.
