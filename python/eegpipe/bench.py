"""Benchmark tool: runs eegpipe and eegload, checks regressions, measures scrape cost, collects profiles.

Run as ``.venv/bin/python -m eegpipe.bench <command>`` from the repository root.
"""

import argparse
import json
import math
import os
import platform
import re
import shutil
import signal
import socket
import statistics
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
GO = shutil.which("go") or "/opt/homebrew/bin/go"
TIME = "/usr/bin/time"


# ---------------------------------------------------------------- parsers

def parse_kv(line: str) -> dict[str, str]:
    out = {}
    for tok in line.split():
        if "=" in tok:
            k, v = tok.split("=", 1)
            out[k] = v
    return out


def parse_server_output(text: str) -> dict:
    summary: dict = {}
    streams: list[dict] = []
    procs: list[dict] = []
    for line in text.splitlines():
        if line.startswith("summary: "):
            summary = parse_kv(line)
        elif line.startswith("stream: "):
            streams.append(parse_kv(line))
        elif line.startswith("proc: "):
            procs.append(parse_kv(line))
    return {"summary": summary, "streams": streams, "procs": procs}


_TIME_RE = re.compile(r"^\s*([0-9.]+)\s+real\s+([0-9.]+)\s+user\s+([0-9.]+)\s+sys\s*$", re.M)
_RSS_RE = re.compile(r"^\s*(\d+)\s+maximum resident set size\s*$", re.M)


def parse_time_l(text: str) -> dict:
    t = _TIME_RE.search(text)
    r = _RSS_RE.search(text)
    if t is None or r is None:
        raise ValueError("no /usr/bin/time -l output found")
    return {"real": float(t.group(1)), "user": float(t.group(2)), "sys": float(t.group(3)),
            "maxrss": int(r.group(1))}


def parse_load_output(text: str) -> dict:
    streams: list[dict] = []
    total: dict = {}
    for line in text.splitlines():
        if line.startswith("summary: "):
            streams.append(parse_kv(line))
        elif line.startswith("total: "):
            total = parse_kv(line)
    return {"streams": streams, "total": total}


def parse_metrics(text: str) -> dict[str, float]:
    out = {}
    for line in text.splitlines():
        if not line or line.startswith("#"):
            continue
        key, _, val = line.rpartition(" ")
        out[key] = float(val)
    return out


def _max_float(dicts, key):
    vals = []
    for d in dicts:
        v = d.get(key)
        if v is None or v == "n/a":
            continue
        vals.append(float(v))
    return max(vals) if vals else None


def summarize(server, timing, load, load_timing, metrics, load_exit, streams, procs, scrape) -> dict:
    total = load["total"]
    frames = int(total.get("frames", 0))
    sent = int(total.get("sent", 0))
    late = int(total.get("late", 0))
    summ = server["summary"]
    try:
        accepted = int(summ["accepted"])
        missing = int(summ["missing"])
        processed = int(summ["processed"])
        gaps = int(summ["gaps"])
        overruns = int(summ["overruns"])
    except KeyError as e:
        raise RuntimeError(f"server summary line lacks {e.args[0]}") from None
    p99 = summ.get("proc_p99_ms")
    proc_p99 = None if p99 is None or p99 == "n/a" else float(p99)
    stream_max = [float(s["max_late_ms"]) for s in load["streams"] if "max_late_ms" in s]

    def metric(name):
        return metrics.get(name)

    cycles = metric("eegpipe_go_gc_cycles_total")
    pause_total = metric("eegpipe_go_gc_pause_seconds_total")
    pause_max = metric("eegpipe_go_gc_pause_max_seconds")
    return {
        "streams": streams,
        "procs": procs,
        "scrape": scrape,
        "load_exit": load_exit,
        "frames": frames,
        "sent": sent,
        "late": late,
        "late_pct": 100 * late / frames if frames else 0.0,
        "max_late_ms": max(stream_max) if stream_max else 0.0,
        "mb_s": float(total["MB/s"]) if "MB/s" in total else 0.0,
        "accepted": accepted,
        "missing": missing,
        "processed": processed,
        "gaps": gaps,
        "overruns": overruns,
        "lost": sent - accepted,
        "ingest_p99_ms": _max_float(server["streams"], "lat_p99_ms"),
        "proc_p50_ms": _max_float(server["procs"], "lat_p50_ms"),
        "proc_max_ms": _max_float(server["procs"], "lat_max_ms"),
        "proc_p99_ms": proc_p99,
        "cpu_s": timing["user"] + timing["sys"],
        "load_cpu_s": load_timing["user"] + load_timing["sys"],
        "maxrss_mb": timing["maxrss"] / 1e6,
        "gc_cycles": None if cycles is None else int(cycles),
        "gc_pause_total_ms": None if pause_total is None else 1000 * pause_total,
        "gc_pause_max_ms": None if pause_max is None else 1000 * pause_max,
    }


