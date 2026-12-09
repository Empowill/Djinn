package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/empowill/djinn/internal/server"
)

// TestTilasmFrames: the window's tilasm server on Linux (W1554) serves a tilasm's files at its address with its key,
// and the bridge, telling the files the window may frame them; nothing else of Djinn, with or without a credential.
func TestTilasmFrames(t *testing.T) {
	t.Parallel()
	const id = "01a1223a-ae45-728f-8c37-c005eee91edb"
	const origin = "http://127.0.0.1:4000"
	var served []string
	var ancestors []string
	files := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served = append(served, r.URL.Path)
		ancestors = append(ancestors, server.FrameAncestor(r.Context()))
	})
	h := server.TilasmFrames(files, token, server.WindowOrigin)
	address := strings.TrimPrefix(server.TilasmAddress(origin, token, id), origin)

	// Its page and its sound, from the frame: no cookie, no credential, Origin null.
	for _, target := range []string{address, address + "sons/chat.ogg"} {
		rec, _ := get(t, h, target, http.Header{"Origin": {"null"}, "Range": {"bytes=0-1445"}})
		if want := "/tilasm/" + id + "/" + strings.TrimPrefix(target, address); rec.Code != http.StatusOK ||
			served[len(served)-1] != want || ancestors[len(ancestors)-1] != server.WindowOrigin {
			t.Fatalf("%s: %d, served %v with ancestors %q, want %s framed by %s", target, rec.Code, served, ancestors,
				want, server.WindowOrigin)
		}
	}
	if rec, _ := get(t, h, server.TilasmBridge, http.Header{"Origin": {"null"}}); rec.Code != http.StatusOK ||
		served[len(served)-1] != server.TilasmBridge {
		t.Fatalf("the bridge: %d, served %v", rec.Code, served)
	}
	n := len(served)

	// Another tilasm's key, a wrong key: refused. The tilasm without its key, the interface, a service, the
	// documentation, even with the token as a bearer or a cookie: not found.
	for target, status := range map[string]int{
		"/tilasm/01a1223a-ae45-728f-8c37-c005eee91ede/@" + server.FrameKey(token, id) + "/index.html": http.StatusUnauthorized,
		"/tilasm/" + id + "/@" + strings.Repeat("0", 32) + "/index.html":                              http.StatusUnauthorized,
		"/tilasm/" + id + "/index.html":                                                               http.StatusNotFound,
		"/":                                                                                           http.StatusNotFound,
		"/?token=" + token:                                                                            http.StatusNotFound,
		"/plan.v1.WishService/List":                                                                   http.StatusNotFound,
		"/docs/":                                                                                      http.StatusNotFound,
	} {
		header := http.Header{"Authorization": {"Bearer " + token}, "Cookie": {"djinn_token_4000=" + token}}
		if rec, _ := get(t, h, target, header); rec.Code != status {
			t.Errorf("%s: %d, want %d", target, rec.Code, status)
		}
	}
	// A write, with the key or to the bridge: refused.
	for _, target := range []string{address + "index.html", server.TilasmBridge} {
		req := httptest.NewRequest(http.MethodPost, target, nil)
		rec := httptest.NewRecorder()
		if h.ServeHTTP(rec, req); rec.Code < 400 {
			t.Errorf("POST %s: %d, want refused", target, rec.Code)
		}
	}
	if len(served) != n {
		t.Errorf("served past the refusals: %v", served[n:])
	}

	// The main server marks no ancestor.
	ancestors = nil
	if get(t, server.Guard(files, token, origin), address, nil); len(ancestors) != 1 || ancestors[0] != "" {
		t.Errorf("the main server's frame: ancestors %q, want none", ancestors)
	}
}
