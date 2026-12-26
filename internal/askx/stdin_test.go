package askx

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func withStdinWait(t *testing.T, d time.Duration) {
	old := stdinWait
	stdinWait = d
	t.Cleanup(func() { stdinWait = old })
}

// A coding agent may start askx with a socket on stdin that it never writes to and never closes.
func TestStdin_ASilentSocketIsLeftWhenTheCallHasItsInput(t *testing.T) {
	withStdinWait(t, 30*time.Millisecond)
	for name, co := range map[string]*callOpts{"prompt": {prompt: "x"}, "file": {files: []string{"a.txt"}}} {
		open, w := io.Pipe()
		defer w.Close()
		var se bytes.Buffer
		b, err := io.ReadAll(callStdin(IO{Stdin: open, StdinPiped: true, StdinSocket: true, Stderr: &se}, co))
		if err != nil || len(b) != 0 || !strings.Contains(se.String(), "goes on without it") {
			t.Fatalf("%s: %q %v %q", name, b, err, se.String())
		}
	}
}

// saidWriter says when something was written to it.
type saidWriter struct {
	bytes.Buffer
	once sync.Once
	said chan struct{}
}

func (w *saidWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.once.Do(func() { close(w.said) })
	return n, err
}

// Input that comes late is never dropped: a pipe, or a socket the call cannot do without.
func TestStdin_LateInputIsWaitedFor(t *testing.T) {
	withStdinWait(t, 20*time.Millisecond)
	for name, c := range map[string]struct {
		socket bool
		co     *callOpts
	}{
		"pipe":              {false, &callOpts{prompt: "x"}},
		"socket, no prompt": {true, &callOpts{}},
		"socket, -f -":      {true, &callOpts{prompt: "x", files: []string{"-"}}},
		"socket, --filter":  {true, &callOpts{prompt: "x", filter: true}},
	} {
		r, w := io.Pipe()
		se := &saidWriter{said: make(chan struct{})}
		go func() {
			<-se.said // late is after askx said that it waits
			io.WriteString(w, "late ")
			io.WriteString(w, "input")
			w.Close()
		}()
		b, err := io.ReadAll(callStdin(IO{Stdin: r, StdinPiped: true, StdinSocket: c.socket, Stderr: se}, c.co))
		if err != nil || string(b) != "late input" || !strings.Contains(se.String(), "waiting for stdin") {
			t.Fatalf("%s: %q %v %q", name, b, err, se.String())
		}
	}
}

func TestStdin_InputThatIsThereIsReadInSilence(t *testing.T) {
	big := strings.Repeat("0123456789", 20000)
	for _, in := range []string{"", "short", big} {
		var se bytes.Buffer
		b, err := io.ReadAll(callStdin(IO{Stdin: strings.NewReader(in), StdinPiped: true, StdinSocket: true, Stderr: &se}, &callOpts{prompt: "x"}))
		if err != nil || string(b) != in || se.Len() != 0 {
			t.Fatalf("%d of %d bytes, %v %q", len(b), len(in), err, se.String())
		}
	}
}
