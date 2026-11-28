package main

import (
	"bytes"
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aakenapalli/RealEEG/go/internal/ingest"
	"github.com/aakenapalli/RealEEG/go/internal/protocol"
)

func runArgs(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func startIngest(t *testing.T) (int, func() (ingest.Summary, string)) {
	t.Helper()
	cfg := ingest.DefaultConfig()
	cfg.Port = 0
	cfg.MetricsAddr = ""
	cfg.ExitAfterIdle = time.Second
	cfg.Duration = 30 * time.Second
	srv, err := ingest.Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	var sum ingest.Summary
	done := make(chan struct{})
	go func() {
		sum = srv.Run(context.Background(), &buf)
		close(done)
	}()
	wait := func() (ingest.Summary, string) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(35 * time.Second):
			t.Fatal("Run did not return")
		}
		return sum, buf.String()
	}
	return srv.Port(), wait
}

func TestBadFlags(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--streams", "0"}, "--streams must be an integer in 1..64"},
		{[]string{"--streams", "65"}, "--streams must be an integer in 1..64"},
		{[]string{"--channels", "0"}, "--channels must be an integer in 1..4096"},
		{[]string{"--channels", "4097"}, "--channels must be an integer in 1..4096"},
		{[]string{"--rate", "0"}, "--rate must be a number in (0, 100000]"},
		{[]string{"--rate", "100001"}, "--rate must be a number in (0, 100000]"},
		{[]string{"--duration", "0"}, "--duration must be a number in (0, 86400]"},
		{[]string{"--first-stream-id", "ZZ"}, "--first-stream-id must be 16 lowercase hex digits"},
		{[]string{"--first-stream-id", "ffffffffffffffff", "--streams", "2"}, "--first-stream-id leaves no room for --streams"},
		{[]string{"--port", "0"}, "--port must be an integer in 1..65535"},
		{[]string{"extra"}, `unexpected argument "extra"`},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, "_"), func(t *testing.T) {
			code, _, errs := runArgs(c.args...)
			if code != 2 || !strings.Contains(errs, c.want) {
				t.Fatalf("code %d, stderr %q, want %q", code, errs, c.want)
			}
		})
	}
}

func TestHelp(t *testing.T) {
	code, _, errs := runArgs("--help")
	if code != 0 || !strings.Contains(errs, "-first-stream-id") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}

func TestBuildFrames(t *testing.T) {
	for _, c := range []struct {
		ch   int
		rate float64
		s    int
	}{{2, 1000, 20}, {1024, 30000, 600}} {
		s, p, frames, err := buildFrames(c.ch, c.rate)
		if err != nil {
			t.Fatal(err)
		}
		if s != c.s || p != 0.02 {
			t.Errorf("channels %d: s %d p %v", c.ch, s, p)
		}
		for q, f := range frames {
			m, err := protocol.DecodeMessage(f)
			if err != nil {
				t.Fatalf("frame %d: %v", q, err)
			}
			if m.Frame.Seq != uint64(q) || m.Frame.NChannels != c.ch || m.Frame.SamplesPerFrame != c.s {
				t.Errorf("frame %d: %+v", q, m.Frame)
			}
		}
	}
}

func TestPatchFrame(t *testing.T) {
	_, p, frames, err := buildFrames(2, 1000)
	if err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, len(frames[2]))
	patchFrame(dst, frames[7%5], 7, 1e18, p)
	m, err := protocol.DecodeMessage(dst)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Frame
	if f.Seq != 7 || f.TimestampNs != 1000000000140000000 || f.NChannels != 2 || f.SamplesPerFrame != 20 {
		t.Fatalf("frame %+v", f)
	}
	orig, err := protocol.DecodeMessage(frames[2])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.Samples, orig.Frame.Samples) {
		t.Error("samples differ")
	}
}

func TestLoadAgainstIngest(t *testing.T) {
	port, wait := startIngest(t)
	code, out, errs := runArgs("--port", strconv.Itoa(port), "--streams", "2", "--channels", "8", "--rate", "1000", "--duration", "1")
	if code != 0 {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errs)
	}
	for _, id := range []string{"00000000000000c1", "00000000000000c2"} {
		found := false
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "summary: stream_id="+id+" ") && strings.Contains(l, " frames=50 sent=50 ") {
				found = true
			}
		}
		if !found {
			t.Errorf("no line for %s in:\n%s", id, out)
		}
	}
	if !strings.Contains(out, "\ntotal: streams=2 frames=100 sent=100") {
		t.Errorf("no total line in:\n%s", out)
	}
	sum, _ := wait()
	if sum.Accepted != 100 || sum.Missing != 0 || sum.Processed != 100 || sum.Streams != 2 {
		t.Errorf("summary %+v", sum)
	}
}

func TestConnectRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	code, _, errs := runArgs("--port", strconv.Itoa(port), "--duration", "1")
	if code != 1 || !strings.HasPrefix(errs, "eegload: error: ") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}