def check(result: dict, baseline: dict | None) -> tuple[list[str], list[str]]:
    failures: list[str] = []
    warnings: list[str] = []
    if result["load_exit"] != 0:
        failures.append(f"load_exit {result['load_exit']} != 0")
    if result["sent"] != result["frames"]:
        failures.append(f"sent {result['sent']} != frames {result['frames']}")
    if result["late_pct"] > 1.0:
        failures.append(f"late_pct {result['late_pct']:.2f} > 1.0")
    p99 = result["proc_p99_ms"]
    if p99 is None or p99 >= 20.0:
        failures.append(f"proc_p99_ms {p99} is not below 20.0")
    if result["lost"] != 0:
        failures.append(f"lost {result['lost']} != 0")
    if result["missing"] != 0:
        failures.append(f"missing {result['missing']} != 0")
    if result["processed"] != result["accepted"]:
        failures.append(f"processed {result['processed']} != accepted {result['accepted']}")
    if result["overruns"] != 0:
        failures.append(f"overruns {result['overruns']} != 0")
    if baseline is not None:
        for key in ("proc_p99_ms", "cpu_s"):
            cur, base = result.get(key), baseline.get(key)
            if cur is not None and base is not None and cur > 1.2 * base:
                warnings.append(f"{key} {cur} > 1.2 x baseline {base}")
    return failures, warnings


def _run_problem(r: dict) -> str | None:
    if r["load_exit"] != 0:
        return f"load_exit {r['load_exit']} != 0"
    if r["sent"] != r["frames"]:
        return f"sent {r['sent']} != frames {r['frames']}"
    if r["late_pct"] > 1.0:
        return f"late_pct {r['late_pct']:.2f} > 1.0"
    if r["lost"] != 0:
        return f"lost {r['lost']} != 0"
    if r["missing"] != 0:
        return f"missing {r['missing']} != 0"
    if r["overruns"] != 0:
        return f"overruns {r['overruns']} != 0"
    if r["processed"] != r["accepted"]:
        return f"processed {r['processed']} != accepted {r['accepted']}"
    if r["proc_p99_ms"] is None:
        return "proc_p99_ms is None"
    return None


def overhead_verdict(plain: list[dict], scraped: list[dict]) -> tuple[bool, str, float]:
    delta = statistics.median(r["cpu_s"] for r in scraped) - statistics.median(r["cpu_s"] for r in plain)
    for label, runs in (("plain", plain), ("scraped", scraped)):
        for i, r in enumerate(runs):
            problem = _run_problem(r)
            if problem is not None:
                return False, f"{label} run {i + 1}: {problem}", delta
    p_plain = [r["proc_p99_ms"] for r in plain]
    margin = max(2.0, max(p_plain) - min(p_plain))
    med_plain = statistics.median(p_plain)
    med_scraped = statistics.median(r["proc_p99_ms"] for r in scraped)
    reason = f"median proc p99 {med_scraped:g} ms scraped vs {med_plain:g} ms plain, margin {margin:g} ms"
    return med_scraped <= med_plain + margin, reason, delta


