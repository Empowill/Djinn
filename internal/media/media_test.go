package media

import (
	"bytes"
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
// again writes nothing and names the file there; the image made smaller for agents goes beside its original, and one
// that is no PNG is left out.
func TestKeep(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "files")
	shot, small := pngOf(t, 3000, 2000), pngOf(t, 1568, 1045)
	m, err := Keep(dir, "2026-12-04-101010", Input{Name: "Screen shot.png", Data: shot, Agent: small})
	if err != nil {
		t.Fatal(err)
	}
	if m.Path != filepath.Join(dir, "2026-12-04-101010-Screen-shot.png") || m.Type != "image/png" ||
		m.Dims != "3000\u00d72000" || len(m.Sha) != 64 || m.Kept {
		t.Errorf("kept %+v", m)
	}
	if m.Agent != filepath.Join(dir, "2026-12-04-101010-Screen-shot-agent.png") || m.AgentDims != "1568\u00d71045" {
		t.Errorf("agent %q %q", m.Agent, m.AgentDims)
	}
	if data, _ := os.ReadFile(m.Agent); !bytes.Equal(data, small) {
		t.Errorf("agent image: %d bytes", len(data))
	}

	again, err := Keep(dir, "2026-12-04-111111", Input{Name: "other.png", Data: shot, Agent: small})
	if err != nil {
		t.Fatal(err)
	}
	if !again.Kept || again.Path != m.Path || again.Agent != m.Agent || again.Sha != m.Sha {
		t.Errorf("the same content again: %+v, want the file kept at %s", again, m.Path)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("%d files in the folder, want the original and its image for agents", len(entries))
	}

	log, err := Keep(dir, "2026-12-04-101010", Input{Name: "x.log", Type: "text/plain; charset=utf-8", Data: []byte("a\n"),
		Agent: []byte("no png")})
	if err != nil {
		t.Fatal(err)
	}
	if log.Type != "text/plain" || log.Agent != "" || log.Dims != "" || log.Size != "2 B" {
		t.Errorf("a log: %+v", log)
	}
	webp, err := Keep(dir, "2026-12-04-101010", Input{Name: "a.webp", Data: []byte("RIFF....WEBP"), Width: 640, Height: 480})
	if err != nil {
		t.Fatal(err)
	}
	if webp.Dims != "640\u00d7480" {
		t.Errorf("the pixels the window read of an image Go does not decode: %q", webp.Dims)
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
