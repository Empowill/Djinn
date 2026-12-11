//go:build linux

package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/empowill/djinn/internal/server"
)

// pipeWriter answers as Wails does on Linux's wails://: its header makes a pipe without FD_CLOEXEC, whose reading end
// is the page's, and its end closes the writing end.
type pipeWriter struct {
	header http.Header
	read   *os.File
	write  *os.File
}

func (w *pipeWriter) Header() http.Header { return w.header }

func (w *pipeWriter) WriteHeader(int) {
	if w.write != nil {
		return
	}
	var p [2]int
	if err := syscall.Pipe2(p[:], 0); err != nil {
		panic(err)
	}
	w.read, w.write = os.NewFile(uintptr(p[0]), "read"), os.NewFile(uintptr(p[1]), "write")
}

func (w *pipeWriter) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.write.Write(b)
}

// TestKeepPipes: a process started while a wails:// response is open does not keep it open. Before (W1932), a
// dictation stopped in the window stayed "stopping" its 3 s: the git or the worker Djinn started meanwhile held the
// writing end of its stream, and the page saw no end. The process lives on after the response; the page reads its end
// at once. Serial: it starts a process, which inherits whatever is open in the test binary at that moment.
func TestKeepPipes(t *testing.T) {
	var started *exec.Cmd
	h := server.KeepPipes(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("listening"))
		started = exec.Command("sleep", "30")
		if err := started.Start(); err != nil {
			t.Error(err)
		}
	}))
	w := &pipeWriter{header: http.Header{}}
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", nil))
	t.Cleanup(func() {
		if started != nil && started.Process != nil {
			_ = started.Process.Kill()
			_ = started.Wait()
		}
	})
	_ = w.write.Close() // The response ends.

	got := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(w.read)
		got <- string(b)
	}()
	select {
	case b := <-got:
		if b != "listening" {
			t.Errorf("the page read %q, want %q", b, "listening")
		}
	case <-time.After(time.Second):
		t.Fatal("the response did not end for the page: the process started meanwhile holds its pipe")
	}
	_ = w.read.Close()
}
