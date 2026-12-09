// Package media is the media driver of the files handed to the lead with a message from the window (tilasm L143): a
// screenshot, a log. A file travels only as a file on disk, in its wish's folder of Djinn's data folder, named in the
// message by a line "Files: <path> (<type>, <size>)": every agent follows that, opening it with its own file tool, and
// a worker gets the folder to read when its prompt names it (plan.FileDirs). The driver writes the file once per
// content (its sha256), keeps beside it the image the window made smaller for the agents, says it in that line and in
// the content of the file's block, and drops the folder with its wish. The folder's index (index.json) links each
// original to its copy for agents, and keeps the description the lead wrote of a file handed about no wish, which has
// no block.
package media

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // DecodeConfig reads the size of a GIF.
	_ "image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	// MaxFiles is how many files one message to the lead hands it at most (LeadServiceTellRequest.files).
	MaxFiles = 10
	// MaxFileBytes is the largest file a message to the lead hands it, and the largest image made smaller for agents.
	MaxFileBytes = 20 << 20
	// AgentSide is the longer side, in pixels, of an image made smaller for agents: what they read at full detail
	// without paying for more.
	AgentSide = 1568
	// LinePrefix starts the line of a message to the lead, or of a worker's prompt, that names a file it was handed.
	LinePrefix = "Files: "
	// agentSuffix ends the name of the image made smaller for agents, beside its original.
	agentSuffix = "-agent.png"
	// indexName is the folder's index: a kept file's name never is (it starts with the time it came).
	indexName = "index.json"
)

// ErrUnknown says a path names no file the folder keeps.
var ErrUnknown = errors.New("no file kept in its folder")

// folders serializes what reads and writes a folder's files and index: two messages at once keep a content once, and
// no index update is lost.
var folders sync.Mutex

// Media is a file handed to the lead, as kept in Djinn's data folder: what the line that names it and its block say.
// The sizes and dimensions are text, as a person reads them: Djinn computes nothing on them.
type Media struct {
	// Path is the file, Name its safe name, Type its media type, Size its size (240 KB), Dims its pixels (1920×1080)
	// when it is an image whose size is known.
	Path, Name, Type, Size, Dims string
	// Sha is the sha256 of its content, in hexadecimal.
	Sha string
	// Agent is the image made smaller for agents beside it, a PNG of AgentSize and AgentDims; empty when they read
	// the original.
	Agent, AgentSize, AgentDims string
	// Description is what the lead wrote of it once opened, in a line (plan's LeadService.Describe).
	Description string
	// Kept says the folder held this content already: no file was written, Path names the one there.
	Kept bool
}

// Folder is where the files handed to the lead about wishID are kept: wishes/<wish>/files in Djinn's data folder
// home, lead/files about no wish.
func Folder(home, wishID string) string {
	if wishID == "" {
		return filepath.Join(home, "lead", "files")
	}
	return filepath.Join(home, "wishes", wishID, "files")
}

// Input is a file the window or the command line hands the lead.
type Input struct {
	// Name is its name as given, Type its media type (empty: told from the name or the bytes).
	Name, Type string
	// Data is its content; Agent the same image made smaller for agents, a PNG, or empty.
	Data, Agent []byte
	// Width and Height are its pixels as the window read them, 0 when unknown.
	Width, Height int
}

