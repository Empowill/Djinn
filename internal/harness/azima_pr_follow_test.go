package harness

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// openAzimaRequest makes an azima of in, T1, with one part done and its branch pushed, whose request the forge says
// open for its branch with view: past its draft, Djinn records it open. It returns the azima and its branch.
func openAzimaRequest(t *testing.T, in *integration, forge *fakeForge, view string) (*planv1.Task, string) {
	t.Helper()
	b1 := "djinn/T1-one-alpha"
	forge.mu.Lock()
	forge.views[b1] = view
	forge.mu.Unlock()
	t1 := in.azima(t, in.wishID, "One Alpha")
	in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"}, func(task *planv1.Task) { task.PartOf = t1.GetId() })
	in.pass(t, 0)
	in.git(t, in.repo, "push", "origin", b1)
	in.git(t, in.repo, "update-ref", "refs/remotes/origin/"+b1, in.git(t, in.repo, "rev-parse", "refs/heads/"+b1))
	pastDraft(t, in)
	if got := in.get(t, t1.GetId()).GetAzima().GetPr().GetState(); got != planv1.AzimaPrState_AZIMA_PR_STATE_OPEN {
		t.Fatalf("T1's request = %v, want open", got)
	}
	return t1, b1
}

// TestAzimaPRFollowed: a request recorded open is read on the forge again by its number, whatever the azima's parts
// do and once its branch is gone, so that Djinn never shows it open once merged or closed (W81, wish Dew: dolmen!3011
// merged beside a watcher that runs for good, dolmen!2776 closed without a merge, both left open).
func TestAzimaPRFollowed(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	// A watcher that runs for good is part of the azima: its request, merged and its branch deleted, shows merged, and
	// the azima's work is in main; the azima stays open while the watcher runs.
	t.Run("merged beside a watcher", func(t *testing.T) {
		t.Parallel()
		in := integrating(t)
		in.setAzimaStrategy(t)
		in.remote(t)
		forge := &fakeForge{views: map[string]string{}}
		in.mu.Lock()
		in.forge = forge
		in.mu.Unlock()
		const url = "https://github.com/acme/app/pull/42"
		t1, b1 := openAzimaRequest(t, in, forge,
			`{"number":42,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"`+url+`"}`)

		putTask(t, in.db, &planv1.Task{
			Id: store.NewID(), WishId: in.wishID, ProjectId: in.projectID, Code: "W2", Title: "Watch the deploys",
			Kind: planv1.TaskKind_TASK_KIND_WATCHER, Provider: planv1.Provider_PROVIDER_WATCH, Restart: true,
			Status: planv1.TaskStatus_TASK_STATUS_RUNNING, PartOf: t1.GetId(), StartTime: timestamppb.New(in.clock()),
		}, "watch the deploys")
		forge.mu.Lock()
		delete(forge.views, b1) // deleted with the merge: the forge finds no request for it any more
		forge.views["42"] = `{"number":42,"state":"MERGED","baseRefName":"main","mergeable":"UNKNOWN","url":"` + url + `"}`
		forge.mu.Unlock()

		in.pass(t, 0)

		got := in.get(t, t1.GetId())
		if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_MERGED || pr.GetUrl() != url {
			t.Errorf("T1's request = %v, want merged at %s", pr, url)
		}
		if got.GetAzima().GetMerged().GetRequestUrl() != url {
			t.Errorf("T1 merged into main = %v, want by %s", got.GetAzima().GetMerged(), url)
		}
		if got.GetStatus() == planv1.TaskStatus_TASK_STATUS_DONE {
			t.Errorf("T1 is done while its watcher runs")
		}
		if !slices.Contains(forge.called(), "gh pr view 42 --json number,state,baseRefName,mergeable,url") {
			t.Errorf("the request was not read by its number: %v", forge.called())
		}
	})

	// A merge request closed without a merge shows closed, and the lead hears it once; Djinn closes nothing, proposes
	// none again while the forge lists only open ones for the branch, and follows it again once it is reopened.
	t.Run("closed without merging", func(t *testing.T) {
		t.Parallel()
		in := integrating(t)
		in.setAzimaStrategy(t)
		in.remote(t)
		queue := &leadQueue{}
		in.h.NotifyLead(queue.notify)
		forge := &fakeForge{views: map[string]string{}}
		in.mu.Lock()
		in.forge = forge
		in.mu.Unlock()
		err := in.db.Tx(t.Context(), func(tx *store.Tx) error {
			p, err := store.Get[*planv1.Project](t.Context(), tx, in.projectID)
			if err != nil {
				return err
			}
			p.Remote = "https://gitlab.example.com/acme/project.git"
			if err := tx.Journal("test", "remote", p); err != nil {
				return err
			}
			return tx.Put(p)
		})
		if err != nil {
			t.Fatal(err)
		}
		const url = "https://gitlab.example.com/acme/project/-/merge_requests/301"
		opened := `{"iid":301,"state":"opened","target_branch":"main","web_url":"` + url + `","detailed_merge_status":"mergeable","head_pipeline":{"id":9,"status":"running"}}`
		t1, b1 := openAzimaRequest(t, in, forge, opened)

		forge.mu.Lock()
		delete(forge.views, b1)
		forge.views["301"] = `{"iid":301,"state":"closed","target_branch":"main","web_url":"` + url + `"}`
		forge.mu.Unlock()
		in.pass(t, 0)
		in.pass(t, 0)

		got := in.get(t, t1.GetId())
		if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED || pr.GetUrl() != url {
			t.Errorf("T1's request = %v, want closed at %s", pr, url)
		}
		if got.GetStatus() == planv1.TaskStatus_TASK_STATUS_DONE || got.GetAzima().GetMerged() != nil {
			t.Errorf("T1 = %v, merged %v; want it open, not merged", got.GetStatus(), got.GetAzima().GetMerged())
		}
		lines := leadLines(queue, "T1")
		closed := slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return !strings.Contains(l, "closed without merging") })
		if want := "move T1: MR !301 closed without merging, the azima stays open"; len(closed) != 1 || closed[0] != want {
			t.Errorf("lead lines about T1 = %q, want %q once", lines, want)
		}
		if slices.ContainsFunc(in.questions(t), func(q *planv1.Question) bool {
			return strings.Contains(q.GetText(), "Open a pull request")
		}) {
			t.Errorf("a pull request was proposed again for the closed one: %v", in.questions(t))
		}

		forge.mu.Lock()
		forge.views[b1] = opened
		forge.mu.Unlock()
		in.pass(t, 0)
		if pr := in.get(t, t1.GetId()).GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_OPEN {
			t.Errorf("T1's request reopened = %v, want open", pr)
		}
	})
}

