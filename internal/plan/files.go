package plan

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
	"github.com/empowill/djinn/internal/media"
	"github.com/empowill/djinn/internal/store"
)

const (
	// MaxTellFiles is how many files one message to the lead hands it at most (LeadServiceTellRequest.files).
	MaxTellFiles = media.MaxFiles
	// MaxTellFileBytes is the largest file a message to the lead hands it.
	MaxTellFileBytes = media.MaxFileBytes
	// maxTellBytes is the largest request LeadService reads: its files whole, each with its image made smaller for
	// agents, and room for the rest.
	maxTellBytes = 2*MaxTellFiles*MaxTellFileBytes + 1<<20
	// fileKind is the kind of the block a file handed to the lead puts on its wish.
	fileKind = "file"
)

// keepFiles writes the files of a message to the lead about wishID (KeepFiles), and returns the lines that name them,
// one per content.
func (w *Wishes) keepFiles(ctx context.Context, wishID string, files []*planv1.LeadFile) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	var lines []string
	err := Status(w.Store.Tx(ctx, func(tx *store.Tx) error {
		var err error
		lines, err = KeepFiles(ctx, tx, w.home(), w.now(), wishID, files)
		return err
	}))
	return strings.Join(lines, "\n"), err
}

// KeepFiles is the one service of the files the window hands the lead, with a message (LeadService.Tell) or with an
// answer (QuestionService.Answer): it writes them in the folder of wishID in Djinn's data folder home (media.Keep),
// stamped with now, and puts a block of kind "file" on the wish in tx for each new one. A content the folder holds
// already is not kept again: its line names the file there, with the description its block holds. It returns the
// lines that name them, "Files: <path> (<type>, <size>)", one per content.
func KeepFiles(
	ctx context.Context, tx *store.Tx, home string, now time.Time, wishID string, files []*planv1.LeadFile,
) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if home == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this server keeps no files: it has no data folder"))
	}
	if wishID != "" {
		// A wish deleted already keeps no file: its folder is gone (media.Drop), and a file written now would stay.
		// Its deletion, in a transaction of its own, comes before this one or after it, with its Drop.
		if _, err := store.Get[*planv1.Wish](ctx, tx, wishID); err != nil {
			return nil, err
		}
	}
	dir := media.Folder(home, wishID)
	stamp := now.Format("2006-01-02-150405")
	kept := make([]media.Media, 0, len(files))
	for _, f := range files {
		m, err := media.Keep(dir, stamp, media.Input{
			Name: f.GetName(), Type: f.GetType(), Data: f.GetData(), Agent: f.GetAgent(),
			Width: int(f.GetWidth()), Height: int(f.GetHeight()),
		})
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if !slices.ContainsFunc(kept, func(k media.Media) bool { return k.Path == m.Path }) {
			kept = append(kept, m)
		}
	}
	if wishID != "" {
		blocks, err := fileBlocks(ctx, tx, home, wishID)
		if err != nil {
			return nil, err
		}
		for i, m := range kept {
			if b := blockOf(blocks, m.Path); b != nil && m.Kept {
				// The block says one thing more than the folder: the description the lead wrote. The rest, the paths
				// first, is what the folder holds now.
				kept[i].Description = media.Parse(b.GetContent()).Description
				continue
			}
			req := &planv1.BlockServicePutRequest{
				WishId: wishID, Kind: fileKind, Title: m.Name, Icon: "📎", MediaType: "text/markdown",
				Content: media.Content(m),
			}
			if err := tx.Journal(CallerActor(ctx), planv1connect.BlockServicePutProcedure, req); err != nil {
				return nil, err
			}
			if _, err := PutBlock(ctx, tx, req); err != nil {
				return nil, err
			}
		}
	}
	lines := make([]string, len(kept))
	for i, m := range kept {
		lines[i] = media.Line(m)
	}
	return lines, nil
}

