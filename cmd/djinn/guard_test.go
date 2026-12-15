package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	knownGOOS = map[string]bool{
		"aix": true, "android": true, "darwin": true, "dragonfly": true,
		"freebsd": true, "illumos": true, "ios": true, "js": true,
		"linux": true, "netbsd": true, "openbsd": true, "plan9": true,
		"solaris": true, "wasip1": true, "windows": true,
	}
	knownGOARCH = map[string]bool{
		"386": true, "amd64": true, "arm": true, "arm64": true,
		"loong64": true, "mips": true, "mips64": true, "mips64le": true,
		"mipsle": true, "ppc64": true, "ppc64le": true, "riscv64": true,
		"s390x": true, "wasm": true,
	}
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root (go.mod not found)")
		}
		dir = parent
	}
}

// TestNoMisnamedTestFiles ensures that no file in the repository follows the *_test_<goos>.go or
// *_test_<goarch>.go naming pattern. Go only recognizes files ending in _test.go (such as
// foo_windows_test.go or foo_amd64_test.go) as test files; naming them *_test_<target>.go causes Go
// to treat <target> as a build constraint and compile the file into non-test builds.
func TestNoMisnamedTestFiles(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "bin", ".release", ".app":
				return filepath.SkipDir
			}
			return nil
		}

		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}

		base := strings.TrimSuffix(name, ".go")
		idx := strings.Index(base, "_test_")
		if idx == -1 {
			return nil
		}

		suffix := base[idx+len("_test_"):]
		parts := strings.Split(suffix, "_")
		allTargetTokens := true
		for _, part := range parts {
			if !knownGOOS[part] && !knownGOARCH[part] {
				allTargetTokens = false
				break
			}
		}
		if allTargetTokens && len(parts) > 0 {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}
			t.Errorf("misnamed test file %s: Go test files must end with _test.go (e.g. name_<goos>_test.go); Go compiles *_test_<goos>.go into regular binaries", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking repo: %v", err)
	}
}

// TestCgoCachedPerFolder ensures that every file that imports "C" has the line "#cgo CFLAGS: -I${SRCDIR}" (W1976).
// Workers build with -trimpath, which leaves the package's folder out of the Go build cache's key, while cgo's output
// names its source by an absolute path: the lint of every worktree failed once the one that built it was removed. The
// CFLAGS are in the key, and ${SRCDIR} is the folder.
func TestCgoCachedPerFolder(t *testing.T) {
	t.Parallel()
	const line = "#cgo CFLAGS: -I${SRCDIR}"
	root, found := repoRoot(t), 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "bin", ".release", ".app", "gen":
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if imp.Path.Value != `"C"` {
				continue
			}
			found++
			if !strings.Contains(string(src), line) {
				t.Errorf("%s imports \"C\" without the line %q above it", path, line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Error("no file imports \"C\": this test looks at nothing")
	}
}