// TestAzimaPRFollowedClosedAzima: the forge read again (Q534 B) tells the lead nothing of the request of an azima
// already closed, merged or closed without a merge: it records where the request stands, and the lead, who closed the
// azima, hears no landed and no "the azima stays open". An azima still open hears both (W108, wish Dew: 12 landed and
// 4 moves for azimas the brief showed done).
func TestAzimaPRFollowedClosedAzima(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	const url = "https://github.com/acme/app/pull/42"
	for _, c := range []struct {
		name, state string
		closed      bool
		want        planv1.AzimaPrState
		told        string // the lead's line about T1 once the forge is read again; empty: none
	}{
		{"merged, azima closed", "MERGED", true, planv1.AzimaPrState_AZIMA_PR_STATE_MERGED, ""},
		{"closed, azima closed", "CLOSED", true, planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED, ""},
		{"merged, azima open", "MERGED", false, planv1.AzimaPrState_AZIMA_PR_STATE_MERGED, "landed Djinn: T1's work is in"},
		{"closed, azima open", "CLOSED", false, planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED,
			"move T1: PR #42 closed without merging, the azima stays open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := integrating(t)
			in.setAzimaStrategy(t)
			in.remote(t)
			queue := &leadQueue{}
			in.h.NotifyLead(queue.notify)
			forge := &fakeForge{views: map[string]string{}}
			in.mu.Lock()
			in.forge = forge
			in.mu.Unlock()
			t1, b1 := openAzimaRequest(t, in, forge,
				`{"number":42,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"`+url+`"}`)
			if c.closed {
				_, err := in.h.Done(t.Context(), "/plan.v1.TaskService/Done", &planv1.TaskServiceDoneRequest{
					TaskId: t1.GetId(), By: planv1.Closer_CLOSER_LEAD, Note: "closed by hand",
				})
				if err != nil {
					t.Fatal(err)
				}
				if got := in.get(t, t1.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE ||
					got.GetAzima().GetPr().GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_OPEN {
					t.Fatalf("T1 = %v, request %v; want done, its request recorded open", got.GetStatus(), got.GetAzima().GetPr())
				}
			}
			before := len(leadLines(queue, "T1"))

			forge.mu.Lock()
			delete(forge.views, b1)
			forge.views["42"] = `{"number":42,"state":"` + c.state + `","baseRefName":"main","mergeable":"UNKNOWN","url":"` + url + `"}`
			forge.mu.Unlock()
			in.pass(t, 0)
			in.pass(t, 0)

			if pr := in.get(t, t1.GetId()).GetAzima().GetPr(); pr.GetState() != c.want || pr.GetUrl() != url {
				t.Errorf("T1's request = %v, want %v at %s", pr, c.want, url)
			}
			lines := leadLines(queue, "T1")[before:]
			told := slices.DeleteFunc(slices.Clone(lines), func(l string) bool {
				return !strings.HasPrefix(l, "landed ") && !strings.Contains(l, "closed without merging")
			})
			switch {
			case c.told == "" && len(told) != 0:
				t.Errorf("lead lines about the closed T1 = %q, want none", told)
			case c.told != "" && (len(told) != 1 || !strings.HasPrefix(told[0], c.told)):
				t.Errorf("lead lines about T1 = %q, want %q once", lines, c.told)
			}
		})
	}
}

