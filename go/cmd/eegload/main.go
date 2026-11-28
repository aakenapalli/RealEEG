// Command eegload sends synthetic full-scale EEGP streams to an eegpipe server.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"net"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/aakenapalli/RealEEG/go/internal/protocol"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

var hexID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// streamResult is the outcome of one stream's send loop.
type streamResult struct {
	id      uint64
	frames  int
	sent    int
	late    int
	maxLate time.Duration
	bytes   int64
	end     time.Duration
	err     error
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("eegload", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "127.0.0.1", "server host")
	port := fs.Int("port", 7700, "server port (1 to 65535)")
	streams := fs.Int("streams", 1, "number of streams (1 to 64)")
	channels := fs.Int("channels", 1024, "channels per stream (1 to 4096)")
	rate := fs.Float64("rate", 30000, "sample rate in Hz, up to 100000")
	duration := fs.Float64("duration", 10, "seconds to send, up to 86400")
	firstID := fs.String("first-stream-id", "00000000000000c1", "stream ID of the first stream (16 lowercase hex digits)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "eegload: error: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	fail := func(msg string) int {
		fmt.Fprintln(stderr, "eegload: error: "+msg)
		return 2
	}
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

	if *host == "" {
		return fail("--host must be non-empty")
	}
	if *port < 1 || *port > 65535 {
		return fail("--port must be an integer in 1..65535")
	}
	if *streams < 1 || *streams > 64 {
		return fail("--streams must be an integer in 1..64")
	}
	if *channels < 1 || *channels > 4096 {
		return fail("--channels must be an integer in 1..4096")
	}
	if !finite(*rate) || !(*rate > 0) || *rate > 100000 {
		return fail("--rate must be a number in (0, 100000]")
	}
	if !finite(*duration) || !(*duration > 0) || *duration > 86400 {
		return fail("--duration must be a number in (0, 86400]")
	}
	if !hexID.MatchString(*firstID) {
		return fail("--first-stream-id must be 16 lowercase hex digits")
	}
	first, err := strconv.ParseUint(*firstID, 16, 64)
	if err != nil {
		return fail("--first-stream-id must be 16 lowercase hex digits")
	}
	if first > math.MaxUint64-uint64(*streams-1) {
		return fail("--first-stream-id leaves no room for --streams")
	}

	s, p, frames, err := buildFrames(*channels, *rate)
	if err != nil {
		fmt.Fprintf(stderr, "eegload: error: %v\n", err)
		return 1
	}
	F := max(1, int(math.RoundToEven(*duration/p)))

	// Connect every stream and send its HELLO.
	n := *streams
	conns := make([]net.Conn, 0, n)
	helloBytes := make([]int, n)
	closeAll := func() {
		for _, c := range conns {
			c.Close()
		}
	}
	addr := net.JoinHostPort(*host, strconv.Itoa(*port))
	dialer := net.Dialer{Timeout: 2 * time.Second}
	for k := 0; k < n; k++ {
		c, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			closeAll()
			fmt.Fprintf(stderr, "eegload: error: %v\n", err)
			return 1
		}
		conns = append(conns, c)
		if tc, ok := c.(*net.TCPConn); ok {
			tc.SetNoDelay(true)
		}
		names := make([]string, *channels)
		for i := range names {
			names[i] = fmt.Sprintf("ch%04d", i)
		}
		hello, err := protocol.EncodeHello(protocol.Hello{StreamID: first + uint64(k), DeviceName: "eegload",
			NChannels: *channels, SamplesPerFrame: s, SampleRateHz: *rate, ChannelNames: names})
		if err == nil {
			_, err = c.Write(hello)
		}
		if err != nil {
			closeAll()
			fmt.Fprintf(stderr, "eegload: error: %v\n", err)
			return 1
		}
		helloBytes[k] = len(hello)
	}

	// Send.
	results := make([]streamResult, n)
	t0 := time.Now()
	t0Wall := t0.UnixNano()
	var wg sync.WaitGroup
	for k := 0; k < n; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			r := &results[k]
			r.id = first + uint64(k)
			r.frames = F
			r.bytes = int64(helloBytes[k])
			conn := conns[k]
			buf := make([]byte, len(frames[0]))
			timer := time.NewTimer(time.Hour)
			if !timer.Stop() {
				<-timer.C
			}
			defer timer.Stop()
			defer func() { r.end = time.Since(t0) }()
			for f := 0; f < F; f++ {
				deadline := t0.Add(time.Duration(math.RoundToEven(float64(f+1) * p * 1e9)))
				if d := time.Until(deadline); d > 0 {
					timer.Reset(d)
					select {
					case <-timer.C:
					case <-ctx.Done():
						return
					}
				}
				if ctx.Err() != nil {
					return
				}
				patchFrame(buf, frames[f%5], uint64(f), t0Wall, p)
				start := time.Now()
				late := start.Sub(deadline)
				conn.SetWriteDeadline(start.Add(5 * time.Second))
				if _, err := conn.Write(buf); err != nil {
					r.err = err
					return
				}
				r.sent++
				r.bytes += int64(len(buf))
				if late > 20*time.Millisecond {
					r.late++
				}
				if late > r.maxLate {
					r.maxLate = late
				}
			}
		}(k)
	}
	wg.Wait()
	closeAll()

	var totFrames, totSent, totLate int
	var totBytes int64
	var totElapsed time.Duration
	ok := true
	for _, r := range results {
		el := r.end.Seconds()
		mbs := 0.0
		if el > 0 {
			mbs = float64(r.bytes) / el / 1e6
		}
		fmt.Fprintf(stdout, "summary: stream_id=%016x frames=%d sent=%d late=%d max_late_ms=%.1f bytes=%d elapsed_s=%.3f MB/s=%.2f\n",
			r.id, r.frames, r.sent, r.late, float64(r.maxLate)/1e6, r.bytes, el, mbs)
		totFrames += r.frames
		totSent += r.sent
		totLate += r.late
		totBytes += r.bytes
		if r.end > totElapsed {
			totElapsed = r.end
		}
		if r.sent != r.frames {
			ok = false
		}
	}
	mbs := 0.0
	if totElapsed > 0 {
		mbs = float64(totBytes) / totElapsed.Seconds() / 1e6
	}
	fmt.Fprintf(stdout, "total: streams=%d frames=%d sent=%d late=%d bytes=%d elapsed_s=%.3f MB/s=%.2f\n",
		n, totFrames, totSent, totLate, totBytes, totElapsed.Seconds(), mbs)
	for _, r := range results {
		if r.err != nil {
			fmt.Fprintf(stderr, "eegload: error: stream %016x: %v\n", r.id, r.err)
		}
	}
	if ok {
		return 0
	}
	return 1
}