// Keep writes in into the folder dir, under stamp (the time it came) and its safe name, unless dir holds its content
// already: then it names the file there (Kept), with its copy for agents and its description as the index keeps them.
// The image made smaller for agents is written beside it as <name>-agent.png (-agent-2.png when that is taken), and
// the index links the two; a file is never left half written.
func Keep(dir, stamp string, in Input) (Media, error) {
	sum := sha256.Sum256(in.Data)
	m := Media{
		Name: SafeName(in.Name), Type: fileType(in.Name, in.Type, in.Data), Size: SizeText(len(in.Data)),
		Sha: hex.EncodeToString(sum[:]), Dims: dims(in.Data, in.Width, in.Height),
	}
	folders.Lock()
	defer folders.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Media{}, err
	}
	idx, err := readIndex(dir)
	if err != nil {
		return Media{}, err
	}
	if path, err := find(dir, idx, sum, int64(len(in.Data))); err != nil {
		return Media{}, err
	} else if path != "" {
		m.Path, m.Name, m.Kept = path, filepath.Base(path), true
		if e, ok := idx[m.Name]; ok {
			m.Agent, m.AgentSize, m.AgentDims = e.agentPath(dir), e.AgentSize, e.AgentDims
			m.Description = e.Description
		}
		return m, nil
	}
	path, err := writeNew(dir, stamp+"-"+m.Name, in.Data)
	if err != nil {
		return Media{}, err
	}
	m.Path = path
	if agentDims := pngDims(in.Agent); agentDims != "" && strings.HasPrefix(m.Type, "image/") {
		agent, err := writeNew(dir, agentName(filepath.Base(path)), in.Agent)
		if err != nil {
			_ = os.Remove(path)
			return Media{}, err
		}
		m.Agent, m.AgentSize, m.AgentDims = agent, SizeText(len(in.Agent)), agentDims
	}
	idx[filepath.Base(path)] = entryOf(m)
	if err := writeIndex(dir, idx); err != nil {
		_ = os.Remove(path)
		if m.Agent != "" {
			_ = os.Remove(m.Agent)
		}
		return Media{}, err
	}
	return m, nil
}

// Lookup is the Media of the file kept in the folder dir that path names, the original or its copy for agents, as
// its index keeps it; ErrUnknown when none.
func Lookup(dir, path string) (Media, error) {
	folders.Lock()
	defer folders.Unlock()
	idx, err := readIndex(dir)
	if err != nil {
		return Media{}, err
	}
	name, ok := idx.named(dir, path)
	if !ok {
		return Media{}, ErrUnknown
	}
	return idx[name].media(dir, name), nil
}

// Describe writes text, the line the lead wrote of a file once opened, in the index of the folder dir, for the file
// that path names, the original or its copy for agents: what a worker that cannot see it acts on when the file has no
// block. It returns the file's Media; ErrUnknown when the folder keeps no file at path.
func Describe(dir, path, text string) (Media, error) {
	folders.Lock()
	defer folders.Unlock()
	idx, err := readIndex(dir)
	if err != nil {
		return Media{}, err
	}
	name, ok := idx.named(dir, path)
	if !ok {
		return Media{}, ErrUnknown
	}
	e := idx[name]
	e.Description = OneLine(text)
	idx[name] = e
	if err := writeIndex(dir, idx); err != nil {
		return Media{}, err
	}
	return e.media(dir, name), nil
}

// entry is what the index of a folder keeps of an original, under its name: what its line says, and the name of its
// copy for agents beside it, the one link between them.
type entry struct {
	// Name is the safe name the file came with, before its time (Media.Name).
	Name        string `json:"name,omitempty"`
	Type        string `json:"type,omitempty"`
	Size        string `json:"size,omitempty"`
	Dims        string `json:"dims,omitempty"`
	Sha         string `json:"sha256,omitempty"`
	Agent       string `json:"agent,omitempty"`
	AgentSize   string `json:"agent_size,omitempty"`
	AgentDims   string `json:"agent_dims,omitempty"`
	Description string `json:"description,omitempty"`
}

// index is a folder's index: the entry of each original, by its name.
type index map[string]entry

func entryOf(m Media) entry {
	e := entry{Name: m.Name, Type: m.Type, Size: m.Size, Dims: m.Dims, Sha: m.Sha, AgentSize: m.AgentSize, AgentDims: m.AgentDims}
	if m.Agent != "" {
		e.Agent = filepath.Base(m.Agent)
	}
	return e
}

// agentPath is the path of the copy for agents of e in the folder dir, "" when it has none.
func (e entry) agentPath(dir string) string {
	if e.Agent == "" {
		return ""
	}
	return filepath.Join(dir, e.Agent)
}

// media is the Media of e, the original name in the folder dir.
func (e entry) media(dir, name string) Media {
	return Media{
		Path: filepath.Join(dir, name), Name: cmp.Or(e.Name, name), Type: e.Type, Size: e.Size, Dims: e.Dims, Sha: e.Sha,
		Agent: e.agentPath(dir), AgentSize: e.AgentSize, AgentDims: e.AgentDims, Description: e.Description,
	}
}

