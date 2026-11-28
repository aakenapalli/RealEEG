import copy

import pytest

from eegpipe.bench import (
    check, machine, overhead_verdict, parse_kv, parse_load_output, parse_metrics,
    parse_server_output, parse_time_l, render_doc, summarize,
)

SERVER_OUT = """start: listen=127.0.0.1:7700 max_conns=16 ring_seconds=2 ring_budget_mb=1024 hello_timeout_s=5 idle_timeout_s=5 mains_hz=60 metrics=127.0.0.1:7701
summary: connections=2 rejected_conns=0 accepted=1000 missing=0 dup=0 stale=0 eof_closes=2 truncated=0 idle_closes=0 hello_timeouts=0 conn_errors=0 accept_errors=0 superseded=0 errors=none streams=2 evicted=0 bytes=2457654792 elapsed_s=12.602 MB/s=195.02 processed=1000 gaps=0 overruns=0 proc_p99_ms=22.8 proc_max_ms=43.5
stream: id=00000000000000c1 device=eegload channels=1024 rate_hz=30000 samples_per_frame=600 initial_seq=0 last_seq=499 accepted=500 missing=0 dup=0 stale=0 ring_frames=100 state=live drift_ppm=55.6 lat_p50_ms=4.0 lat_p99_ms=19.8 lat_max_ms=30.6
proc: id=00000000000000c1 decim=120 out_rate_hz=250 frames=500 gaps=0 overruns=0 features=37 lat_p50_ms=4.2 lat_p99_ms=21.2 lat_max_ms=35.9 bp_delta=0.004 bp_theta=0.007 bp_alpha=200.5 bp_beta=49 bp_gamma=0.5
stream: id=00000000000000c2 device=eegload channels=1024 rate_hz=30000 samples_per_frame=600 initial_seq=0 last_seq=499 accepted=500 missing=0 dup=0 stale=0 ring_frames=100 state=live drift_ppm=4.9 lat_p50_ms=4.1 lat_p99_ms=13.8 lat_max_ms=28.6
proc: id=00000000000000c2 decim=120 out_rate_hz=250 frames=500 gaps=0 overruns=0 features=37 lat_p50_ms=4.1 lat_p99_ms=28.0 lat_max_ms=43.5 bp_delta=0.004 bp_theta=0.007 bp_alpha=200.5 bp_beta=49 bp_gamma=0.5
        12.71 real        11.44 user         1.46 sys
           617201664  maximum resident set size
"""
LOAD_OUT = """summary: stream_id=00000000000000c1 frames=500 sent=500 late=2 max_late_ms=31.0 bytes=1228827396 elapsed_s=10.003 MB/s=122.85
summary: stream_id=00000000000000c2 frames=500 sent=500 late=1 max_late_ms=25.5 bytes=1228827396 elapsed_s=10.004 MB/s=122.83
total: streams=2 frames=1000 sent=1000 late=3 bytes=2457654792 elapsed_s=10.004 MB/s=245.67
"""
LOAD_TIME = """        10.31 real         1.52 user         0.88 sys
            40763392  maximum resident set size
"""
METRICS = """# HELP eegpipe_go_gc_cycles_total Completed GC cycles.
# TYPE eegpipe_go_gc_cycles_total counter
eegpipe_go_gc_cycles_total 12
eegpipe_go_gc_pause_seconds_total 0.0042
eegpipe_go_gc_pause_max_seconds 0.0011
eegpipe_stream_ingest_latency_seconds_bucket{stream_id="00000000000000c1",le="+Inf"} 500
"""

RESULT = summarize(parse_server_output(SERVER_OUT), parse_time_l(SERVER_OUT), parse_load_output(LOAD_OUT),
                   parse_time_l(LOAD_TIME), parse_metrics(METRICS), 0, 2, 10, True)


def with_(**kw):
    r = copy.deepcopy(RESULT)
    r.update(kw)
    return r


def test_parse_kv():
    assert parse_kv("summary: a=1 b=x=y c") == {"a": "1", "b": "x=y"}


def test_parse_server_output():
    out = parse_server_output(SERVER_OUT)
    assert out["summary"]["accepted"] == "1000"
    assert len(out["streams"]) == 2
    assert len(out["procs"]) == 2
    assert out["procs"][1]["lat_max_ms"] == "43.5"