// TestAzimaPRFollowedInItsOwnProject replays T106 of wish W1094 (27/11/2026): in a wish of two projects, an azima's
// request recorded open, Djinn's PR #46 on GitHub, is read again in its own project only. The other project's request
// numbered 46, dolmen!46 on GitLab or a pull request of another GitHub repository, merged long ago, neither marks the
// azima merged nor closes it, and the lead hears no landed: it was read in place of PR #46, just opened as a draft.
func TestAzimaPRFollowedInItsOwnProject(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	const ours = "https://github.com/Empowill/Djinn/pull/46"
	for _, c := range []struct {
		name, remote, view string
	}{
		{
			"another forge", "https://gitlab.com/empowill/dolmen.git",
			`{"iid":46,"state":"merged","target_branch":"main","web_url":"https://gitlab.com/empowill/dolmen/-/merge_requests/46"}`,
		},
		{
			"another repository of the forge", "https://github.com/Empowill/other.git",
			// T1's branch is not there: never asked since T109, asked and its answer refused before (W1094).
			`{"number":46,"state":"MERGED","baseRefName":"main","mergeable":"UNKNOWN","url":"https://github.com/Empowill/other/pull/46"}`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := integrating(t)
			in.setAzimaStrategy(t)
			in.remote(t)
			queue := &leadQueue{}
			in.h.NotifyLead(queue.notify)
			forge := &fakeForge{views: map[string]string{}}
			in.mu.Lock()
			in.forge = forge
			in.mu.Unlock()
			open := `{"number":46,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"` + ours + `"}`
			t1, _ := openAzimaRequest(t, in, forge, open)

			// The wish's second project, whose forge holds a request 46 merged long ago.
			other := gitRepo(t)
			in.git(t, other, "remote", "add", "origin", c.remote)
			p, err := in.env.project.Add(t.Context(), connect.NewRequest(&planv1.ProjectServiceAddRequest{Directory: other}))
			if err != nil {
				t.Fatal(err)
			}
			err = in.db.Tx(t.Context(), func(tx *store.Tx) error {
				w, err := store.Get[*planv1.Wish](t.Context(), tx, in.wishID)
				if err != nil {
					return err
				}
				w.ProjectIds = append(w.ProjectIds, p.Msg.GetProject().GetId())
				if err := tx.Journal("test", "projects", w); err != nil {
					return err
				}
				return tx.Put(w)
			})
			if err != nil {
				t.Fatal(err)
			}
			theirs := &fakeForge{views: map[string]string{"46": c.view}}
			forge.mu.Lock()
			forge.views["46"] = open
			forge.elsewhere = map[string]*fakeForge{other: theirs}
			forge.mu.Unlock()
			before := len(leadLines(queue, "T1"))

			in.pass(t, 0)
			in.pass(t, 0)

			got := in.get(t, t1.GetId())
			if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_OPEN || pr.GetUrl() != ours {
				t.Errorf("T1's request = %v, want open at %s", pr, ours)
			}
			if m := got.GetAzima().GetMerged(); m != nil {
				t.Errorf("T1 merged into main = %v, want not", m)
			}
			if got.GetStatus() == planv1.TaskStatus_TASK_STATUS_DONE {
				t.Errorf("T1 is done while its request is open")
			}
			if landed := slices.DeleteFunc(leadLines(queue, "T1")[before:], func(l string) bool {
				return !strings.HasPrefix(l, "landed ") && !strings.Contains(l, "closed without merging")
			}); len(landed) != 0 {
				t.Errorf("lead lines about T1 = %q, want none", landed)
			}
			if calls := theirs.called(); len(calls) != 0 {
				t.Errorf("the other project's forge was asked %q, want never", calls)
			}
			if !slices.Contains(forge.called(), "gh pr view 46 --json number,state,baseRefName,mergeable,url") {
				t.Errorf("T1's request was not read by its number in its project: %v", forge.called())
			}
		})
	}
}