# ---------------------------------------------------------------- rendering

def _fmt(v, spec):
    return "n/a" if v is None else spec % v


def render_row(r: dict) -> str:
    cells = [
        "%d" % r["streams"], "%d" % r["procs"],
        _fmt(r["mb_s"], "%.1f"), _fmt(r["lost"], "%d"), _fmt(r["overruns"], "%d"),
        _fmt(r["late_pct"], "%.1f"), _fmt(r["ingest_p99_ms"], "%.1f"),
        _fmt(r["proc_p50_ms"], "%.1f"), _fmt(r["proc_p99_ms"], "%.1f"), _fmt(r["proc_max_ms"], "%.1f"),
        _fmt(r["cpu_s"], "%.1f"), _fmt(r["load_cpu_s"], "%.1f"), _fmt(r["maxrss_mb"], "%.0f"),
        _fmt(r["gc_cycles"], "%d"), _fmt(r["gc_pause_max_ms"], "%.1f"),
    ]
    return "| " + " | ".join(cells) + " |"


_DOC = """# Benchmarks

Measured with `.venv/bin/python -m eegpipe.bench matrix --write-doc`. Each run sends full-scale
streams (1,024 channels at 30 kHz, 123 MB/s each) for 10 s from `eegload` to one `eegpipe`
process with `GOMAXPROCS` set as shown (a thread limit, not pinned cores), while `/metrics` is
scraped once a second. `eegload` runs on the same machine.

**Machine:** <m.cpu>, <m.cores> cores (<m.performance_cores> performance, <m.efficiency_cores> efficiency), <m.memory_gb> GB, macOS <m.os>, <m.go>.

| Streams | GOMAXPROCS | MB/s | Lost | Overruns | Late % | Ingest p99 ms | Proc p50 ms | Proc p99 ms | Proc max ms | CPU s | Load CPU s | Peak RSS MB | GC cycles | GC pause max ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
<rows>

- **Lost** is frames sent by `eegload` minus frames accepted. `eegload` writes on blocking sockets, so a server that falls behind shows as **Late %** (sends starting more than 20 ms after their deadline), not as loss. **Overruns** counts times processing fell behind ([PROCESSING.md](PROCESSING.md)).
- **Ingest p99** is the worst stream's frame-end-to-ingest latency; **Proc p99** is ingest-to-processed latency over all streams; **Proc p50** and **Proc max** are the worst stream's.
- **CPU s** and **Load CPU s** are user plus system time of `eegpipe` and of `eegload` for the whole run.
- Results at low `GOMAXPROCS` vary between runs, because the scheduler may place the threads on performance or efficiency cores.
- The real-time budget is one 20 ms frame. `.venv/bin/python -m eegpipe.bench check` fails if, for one stream at full `GOMAXPROCS`, processing p99 reaches it, a frame is lost, missing, unprocessed or overrun, or more than 1 % of frames are sent late.
"""


def render_doc(results: list[dict], machine: dict) -> str:
    def m(key):
        v = machine.get(key)
        if v is None:
            return "unknown"
        return "%g" % v if key == "memory_gb" else str(v)

    text = _DOC
    for key in ("cpu", "cores", "performance_cores", "efficiency_cores", "memory_gb", "os", "go"):
        text = text.replace("<m.%s>" % key, m(key))
    return text.replace("<rows>", "\n".join(render_row(r) for r in results))


# ---------------------------------------------------------------- machine

def _cmd_out(cmd):
    try:
        out = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
        if out.returncode != 0:
            return None
        return out.stdout.strip()
    except Exception:
        return None