// named is the name of the original that path names in the folder dir, itself or by its copy for agents.
func (idx index) named(dir, path string) (string, bool) {
	if filepath.Clean(filepath.Dir(path)) != filepath.Clean(dir) {
		return "", false
	}
	base := filepath.Base(path)
	if _, ok := idx[base]; ok {
		return base, true
	}
	for name, e := range idx {
		if e.Agent == base {
			return name, true
		}
	}
	return "", false
}

// readIndex reads the index of the folder dir: empty when it has none.
func readIndex(dir string) (index, error) {
	data, err := os.ReadFile(filepath.Join(dir, indexName))
	if errors.Is(err, os.ErrNotExist) {
		return index{}, nil
	}
	if err != nil {
		return nil, err
	}
	idx := index{}
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, indexName), err)
	}
	return idx, nil
}

// writeIndex writes idx as the index of the folder dir, whole or not at all.
func writeIndex(dir string, idx index) error {
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+indexName+"-*")
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, indexName))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// Drop removes the files handed to the lead about the wish wishID: they live and die with it. The wish's folder goes
// too when nothing else is left in it.
func Drop(home, wishID string) error {
	if home == "" || wishID == "" {
		return nil
	}
	dir := Folder(home, wishID)
	folders.Lock() // Not while Keep writes in it: a file kept there would stay.
	defer folders.Unlock()
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(dir))
	return nil
}

// Line is how a message to the lead, or a worker's prompt, names m: the file to read (the image made smaller for
// agents when there is one), its type, size and pixels, and its description once the lead wrote it.
func Line(m Media) string {
	var b strings.Builder
	b.WriteString(LinePrefix)
	if m.Agent != "" {
		fmt.Fprintf(&b, "%s (image/png, %s", m.Agent, m.AgentSize)
		if m.AgentDims != "" {
			b.WriteString(", " + m.AgentDims)
		}
		b.WriteString("; original")
		if m.Dims != "" {
			b.WriteString(" " + m.Dims + ",")
		}
		fmt.Fprintf(&b, " %s: %s)", m.Size, m.Path)
	} else {
		fmt.Fprintf(&b, "%s (%s, %s", m.Path, m.Type, m.Size)
		if m.Dims != "" {
			b.WriteString(", " + m.Dims)
		}
		b.WriteString(")")
	}
	if m.Description != "" {
		b.WriteString(" — " + m.Description)
	}
	return b.String()
}

// The lines of a file's block content after its first: Parse reads what Content writes.
const (
	agentItem       = "- For agents: "
	shaItem         = "- sha256: "
	descriptionItem = "- Description: "
)

// Content is the Markdown of m's block: its path, type, size and pixels on the first line, then a list of the image
// made smaller for agents, its sha256 and its description.
func Content(m Media) string {
	var b strings.Builder
	fmt.Fprintf(&b, "`%s` (%s, %s", m.Path, m.Type, m.Size)
	if m.Dims != "" {
		b.WriteString(", " + m.Dims)
	}
	b.WriteString(")\n")
	var items []string
	if m.Agent != "" {
		item := fmt.Sprintf("%s`%s` (%s", agentItem, m.Agent, m.AgentSize)
		if m.AgentDims != "" {
			item += ", " + m.AgentDims
		}
		items = append(items, item+")")
	}
	if m.Sha != "" {
		items = append(items, shaItem+"`"+m.Sha+"`")
	}
	if m.Description != "" {
		items = append(items, descriptionItem+m.Description)
	}
	if len(items) > 0 {
		b.WriteString("\n" + strings.Join(items, "\n") + "\n")
	}
	return b.String()
}

var (
	headLine  = regexp.MustCompile("^`([^`]+)` \\(([^,()]+), ([^,()]+)(?:, ([^,()]+))?\\)")
	agentLine = regexp.MustCompile("^`([^`]+)` \\(([^,()]+)(?:, ([^,()]+))?\\)")
)

