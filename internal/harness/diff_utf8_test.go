package harness

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// TestDiffNotUTF8 shows the diff of a task that commits a file in Latin-1, and leaves another one not committed: git
// prints their bytes as they are, which protobuf refuses in a string. The diff does not go through the store, which
// repairs what it writes (W1624): the answer is sent as is, so a byte that is not UTF-8 failed the whole call (W1631).
// Each broken byte of a line reads U+FFFD instead, and the rest of the line its own text. A name keeps its bytes, escaped:
// the file it lists opens, and never another one whose name in UTF-8 reads like its repair (PR #67).
func TestDiffNotUTF8(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	ctx := t.Context()

	// "caf\xe9" is a word with an accent in Latin-1: the 0xe9 byte alone is no UTF-8.
	const latin1 = "# caf\xe9 cr\xe8me\nsecond line\n"
	repo := gitRepo(t)
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir string, args ...string) {
		t.Helper()
		if _, err := git(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	write(repo, "README.md", "readme\n")
	run(repo, "add", ".")
	run(repo, "commit", "--quiet", "-m", "Base commit")
	baseBranch := plan.CheckedOutBranch(ctx, repo)

	branch := "djinn/W1-latin1"
	wt := filepath.Join(t.TempDir(), "wt")
	run(repo, "worktree", "add", "--quiet", "-b", branch, wt)
	write(wt, "notes.md", latin1)
	// A name in Latin-1 too, where the file system takes one: macOS refuses it, Windows names are UTF-16.
	names := runtime.GOOS == "linux"
	if names {
		write(wt, "r\xe9sum\xe9.txt", "summary\n")
		write(wt, "r\uFFFDsum\uFFFD.txt", "look-alike\n")
	}
	run(wt, "add", ".")
	run(wt, "commit", "--quiet", "-m", "Latin-1 notes")
	// Not committed: a tracked file changed to Latin-1, and an untracked one.
	write(wt, "README.md", "readme \xe0 jour\n")
	write(wt, "draft.md", "draft \xe9t\xe9\n")
	if names {
		write(wt, "scratch \xe9.md", "untracked\n")
	}
	if b := plan.CheckedOutBranch(ctx, repo); b != baseBranch {
		t.Fatalf("repo on %q, want %q", b, baseBranch)
	}

	e := up(t, t.TempDir())
	wishID, projectID := e.wish(t, repo)
	err := e.db.Tx(ctx, func(tx *store.Tx) error {
		if err := tx.Journal("local", "test", &planv1.Task{}); err != nil {
			return err
		}
		return tx.Put(&planv1.Task{
			Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W1", Title: "Latin-1",
			Branch: branch, Worktree: wt, Status: planv1.TaskStatus_TASK_STATUS_RUNNING, CreateTime: timestamppb.Now(),
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	diff := func(file string, uncommitted bool) *planv1.TaskServiceDiffResponse {
		t.Helper()
		res, err := e.tasks.Diff(ctx, connect.NewRequest(&planv1.TaskServiceDiffRequest{
			Task: &planv1.TaskRef{Ref: &planv1.TaskRef_Code{Code: "W1"}}, WishId: wishID, File: file, Uncommitted: uncommitted,
		}))
		if err != nil {
			t.Fatalf("Diff %q (uncommitted %v): %v", file, uncommitted, err)
		}
		return res.Msg
	}
	added := func(d *planv1.TaskFileDiff) (out []string) {
		for _, h := range d.GetHunks() {
			for _, l := range h.GetLines() {
				if l.GetKind() == planv1.DiffLineKind_DIFF_LINE_KIND_ADDED {
					var tokens strings.Builder
					for _, tok := range l.GetTokens() {
						tokens.WriteString(tok.GetText())
					}
					if tokens.String() != l.GetText() {
						t.Errorf("%s: tokens %q, text %q", d.GetPath(), tokens.String(), l.GetText())
					}
					out = append(out, l.GetText())
				}
			}
		}
		return out
	}

	var committed []string
	for _, f := range diff("", false).GetFiles() {
		committed = append(committed, f.GetPath())
		if f.GetPath() == "notes.md" && f.GetAdded() != 2 {
			t.Errorf("notes.md: +%d, want +2", f.GetAdded())
		}
	}
	want := []string{"notes.md"}
	if names {
		want = append(want, "r\uFFFDE9sum\uFFFDE9.txt", "r\uFFFD\uFFFDsum\uFFFD\uFFFD.txt")
	}
	if !slices.Equal(committed, want) {
		t.Errorf("committed files = %q, want %q", committed, want)
	}
	if names {
		// Each listed name opens its own file.
		for name, text := range map[string]string{want[1]: "summary", want[2]: "look-alike"} {
			d := diff(name, false).GetFile()
			if got := added(d); !slices.Equal(got, []string{text}) {
				t.Errorf("%q added lines = %q, want %q", name, got, []string{text})
			}
			if d.GetPath() != name {
				t.Errorf("%q diff path = %q", name, d.GetPath())
			}
		}
	}
	notes := diff("notes.md", false).GetFile()
	if got, want := added(notes), []string{"# caf\uFFFD cr\uFFFDme", "second line"}; !slices.Equal(got, want) {
		t.Errorf("notes.md added lines = %q, want %q", got, want)
	}
	if !strings.Contains(notes.GetPatch(), "+# caf\uFFFD cr\uFFFDme\n") {
		t.Errorf("notes.md patch = %q, want its first line repaired", notes.GetPatch())
	}

	var paths []string
	for _, f := range diff("", true).GetFiles() {
		paths = append(paths, f.GetPath())
	}
	want = []string{"README.md", "draft.md"}
	if names {
		want = append(want, "scratch \uFFFDE9.md")
	}
	slices.Sort(want)
	if !slices.Equal(paths, want) {
		t.Errorf("uncommitted files = %q, want %q", paths, want)
	}
	if names {
		if got := added(diff("scratch \uFFFDE9.md", true).GetFile()); !slices.Equal(got, []string{"untracked"}) {
			t.Errorf("untracked Latin-1 name added lines = %q, want [untracked]", got)
		}
	}
	if got, want := added(diff("README.md", true).GetFile()), []string{"readme \uFFFD jour"}; !slices.Equal(got, want) {
		t.Errorf("README.md added lines = %q, want %q", got, want)
	}
	if got, want := added(diff("draft.md", true).GetFile()), []string{"draft \uFFFDt\uFFFD"}; !slices.Equal(got, want) {
		t.Errorf("draft.md added lines = %q, want %q", got, want)
	}
}

// TestPathName escapes a name that is not UTF-8 so that it comes back whole, and no two names share an escaped form.
func TestPathName(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, raw string }{
		{"empty", ""},
		{"utf8", "a/b.go"},
		{"latin1", "caf\xe9"},
		{"replacement char", "caf\uFFFD"},
		{"replacement and hex", "caf\uFFFDE9"},
		{"two broken bytes", "\xff\xfe"},
		{"two replacement chars", "\uFFFD\uFFFD"},
		{"cut rune", "a\xe2\x82"},
		{"replacement then letters", "x\uFFFDzz"},
	}
	// No two names share an escaped form: the window would open one file for the other.
	seen := map[string]string{}
	for _, c := range cases {
		name := pathName(c.raw)
		if other, ok := seen[name]; ok {
			t.Errorf("pathName(%q) = pathName(%q) = %q", c.raw, other, name)
		}
		seen[name] = c.raw
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			name := pathName(c.raw)
			if !utf8.ValidString(name) {
				t.Errorf("pathName(%q) = %q, not UTF-8", c.raw, name)
			}
			if back := rawPath(name); back != c.raw {
				t.Errorf("rawPath(pathName(%q)) = %q", c.raw, back)
			}
			if utf8.ValidString(c.raw) && !strings.Contains(c.raw, pathEscape) && name != c.raw {
				t.Errorf("pathName of a name in UTF-8 = %q, want it as is", name)
			}
		})
	}
}