// TestAzimaPRStrayRecordReadAgain replays T109 of wish Dew (27/11/2026): in a wish of two projects, Djinn's PR #48 on
// GitHub, opened as a draft for the azima, open, and dolmen!48 on GitLab, closed in 2023. A request recorded open is
// never read in the other project (W1094); one recorded from the other project before W1094, closed at its address,
// is read again in the azima's own project, by its branch, while a watcher part of it runs for good: the azima's own PR
// #48 is recorded in its place, and the other project's forge is never asked.
func TestAzimaPRStrayRecordReadAgain(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	const ours = "https://github.com/Empowill/Djinn/pull/48"
	for _, c := range []struct {
		name     string
		recorded *planv1.AzimaPr // nil: as Djinn records it, open at ours
		closed   bool            // ours closed without merging since
	}{
		{"recorded open", nil, false},
		{"recorded closed at the other forge's address", &planv1.AzimaPr{
			Url: "https://gitlab.com/empowill/dolmen/-/merge_requests/48", State: planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED,
		}, false},
		{"recorded closed at another repository's of the forge", &planv1.AzimaPr{
			Url: "https://github.com/Empowill/other/pull/48", State: planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED,
		}, false},
		{"recorded closed at another host's repository of the same path", &planv1.AzimaPr{
			Url: "https://github.example.com/Empowill/Djinn/pull/48", State: planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED,
		}, false},
		{"recorded open at the other forge's address", &planv1.AzimaPr{
			Url: "https://gitlab.com/empowill/dolmen/-/merge_requests/48", State: planv1.AzimaPrState_AZIMA_PR_STATE_OPEN,
		}, false},
		{"recorded closed at the other forge's address, ours closed too", &planv1.AzimaPr{
			Url: "https://gitlab.com/empowill/dolmen/-/merge_requests/48", State: planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED,
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := integrating(t)
			in.setAzimaStrategy(t)
			in.remote(t)
			queue := &leadQueue{}
			in.h.NotifyLead(queue.notify)
			forge := &fakeForge{views: map[string]string{}}
			in.mu.Lock()
			in.forge = forge
			in.mu.Unlock()
			err := in.db.Tx(t.Context(), func(tx *store.Tx) error {
				p, err := store.Get[*planv1.Project](t.Context(), tx, in.projectID)
				if err != nil {
					return err
				}
				p.Remote = "git@github.com:Empowill/Djinn.git"
				if err := tx.Journal("test", "remote", p); err != nil {
					return err
				}
				return tx.Put(p)
			})
			if err != nil {
				t.Fatal(err)
			}
			open := `{"number":48,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"` + ours + `"}`
			t1, b1 := openAzimaRequest(t, in, forge, open)
			putTask(t, in.db, &planv1.Task{
				Id: store.NewID(), WishId: in.wishID, ProjectId: in.projectID, Code: "W2", Title: "Babysit PR #48",
				Kind: planv1.TaskKind_TASK_KIND_WATCHER, Provider: planv1.Provider_PROVIDER_WATCH, Restart: true,
				Status: planv1.TaskStatus_TASK_STATUS_RUNNING, PartOf: t1.GetId(), StartTime: timestamppb.New(in.clock()),
			}, "sh .agents/skills/babysit-pr/watch.sh 48")
			if c.recorded != nil {
				stray := in.stored(t, t1.GetId())
				stray.Azima.Pr = c.recorded
				putTaskInDB(t, in.db, stray)
			}

			// The wish's second project, on GitLab, whose merge request 48 was closed long ago.
			other := gitRepo(t)
			in.git(t, other, "remote", "add", "origin", "https://gitlab.com/empowill/dolmen.git")
			p, err := in.env.project.Add(t.Context(), connect.NewRequest(&planv1.ProjectServiceAddRequest{Directory: other}))
			if err != nil {
				t.Fatal(err)
			}
			err = in.db.Tx(t.Context(), func(tx *store.Tx) error {
				w, err := store.Get[*planv1.Wish](t.Context(), tx, in.wishID)
				if err != nil {
					return err
				}
				w.ProjectIds = append(w.ProjectIds, p.Msg.GetProject().GetId())
				if err := tx.Journal("test", "projects", w); err != nil {
					return err
				}
				return tx.Put(w)
			})
			if err != nil {
				t.Fatal(err)
			}
			theirs := &fakeForge{views: map[string]string{
				"48": `{"iid":48,"state":"closed","target_branch":"main","web_url":"https://gitlab.com/empowill/dolmen/-/merge_requests/48"}`,
			}}
			forge.mu.Lock()
			forge.views["48"] = open
			if c.closed {
				open = `{"number":48,"state":"CLOSED","baseRefName":"main","mergeable":"UNKNOWN","url":"` + ours + `"}`
				forge.views["48"], forge.views[b1] = open, open
			}
			forge.elsewhere = map[string]*fakeForge{other: theirs}
			forge.mu.Unlock()
			before := len(leadLines(queue, "T1"))

			in.pass(t, 0)
			in.pass(t, 0)

			got := in.get(t, t1.GetId())
			want := planv1.AzimaPrState_AZIMA_PR_STATE_OPEN
			if c.closed {
				want = planv1.AzimaPrState_AZIMA_PR_STATE_CLOSED
			}
			if pr := got.GetAzima().GetPr(); pr.GetState() != want || pr.GetUrl() != ours {
				t.Errorf("T1's request = %v, want %v at %s", pr, want, ours)
			}
			if got.GetStatus() == planv1.TaskStatus_TASK_STATUS_DONE || got.GetAzima().GetMerged() != nil {
				t.Errorf("T1 = %v, merged %v; want it open, not merged", got.GetStatus(), got.GetAzima().GetMerged())
			}
			if closed := slices.DeleteFunc(leadLines(queue, "T1")[before:], func(l string) bool {
				return !strings.HasPrefix(l, "landed ") && !strings.Contains(l, "closed without merging")
			}); c.closed && !slices.Equal(closed, []string{"move T1: PR #48 closed without merging, the azima stays open"}) ||
				!c.closed && len(closed) != 0 {
				t.Errorf("lead lines about T1 = %q, want ours closed once if closed, else none", closed)
			}
			if calls := theirs.called(); len(calls) != 0 {
				t.Errorf("the other project's forge was asked %q, want never", calls)
			}
			read := slices.ContainsFunc(in.events(t, t1), func(e *planv1.TaskEvent) bool {
				return strings.HasPrefix(e.GetText(), "PR #48 is the request of djinn/T1-one-alpha: "+ours)
			})
			if want := c.recorded != nil && !c.closed; read != want {
				t.Errorf("T1 says its own request was read in place of the recorded one: %v, want %v", read, want)
			}
		})
	}
}

