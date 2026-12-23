package plan

// The models the Summoning Circle offers come from each agent's command line, as it announces them, so that a new model
// shows up without a release of Djinn (Q64 A, L03): Claude Code answers an initialize control request with its list
// (aliases such as opus and pinned ids, no turn, no cost), agy prints its own with agy models. Codex keeps the price
// table: its app-server's model listing is not verified. Each list is kept in memory and in models.json in the data
// folder, so that a start offline, or a command line that fails, still offers it; with no list kept, the Circle falls
// back on the price table (internal/usage/prices.yaml), which only prices the models.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/usage"
)

// modelsFile is the file of the data folder that keeps the last list of each agent.
const modelsFile = "models.json"

// liveModelsAge is how long a list read from an agent serves before the Circle asks it again.
const liveModelsAge = time.Hour

// liveRetry is how long a read that failed holds the next one back.
const liveRetry = 5 * time.Minute

// liveModelsTimeout bounds one listing: Claude Code answers in 0.5 to 0.6 s (L03), a cold start takes longer.
var liveModelsTimeout = 10 * time.Second

// claudeAliases are the aliases Claude Code resolves at each start to its newest model of a family (measured on
// Claude Code 2.1.357: opus to claude-opus-5-6). Djinn accepts them even with no list kept: the command line knows them.
var claudeAliases = []string{"opus", "sonnet", "fable", "haiku"}

// claudeModelsRequest asks claude for what it offers, its models among them: no turn, no cost.
const claudeModelsRequest = `{"type":"control_request","request_id":"djinn-models","request":{"subtype":"initialize"}}`

// liveList is one agent's list, as read at At.
type liveList struct {
	At     time.Time   `json:"at"`
	Models []liveModel `json:"models"`
}

// liveModel is one model of a liveList.
type liveModel struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Latest bool   `json:"latest,omitempty"`
}

// liveCache is the lists of one data folder, by provider word (claude, antigravity).
type liveCache struct {
	mu     sync.Mutex
	loaded bool
	lists  map[string]liveList
	// failed is when the last read of each agent failed: the Circle waits liveRetry before it asks again, so that an
	// agent that hangs does not hold every opening of the Circle for liveModelsTimeout.
	failed map[string]time.Time
}

var (
	liveCachesMu sync.Mutex
	liveCaches   = map[string]*liveCache{}
)

// cacheOf is the cache of the data folder home, read from its models.json the first time.
func cacheOf(home string) *liveCache {
	liveCachesMu.Lock()
	c, ok := liveCaches[home]
	if !ok {
		c = &liveCache{lists: map[string]liveList{}, failed: map[string]time.Time{}}
		liveCaches[home] = c
	}
	liveCachesMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded && home != "" {
		c.loaded = true
		if data, err := os.ReadFile(filepath.Join(home, modelsFile)); err == nil {
			var lists map[string]liveList
			if json.Unmarshal(data, &lists) == nil {
				for k, l := range lists {
					c.lists[k] = l
				}
			}
		}
	}
	return c
}

// LoadLiveModels reads the lists kept in home, so that a task spawned before the Circle opens may name a model only
// an agent listed.
func LoadLiveModels(home string) { cacheOf(home) }

// list is the list kept for provider word; ok is false when none is.
func (c *liveCache) list(word string) (liveList, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.lists[word]
	return l, ok
}

// keep records l as the list of word, and writes every list to home's models.json; a write that fails only costs the
// list at the next start.
func (c *liveCache) keep(home, word string, l liveList) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lists[word] = l
	if home == "" {
		return
	}
	if data, err := json.MarshalIndent(c.lists, "", "  "); err == nil {
		tmp := filepath.Join(home, modelsFile+".tmp")
		if os.WriteFile(tmp, data, 0o600) == nil {
			_ = os.Rename(tmp, filepath.Join(home, modelsFile))
		}
	}
}

// liveListed tells whether an agent listed model, in any data folder this process read.
func liveListed(model string) bool {
	liveCachesMu.Lock()
	caches := make([]*liveCache, 0, len(liveCaches))
	for _, c := range liveCaches {
		caches = append(caches, c)
	}
	liveCachesMu.Unlock()
	for _, c := range caches {
		c.mu.Lock()
		for _, l := range c.lists {
			for _, m := range l.Models {
				if m.ID == model {
					c.mu.Unlock()
					return true
				}
			}
		}
		c.mu.Unlock()
	}
	return false
}

// liveModels is the list of provider p in home: the one kept while younger than liveModelsAge, else the one read
// now with read; a read that fails keeps the last list. ok is false when there is none: the price table serves.
func liveModels(home string, p planv1.Provider, read func() ([]liveModel, error)) ([]liveModel, bool) {
	word := providerWord(p)
	c := cacheOf(home)
	kept, had := c.list(word)
	if had && time.Since(kept.At) < liveModelsAge || time.Since(c.failedAt(word)) < liveRetry {
		return kept.Models, had
	}
	models, err := read()
	if err != nil || len(models) == 0 {
		c.mu.Lock()
		c.failed[word] = time.Now()
		c.mu.Unlock()
		return kept.Models, had
	}
	c.keep(home, word, liveList{At: time.Now(), Models: models})
	return models, true
}

