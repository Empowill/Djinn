package server

import (
	"context"
	"net/http"
)

// WindowOrigin is the origin of the window's page where Wails serves it, on Linux and macOS: its asset server, at
// wails://localhost.
const WindowOrigin = "wails://localhost"

// TilasmFrames serves the tilasms' files from files, only at their addresses with their keys for token (TilasmAddress),
// and the bridge: any other address is not found, any method but GET and HEAD refused. A file it serves says that
// ancestor may frame it (FrameAncestor).
//
// It is the window's tilasm server on Linux, on a loopback port of its own (W1554): the media player of WebKitGTK reads
// no address of a custom scheme. It refuses wails:// before a byte is read (GStreamer's isProtocolAllowed), and
// GStreamer has no source for it once allowed ("No URI handler implemented"): a sound or a video of a tilasm framed at
// wails://localhost never plays, while the same file plays from http://127.0.0.1. A tilasm framed from this server
// reaches nothing else of Djinn: it holds no service, and a key opens one tilasm.
func TilasmFrames(files http.Handler, token, ancestor string) http.Handler {
	return recovered(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(context.WithValue(r.Context(), frameAncestorKey{}, ancestor))
		if r.URL.Path == TilasmBridge && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			files.ServeHTTP(w, r)
			return
		}
		if !serveKeyed(files, token, w, r) {
			http.NotFound(w, r)
		}
	}))
}

type frameAncestorKey struct{}

// FrameAncestor is the origin TilasmFrames lets frame the tilasm's file r serves, besides the server's own; empty
// for any other request.
func FrameAncestor(ctx context.Context) string {
	s, _ := ctx.Value(frameAncestorKey{}).(string)
	return s
}