// TestRequestRepoPaths: a request and a Git remote name their repository alike, whatever the remote's form, so that a
// request of another repository of the same forge is told stray without asking it (T109).
func TestRequestRepoPaths(t *testing.T) {
	t.Parallel()
	for remote, want := range map[string]string{
		"https://github.com/Empowill/Djinn.git":          "Empowill/Djinn",
		"git@github.com:Empowill/Djinn.git":              "Empowill/Djinn",
		"ssh://git@gitlab.com:22/empowill/dolmen.git":    "empowill/dolmen",
		"gitlab:empowill/dolmen":                         "empowill/dolmen",
		"https://gitlab.example.com/group/sub/proj.git/": "group/sub/proj",
		"/srv/git/origin.git":                            "",
		`C:\repos\origin.git`:                            "",
		"file:///srv/git/origin.git":                     "",
		"":                                               "",
	} {
		if got := remoteRepoPath(remote); got != want {
			t.Errorf("remoteRepoPath(%q) = %q, want %q", remote, got, want)
		}
	}
	for remote, want := range map[string]string{
		"https://github.com/Empowill/Djinn.git":            "github.com",
		"https://user:token@GitHub.com:443/Empowill/Djinn": "github.com",
		"git@gitlab.company.com:team/app.git":              "gitlab.company.com",
		"ssh://git@gitlab.com:22/empowill/dolmen.git":      "gitlab.com",
		"gitlab:empowill/dolmen":                           "gitlab",
		"file:///srv/git/origin.git":                       "",
		"/srv/git/origin.git":                              "",
	} {
		if got := remoteHost(remote); got != want {
			t.Errorf("remoteHost(%q) = %q, want %q", remote, got, want)
		}
	}
	for url, want := range map[string]string{
		"https://github.com/Empowill/Djinn/pull/48":                     "Empowill/Djinn",
		"https://gitlab.com/empowill/dolmen/-/merge_requests/48":        "empowill/dolmen",
		"https://gitlab.example.com/group/sub/proj/-/merge_requests/3/": "group/sub/proj",
		"https://github.com/Empowill/Djinn/issues/48":                   "",
	} {
		if got := requestRepoPath(url); got != want {
			t.Errorf("requestRepoPath(%q) = %q, want %q", url, got, want)
		}
	}
}