def machine() -> dict:
    def sysctl(name):
        return _cmd_out(["sysctl", "-n", name])

    def as_int(v):
        try:
            return int(v)
        except (TypeError, ValueError):
            return None

    mem = as_int(sysctl("hw.memsize"))
    go = _cmd_out([GO, "version"])
    if go is not None and go.startswith("go version "):
        go = go[len("go version "):]
    return {
        "cpu": sysctl("machdep.cpu.brand_string"),
        "cores": as_int(sysctl("hw.ncpu")),
        "performance_cores": as_int(sysctl("hw.perflevel0.physicalcpu")),
        "efficiency_cores": as_int(sysctl("hw.perflevel1.physicalcpu")),
        "memory_gb": None if mem is None else round(mem / 2**30, 1),
        "os": platform.mac_ver()[0] or None,
        "go": go,
    }


# ---------------------------------------------------------------- running

def _get(url, timeout=5):
    with urllib.request.urlopen(url, timeout=timeout) as resp:
        return resp.status, resp.read()


def _free_ports():
    a = socket.socket()
    b = socket.socket()
    try:
        a.bind(("127.0.0.1", 0))
        b.bind(("127.0.0.1", 0))
        return a.getsockname()[1], b.getsockname()[1]
    finally:
        a.close()
        b.close()


def _kill_group(pgid, proc=None):
    """SIGTERM the process group, wait up to 5 s for it to vanish, then SIGKILL."""
    try:
        os.killpg(pgid, signal.SIGTERM)
    except ProcessLookupError:
        pass
    if proc is not None:
        try:
            proc.wait(timeout=5)
        except Exception:
            pass
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        try:
            os.killpg(pgid, 0)
        except ProcessLookupError:
            return
        time.sleep(0.1)
    try:
        os.killpg(pgid, signal.SIGKILL)
    except ProcessLookupError:
        pass