// Parse reads the Media a file block's content describes (Content), and the first line alone of a block written
// before the driver: its path, type and size.
func Parse(content string) Media {
	var m Media
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if i == 0 {
			if g := headLine.FindStringSubmatch(line); g != nil {
				m.Path, m.Type, m.Size, m.Dims = g[1], g[2], g[3], g[4]
				m.Name = filepath.Base(m.Path)
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, agentItem); ok {
			if g := agentLine.FindStringSubmatch(rest); g != nil {
				m.Agent, m.AgentSize, m.AgentDims = g[1], g[2], g[3]
			}
		} else if rest, ok := strings.CutPrefix(line, shaItem); ok {
			m.Sha = strings.Trim(rest, "`")
		} else if rest, ok := strings.CutPrefix(line, descriptionItem); ok {
			m.Description = rest
		}
	}
	return m
}

// Names says whether path is m's file or the image made smaller for it.
func (m Media) Names(path string) bool {
	path = filepath.Clean(path)
	return (m.Path != "" && filepath.Clean(m.Path) == path) || (m.Agent != "" && filepath.Clean(m.Agent) == path)
}

// OneLine is text on one line, its runs of spaces and line breaks made one space: a description.
func OneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// find is the original of dir, as its index has it, whose content has the sha256 sum and is size bytes long; "" when
// there is none. A copy for agents the index links, the index and what is hidden are no original; a file the developer
// gave named like a copy is one.
func find(dir string, idx index, sum [sha256.Size]byte, size int64) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	copies := map[string]bool{}
	for _, e := range idx {
		if e.Agent != "" {
			copies[e.Agent] = true
		}
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || copies[e.Name()] || e.Name() == indexName || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() != size {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if same, err := hasSum(path, sum); err == nil && same {
			return path, nil
		}
	}
	return "", nil
}

// hasSum says whether the content of the file at path has the sha256 sum.
func hasSum(path string, sum [sha256.Size]byte) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return [sha256.Size]byte(h.Sum(nil)) == sum, nil
}

// agentName is the name the image made smaller for agents takes beside the original name, when it is free: the
// index, not the name, links the two.
func agentName(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + agentSuffix
}

// dims are an image's pixels, 1920×1080: read from its bytes when Go decodes its header (PNG, JPEG, GIF), else those
// given; "" when neither tells them.
func dims(data []byte, width, height int) string {
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && c.Width > 0 && c.Height > 0 {
		width, height = c.Width, c.Height
	}
	if width <= 0 || height <= 0 {
		return ""
	}
	return fmt.Sprintf("%d×%d", width, height)
}

// pngDims are the pixels of a PNG, "" when data is none: an image made smaller for agents that is no PNG is left out.
func pngDims(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	c, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width <= 0 || c.Height <= 0 {
		return ""
	}
	return fmt.Sprintf("%d×%d", c.Width, c.Height)
}

// writeNew writes data in a new file of dir named name, or name-2, name-3… when it is taken, and returns its path.
func writeNew(dir, name string, data []byte) (string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 1; ; n++ {
		path := filepath.Join(dir, name)
		if n > 1 {
			path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, n, ext))
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) && n < 1000 {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
}

// unsafeRun is a run of the characters a kept file's name leaves out: anything but letters, digits, dot, dash and
// underscore of ASCII, so that its path is one word in a prompt and on every file system.
var unsafeRun = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// SafeName is name made safe for a file of the data folder: no folder, no space, at most 80 characters, its extension
// kept; "file" when nothing is left.
func SafeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimRight(strings.TrimLeft(unsafeRun.ReplaceAllString(name, "-"), "-"), "-.")
	if ext := filepath.Ext(name); len(name) > 80 {
		if len(ext) > 16 {
			ext = ""
		}
		name = strings.TrimRight(name[:80-len(ext)], "-.") + ext
	}
	if name == "" || strings.HasPrefix(name, ".") {
		return "file" + name
	}
	return name
}

// fileType is the media type of a file: the one given, else the one of its name's extension, else the one its bytes
// tell.
func fileType(name, given string, data []byte) string {
	t := given
	if t == "" {
		t = mime.TypeByExtension(filepath.Ext(name))
	}
	if t == "" {
		t = http.DetectContentType(data)
	}
	if base, _, err := mime.ParseMediaType(t); err == nil {
		return base
	}
	return "application/octet-stream"
}

// SizeText is a size in bytes as a person reads it: 512 B, 240 KB, 3.4 MB.
func SizeText(n int) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+1<<9)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
