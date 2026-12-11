package dictation

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func sum(b string) string {
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:])
}

// fakeRemote serves a model of two files and a wheel holding the engine's library, and counts the requests.
func fakeRemote(t *testing.T) (*httptest.Server, []download, engineWheel, *atomic.Int32) {
	t.Helper()
	var wheel bytes.Buffer
	z := zip.NewWriter(&wheel)
	for name, body := range map[string]string{"sherpa_onnx/lib/libengine.so": "engine", "sherpa_onnx/x.py": "x"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"/model/encoder.onnx": "weights", "/model/tokens.txt": "tokens", "/engine.whl": wheel.String()}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	model := []download{{"encoder.onnx", sum("weights"), 7}, {"tokens.txt", sum("tokens"), 6}}
	eng := engineWheel{url: srv.URL + "/engine.whl", sha256: sum(wheel.String()),
		files: []download{{"libengine.so", sum("engine"), 6}}}
	return srv, model, eng, &requests
}

func TestInstallDownloadsOnce(t *testing.T) {
	t.Parallel()
	srv, model, wheel, requests := fakeRemote(t)
	p := PathsIn(t.TempDir())
	var last, total int64
	err := p.install(t.Context(), srv.Client(), func(d, tot int64) { last, total = d, tot }, srv.URL+"/model/", model, wheel)
	if err != nil {
		t.Fatal(err)
	}
	if last != total || total != 7+6+6 {
		t.Errorf("progress ended at %d of %d, want 19 of 19", last, total)
	}
	if !present(p.Model, model) || !present(p.Engine, wheel.files) {
		t.Fatal("files not in place")
	}
	if b, _ := os.ReadFile(filepath.Join(p.Engine, "libengine.so")); string(b) != "engine" {
		t.Errorf("engine library holds %q", b)
	}
	if entries, _ := os.ReadDir(filepath.Dir(p.Engine)); len(entries) != 2 {
		t.Errorf("dictation folder holds %d entries, want the model and the engine only (no archive left)", len(entries))
	}
	n := requests.Load()
	if err := p.install(t.Context(), srv.Client(), nil, srv.URL+"/model/", model, wheel); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != n {
		t.Errorf("a second install made %d requests, want none", requests.Load()-n)
	}
}

func TestInstallRefusesABadChecksum(t *testing.T) {
	t.Parallel()
	srv, model, wheel, _ := fakeRemote(t)
	model[1].sha256 = sum("other tokens")
	p := PathsIn(t.TempDir())
	err := p.install(t.Context(), srv.Client(), nil, srv.URL+"/model/", model, wheel)
	if err == nil || !strings.Contains(err.Error(), "file refused") {
		t.Fatalf("install with a wrong checksum: %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(p.Model, "tokens.txt")); !os.IsNotExist(err) {
		t.Error("the refused file was kept")
	}
	if entries, _ := os.ReadDir(p.Model); len(entries) != 1 {
		t.Errorf("model folder holds %d files, want the one checked (no partial file)", len(entries))
	}
}

func TestInstallWithoutEngineForTheSystem(t *testing.T) {
	t.Parallel()
	srv, model, _, _ := fakeRemote(t)
	err := PathsIn(t.TempDir()).install(t.Context(), srv.Client(), nil, srv.URL+"/model/", model, engineWheel{})
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("install without an engine: %v, want ErrUnsupported", err)
	}
}
