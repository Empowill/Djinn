package plan

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"connectrpc.com/connect"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/usage"
)

// claudeInitialize is Claude Code 2.1.357's answer to claudeModelsRequest on this machine (L03), cut to its models.
func claudeInitialize(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude-initialize.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestParseClaudeModels (Q64 A): claude's aliases come first, following the newest model and named after it, then the
// model each resolves to now as a pinned id, then the pinned ids claude lists, priced or not; "default" is left out.
func TestParseClaudeModels(t *testing.T) {
	t.Parallel()
	table, err := usage.DefaultTable()
	if err != nil {
		t.Fatal(err)
	}
	models, err := parseClaudeModels(claudeInitialize(t), table)
	if err != nil {
		t.Fatalf("parseClaudeModels: %v", err)
	}
	var ids []string
	byID := map[string]liveModel{}
	for _, m := range models {
		ids = append(ids, m.ID)
		byID[m.ID] = m
	}
	if want := []string{"opus", "fable", "sonnet", "haiku", "claude-opus-5-6", "claude-fable-5-2", "claude-sonnet-5-6",
		"claude-haiku-5-5", "claude-opus-5-5"}; !slices.Equal(ids[:len(want)], want) {
		t.Errorf("ids = %v; want them to start with %v", ids, want)
	}
	if slices.Contains(ids, "default") {
		t.Errorf("ids = %v; want no default", ids)
	}
	if m := byID["opus"]; !m.Latest || m.Label != "Claude Opus 5.6" {
		t.Errorf("opus = %+v; want latest, labelled as the table names claude-opus-5-6", m)
	}
	if m := byID["claude-opus-5-6"]; m.Latest || m.Label != "Claude Opus 5.6" {
		t.Errorf("claude-opus-5-6 = %+v; want pinned, the table's label", m)
	}
	// Not in the price table: offered all the same, with claude's own label.
	if m, ok := byID["claude-opus-4-8"]; !ok || m.Label != "Opus 4.8" {
		t.Errorf("claude-opus-4-8 = %+v, %v; want offered as Opus 4.8", m, ok)
	}

	if _, err := parseClaudeModels([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"other"}}`), table); !errors.Is(err, errOtherModelsResponse) {
		t.Errorf("another request's answer: %v; want errOtherModelsResponse", err)
	}
	if _, err := parseClaudeModels([]byte(`{"type":"control_response","response":{"subtype":"error","request_id":"djinn-models","error":"no"}}`), table); err == nil {
		t.Error("a refused request: no error")
	}
}

// TestCircleLiveModels (Q64 A): the Circle offers what claude lists, a model missing from the price table among them,
// and SetCircle and a task's model accept it; the list is kept in models.json, and a data folder that keeps one
// offers it when claude fails; with none kept, the price table serves.
func TestCircleLiveModels(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := store.Open(ctx, "", Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	userHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userHome, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A claude that lists claude-opus-4-8, which the price table does not have, and one that fails.
	listing, failing := t.TempDir(), t.TempDir()
	fixture := filepath.Join(listing, "initialize.json")
	if err := os.WriteFile(fixture, claudeInitialize(t), 0o600); err != nil {
		t.Fatal(err)
	}
	writeClaude := func(dir, sh, cmd string) {
		t.Helper()
		p, content := filepath.Join(dir, "claude"), sh
		if runtime.GOOS == "windows" {
			p, content = p+".cmd", cmd
		}
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeClaude(listing, // No cat: PATH holds only this folder.
		"#!/bin/sh\nif [ \"$1\" = \"-p\" ]; then IFS= read -r l < '"+fixture+"'; printf '%s\\n' \"$l\"; fi\nexit 0\n",
		"@echo off\r\nif \"%~1\"==\"-p\" type \""+fixture+"\"\r\nexit /b 0\r\n")
	writeClaude(failing, "#!/bin/sh\n[ \"$1\" = \"-p\" ] && exit 1\nexit 0\n",
		"@echo off\r\nif \"%~1\"==\"-p\" exit /b 1\r\nexit /b 0\r\n")

	offered := func(lead *LeadService) map[string]*planv1.CircleModel {
		t.Helper()
		res, err := lead.GetCircle(ctx, connect.NewRequest(&planv1.LeadServiceGetCircleRequest{}))
		if err != nil {
			t.Fatalf("GetCircle: %v", err)
		}
		out := map[string]*planv1.CircleModel{}
		for _, m := range res.Msg.GetModels() {
			if m.GetProvider() == planv1.Provider_PROVIDER_CLAUDE {
				out[m.GetId()] = m
			}
		}
		return out
	}

	home := t.TempDir()
	lead := &LeadService{Wishes: &Wishes{Store: st, Home: home}, UserHome: userHome, Path: listing}
	models := offered(lead)
	if m := models["claude-opus-4-8"]; m == nil || m.GetLabel() != "Opus 4.8" {
		t.Errorf("claude-opus-4-8 = %v; want offered from claude's list", m)
	}
	if m := models["opus"]; m == nil || !m.GetLatest() {
		t.Errorf("opus = %v; want offered as following the newest", m)
	}
	if _, ok := models["claude-sonnet-4-5"]; ok {
		t.Error("claude-sonnet-4-5 offered: claude does not list it, the table does")
	}
	if _, err := os.Stat(filepath.Join(home, modelsFile)); err != nil {
		t.Errorf("the list is not kept: %v", err)
	}

	for _, model := range []string{"claude-opus-4-8", "opus"} {
		if _, err := lead.SetCircle(ctx, connect.NewRequest(&planv1.LeadServiceSetCircleRequest{
			Kind: planv1.WorkerKind_WORKER_KIND_WORK, Provider: planv1.Provider_PROVIDER_CLAUDE, Model: model,
		})); err != nil {
			t.Errorf("SetCircle(WORK, %s): %v", model, err)
		}
		if p, m, ok := ResolveWorkerSeat(home, planv1.WorkerKind_WORKER_KIND_WORK); !ok || p != planv1.Provider_PROVIDER_CLAUDE || m != model {
			t.Errorf("work seat = (%v, %q, %v); want (CLAUDE, %s, true): an alias is kept as it is", p, m, ok, model)
		}
		if norm, err := ValidateTaskModel(planv1.Provider_PROVIDER_CLAUDE, model); err != nil || norm != model {
			t.Errorf("ValidateTaskModel(%s) = %q, %v; want it accepted as it is", model, norm, err)
		}
	}
	if _, err := lead.SetCircle(ctx, connect.NewRequest(&planv1.LeadServiceSetCircleRequest{
		Kind: planv1.WorkerKind_WORKER_KIND_WORK, Provider: planv1.Provider_PROVIDER_CLAUDE, Model: "claude-opus-9-9",
	})); err == nil {
		t.Error("SetCircle(WORK, claude-opus-9-9): accepted, though no agent listed it and the table lacks it")
	}

	// Another data folder that keeps the list, as after a restart: claude fails, the kept list serves.
	kept := t.TempDir()
	data, err := os.ReadFile(filepath.Join(home, modelsFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kept, modelsFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if m := offered(&LeadService{Wishes: &Wishes{Store: st, Home: kept}, UserHome: userHome, Path: failing})["claude-opus-4-8"]; m == nil {
		t.Error("claude-opus-4-8 not offered from the kept list while claude fails")
	}

	// None kept and claude fails: the price table.
	none := t.TempDir()
	table := offered(&LeadService{Wishes: &Wishes{Store: st, Home: none}, UserHome: userHome, Path: failing})
	if _, ok := table["claude-sonnet-4-5"]; !ok {
		t.Errorf("claude fails, nothing kept: models %v; want the price table's", table)
	}
	if _, ok := table["claude-opus-4-8"]; ok {
		t.Error("claude-opus-4-8 offered from the price table")
	}
	// A read that failed holds the next one back (liveRetry): a claude that hangs does not hold every opening.
	if _, ok := offered(&LeadService{Wishes: &Wishes{Store: st, Home: none}, UserHome: userHome, Path: listing})["claude-opus-4-8"]; ok {
		t.Error("claude asked again at once after a failed read")
	}
}