// TestAzimaPRMisjudgedStrayStillFollowed: a request recorded open at its own address, its project's remote naming the
// repository otherwise (renamed since the project was added), is judged stray (W1360's first risk on PR #54). Its
// branch finds none on the forge (glab lists only open ones; merged, its branch deleted), so it is read by its number
// as before T109, and shows merged.
func TestAzimaPRMisjudgedStrayStillFollowed(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	in := integrating(t)
	in.setAzimaStrategy(t)
	in.remote(t)
	forge := &fakeForge{views: map[string]string{}}
	in.mu.Lock()
	in.forge = forge
	in.mu.Unlock()
	const ours = "https://github.com/Empowill/Djinn/pull/48"
	t1, b1 := openAzimaRequest(t, in, forge,
		`{"number":48,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"`+ours+`"}`)
	err := in.db.Tx(t.Context(), func(tx *store.Tx) error {
		p, err := store.Get[*planv1.Project](t.Context(), tx, in.projectID)
		if err != nil {
			return err
		}
		p.Remote = "git@github.com:Empowill/OldDjinn.git"
		if err := tx.Journal("test", "remote", p); err != nil {
			return err
		}
		return tx.Put(p)
	})
	if err != nil {
		t.Fatal(err)
	}
	forge.mu.Lock()
	delete(forge.views, b1)
	forge.views["48"] = `{"number":48,"state":"MERGED","baseRefName":"main","mergeable":"UNKNOWN","url":"` + ours + `"}`
	forge.mu.Unlock()

	in.pass(t, 0)
	in.pass(t, 0)

	got := in.get(t, t1.GetId())
	if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_MERGED || pr.GetUrl() != ours {
		t.Errorf("T1's request = %v, want merged at %s", pr, ours)
	}
	if got.GetAzima().GetMerged() == nil {
		t.Errorf("T1 not marked merged into main")
	}
}