// buildFrames encodes the five shared frames: samples per frame s, frame
// duration p in seconds, and the encoded frames 0..4.
func buildFrames(channels int, rate float64) (s int, p float64, frames [5][]byte, err error) {
	s = max(1, min(1024, int(math.RoundToEven(rate*0.02))))
	p = float64(s) / rate
	for q := 0; q < 5; q++ {
		samples := make([]float32, channels*s)
		for c := 0; c < channels; c++ {
			for i := 0; i < s; i++ {
				t := float64(q*s+i) / rate
				samples[c*s+i] = float32(20 * math.Sin(2*math.Pi*10*t+0.5*float64(c)))
			}
		}
		frames[q], err = protocol.EncodeFrame(uint64(q), 0, channels, s, samples)
		if err != nil {
			return 0, 0, frames, err
		}
	}
	return s, p, frames, nil
}

// patchFrame copies src to dst and sets frame f's sequence number, timestamp and CRC.
func patchFrame(dst, src []byte, f uint64, t0Wall int64, p float64) {
	copy(dst, src)
	binary.LittleEndian.PutUint64(dst[12:], f)
	binary.LittleEndian.PutUint64(dst[20:], uint64(t0Wall+int64(math.RoundToEven(float64(f)*p*1e9))))
	binary.LittleEndian.PutUint32(dst[len(dst)-4:], crc32.ChecksumIEEE(dst[:len(dst)-4]))
}
