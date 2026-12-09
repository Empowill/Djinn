package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/empowill/djinn/internal/server"
)

// TestFramesFrom: the window's pages name the tilasm server in frame-src, sent whole each time with no ETag; the
// tilasms' files, the documentation, the files of the interface and the calls pass untouched (W1554).
func TestFramesFrom(t *testing.T) {
	t.Parallel()
	// As the build writes it: its quotes as &#39;.
	const policy = `<meta http-equiv="Content-Security-Policy" content="default-src &#39;self&#39;; frame-src &#39;self&#39;; object-src &#39;none&#39;">`
	var conditional []string
	h := framesFrom(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conditional = append(conditional, r.Header.Get("If-None-Match"))
		w.Header().Set("Etag", `"a"`)
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte("// frame-src "))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<head>" + policy + "</head><p>frame-src </p>"))
	}), "http://127.0.0.1:4100")

	for _, target := range []string{"/", "/index.html", "/wish/01a1223a"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("If-None-Match", `"a"`)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		want := "<head>" + strings.Replace(policy, "frame-src &#39;self&#39;", "frame-src http://127.0.0.1:4100 &#39;self&#39;", 1) +
			"</head><p>frame-src </p>"
		if rec.Code != http.StatusOK || rec.Body.String() != want || rec.Header().Get("Etag") != "" ||
			rec.Header().Get("Content-Length") != strconv.Itoa(len(want)) || conditional[len(conditional)-1] != "" {
			t.Errorf("%s: %d %v %q, asked with If-None-Match %q", target, rec.Code, rec.Header(), rec.Body.String(),
				conditional[len(conditional)-1])
		}
	}
	for _, target := range []string{"/assets/app.js", server.TilasmPrefix + "01a1223a/", server.DocsPath} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if strings.Contains(rec.Body.String(), "4100") || rec.Header().Get("Etag") == "" {
			t.Errorf("%s changed: %v %q", target, rec.Header(), rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/plan.v1.WishService/List", nil))
	if strings.Contains(rec.Body.String(), "4100") {
		t.Errorf("a call changed: %q", rec.Body.String())
	}
	// No tilasm server, as on macOS: the pages as they are.
	page := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(policy))
	})
	rec = httptest.NewRecorder()
	if framesFrom(page, "").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil)); rec.Body.String() != policy {
		t.Errorf("no tilasm server: %q", rec.Body.String())
	}
}