// TestAzimaPROpenedInAnotherProjectFollowed: an azima of the first project whose request was opened in the wish's
// second project, its branch since deleted there, is read by its number in that project, its address that project's
// own, and shows merged (W1360's second risk on PR #54); the first project's forge never reads it.
func TestAzimaPROpenedInAnotherProjectFollowed(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	in := integrating(t)
	in.setAzimaStrategy(t)
	in.remote(t)
	forge := &fakeForge{views: map[string]string{}}
	in.mu.Lock()
	in.forge = forge
	in.mu.Unlock()
	const ours = "https://github.com/Empowill/Djinn/pull/48"
	t1, b1 := openAzimaRequest(t, in, forge,
		`{"number":48,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"`+ours+`"}`)

	other := gitRepo(t)
	in.git(t, other, "remote", "add", "origin", "https://gitlab.com/empowill/dolmen.git")
	p, err := in.env.project.Add(t.Context(), connect.NewRequest(&planv1.ProjectServiceAddRequest{Directory: other}))
	if err != nil {
		t.Fatal(err)
	}
	err = in.db.Tx(t.Context(), func(tx *store.Tx) error {
		w, err := store.Get[*planv1.Wish](t.Context(), tx, in.wishID)
		if err != nil {
			return err
		}
		w.ProjectIds = append(w.ProjectIds, p.Msg.GetProject().GetId())
		if err := tx.Journal("test", "projects", w); err != nil {
			return err
		}
		return tx.Put(w)
	})
	if err != nil {
		t.Fatal(err)
	}
	const theirsURL = "https://gitlab.com/empowill/dolmen/-/merge_requests/7"
	stray := in.stored(t, t1.GetId())
	stray.Azima.Pr = &planv1.AzimaPr{Url: theirsURL, State: planv1.AzimaPrState_AZIMA_PR_STATE_OPEN}
	putTaskInDB(t, in.db, stray)
	theirs := &fakeForge{views: map[string]string{
		"7": `{"iid":7,"state":"merged","target_branch":"main","web_url":"` + theirsURL + `"}`,
	}}
	forge.mu.Lock()
	delete(forge.views, b1)
	forge.elsewhere = map[string]*fakeForge{other: theirs}
	forge.mu.Unlock()

	in.pass(t, 0)
	in.pass(t, 0)

	got := in.get(t, t1.GetId())
	if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_MERGED || pr.GetUrl() != theirsURL {
		t.Errorf("T1's request = %v, want merged at %s", pr, theirsURL)
	}
	if !slices.Contains(theirs.called(), "glab mr view 7 --output json") {
		t.Errorf("the request was not read by its number in its project: %v", theirs.called())
	}
	if slices.ContainsFunc(forge.called(), func(c string) bool { return strings.HasPrefix(c, "gh pr view 7 ") }) {
		t.Errorf("the first project's forge read it by number: %v", forge.called())
	}
}

// TestAzimaPROpenedInRenamedProjectFollowed: as TestAzimaPROpenedInAnotherProjectFollowed, the second project's remote
// naming its repository by an old name (renamed since it was added): no project's address names the request, so the
// second project still reads it by its number, keeps the answer at its very address, and it shows merged (Greptile
// thread r4803323624 on PR #54).
func TestAzimaPROpenedInRenamedProjectFollowed(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	in := integrating(t)
	in.setAzimaStrategy(t)
	in.remote(t)
	forge := &fakeForge{views: map[string]string{}}
	in.mu.Lock()
	in.forge = forge
	in.mu.Unlock()
	const ours = "https://github.com/Empowill/Djinn/pull/48"
	t1, b1 := openAzimaRequest(t, in, forge,
		`{"number":48,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"`+ours+`"}`)

	other := gitRepo(t)
	in.git(t, other, "remote", "add", "origin", "https://gitlab.com/empowill/dolmen-old.git")
	p, err := in.env.project.Add(t.Context(), connect.NewRequest(&planv1.ProjectServiceAddRequest{Directory: other}))
	if err != nil {
		t.Fatal(err)
	}
	err = in.db.Tx(t.Context(), func(tx *store.Tx) error {
		w, err := store.Get[*planv1.Wish](t.Context(), tx, in.wishID)
		if err != nil {
			return err
		}
		w.ProjectIds = append(w.ProjectIds, p.Msg.GetProject().GetId())
		if err := tx.Journal("test", "projects", w); err != nil {
			return err
		}
		return tx.Put(w)
	})
	if err != nil {
		t.Fatal(err)
	}
	const theirsURL = "https://gitlab.com/empowill/dolmen/-/merge_requests/7"
	stray := in.stored(t, t1.GetId())
	stray.Azima.Pr = &planv1.AzimaPr{Url: theirsURL, State: planv1.AzimaPrState_AZIMA_PR_STATE_OPEN}
	putTaskInDB(t, in.db, stray)
	theirs := &fakeForge{views: map[string]string{
		"7": `{"iid":7,"state":"merged","target_branch":"main","web_url":"` + theirsURL + `"}`,
	}}
	forge.mu.Lock()
	delete(forge.views, b1)
	forge.elsewhere = map[string]*fakeForge{other: theirs}
	forge.mu.Unlock()

	in.pass(t, 0)
	in.pass(t, 0)

	got := in.get(t, t1.GetId())
	if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_MERGED || pr.GetUrl() != theirsURL {
		t.Errorf("T1's request = %v, want merged at %s", pr, theirsURL)
	}
	if !slices.Contains(theirs.called(), "glab mr view 7 --output json") {
		t.Errorf("the request was not read by its number in the renamed project: %v", theirs.called())
	}
}
