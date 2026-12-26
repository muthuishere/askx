package askx

import (
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

// stdinWait is how long a call waits for the first byte of stdin before it says so.
var stdinWait = 3 * time.Second

// waitingStdin reads the stdin of a call and does not wait in silence. A coding agent often starts a
// command with a stdin that it never writes to and never closes. When stdin is a socket, which is
// what Node gives a child process, and the call has its input already, the call goes on without it.
// A shell pipe is different: the command in front of askx may still be working, so askx waits for as
// long as it takes and only says what it is waiting for.
type waitingStdin struct {
	in     io.Reader
	stderr io.Writer
	leave  bool // stdin may be left unread

	once sync.Once
	pr   *io.PipeReader
	eof  bool
}

// callStdin wraps the stdin of a call. The prompt has to be known by then.
func callStdin(o IO, co *callOpts) io.Reader {
	if o.Stdin == nil || !o.StdinPiped {
		return o.Stdin
	}
	has := co.prompt != "" || len(co.files) > 0
	if co.filter { // stdin holds the items, unless files do
		has = len(co.files) > 0
	}
	return &waitingStdin{in: o.Stdin, stderr: o.Stderr, leave: o.StdinSocket && has && !slices.Contains(co.files, "-")}
}

func (w *waitingStdin) Read(p []byte) (int, error) {
	w.once.Do(w.start)
	if w.eof {
		return 0, io.EOF
	}
	return w.pr.Read(p)
}

// start waits for the first bytes, the end of stdin or the time limit.
func (w *waitingStdin) start() {
	pr, pw := io.Pipe()
	w.pr = pr
	first := make(chan struct{})
	go func() {
		buf := make([]byte, 32*1024)
		n, err := w.in.Read(buf)
		close(first)
		if n > 0 {
			if _, werr := pw.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err == nil {
			_, err = io.Copy(pw, w.in)
		}
		pw.CloseWithError(err) // nil and io.EOF are both the end
	}()
	timer := time.NewTimer(stdinWait)
	defer timer.Stop()
	select {
	case <-first:
	case <-timer.C:
		select {
		case <-first: // it came just in time: with both ready, select takes either
			return
		default:
		}
		if w.leave {
			w.eof = true
			pr.Close()
			fmt.Fprintf(w.stderr, "askx: nothing came on stdin in %s, so the call goes on without it (-f - waits for it, </dev/null skips this wait)\n", stdinWait)
			return
		}
		fmt.Fprintln(w.stderr, "askx: waiting for stdin to end; if there is no input for this call, run it with </dev/null")
	}
}
