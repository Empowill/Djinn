package server

import (
	"net/http"
	"sync"
)

// KeepPipes marks close-on-exec the pipe the window's engine reads a response from, as soon as it exists. On Linux,
// Wails (v3.0.0-beta.28, internal/assetserver/webview, pipe) answers each wails:// request through a pipe made
// without FD_CLOEXEC: every process Djinn starts while a response is open (git, a worker, the microphone's
// pw-record) keeps a copy of its writing end, and the page sees the response end only once the last of them exits.
// A stream stopped stayed open on the page (the dictation of a field waited out its 3 s, W1932), and a unary call
// made at the moment a long-lived process started waited as long as it lived. The pipe is made when the response's
// header is written: KeepPipes marks the pipes left inheritable right after. A process started between the two
// still inherits it, for that moment only; a pipe a process of Djinn's own gets on purpose is set on the child's
// side, after the fork, and stays untouched.
func KeepPipes(h http.Handler) http.Handler {
	if !pipesLeak {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(&keepPipes{ResponseWriter: w}, r)
	})
}

// keepPipes marks the pipes after the first write of a response's header, which makes its pipe.
type keepPipes struct {
	http.ResponseWriter
	once sync.Once
}

func (w *keepPipes) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
	w.once.Do(markPipes)
}

func (w *keepPipes) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.once.Do(markPipes)
	return n, err
}

// Flush flushes the writer beneath, which has nothing held back on wails://.
func (w *keepPipes) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the writer beneath.
func (w *keepPipes) Unwrap() http.ResponseWriter { return w.ResponseWriter }