def test_parse_time_l():
    assert parse_time_l(SERVER_OUT) == {"real": 12.71, "user": 11.44, "sys": 1.46, "maxrss": 617201664}


def test_parse_time_l_missing():
    with pytest.raises(ValueError):
        parse_time_l("nothing")


def test_parse_load_output():
    out = parse_load_output(LOAD_OUT)
    assert len(out["streams"]) == 2
    assert out["total"]["sent"] == "1000"


def test_parse_load_output_empty():
    assert parse_load_output("") == {"streams": [], "total": {}}


def test_parse_metrics():
    m = parse_metrics(METRICS)
    assert len(m) == 4
    assert m["eegpipe_go_gc_cycles_total"] == 12.0
    assert m['eegpipe_stream_ingest_latency_seconds_bucket{stream_id="00000000000000c1",le="+Inf"}'] == 500.0


def test_summarize():
    expected = {
        "streams": 2, "procs": 10, "scrape": True, "load_exit": 0, "frames": 1000, "sent": 1000, "late": 3,
        "late_pct": 0.3, "max_late_ms": 31.0, "mb_s": 245.67, "accepted": 1000, "missing": 0, "processed": 1000,
        "gaps": 0, "overruns": 0, "lost": 0, "ingest_p99_ms": 19.8, "proc_p50_ms": 4.2, "proc_max_ms": 43.5,
        "proc_p99_ms": 22.8, "cpu_s": 12.9, "load_cpu_s": 2.4, "maxrss_mb": 617.201664, "gc_cycles": 12,
        "gc_pause_total_ms": 4.2, "gc_pause_max_ms": 1.1,
    }
    assert RESULT.keys() == expected.keys()
    assert RESULT == pytest.approx(expected)


def test_check_pass():
    assert check(with_(proc_p99_ms=10.0), None) == ([], [])


def test_check_failures():
    failures, warnings = check(with_(lost=1, overruns=1), None)
    assert len(failures) == 3
    assert warnings == []


def test_check_load_failures():
    failures, _ = check(with_(proc_p99_ms=10.0, load_exit=1, sent=999, late_pct=1.5), None)
    assert len(failures) == 3


def test_check_warnings():
    base = with_(proc_p99_ms=10.0, cpu_s=10.0)
    failures, warnings = check(with_(proc_p99_ms=13.0, cpu_s=13.0), base)
    assert failures == []
    assert len(warnings) == 2
    failures, warnings = check(with_(proc_p99_ms=13.0, cpu_s=13.0), with_(proc_p99_ms=None, cpu_s=10.0))
    assert failures == []
    assert len(warnings) == 1


def test_overhead_verdict():
    def runs(p99s, **extra):
        out = [with_(proc_p99_ms=float(p)) for p in p99s]
        if extra:
            out[0].update(extra)
        return out

    plain = runs([5, 6, 7, 6, 5])
    assert overhead_verdict(plain, runs([6, 6, 7, 7, 6]))[0] is True
    assert overhead_verdict(plain, runs([9] * 5))[0] is False
    assert overhead_verdict(runs([5, 6, 7, 6, 5], overruns=1), runs([6, 6, 7, 7, 6]))[0] is False
    assert overhead_verdict(plain, runs([6, 6, 7, 7, 6], late_pct=1.5))[0] is False


def test_render_doc_layout():
    mach = {"cpu": "Apple M4", "cores": 10, "performance_cores": 4, "efficiency_cores": 6,
            "memory_gb": 16.0, "os": "26.1", "go": None}
    text = render_doc([RESULT, with_(proc_p50_ms=None)], mach)
    lines = text.split("\n")
    assert lines[0] == "# Benchmarks"
    assert "**Machine:** Apple M4, 10 cores (4 performance, 6 efficiency), 16 GB, macOS 26.1, unknown." in text
    row = "| 2 | 10 | 245.7 | 0 | 0 | 0.3 | 19.8 | 4.2 | 22.8 | 43.5 | 12.9 | 2.4 | 617 | 12 | 1.1 |"
    assert row in lines
    i = lines.index(row)
    assert lines[i + 1].split(" | ")[7] == "n/a"
    assert text.endswith("\n") and not text.endswith("\n\n")


def test_machine_keys():
    assert set(machine()) == {"cpu", "cores", "performance_cores", "efficiency_cores", "memory_gb", "os", "go"}