def run_once(bins, streams, procs, scrape, duration=10.0, profile_dir=None) -> dict:
    p_port, m_port = _free_ports()
    base = f"http://127.0.0.1:{m_port}"
    cmd = [TIME, "-l", str(bins["eegpipe"]), "--port", str(p_port), "--metrics-addr", f"127.0.0.1:{m_port}",
           "--exit-after-idle", "3", "--duration", "300"]
    if profile_dir is not None:
        cmd.append("--profile-contention")
    env = dict(os.environ, GOMAXPROCS=str(procs))
    errf = tempfile.TemporaryFile(mode="w+")
    proc = subprocess.Popen(cmd, env=env, stdout=subprocess.DEVNULL, stderr=errf, start_new_session=True)
    pgid = proc.pid
    event = threading.Event()
    threads: list[threading.Thread] = []
    thread_errors: dict[str, BaseException] = {}
    load_proc = None

    def server_text():
        errf.flush()
        errf.seek(0)
        return errf.read()

    def scrape_loop():
        try:
            while not event.is_set():
                _get(base + "/metrics", 5)
                event.wait(1.0)
        except BaseException as e:  # noqa: BLE001
            thread_errors["scrape"] = e

    def profile_loop():
        try:
            if event.wait(2.0):
                return
            for kind, path, timeout in (
                ("cpu", "/debug/pprof/profile?seconds=5", 15),
                ("heap", "/debug/pprof/heap?debug=0", 5),
                ("mutex", "/debug/pprof/mutex?debug=0", 5),
                ("block", "/debug/pprof/block?debug=0", 5),
            ):
                _, body = _get(base + path, timeout)
                (Path(profile_dir) / f"{streams}s-{kind}.pb.gz").write_bytes(body)
        except BaseException as e:  # noqa: BLE001
            thread_errors["profile"] = e

    try:
        deadline = time.monotonic() + 10
        while True:
            if proc.poll() is not None:
                raise RuntimeError("eegpipe exited before /healthz answered: " + server_text().strip())
            try:
                status, _ = _get(base + "/healthz", 5)
                if status == 200:
                    break
            except Exception:
                pass
            if time.monotonic() > deadline:
                raise RuntimeError("eegpipe /healthz did not answer within 10 s")
            time.sleep(0.05)

        if scrape:
            threads.append(threading.Thread(target=scrape_loop, daemon=True))
        if profile_dir is not None:
            threads.append(threading.Thread(target=profile_loop, daemon=True))
        for t in threads:
            t.start()

        load_cmd = [TIME, "-l", str(bins["eegload"]), "--port", str(p_port), "--streams", str(streams),
                    "--channels", "1024", "--rate", "30000", "--duration", str(duration)]
        load_proc = subprocess.Popen(load_cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                                     start_new_session=True)
        try:
            load_out, load_err = load_proc.communicate(timeout=duration + 60)
        except subprocess.TimeoutExpired:
            raise RuntimeError("eegload timed out") from None
        load_exit = load_proc.returncode

        event.set()
        for t in threads:
            t.join(timeout=15)
            if t.is_alive():
                raise RuntimeError("a bench thread did not finish within 15 s")
        for name, exc in thread_errors.items():
            if name == "profile" and load_exit != 0:
                continue
            raise RuntimeError(f"{name} thread failed: {exc}")

        try:
            _, body = _get(base + "/metrics", 5)
            metrics = parse_metrics(body.decode("utf-8"))
        except Exception:
            metrics = {}

        killed = False
        try:
            proc.wait(timeout=4 if load_exit != 0 else 60)
        except subprocess.TimeoutExpired:
            if load_exit == 0:
                raise RuntimeError("eegpipe did not exit within 60 s") from None
            _kill_group(pgid, proc)
            killed = True
        if proc.returncode != 0 and not killed:
            raise RuntimeError(f"eegpipe exited with status {proc.returncode}")

        text = server_text()
        server = parse_server_output(text)
        if not server["summary"]:
            raise RuntimeError("eegpipe output has no summary line")
        try:
            timing = parse_time_l(text)
        except ValueError as e:
            raise RuntimeError(f"eegpipe output: {e}") from None
        load = parse_load_output(load_out)
        try:
            load_timing = parse_time_l(load_err)
        except ValueError as e:
            if load_exit == 0:
                raise RuntimeError(f"eegload output: {e}") from None
            load_timing = {"real": 0.0, "user": 0.0, "sys": 0.0, "maxrss": 0}
        return summarize(server, timing, load, load_timing, metrics, load_exit, streams, procs, scrape)
    except BaseException:
        event.set()
        _kill_group(pgid, proc)
        if load_proc is not None and load_proc.poll() is None:
            _kill_group(load_proc.pid, load_proc)
        for t in threads:
            t.join(timeout=15)
        raise
    finally:
        errf.close()


class _Bins:
    """Builds eegpipe and eegload into a temporary directory."""

    def __enter__(self):
        self.tmp = tempfile.TemporaryDirectory()
        d = Path(self.tmp.name)
        try:
            for name in ("eegpipe", "eegload"):
                r = subprocess.run([GO, "build", "-o", str(d / name), f"./cmd/{name}"], cwd=REPO / "go",
                                   capture_output=True, text=True)
                if r.returncode != 0:
                    raise RuntimeError("go build failed: " + r.stderr)
        except BaseException:
            self.tmp.cleanup()
            raise
        return {"eegpipe": d / "eegpipe", "eegload": d / "eegload"}

    def __exit__(self, *exc):
        self.tmp.cleanup()
        return False


def _write_text(path: Path, text: str):
    path.write_text(text)


def _write_json(path: Path, obj):
    path.write_text(json.dumps(obj, indent=1) + "\n")


# ---------------------------------------------------------------- commands

