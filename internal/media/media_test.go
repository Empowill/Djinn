package media

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pngOf is a PNG of w by h pixels.
func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestKeep: a file is written under its time and safe name with its sha256, type, size and pixels; the same content
// again writes nothing and names the file there, even an original named like an image made smaller for agents; that
// image goes beside its original, is never taken for one, and one that is no PNG is left out.
func TestKeep(t *testing.T) {
	t.Parallel()
	shot, small := pngOf(t, 3000, 2000), pngOf(t, 1568, 1045)
	const stamp = "2026-12-04-101010"
	for _, tc := range []struct {
		name string
		// before are kept in the folder first, under stamp; in after them, under a later time.
		before []Input
		in     Input
		check  func(t *testing.T, dir string, before []Media, m Media)
	}{
		{
			name: "an image larger than agents read, and its copy for them",
			in:   Input{Name: "Screen shot.png", Data: shot, Agent: small},
			check: func(t *testing.T, dir string, _ []Media, m Media) {
				if m.Path != filepath.Join(dir, "2026-12-04-111111-Screen-shot.png") || m.Type != "image/png" ||
					m.Dims != "3000\u00d72000" || len(m.Sha) != 64 || m.Kept {
					t.Errorf("kept %+v", m)
				}
				if m.Agent != filepath.Join(dir, "2026-12-04-111111-Screen-shot-agent.png") || m.AgentDims != "1568\u00d71045" {
					t.Errorf("agent %q %q", m.Agent, m.AgentDims)
				}
				if data, _ := os.ReadFile(m.Agent); !bytes.Equal(data, small) {
					t.Errorf("agent image: %d bytes", len(data))
				}
			},
		},
		{
			name:   "the same content again names the file there",
			before: []Input{{Name: "Screen shot.png", Data: shot, Agent: small}},
			in:     Input{Name: "other.png", Data: shot, Agent: small},
			check: func(t *testing.T, dir string, before []Media, m Media) {
				if !m.Kept || m.Path != before[0].Path || m.Agent != before[0].Agent || m.Sha != before[0].Sha {
					t.Errorf("the same content again: %+v, want the file kept at %s", m, before[0].Path)
				}
				if entries, _ := os.ReadDir(dir); len(entries) != 3 {
					t.Errorf("%d files in the folder, want the original, its image for agents and the index", len(entries))
				}
			},
		},
		{
			name:   "an original named like an image for agents is found again",
			before: []Input{{Name: "shot-agent.png", Data: small}},
			in:     Input{Name: "again.png", Data: small},
			check: func(t *testing.T, dir string, before []Media, m Media) {
				if !m.Kept || m.Path != before[0].Path {
					t.Errorf("the same content again: %+v, want the file kept at %s", m, before[0].Path)
				}
				if entries, _ := os.ReadDir(dir); len(entries) != 2 {
					t.Errorf("%d files in the folder, want the one original and the index", len(entries))
				}
			},
		},
		{
			// PR #59: two images of one message whose names differ by their extension, the second's copy written as
			// -agent-2.png; the second sent again names its own copy, never the first's.
			name: "two originals of one name but their extension each keep their copy",
			before: []Input{
				{Name: "shot.png", Data: shot, Agent: small},
				{Name: "shot.jpg", Data: pngOf(t, 3000, 1999), Agent: pngOf(t, 1568, 1044)},
			},
			in: Input{Name: "again.jpg", Data: pngOf(t, 3000, 1999), Agent: pngOf(t, 1568, 1044)},
			check: func(t *testing.T, dir string, before []Media, m Media) {
				if before[0].Agent == before[1].Agent || filepath.Base(before[1].Agent) != stamp+"-shot-agent-2.png" {
					t.Fatalf("the copies: %s and %s", before[0].Agent, before[1].Agent)
				}
				if !m.Kept || m.Path != before[1].Path || m.Agent != before[1].Agent || m.AgentDims != "1568\u00d71044" {
					t.Errorf("the second sent again: %+v, want %s and its copy %s", m, before[1].Path, before[1].Agent)
				}
				if again, err := Keep(dir, "2026-12-04-121212", Input{Name: "x.png", Data: shot}); err != nil ||
					again.Path != before[0].Path || again.Agent != before[0].Agent {
					t.Errorf("the first sent again: %+v, %v", again, err)
				}
			},
		},
		{
			name:   "the content of an image for agents is no original",
			before: []Input{{Name: "Screen shot.png", Data: shot, Agent: small}},
			in:     Input{Name: "small.png", Data: small},
			check: func(t *testing.T, dir string, before []Media, m Media) {
				if m.Kept || m.Path == before[0].Agent {
					t.Errorf("the image for agents taken for an original: %+v", m)
				}
			},
		},
		{
			name: "a log, with an image for agents that is no PNG",
			in:   Input{Name: "x.log", Type: "text/plain; charset=utf-8", Data: []byte("a\n"), Agent: []byte("no png")},
			check: func(t *testing.T, _ string, _ []Media, m Media) {
				if m.Type != "text/plain" || m.Agent != "" || m.Dims != "" || m.Size != "2 B" {
					t.Errorf("a log: %+v", m)
				}
			},
		},
		{
			name: "an image Go does not decode takes the pixels the window read",
			in:   Input{Name: "a.webp", Data: []byte("RIFF....WEBP"), Width: 640, Height: 480},
			check: func(t *testing.T, _ string, _ []Media, m Media) {
				if m.Dims != "640\u00d7480" {
					t.Errorf("the pixels: %q", m.Dims)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "files")
			var before []Media
			for _, in := range tc.before {
				m, err := Keep(dir, stamp, in)
				if err != nil {
					t.Fatal(err)
				}
				before = append(before, m)
			}
			m, err := Keep(dir, "2026-12-04-111111", tc.in)
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, dir, before, m)
		})
	}
}

