package main

import (
	"bytes"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/empowill/djinn/internal/server"
)

// framesFrom lets the pages of the interface h serves frame origin, besides their own origin: the first "frame-src "
// of a page, in the policy the build writes in its head (src/renderer-policy.ts, its quotes written &#39;), names
// origin first. origin is the window's tilasm server on Linux (server.TilasmFrames, W1554), whose port is known once
// djinn up runs.
//
// A page is a GET with no extension, or .html, outside the tilasms' and the documentation's: it is held whole, and sent
// again in full each time, without its ETag, since a page the window kept from an earlier start names an earlier
// port. Everything else, the Connect streams first, passes untouched.
func framesFrom(h http.Handler, origin string) http.Handler {
	if origin == "" {
		return h
	}
	widened := []byte("frame-src " + origin + " ")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if ext := path.Ext(p); r.Method != http.MethodGet || (ext != "" && ext != ".html") ||
			strings.HasPrefix(p, server.TilasmPrefix) || strings.HasPrefix(p, server.DocsPath) {
			h.ServeHTTP(w, r)
			return
		}
		r = r.Clone(r.Context())
		r.Header.Del("If-None-Match")
		r.Header.Del("If-Modified-Since")
		page := &heldPage{header: http.Header{}, code: http.StatusOK}
		h.ServeHTTP(page, r)
		body := page.body.Bytes()
		if strings.HasPrefix(page.header.Get("Content-Type"), "text/html") {
			body = bytes.Replace(body, []byte("frame-src "), widened, 1)
			page.header.Del("Etag")
			page.header.Set("Content-Length", strconv.Itoa(len(body)))
		}
		for k, v := range page.header {
			w.Header()[k] = v
		}
		w.WriteHeader(page.code)
		_, _ = w.Write(body)
	})
}

// heldPage holds a page until it is complete.
type heldPage struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (p *heldPage) Header() http.Header         { return p.header }
func (p *heldPage) WriteHeader(code int)        { p.code = code }
func (p *heldPage) Write(b []byte) (int, error) { return p.body.Write(b) }
