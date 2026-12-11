package dictation

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
)

// ErrNoModel says the speech model or its engine is not in Djinn's data folder yet: Install downloads them.
var ErrNoModel = errors.New("the dictation model is not installed")

// ErrUnsupported says Djinn has no speech engine for this system yet.
var ErrUnsupported = fmt.Errorf("dictation has no speech engine for %s/%s yet", runtime.GOOS, runtime.GOARCH)

// What dictation downloads, once, into its folder of Djinn's data folder; every file is checked against its SHA-256
// before it is kept. Nothing is downloaded at run time.
//
// The model: NVIDIA's Parakeet TDT 0.6B v3 (CC-BY-4.0), 25 European languages, as exported to ONNX and quantized to
// int8 by sherpa-onnx (Apache-2.0), on Hugging Face at a fixed commit. The developer's bench chose it (Q79, Q81).
const (
	// libVersion is the version of sherpa-onnx whose C API sherpa.go reads.
	libVersion = "2.0.3"
	modelName  = "parakeet-tdt-0.6b-v3-int8"
	modelURL   = "https://huggingface.co/csukuangfj/sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8/resolve/" +
		"ed5d745623472f97cfc2e6c2916ee248798fc5a8/"
	engineName = "sherpa-onnx-" + libVersion
)

type download struct {
	name   string
	sha256 string
	size   int64
}

var modelFiles = []download{
	{"encoder.int8.onnx", "1afbe69c1ffdabee94755f42e4daf1d93549131a3da11356bda84fcef0f2c479", 652282294},
	{"decoder.int8.onnx", "0222a86147299d4dee90edf95b6d13827edb42ad8b7c9cf0b2582f030937c0b5", 11845274},
	{"joiner.int8.onnx", "cbd02f3696e9944970111fb439d9c3fd365a80374565f13f2b9c7007d253fc98", 6355277},
	{"tokens.txt", "d58544679ea4bc6ac563d1f545eb7d474bd6cfa467f0a6e2c1dc1c7d37e3c35d", 93939},
}

// The engine: the shared libraries of sherpa-onnx (Apache-2.0) and ONNX Runtime (MIT), taken from the wheel
// sherpa-onnx-core of PyPI at a fixed version. A system without an entry has no engine (ErrUnsupported): its
// wheel's checksums were never read.
type engineWheel struct {
	url    string
	sha256 string
	files  []download // in the wheel, under sherpa_onnx/lib/
}

var engineWheels = map[string]engineWheel{
	"linux/amd64": {
		url: "https://files.pythonhosted.org/packages/44/a8/339ae6e5edd700c0e3a5a5dbfa64136d186bf1c1c795295fab0df2b57bf7/" +
			"sherpa_onnx_core-2.0.3-py3-none-manylinux2014_x86_64.whl",
		sha256: "3c4e54ed9ac03ef8cc9b7340dc18a1203017bdd0e4ecc9923562560006d881e0",
		files: []download{
			{"libsherpa-onnx-c-api.so", "641cea8ebc697d550212f781852d400a58295b51f4f55ee7854e84a82020fb4e", 5801096},
			{"libonnxruntime.so", "4b3607aebd1784b26b6f9b20e4bd974c7ab8287043e4d095cb7d2cb40b5e566e", 27026609},
		},
	},
}

// Paths are where dictation keeps its model and engine.
type Paths struct {
	Model  string
	Engine string
}

// PathsIn is dictation's folder in the data folder home.
func PathsIn(home string) Paths {
	dir := filepath.Join(home, "dictation")
	return Paths{Model: filepath.Join(dir, modelName), Engine: filepath.Join(dir, engineName)}
}

// Installed tells whether the model and the engine are in place, by their names and sizes: Install checked their
// sums when it put them there.
func (p Paths) Installed() (bool, error) {
	wheel, ok := engineWheels[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return false, ErrUnsupported
	}
	return present(p.Model, modelFiles) && present(p.Engine, wheel.files), nil
}

func present(dir string, files []download) bool {
	for _, f := range files {
		if st, err := os.Stat(filepath.Join(dir, f.name)); err != nil || st.Size() != f.size {
			return false
		}
	}
	return true
}

// Progress is called as Install downloads: bytes done of total.
type Progress func(done, total int64)

// Install downloads what is missing of the model and the engine, checks every file, and puts it in place. Run again,
// it downloads nothing it has.
func (p Paths) Install(ctx context.Context, client *http.Client, progress Progress) error {
	return p.install(ctx, client, progress, modelURL, modelFiles, engineWheels[runtime.GOOS+"/"+runtime.GOARCH])
}

func (p Paths) install(
	ctx context.Context, client *http.Client, progress Progress, model string, files []download, wheel engineWheel,
) error {
	if wheel.url == "" {
		return ErrUnsupported
	}
	var total, done int64
	var missing []download
	for _, f := range files {
		if !present(p.Model, []download{f}) {
			missing = append(missing, f)
			total += f.size
		}
	}
	needEngine := !present(p.Engine, wheel.files)
	if needEngine {
		for _, f := range wheel.files {
			total += f.size // The wheel is smaller than what it holds: close enough for a progress bar.
		}
	}
	count := func(n int64) {
		done += n
		if progress != nil {
			progress(min(done, total), total)
		}
	}
	for _, d := range []string{p.Model, p.Engine} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	for _, f := range missing {
		if err := fetch(ctx, client, model+f.name, filepath.Join(p.Model, f.name), f.sha256, count); err != nil {
			return err
		}
	}
	if !needEngine {
		return nil
	}
	zipPath := filepath.Join(filepath.Dir(p.Engine), engineName+".whl")
	defer func() { _ = os.Remove(zipPath) }()
	var engine, got int64
	for _, f := range wheel.files {
		engine += f.size
	}
	err := fetch(ctx, client, wheel.url, zipPath, wheel.sha256, func(n int64) {
		n = min(n, engine-got) // The wheel's bytes count for the files it holds, up to their size.
		got += n
		count(n)
	})
	if err != nil {
		return err
	}
	if err := unpack(zipPath, p.Engine, wheel.files); err != nil {
		return err
	}
	count(engine - got)
	return nil
}

// fetch downloads url into path, through a file beside it, and keeps it only if its sum is sha.
func fetch(ctx context.Context, client *http.Client, url, path, sha string, count func(int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", filepath.Base(path), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", filepath.Base(path), resp.Status)
	}
	part := path + ".part"
	out, err := os.Create(part)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(part) }()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h, counter(count)), resp.Body)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download %s: %w", filepath.Base(path), err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sha {
		return fmt.Errorf("download %s: checksum %s, want %s: file refused", filepath.Base(path), got, sha)
	}
	return os.Rename(part, path)
}

type counter func(int64)

func (c counter) Write(p []byte) (int, error) {
	c(int64(len(p)))
	return len(p), nil
}

// unpack takes files out of the wheel at zipPath, under sherpa_onnx/lib/, into dir, checking each one's sum.
func unpack(zipPath, dir string, files []download) error {
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("speech engine archive: %w", err)
	}
	defer func() { _ = z.Close() }()
	for _, f := range files {
		zf, err := z.Open("sherpa_onnx/lib/" + f.name)
		if err != nil {
			return fmt.Errorf("speech engine archive: %w", err)
		}
		err = keep(zf, filepath.Join(dir, f.name), f.sha256)
		_ = zf.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func keep(r io.Reader, path, sha string) error {
	part := path + ".part"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(part) }()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), r)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sha {
		return fmt.Errorf("%s: checksum %s, want %s: file refused", filepath.Base(path), got, sha)
	}
	return os.Rename(part, path)
}