// fileBlocks are the blocks of kind "file" of the wish wishID that Djinn wrote, of files in its folder of Djinn's data
// folder home. A block a worker put, or changed, carries its task (WorkerGuard sets it), and is not one: the lead
// opens the paths these blocks name as files the developer gave, and workers read them in their first prompt.
func fileBlocks(ctx context.Context, r store.Reader, home, wishID string) ([]*planv1.Block, error) {
	blocks, err := store.List[*planv1.Block](ctx, r, store.Where{"wish_id": wishID})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(blocks, func(b *planv1.Block) bool {
		if b.GetKind() != fileKind || b.GetTaskId() != "" {
			return true
		}
		m := media.Parse(b.GetContent())
		return fileWish(home, m.Path) != wishID || (m.Agent != "" && fileWish(home, m.Agent) != wishID)
	}), nil
}

// blockOf is the block among blocks of the file at path, or of the image made smaller for it; nil when none names it.
func blockOf(blocks []*planv1.Block, path string) *planv1.Block {
	for _, b := range blocks {
		if media.Parse(b.GetContent()).Names(path) {
			return b
		}
	}
	return nil
}

// fileWish is the wish whose folder of Djinn's data folder home keeps the file at path; "" when path is in none.
func fileWish(home, path string) string {
	if home == "" {
		return ""
	}
	rel, err := filepath.Rel(filepath.Join(home, "wishes"), filepath.Clean(path))
	if err != nil {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 3 || parts[1] != "files" || !wishFolder.MatchString(parts[0]) {
		return ""
	}
	return parts[0]
}

// wishFolder is the name of a wish's folder: its identifier.
var wishFolder = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// Describe writes the line the lead wrote of a file handed to it, once opened: what a worker that cannot see an image
// acts on (FileContext). A wish's file keeps it in its block; a file handed about no wish, which has none, in the
// index of the lead's folder (media.Describe), and the response holds no block.
func (s *LeadService) Describe(
	ctx context.Context, req *connect.Request[planv1.LeadServiceDescribeRequest],
) (*connect.Response[planv1.LeadServiceDescribeResponse], error) {
	text := media.OneLine(req.Msg.GetText())
	if text == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("text: nothing to describe"))
	}
	home := s.Wishes.home()
	path := filepath.Clean(req.Msg.GetPath())
	wishID := fileWish(home, path)
	if wishID == "" && !leadFile(home, path) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(
			"%s is no file handed to the lead: give the path its line \"Files: <path>\" names", path))
	}
	var block *planv1.Block
	err := write(ctx, s.Wishes.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		if wishID == "" {
			_, err := media.Describe(media.Folder(home, ""), path, text)
			if errors.Is(err, media.ErrUnknown) {
				return connect.NewError(connect.CodeNotFound, fmt.Errorf("the lead's folder keeps no file %s", path))
			}
			return err
		}
		blocks, err := fileBlocks(ctx, tx, home, wishID)
		if err != nil {
			return err
		}
		b := blockOf(blocks, path)
		if b == nil {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("no file block of its wish names %s", path))
		}
		m := media.Parse(b.GetContent())
		m.Description = text
		block, err = PutBlock(ctx, tx, &planv1.BlockServicePutRequest{
			WishId: wishID, Id: b.GetId(), Content: media.Content(m),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.LeadServiceDescribeResponse{Block: block}), nil
}

// leadFile says whether path is a file of the lead's folder of Djinn's data folder home: one handed about no wish.
func leadFile(home, path string) bool {
	return home != "" && filepath.Dir(filepath.Clean(path)) == media.Folder(home, "")
}

// filesContextHead opens what a worker's first prompt holds of the files handed to the lead that its words name.
const filesContextHead = "# Files given as context\n"

// LeadWords is a worker's first prompt without what Djinn adds after the lead's words: the tilasms and the files given
// as context.
func LeadWords(prompt string) string {
	for _, head := range []string{tilasmContextHead, filesContextHead} {
		prompt, _, _ = strings.Cut(prompt, "\n"+head)
	}
	return prompt
}

