//go:build linux || darwin

package dictation

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The C API of sherpa-onnx (Apache-2.0, k2-fsa/sherpa-onnx), loaded at run time by purego: Djinn builds without CGO.
// The recognizer's configuration is a C struct of 624 bytes in version 2.0.3 (c-api.h), zero for every default; only
// the fields below are set, at their offsets measured with offsetof on that header. They hold on every 64-bit target
// of the library (the struct has pointers, int32 and float only). A new version of the library needs them measured
// again, and its version in libVersion.
const (
	configSize          = 624
	offSampleRate       = 0
	offFeatureDim       = 4
	offEncoder          = 8
	offDecoder          = 16
	offJoiner           = 24
	offTokens           = 104
	offNumThreads       = 112
	offProvider         = 120
	offModelType        = 128
	offDecodingMethod   = 528
	recognizerThreads   = 4
	recognizerFeatures  = 80
	transducerModelType = "nemo_transducer"
)

// sherpaLib is the C API, loaded once per process: a library stays mapped once loaded.
type sherpaLib struct {
	version          func() string
	createRecognizer func(config unsafe.Pointer) uintptr
	destroyRecog     func(r uintptr)
	createStream     func(r uintptr) uintptr
	destroyStream    func(s uintptr)
	acceptWaveform   func(s uintptr, rate int32, samples *float32, n int32)
	decode           func(r, s uintptr)
	resultJSON       func(s uintptr) *byte
	destroyJSON      func(p *byte)
	// trim is glibc's malloc_trim, nil where there is none (macOS, musl): see Close.
	trim func(pad uintptr) int32
}

var (
	libOnce sync.Once
	lib     *sherpaLib
	errLib  error
	libDir  string
)

// loadLib loads the C API of sherpa-onnx from dir; libonnxruntime is found beside it (its rpath is $ORIGIN). Only
// the first directory is ever loaded.
func loadLib(dir string) (*sherpaLib, error) {
	libOnce.Do(func() {
		libDir = dir
		name := "libsherpa-onnx-c-api.so"
		if runtime.GOOS == "darwin" {
			name = "libsherpa-onnx-c-api.dylib"
		}
		h, err := purego.Dlopen(filepath.Join(dir, name), purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			errLib = fmt.Errorf("load the speech engine: %w", err)
			return
		}
		l := &sherpaLib{}
		for _, f := range []struct {
			fn   any
			name string
		}{
			{&l.version, "SherpaOnnxGetVersionStr"},
			{&l.createRecognizer, "SherpaOnnxCreateOfflineRecognizer"},
			{&l.destroyRecog, "SherpaOnnxDestroyOfflineRecognizer"},
			{&l.createStream, "SherpaOnnxCreateOfflineStream"},
			{&l.destroyStream, "SherpaOnnxDestroyOfflineStream"},
			{&l.acceptWaveform, "SherpaOnnxAcceptWaveformOffline"},
			{&l.decode, "SherpaOnnxDecodeOfflineStream"},
			{&l.resultJSON, "SherpaOnnxGetOfflineStreamResultAsJson"},
			{&l.destroyJSON, "SherpaOnnxDestroyOfflineStreamResultJson"},
		} {
			sym, err := purego.Dlsym(h, f.name)
			if err != nil {
				errLib = fmt.Errorf("speech engine: %s: %w", f.name, err)
				return
			}
			purego.RegisterFunc(f.fn, sym)
		}
		if runtime.GOOS == "linux" {
			if libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
				if sym, err := purego.Dlsym(libc, "malloc_trim"); err == nil {
					purego.RegisterFunc(&l.trim, sym)
				}
			}
		}
		if v := l.version(); v != libVersion {
			errLib = fmt.Errorf("speech engine is version %s, Djinn reads version %s", v, libVersion)
			return
		}
		lib = l
	})
	if errLib == nil && dir != libDir {
		return nil, fmt.Errorf("speech engine already loaded from %s", libDir)
	}
	return lib, errLib
}

// sherpaRecognizer runs Parakeet TDT on sherpa-onnx, one utterance at a time.
type sherpaRecognizer struct {
	lib *sherpaLib
	mu  sync.Mutex
	r   uintptr
}

// openSherpa loads the library from libDir and the Parakeet model from modelDir.
func openSherpa(libDir, modelDir string) (*sherpaRecognizer, error) {
	l, err := loadLib(libDir)
	if err != nil {
		return nil, err
	}
	var pins []*byte
	cfg := make([]byte, configSize)
	str := func(off int, s string) {
		b := append([]byte(s), 0)
		pins = append(pins, &b[0])
		*(*uintptr)(unsafe.Pointer(&cfg[off])) = uintptr(unsafe.Pointer(&b[0]))
	}
	i32 := func(off int, v int32) { *(*int32)(unsafe.Pointer(&cfg[off])) = v }
	i32(offSampleRate, sampleRate)
	i32(offFeatureDim, recognizerFeatures)
	str(offEncoder, filepath.Join(modelDir, "encoder.int8.onnx"))
	str(offDecoder, filepath.Join(modelDir, "decoder.int8.onnx"))
	str(offJoiner, filepath.Join(modelDir, "joiner.int8.onnx"))
	str(offTokens, filepath.Join(modelDir, "tokens.txt"))
	i32(offNumThreads, recognizerThreads)
	str(offProvider, "cpu")
	str(offModelType, transducerModelType)
	str(offDecodingMethod, "greedy_search")
	r := l.createRecognizer(unsafe.Pointer(&cfg[0]))
	runtime.KeepAlive(pins)
	runtime.KeepAlive(cfg)
	if r == 0 {
		return nil, errors.New("the speech engine refused the model: see djinn.log")
	}
	return &sherpaRecognizer{lib: l, r: r}, nil
}

func (s *sherpaRecognizer) Transcribe(samples []float32) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.r == 0 {
		return "", errors.New("speech engine closed")
	}
	if len(samples) == 0 {
		return "", nil
	}
	st := s.lib.createStream(s.r)
	if st == 0 {
		return "", errors.New("speech engine: no stream")
	}
	defer s.lib.destroyStream(st)
	s.lib.acceptWaveform(st, sampleRate, &samples[0], int32(len(samples)))
	s.lib.decode(s.r, st)
	p := s.lib.resultJSON(st)
	if p == nil {
		return "", errors.New("speech engine: no result")
	}
	defer s.lib.destroyJSON(p)
	var res struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(goString(p)), &res); err != nil {
		return "", fmt.Errorf("speech engine result: %w", err)
	}
	return res.Text, nil
}

// Close unloads the model, and hands its memory back to the system: glibc keeps what the engine's threads freed in
// their arenas, 600 MB to 2 GB after a few loads and unloads, never given back (W1946, measured: 655, 1451, then 2088 MB
// left after the 1st, 3rd and 4th unload; 55 MB with malloc_trim).
func (s *sherpaRecognizer) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.r != 0 {
		s.lib.destroyRecog(s.r)
		s.r = 0
		if s.lib.trim != nil {
			s.lib.trim(0)
		}
	}
}

// goString copies the C string at p.
func goString(p *byte) string {
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}