// TestLineContentParse: the line names the image for agents with its original, then the description; the block's
// content reads back whole, and the first line alone of a block written before the driver gives its path.
func TestLineContentParse(t *testing.T) {
	t.Parallel()
	m := Media{
		Path: "/d/wishes/w/files/a.png", Name: "a.png", Type: "image/png", Size: "3.4 MB", Dims: "3000\u00d72000",
		Sha: strings.Repeat("ab", 32), Agent: "/d/wishes/w/files/a-agent.png", AgentSize: "412 KB",
		AgentDims: "1568\u00d71045", Description: "The settings dialog, its Save button hidden under the footer",
	}
	want := "Files: /d/wishes/w/files/a-agent.png (image/png, 412 KB, 1568\u00d71045; original 3000\u00d72000, 3.4 MB: " +
		"/d/wishes/w/files/a.png) \u2014 The settings dialog, its Save button hidden under the footer"
	if got := Line(m); got != want {
		t.Errorf("Line =\n%s\nwant\n%s", got, want)
	}
	if got := Parse(Content(m)); got != m {
		t.Errorf("Parse(Content) = %+v\nwant %+v\ncontent:\n%s", got, m, Content(m))
	}
	old := Parse("`/d/wishes/w/files/x.log` (text/plain, 18 B)")
	if old.Path != "/d/wishes/w/files/x.log" || old.Type != "text/plain" || old.Size != "18 B" || old.Sha != "" {
		t.Errorf("a block from before: %+v", old)
	}
	if got := Line(old); got != "Files: /d/wishes/w/files/x.log (text/plain, 18 B)" {
		t.Errorf("its line: %s", got)
	}
	if !m.Names("/d/wishes/w/files/a-agent.png") || !m.Names("/d/wishes/w/files/./a.png") || m.Names("/d/x") {
		t.Error("Names")
	}
}

// TestLookupDescribe: the index gives back a kept file by its path or its copy's, with the description written of it,
// which the same content sent again carries; a path the folder does not keep is unknown.
func TestLookupDescribe(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "files")
	kept, err := Keep(dir, "t", Input{Name: "shot.png", Data: pngOf(t, 3000, 2000), Agent: pngOf(t, 1568, 1045)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Describe(dir, kept.Agent, "The board,\n its third column empty"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{kept.Path, kept.Agent} {
		got, err := Lookup(dir, path)
		want := kept
		want.Description = "The board, its third column empty"
		if err != nil || got != want {
			t.Errorf("Lookup(%s) = %+v, %v\nwant %+v", path, got, err, want)
		}
	}
	if again, err := Keep(dir, "u", Input{Name: "b.png", Data: pngOf(t, 3000, 2000)}); err != nil ||
		again.Description != "The board, its third column empty" || again.Agent != kept.Agent {
		t.Errorf("the same content again: %+v, %v", again, err)
	}
	for _, bad := range []string{filepath.Join(dir, "none.png"), filepath.Join(dir, indexName), "/elsewhere/" + kept.Name} {
		if _, err := Lookup(dir, bad); !errors.Is(err, ErrUnknown) {
			t.Errorf("Lookup(%s): %v", bad, err)
		}
		if _, err := Describe(dir, bad, "x"); !errors.Is(err, ErrUnknown) {
			t.Errorf("Describe(%s): %v", bad, err)
		}
	}
}

func TestDrop(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if _, err := Keep(Folder(home, "w1"), "t", Input{Name: "a", Data: []byte("a")}); err != nil {
		t.Fatal(err)
	}
	if _, err := Keep(Folder(home, "w2"), "t", Input{Name: "a", Data: []byte("a")}); err != nil {
		t.Fatal(err)
	}
	if err := Drop(home, "w1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Folder(home, "w1")); !os.IsNotExist(err) {
		t.Errorf("w1's files stay: %v", err)
	}
	if _, err := os.Stat(Folder(home, "w2")); err != nil {
		t.Errorf("w2's files are gone: %v", err)
	}
	if err := Drop(home, ""); err != nil {
		t.Error(err)
	}
}

func TestSafeName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"image.png": "image.png",
		"Capture d'" + string(rune(0xe9)) + "cran 12:30.png": "Capture-d-cran-12-30.png",
		`C:\Users\me\shot.png`:                               "shot.png",
		"../../etc/passwd":                                   "passwd",
		"":                                                   "file",
		".png":                                               "file.png",
		strings.Repeat("a", 100) + ".x":                      strings.Repeat("a", 78) + ".x",
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
}