// filePaths are the paths in a prompt of files kept in a wish's folder of Djinn's data folder home, or in the lead's
// folder, each found whole: home may hold spaces (macOS's Application Support), a kept file's name never does
// (media.SafeName), so a path ends at the first character no name holds: a space, a quote, a backtick, a bracket, an
// asterisk. A path inside a longer one is not one.
func filePaths(home, prompt string) []string {
	sep := regexp.QuoteMeta(string(filepath.Separator))
	re := regexp.MustCompile(regexp.QuoteMeta(filepath.Clean(home)) + sep + `(?:wishes` + sep + `[0-9a-fA-F-]{36}|lead)` +
		sep + `files` + sep + `[A-Za-z0-9._-]+`)
	var paths []string
	for _, at := range re.FindAllStringIndex(prompt, -1) {
		if at[0] > 0 && pathByte(prompt[at[0]-1]) {
			continue
		}
		// A name never ends with a dot (media.SafeName): one there ends the sentence.
		paths = append(paths, strings.TrimRight(prompt[at[0]:at[1]], "."))
	}
	return paths
}

// pathByte says whether c may stand in a path before home: an ASCII letter or digit, a separator, a dot, a dash or
// an underscore.
func pathByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(`/\._-`, c) >= 0
}

// FileContext is what a worker's first prompt holds of the files handed to the lead that prompt names, kept in a
// wish's folder of Djinn's data folder home or in the lead's: a line "Files: <path>" for each, with its type, size,
// pixels and the description the lead wrote (its block's, or the lead's folder index's), which an agent that cannot
// open an image acts on. "" when the prompt names none. A path counts wherever it stands: in quotes, backticks, a
// Markdown link or emphasis (filePaths).
func FileContext(ctx context.Context, r store.Reader, home, prompt string) (string, error) {
	if home == "" {
		return "", nil
	}
	var lines []string
	blocksOf := map[string][]*planv1.Block{}
	var seen []string
	for _, path := range filePaths(home, prompt) {
		var m media.Media
		if wishID := fileWish(home, path); wishID != "" {
			blocks, ok := blocksOf[wishID]
			if !ok {
				var err error
				if blocks, err = fileBlocks(ctx, r, home, wishID); err != nil {
					return "", err
				}
				blocksOf[wishID] = blocks
			}
			b := blockOf(blocks, path)
			if b == nil {
				continue
			}
			m = media.Parse(b.GetContent())
		} else if leadFile(home, path) {
			var err error
			if m, err = media.Lookup(media.Folder(home, ""), path); errors.Is(err, media.ErrUnknown) {
				continue
			} else if err != nil {
				return "", err
			}
		} else {
			continue
		}
		if slices.Contains(seen, m.Path) {
			continue
		}
		seen = append(seen, m.Path)
		lines = append(lines, media.Line(m))
	}
	if len(lines) == 0 {
		return "", nil
	}
	return filesContextHead + "\n" +
		"The files your prompt names, handed to the Djinn by the developer: open each with your own file tool (an image " +
		"is a screenshot to look at). An image you cannot open: act on its description; without one, say so in your " +
		"final note.\n\n" + strings.Join(lines, "\n") + "\n", nil
}

// FileDirs are the folders of the files handed to the lead that a worker's prompt names (a "Files: <path>" line, or
// the path anywhere), in Djinn's data folder home: the folders the worker reads besides its own
// (harness.Spec.ReadDirs).
func FileDirs(home, prompt string) []string {
	if home == "" {
		return nil
	}
	sep := regexp.QuoteMeta(string(filepath.Separator))
	root := regexp.QuoteMeta(filepath.Clean(home))
	re := regexp.MustCompile(root + sep + `(?:wishes` + sep + `[0-9a-fA-F-]{36}|lead)` + sep + `files(?:` + sep + `|\b)`)
	var dirs []string
	for _, m := range re.FindAllString(prompt, -1) {
		dir := filepath.Clean(m)
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// ReadDirs are the folders of Djinn's data folder home a worker's prompt gives it to read besides its own: its
// tilasms' versions (TilasmDirs) and the folders of the files handed to the lead it names (FileDirs).
func ReadDirs(home, prompt string) []string {
	dirs := TilasmDirs(home, prompt)
	for _, d := range FileDirs(home, prompt) {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// filesNamed is the request m as the journal keeps it: its files named only, their contents kept in the wish's folder
// (KeepFiles). m itself when it hands no file.
func filesNamed[M interface {
	proto.Message
	GetFiles() []*planv1.LeadFile
}](m M) proto.Message {
	if len(m.GetFiles()) == 0 {
		return m
	}
	named := proto.CloneOf(m)
	for _, f := range named.GetFiles() {
		f.Data, f.Agent = nil, nil
	}
	return named
}