// failedAt is when the last read of word failed; zero when none did.
func (c *liveCache) failedAt(word string) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failed[word]
}

// circleModelsOf turns a list into the Circle's models of provider p.
func circleModelsOf(p planv1.Provider, models []liveModel) []*planv1.CircleModel {
	out := make([]*planv1.CircleModel, 0, len(models))
	for _, m := range models {
		out = append(out, &planv1.CircleModel{Id: m.ID, Label: m.Label, Provider: p, Latest: m.Latest})
	}
	return out
}

// readClaudeModels asks claude, found as command, for its models: one process, no project, no session kept.
func readClaudeModels(ctx context.Context, command, userHome, path string, table *usage.PriceTable) ([]liveModel, error) {
	ctx, cancel := context.WithTimeout(ctx, liveModelsTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, "-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--no-session-persistence", "--strict-mcp-config", "--disable-slash-commands")
	cmd.Dir = os.TempDir() // No project: its settings and instructions are not read.
	cmd.Env = append(os.Environ(), "PATH="+path, "NO_COLOR=1")
	if userHome != "" {
		cmd.Env = append(cmd.Env, "HOME="+userHome, "USERPROFILE="+userHome)
	}
	cmd.Stdin = strings.NewReader(claudeModelsRequest + "\n")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		_ = cmd.Process.Kill() // It answered, or said all it would.
		_ = cmd.Wait()
	}()
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64*1024), 8<<20)
	for scan.Scan() {
		line := scan.Bytes()
		if !bytes.Contains(line, []byte(`"control_response"`)) {
			continue
		}
		models, err := parseClaudeModels(line, table)
		if errors.Is(err, errOtherModelsResponse) {
			continue
		}
		return models, err
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("claude told no models: %w", ctx.Err())
	}
	return nil, errors.New("claude ended without its models")
}

// errOtherModelsResponse is a control response to another request than Djinn's.
var errOtherModelsResponse = errors.New("another control response")

// parseClaudeModels reads claude's answer to claudeModelsRequest. An alias (opus) is offered as following the
// newest model, then the model it resolves to now as a pinned id, then the pinned ids claude lists; "default" is
// left out (an empty model is the agent's default already). A label is the price table's when it has the model, else
// claude's.
func parseClaudeModels(line []byte, table *usage.PriceTable) ([]liveModel, error) {
	var m struct {
		Type     string `json:"type"`
		Response struct {
			Subtype   string `json:"subtype"`
			RequestID string `json:"request_id"`
			Error     string `json:"error"`
			Response  *struct {
				Models []struct {
					Value         string `json:"value"`
					ResolvedModel string `json:"resolvedModel"`
					DisplayName   string `json:"displayName"`
				} `json:"models"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return nil, fmt.Errorf("read claude's models: %w", err)
	}
	r := m.Response
	if m.Type != "control_response" || r.RequestID != "djinn-models" {
		return nil, errOtherModelsResponse
	}
	if r.Subtype != "success" {
		return nil, fmt.Errorf("claude refused the models request: %s", clipText(cmp.Or(r.Error, r.Subtype), 200))
	}
	if r.Response == nil {
		return nil, errors.New("claude told no models")
	}
	label := func(id, given string) string {
		if table != nil {
			if p, ok := table.Models[id]; ok && p.Label != "" {
				return p.Label
			}
		}
		if given != "" {
			return given
		}
		return id
	}
	var aliases, resolved, pinned []liveModel
	seen := map[string]bool{}
	for _, e := range r.Response.Models {
		id := strings.TrimSpace(e.Value)
		if id == "" || id == "default" || seen[id] {
			continue
		}
		seen[id] = true
		if !strings.HasPrefix(id, "claude-") {
			// An alias: the label names what it resolves to now.
			aliases = append(aliases, liveModel{ID: id, Label: label(e.ResolvedModel, e.DisplayName), Latest: true})
			if to := strings.TrimSpace(e.ResolvedModel); strings.HasPrefix(to, "claude-") {
				resolved = append(resolved, liveModel{ID: to, Label: label(to, e.DisplayName)})
			}
			continue
		}
		pinned = append(pinned, liveModel{ID: id, Label: label(id, e.DisplayName)})
	}
	out := aliases
	for _, m := range append(resolved, pinned...) {
		if !containsModel(out, m.ID) {
			out = append(out, m)
		}
	}
	return out, nil
}

// containsModel tells whether models holds id.
func containsModel(models []liveModel, id string) bool {
	for _, m := range models {
		if m.ID == id {
			return true
		}
	}
	return false
}