def cmd_matrix(args) -> int:
    cpus = os.cpu_count()
    results = []
    with _Bins() as bins:
        for streams in (1, 2, 4):
            for procs in (2, 4, cpus):
                r = run_once(bins, streams, procs, True)
                results.append(r)
                print(render_row(r), flush=True)
    m = machine()
    if args.out:
        _write_json(Path(args.out), {"machine": m, "results": results})
    if args.write_doc:
        _write_text(REPO / "docs" / "BENCHMARKS.md", render_doc(results, m))
    if args.write_baseline:
        (REPO / "bench").mkdir(exist_ok=True)
        pick = next(r for r in results if r["streams"] == 1 and r["procs"] == cpus)
        _write_json(REPO / "bench" / "baseline.json", {"machine": m, "result": pick})
    return 0


def cmd_check(args) -> int:
    baseline = None
    if args.baseline is not None:
        path = Path(args.baseline)
        if not path.exists():
            raise RuntimeError(f"baseline file {path} does not exist")
        baseline = json.loads(path.read_text())["result"]
    else:
        path = REPO / "bench" / "baseline.json"
        if path.exists():
            baseline = json.loads(path.read_text())["result"]
    with _Bins() as bins:
        result = run_once(bins, 1, os.cpu_count(), True)
    print(json.dumps(result))
    failures, warnings = check(result, baseline)
    for f in failures:
        print(f"failure: {f}")
    for w in warnings:
        print(f"warning: {w}")
    return 1 if failures else 0


def cmd_overhead(args) -> int:
    plain, scraped = [], []
    with _Bins() as bins:
        for i in range(10):
            scrape = i % 2 == 1
            r = run_once(bins, 1, os.cpu_count(), scrape)
            (scraped if scrape else plain).append(r)
            print(json.dumps(r), flush=True)
    ok, reason, delta = overhead_verdict(plain, scraped)
    if ok:
        print("overhead: pass (%s; cpu %+.2fs)" % (reason, delta))
        return 0
    print("overhead: FAIL (%s)" % reason)
    return 1


def cmd_profile(args) -> int:
    d = Path(args.dir) if args.dir else Path(tempfile.gettempdir()) / "eegpipe-profiles"
    d.mkdir(parents=True, exist_ok=True)
    cpus = os.cpu_count()
    with _Bins() as bins:
        for streams in (1, 2):
            r = run_once(bins, streams, cpus, False, profile_dir=d)
            print(json.dumps(r), flush=True)
        for n in (1, 2):
            for kind in ("cpu", "heap", "mutex", "block"):
                prof = d / f"{n}s-{kind}.pb.gz"
                extra = ["-sample_index=inuse_space"] if kind == "heap" else []
                _pprof(["-top", "-nodecount=30", *extra], bins["eegpipe"], prof, d / f"{n}s-{kind}.txt")
                if kind == "cpu":
                    _pprof(["-top", "-cum", "-nodecount=60"], bins["eegpipe"], prof, d / f"{n}s-cpu-cum.txt")
    print(d)
    return 0


def _pprof(flags, binary, prof, out):
    r = subprocess.run([GO, "tool", "pprof", *flags, str(binary), str(prof)], capture_output=True, text=True)
    if r.returncode != 0:
        raise RuntimeError(f"pprof failed for {prof}: {r.stderr}")
    out.write_text(r.stdout)


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(prog="eegpipe.bench")
    sub = ap.add_subparsers(dest="command", required=True)
    mp = sub.add_parser("matrix")
    mp.add_argument("--out")
    mp.add_argument("--write-doc", action="store_true")
    mp.add_argument("--write-baseline", action="store_true")
    mp.set_defaults(fn=cmd_matrix)
    cp = sub.add_parser("check")
    cp.add_argument("--baseline")
    cp.set_defaults(fn=cmd_check)
    op = sub.add_parser("overhead")
    op.set_defaults(fn=cmd_overhead)
    pp = sub.add_parser("profile")
    pp.add_argument("--dir")
    pp.set_defaults(fn=cmd_profile)
    args = ap.parse_args(argv)
    try:
        return args.fn(args)
    except RuntimeError as e:
        print(f"bench: error: {e}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
