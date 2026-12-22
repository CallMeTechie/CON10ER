package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/moby/moby/client"
)

// remote is a Docker API that answers with whatever h writes.
func remote(t *testing.T, h http.HandlerFunc) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			w.Header().Set("Api-Version", "1.47")
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	reg := NewRegistry()
	t.Cleanup(reg.Close)
	if err := reg.AddRemote("e", func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}); err != nil {
		t.Fatal(err)
	}
	c, _ := reg.Get("e")
	return c
}

// flood writes n bytes of c.
func flood(w io.Writer, c string, n int) {
	b := []byte(strings.Repeat(c, 1<<20/len(c)))
	for ; n > 0; n -= len(b) {
		if _, err := w.Write(b); err != nil {
			return
		}
	}
}

func TestAnswersOfRemoteHostsAreBounded(t *testing.T) {
	c := remote(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = io.WriteString(w, `[{"Id":"`)
			flood(w, "a", 200<<20)
			_, _ = io.WriteString(w, `"}]`)
		case strings.HasSuffix(r.URL.Path, "/events"):
			for range 100 {
				_, _ = fmt.Fprintf(w, `{"Type":"container","Action":"%s"}`+"\n", strings.Repeat("x", 100<<10))
			}
			_, _ = io.WriteString(w, `{"Type":"`)
			flood(w, "a", 200<<20)
		case strings.HasSuffix(r.URL.Path, "/images/create"):
			_, _ = io.WriteString(w, `{"status":"x"}{"status":"`)
			flood(w, "a", 200<<20)
		case strings.HasSuffix(r.URL.Path, "/volumes"):
			_, _ = io.WriteString(w, `{"Volumes":[{"Name":"`+strings.Repeat("v", 4<<20)+`"}]}`)
		case strings.HasSuffix(r.URL.Path, "/logs"):
			flood(w, "log line\n", 80<<20)
		case strings.HasSuffix(r.URL.Path, "/archive"):
			w.Header().Set("X-Docker-Container-Path-Stat", "e30=")
			flood(w, "x", 80<<20)
		}
	})
	ctx := context.Background()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := c.ContainerList(ctx, client.ContainerListOptions{}); !errors.Is(err, ErrAnswerTooLarge) {
		t.Errorf("container list: %v", err)
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 300<<20 {
		t.Errorf("container list allocated %d MiB", n>>20)
	}
	ev := c.Events(ctx, client.EventsListOptions{})
	n := 0
	for err := error(nil); err == nil; {
		select {
		case <-ev.Messages:
			n++
		case err = <-ev.Err:
			if !errors.Is(err, ErrAnswerTooLarge) {
				t.Errorf("events: %v", err)
			}
		}
	}
	if n != 100 {
		t.Errorf("%d events before the large one, want 100", n)
	}
	pull, err := c.ImagePull(ctx, "busybox", client.ImagePullOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := WaitPull(ctx, pull); !errors.Is(err, ErrAnswerTooLarge) {
		t.Errorf("pull: %v", err)
	}
	_ = pull.Close()
	// Many answers one after the other on the same connection are no problem.
	for range 40 {
		if _, err := c.VolumeList(ctx, client.VolumeListOptions{}); err != nil {
			t.Fatalf("volumes: %v", err)
		}
	}
	// Streams pass on as much as there is.
	rc, err := c.ContainerLogs(ctx, "x", client.ContainerLogsOptions{ShowStdout: true})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := io.Copy(io.Discard, rc); err != nil || n < 79<<20 {
		t.Errorf("logs: %d %v", n, err)
	}
	ar, err := c.CopyFromContainer(ctx, "x", client.CopyFromContainerOptions{SourcePath: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := io.Copy(io.Discard, ar.Content); err != nil || n < 80<<20 {
		t.Errorf("archive: %d %v", n, err)
	}
}

// All answers of a host that are read at the same time share one limit.
func TestAnswersShareTheLimitOfTheHost(t *testing.T) {
	l := &hostLimits{}
	open := func(n int64) (*hostConn, error) {
		a, b := net.Pipe()
		go func() { flood(b, "x", int(n)); _ = b.Close() }()
		c := &hostConn{Conn: a, l: l}
		c.begin(false)
		_, err := io.CopyN(io.Discard, c, n)
		return c, err
	}
	var cs []*hostConn
	for i := range 4 {
		c, err := open(30 << 20)
		if (err != nil) != (i == 3) {
			t.Fatalf("answer %d: %v", i, err)
		}
		cs = append(cs, c)
	}
	for _, c := range cs {
		_ = c.Close()
		_ = c.Close()
	}
	if n := l.inUse.Load(); n != 0 {
		t.Fatalf("%d bytes left", n)
	}
}

func TestMessagesKeepTheStream(t *testing.T) {
	src := strings.Repeat(`{"a":"x\"}{","b":[1,{"c":2}]} `, 300000) // 9 MB
	dec := json.NewDecoder(Messages(strings.NewReader(src)))
	n := 0
	for {
		var v map[string]any
		if err := dec.Decode(&v); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			break
		}
		n++
	}
	if n != 300000 {
		t.Fatalf("%d messages", n)
	}
}

func frame(stream byte, size uint32, data string) string {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], size)
	return string(h) + data
}

func TestStdCopy(t *testing.T) {
	var out, errOut bytes.Buffer
	long := strings.Repeat("0123456789", 10000)
	src := frame(1, 5, "hello") + frame(2, 3, "err") + frame(1, 0, "") + frame(1, uint32(len(long)), long)
	if n, err := StdCopy(&out, &errOut, strings.NewReader(src)); err != nil || n != int64(8+len(long)) || out.String() != "hello"+long || errOut.String() != "err" {
		t.Fatalf("%d %v %q", n, err, errOut.String())
	}
	// A frame that claims 4 GiB costs nothing.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := StdCopy(io.Discard, io.Discard, strings.NewReader(frame(1, 1<<32-1, "x"))); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Fatalf("%d bytes allocated for a claimed frame", n)
	}
	if _, err := StdCopy(io.Discard, io.Discard, strings.NewReader(frame(3, 4, "boom"))); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("system error: %v", err)
	}
	if _, err := StdCopy(io.Discard, io.Discard, strings.NewReader(frame(9, 4, "boom"))); err == nil {
		t.Fatal("unknown stream accepted")
	}
}

// A terminal on a remote host is one upgraded connection: it has no limit,
// and the end of the input still reaches the host.
func TestTerminalsPassTheLimits(t *testing.T) {
	const size = maxInUse + 8<<20
	c := remote(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.WriteString(conn, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
		in, _ := io.ReadAll(rw) // until the client closes its side
		if string(in) != "ls\n" {
			t.Errorf("input %q", in)
		}
		flood(conn, "x", size)
	})
	att, err := c.ContainerAttach(context.Background(), "x", client.ContainerAttachOptions{Stream: true, Stdin: true, Stdout: true})
	if err != nil {
		t.Fatal(err)
	}
	defer att.Close()
	if _, err := io.WriteString(att.Conn, "ls\n"); err != nil {
		t.Fatal(err)
	}
	if err := att.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if n, err := io.Copy(io.Discard, att.Reader); err != nil || n < size {
		t.Fatalf("%d bytes: %v", n, err)
	}
}
