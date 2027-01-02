package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stencil-hq/tern/sdk/go/tern"
	"golang.org/x/net/websocket"
)

// serveEnv restores what runServe unsets from the test process's environment.
func serveEnv(t *testing.T) {
	t.Helper()
	for _, name := range serveUnsetEnv {
		t.Setenv(name, os.Getenv(name))
	}
}

// A serve writes its endpoint, refuses a client with the wrong token or protocol, tells a client why it cannot open the Pane
// the client asked for, keeps a second serve of the same endpoint file out, and removes its endpoint when it stops.
func TestServeEndpointLockAndHandshake(t *testing.T) {
	serveEnv(t)
	file := filepath.Join(t.TempDir(), "serve.json")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runServe(ctx, []string{"--endpoint-file", file}, &bytes.Buffer{}) }()

	var ep serveEndpoint
	deadline := time.Now().Add(10 * time.Second)
	for {
		text, err := os.ReadFile(file)
		if err == nil && json.Unmarshal(text, &ep) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no endpoint file: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ep.Protocol != serveProtocol || ep.Token == "" || !strings.HasPrefix(ep.URL, "ws://127.0.0.1:") {
		t.Fatalf("endpoint = %+v", ep)
	}
	own := strconv.Itoa(serveProtocol)
	for name, query := range map[string]string{
		"wrong token":    "?token=nope&protocol=" + own,
		"wrong protocol": "?token=" + ep.Token + "&protocol=" + strconv.Itoa(serveProtocol+1),
		"no protocol":    "?token=" + ep.Token,
	} {
		if ws, err := websocket.Dial(ep.URL+query, "", "http://localhost/"); err == nil {
			ws.Close()
			t.Errorf("%s: connected, want refused", name)
		}
	}
	for query, reason := range map[string]string{
		"&cwd=relative":                  `client folder "relative" is not absolute`,
		"&cwd=/tmp&page=jobs":            `not "jobs"`,
		"&cwd=/tmp&issue=demo%23ab12":    "<project>/<short_id>",
		"&cwd=/tmp&issue=demo/ab12&page": "\x1b_tsp;q;", // a valid ask opens a Pane: its hello, no reason
		"&cwd=/tmp&page=board":           "\x1b_tsp;q;",
		"&cwd=/tmp&page=inbox":           "\x1b_tsp;q;",
	} {
		ws, err := websocket.Dial(ep.URL+"?token="+ep.Token+"&protocol="+own+query, "", "http://localhost/")
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		var got string
		ws.SetReadDeadline(time.Now().Add(2 * time.Second)) //nolint:errcheck // the read below fails either way
		err = websocket.Message.Receive(ws, &got)
		ws.Close()
		if err != nil || !strings.Contains(got, reason) {
			t.Errorf("%s: %q, %v, want a message with %q", query, got, err, reason)
		}
	}

	err := runServe(context.Background(), []string{"--endpoint-file", file}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "already runs") {
		t.Fatalf("second serve: %v, want already runs", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve stopped with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("endpoint file left behind: %v", err)
	}
}

// readFrames reads ws frame by frame, passing each one's payload type and bytes to until, and returns the error that ended the
// reading: errStopReading when until returned true, the connection's own error otherwise.
func readFrames(ws *websocket.Conn, until func(typ byte, msg []byte) bool) error {
	codec := websocket.Codec{Unmarshal: func(data []byte, typ byte, _ any) error {
		if until(typ, data) {
			return errStopReading
		}
		return nil
	}}
	for {
		if err := codec.Receive(ws, nil); err != nil {
			return err
		}
	}
}

var errStopReading = errors.New("stop reading")

// answerHello sends the hello reply of a terminal that speaks the wire, as a client does when it is handed the query.
func answerHello(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	body, err := tern.Marshal(map[string]any{"r": "hello", "v": tern.ProtocolVersion, "term": "test", "ver": "1", "kinds": []string{"text"}, "features": []string{}, "apc": tern.DefaultAPC, "credits": 1 << 20, "cols": 80})
	if err != nil {
		t.Fatal(err)
	}
	reply := tern.Encode(tern.VerbReply, nil, body, tern.DefaultAPC, "")
	if err := websocket.Message.Send(ws, append([]byte{'i'}, reply...)); err != nil {
		t.Fatal(err)
	}
}

// watchedBinary makes a file serve takes for the binary it was started from, watched every 20 ms, and returns it with its
// directory.
func watchedBinary(t *testing.T) (dir, bin string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "tern-kata")
	if err := os.WriteFile(bin, []byte("one"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldBinary, oldGone, oldEvery, oldProbe := serveBinary, serveImageGone, serveWatchEvery, serveProbe
	t.Cleanup(func() {
		serveBinary, serveImageGone, serveWatchEvery, serveProbe = oldBinary, oldGone, oldEvery, oldProbe
	})
	serveBinary = func() (string, error) { return bin, nil }
	serveImageGone = notGone
	serveWatchEvery = 20 * time.Millisecond
	serveProbe = func(context.Context, string) bool { return true }
	return dir, bin
}

// replaceBinary puts another file that runs at bin's path.
func replaceBinary(bin string) error {
	next := bin + ".next"
	if err := os.WriteFile(next, []byte("one"), 0o755); err != nil {
		return err
	}
	return os.Rename(next, bin)
}

// When the binary serve started from is replaced, serve says so, cuts a running Pane with no message and no surface close,
// removes its endpoint file, frees its lock and returns nil.
func TestServeStopsWhenItsBinaryIsReplaced(t *testing.T) {
	serveEnv(t)
	dir, bin := watchedBinary(t)

	file := filepath.Join(dir, "serve.json")
	var out bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- runServe(ctx, []string{"--endpoint-file", file}, &out) }()
	var ep serveEndpoint
	deadline := time.Now().Add(10 * time.Second)
	for {
		text, err := os.ReadFile(file)
		if err == nil && json.Unmarshal(text, &ep) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no endpoint file: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	ws, err := websocket.Dial(ep.URL+"?token="+ep.Token+"&protocol="+strconv.Itoa(serveProtocol)+"&cwd=/tmp&page=inbox", "", "http://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck // the reads below fail either way
	if err := readFrames(ws, func(_ byte, msg []byte) bool { return bytes.Contains(msg, []byte("\x1b_tsp;q;")) }); !errors.Is(err, errStopReading) {
		t.Fatalf("no hello query: %v", err)
	}
	answerHello(t, ws)
	if err := readFrames(ws, func(typ byte, msg []byte) bool {
		if typ != websocket.BinaryFrame {
			t.Fatalf("text frame %q before the replacement", msg)
		}
		return bytes.Contains(msg, []byte("\x1b_tsp;o;"))
	}); !errors.Is(err, errStopReading) {
		t.Fatalf("the Pane never opened its surface: %v", err)
	}

	if err := replaceBinary(bin); err != nil {
		t.Fatal(err)
	}

	// The Pane is cut: every frame until the read fails is binary pty output, none a failure reason or a surface close.
	err = readFrames(ws, func(typ byte, msg []byte) bool {
		if typ != websocket.BinaryFrame {
			t.Errorf("text frame %q: the Pane failed", msg)
		}
		if bytes.Contains(msg, []byte("\x1b_tsp;x;")) {
			t.Errorf("surface closed, not cut: %q", msg)
		}
		return false
	})
	if errors.Is(err, errStopReading) || err == nil {
		t.Fatalf("read ended with %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve stopped with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("endpoint file left behind: %v", err)
	}
	if want := "tern-kata serve: " + bin + " was replaced"; !strings.Contains(out.String(), want) {
		t.Fatalf("output %q lacks %q", out.String(), want)
	}
	serveBinary = func() (string, error) { return "", errors.New("no watch") }
	second := make(chan error, 1)
	ctx2, cancel2 := context.WithCancel(context.Background())
	t.Cleanup(cancel2)
	var out2 bytes.Buffer
	go func() { second <- runServe(ctx2, []string{"--endpoint-file", file}, &out2) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(file); err == nil {
			break
		}
		select {
		case err := <-second:
			t.Fatalf("second serve: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("second serve did not start")
		}
	}
	cancel2()
	if err := <-second; err != nil {
		t.Fatalf("second serve stopped with %v", err)
	}
	if !strings.Contains(out2.String(), "not watching for a replaced binary: no watch") {
		t.Fatalf("output %q does not say the watch is off", out2.String())
	}
}

// A binary replaced while serve is still printing where its endpoint is: the line that says so is written after that one,
// never into it.
func TestServeSerialisesItsOutput(t *testing.T) {
	serveEnv(t)
	dir, bin := watchedBinary(t)
	out := &overlapWriter{other: make(chan struct{}, 1), during: func() {
		if err := replaceBinary(bin); err != nil {
			t.Error(err)
		}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- runServe(ctx, []string{"--endpoint-file", filepath.Join(dir, "serve.json")}, out) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve stopped with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	if out.overlapped {
		t.Fatal("another write entered while the endpoint line was being written")
	}
	_, after, found := strings.Cut(out.text.String(), "endpoint in ")
	if want := "tern-kata serve: " + bin + " was replaced"; !found || !strings.Contains(after, want) {
		t.Fatalf("output %q, want %q after the endpoint line", out.text.String(), want)
	}
}

// overlapWriter stays inside its Write of the endpoint line for a second after running during, or until another Write
// enters, which it records in overlapped.
type overlapWriter struct {
	during     func()
	other      chan struct{}
	overlapped bool
	mu         sync.Mutex
	text       bytes.Buffer
}

func (w *overlapWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("endpoint in ")) {
		w.during()
		select {
		case <-w.other:
			w.overlapped = true
		case <-time.After(time.Second):
		}
	} else {
		select {
		case w.other <- struct{}{}:
		default:
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.Write(p)
}

// When the binary's identity cannot be taken, serve runs without the watch and says so.
func TestServeSaysWhenItCannotWatch(t *testing.T) {
	serveEnv(t)
	oldBinary := serveBinary
	t.Cleanup(func() { serveBinary = oldBinary })
	missing := filepath.Join(t.TempDir(), "gone", "tern-kata")
	serveBinary = func() (string, error) { return missing, nil }
	file := filepath.Join(t.TempDir(), "serve.json")
	var out bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- runServe(ctx, []string{"--endpoint-file", file}, &out) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(file); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("serve did not start")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve stopped with %v", err)
	}
	if want := "tern-kata serve: not watching " + missing + " for a replacement: "; !strings.Contains(out.String(), want) {
		t.Fatalf("output %q lacks %q", out.String(), want)
	}
}

// serve keeps --endpoint-file and --help for itself and hands the Pane's arguments on; it refuses what only a Tern Pane or a
// subcommand takes.
func TestServeArguments(t *testing.T) {
	serveEnv(t)
	var out bytes.Buffer
	if err := runServe(context.Background(), []string{"--help"}, &out); err != nil || !strings.HasPrefix(out.String(), "usage: tern-kata serve") {
		t.Fatalf("--help: %v, %q", err, out.String())
	}
	file, help, rest, err := serveArgs([]string{"--as", "bob", "--endpoint-file=/x/e.json", "--issue", "demo/ab12"})
	if err != nil || help || file != "/x/e.json" || strings.Join(rest, " ") != "--as bob --issue demo/ab12" {
		t.Fatalf("serveArgs = %q, %v, %q, %v", file, help, rest, err)
	}
	for _, args := range [][]string{{"--endpoint-file"}, {"--endpoint-file="}, {"--endpoint-file", "--as", "bob"}, {"demo/ab12"}, {"worker", "status"}, {"--", "--wide"}} {
		err := runServe(context.Background(), args, &bytes.Buffer{})
		if _, refused := errors.AsType[usageError](err); !refused {
			t.Errorf("serve %q: %v, want a usage error", args, err)
		}
	}
}

// A stdout nobody drains does not keep a replaced serve running, whether it stops taking output at the line that says where
// the endpoint is or at the one that says the binary was replaced.
func TestServeStopsWhenNobodyReadsItsOutput(t *testing.T) {
	t.Run("stopped by a signal", func(t *testing.T) {
		serveEnv(t)
		reached, release := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() { close(release) })
		out := writerFunc(func(p []byte) (int, error) {
			if bytes.Contains(p, []byte("endpoint in ")) {
				close(reached)
				<-release
			}
			return len(p), nil
		})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() {
			done <- runServe(ctx, []string{"--endpoint-file", filepath.Join(t.TempDir(), "serve.json")}, out)
		}()
		select {
		case <-reached:
		case <-time.After(10 * time.Second):
			t.Fatal("serve never said where its endpoint is")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("serve stopped with %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("serve did not stop")
		}
	})
	for _, stuck := range []string{"endpoint in ", "was replaced"} {
		t.Run(stuck, func(t *testing.T) {
			serveEnv(t)
			dir, bin := watchedBinary(t)
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			out := writerFunc(func(p []byte) (int, error) {
				if bytes.Contains(p, []byte("endpoint in ")) {
					if err := replaceBinary(bin); err != nil {
						t.Error(err)
					}
				}
				if bytes.Contains(p, []byte(stuck)) {
					<-release
				}
				return len(p), nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			done := make(chan error, 1)
			go func() { done <- runServe(ctx, []string{"--endpoint-file", filepath.Join(dir, "serve.json")}, out) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("serve stopped with %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("serve did not stop")
			}
		})
	}
}

// A stop that arrives while serve is saying its binary was replaced: the line is out before serve returns.
func TestServeWritesNothingAfterItReturns(t *testing.T) {
	serveEnv(t)
	dir, bin := watchedBinary(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	returned := make(chan struct{})
	late := make(chan bool, 1)
	out := writerFunc(func(p []byte) (int, error) {
		if bytes.Contains(p, []byte("endpoint in ")) {
			if err := replaceBinary(bin); err != nil {
				t.Error(err)
			}
		}
		if bytes.Contains(p, []byte("was replaced")) {
			cancel()
			// Room for a serve that does not wait for this write to return first.
			select {
			case <-returned:
				late <- true
			case <-time.After(500 * time.Millisecond):
				late <- false
			}
		}
		return len(p), nil
	})
	done := make(chan error, 1)
	go func() {
		err := runServe(ctx, []string{"--endpoint-file", filepath.Join(dir, "serve.json")}, out)
		close(returned)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve stopped with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	select {
	case after := <-late:
		if after {
			t.Fatal("serve returned while the line was still being written")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the replacement was never said")
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A replaced serve whose stdout has lost its reader removes its endpoint file before the write of that line ends it.
func TestAReplacedServeWithAClosedStdoutRemovesItsEndpoint(t *testing.T) {
	if file := os.Getenv("TERN_KATA_SERVE_ENDPOINT"); file != "" {
		serveEnv(t)
		_, bin := watchedBinary(t)
		go func() {
			// The parent closes stdin once it has closed the other end of stdout.
			io.Copy(io.Discard, os.Stdin) //nolint:errcheck // an error ends the wait as well
			if err := replaceBinary(bin); err != nil {
				t.Error(err)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		// Exits here, as the test's own result line would go to the closed stdout.
		if err := runServe(ctx, []string{"--endpoint-file", file}, os.Stdout); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
	file := filepath.Join(t.TempDir(), "serve.json")
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), "TERN_KATA_SERVE_ENDPOINT="+file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.Contains(line, "endpoint in ") {
		cmd.Process.Kill() //nolint:errcheck // the test has failed
		t.Fatalf("first line %q: %v\n%s", line, err, stderr.String())
	}
	stdout.Close()
	stdin.Close()
	ended := cmd.Wait()
	if _, err := os.Stat(file); ended != nil || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("serve ended with %v; endpoint file: %v\n%s", ended, err, stderr.String())
	}

	// A reader gone before the first line: serve cannot say where its endpoint is, and leaves none.
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	cmd = exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), "TERN_KATA_SERVE_ENDPOINT="+file)
	cmd.Stdout = writer
	ended = cmd.Run()
	writer.Close()
	if exit, ok := errors.AsType[*exec.ExitError](ended); !ok || !exit.Exited() {
		t.Errorf("serve ended with %v, want an exit of its own", ended)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("endpoint file left behind: %v", err)
	}
}
