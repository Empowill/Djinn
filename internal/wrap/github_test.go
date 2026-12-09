package wrap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// mark is what a body ends with once marked.
const mark = "\n\n" + ReplyMark

// TestGitHub: Djinn's gh ends every comment a worker posts on a pull request with the mark, whatever way the worker
// gives its body, and leaves every other command, an edit and a body already marked as they are.
func TestGitHub(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "body.md")
	if err := os.WriteFile(file, []byte("Done in 1a2b3c4: from a file.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const replies = "repos/{owner}/{repo}/pulls/57/comments/4842476061/replies"
	for _, c := range []struct {
		name      string
		args      []string
		stdin     string
		want      []string
		wantInput string
	}{
		// PR #57, 08/12/2026: W1569's answer in a Greptile thread, written without the mark.
		{"answer in a thread", []string{"api", replies, "-f", "body=Done in 1a2b3c4: fixed."},
			"", []string{"api", replies, "-f", "body=Done in 1a2b3c4: fixed." + mark}, ""},
		{"already marked", []string{"api", replies, "-f", "body=Done." + mark},
			"", []string{"api", replies, "-f", "body=Done." + mark}, ""},
		{"trailing new lines", []string{"api", replies, "--raw-field", "body=Done.\n\n"},
			"", []string{"api", replies, "-f", "body=Done." + mark}, ""},
		{"joined field, POST said", []string{"api", "-X", "POST", "/" + replies, "--field=body=Done."},
			"", []string{"api", "-X", "POST", "/" + replies, "-f", "body=Done." + mark}, ""},
		{"body from a file", []string{"api", replies, "-F", "body=@" + file, "--jq", ".html_url"},
			"", []string{"api", replies, "-f", "body=Done in 1a2b3c4: from a file." + mark, "--jq", ".html_url"}, ""},
		{"body from the standard input", []string{"api", replies, "-F", "body=@-"},
			"Done.", []string{"api", replies, "-f", "body=Done." + mark}, ""},
		{"comment on a line", []string{"api", "repos/o/r/pulls/57/comments", "-f", "body=Why?", "-f", "path=a.go", "-F", "line=3"},
			"", []string{"api", "repos/o/r/pulls/57/comments", "-f", "body=Why?" + mark, "-f", "path=a.go", "-F", "line=3"}, ""},
		{"comment of the conversation", []string{"api", "repos/o/r/issues/57/comments", "-f", "body=Pushed."},
			"", []string{"api", "repos/o/r/issues/57/comments", "-f", "body=Pushed." + mark}, ""},
		{"review", []string{"api", "repos/o/r/pulls/57/reviews", "-f", "event=COMMENT", "-f", "body=All answered."},
			"", []string{"api", "repos/o/r/pulls/57/reviews", "-f", "event=COMMENT", "-f", "body=All answered." + mark}, ""},
		{"payload", []string{"api", replies, "--input", "-"},
			`{"body":"Done."}`, []string{"api", replies, "--input", "-"}, `{"body":"Done.` + "\\n\\n" + ReplyMark + `"}`},
		{"edit", []string{"api", "-X", "PATCH", "repos/o/r/pulls/comments/1", "-f", "body=Typo."},
			"", []string{"api", "-X", "PATCH", "repos/o/r/pulls/comments/1", "-f", "body=Typo."}, ""},
		{"not a comment", []string{"api", "repos/o/r/issues", "-f", "body=A bug."},
			"", []string{"api", "repos/o/r/issues", "-f", "body=A bug."}, ""},
		{"a read", []string{"api", "repos/o/r/pulls/57/comments", "--paginate"},
			"", []string{"api", "repos/o/r/pulls/57/comments", "--paginate"}, ""},
		{"graphql variable", []string{"api", "graphql", "-f", "query=mutation($id:ID!,$body:String!){addPullRequestReviewThreadReply(input:{pullRequestReviewThreadId:$id,body:$body}){comment{url}}}", "-f", "id=T1", "-f", "body=Done."},
			"", []string{"api", "graphql", "-f", "query=mutation($id:ID!,$body:String!){addPullRequestReviewThreadReply(input:{pullRequestReviewThreadId:$id,body:$body}){comment{url}}}", "-f", "id=T1", "-f", "body=Done." + mark}, ""},
		{"graphql inline", []string{"api", "graphql", "-f", `query=mutation{addComment(input:{subjectId:"P1",body:"Pushed \"x\"."}){clientMutationId}}`},
			"", []string{"api", "graphql", "-f", `query=mutation{addComment(input:{subjectId:"P1",body:"Pushed \"x\".\n\n` + ReplyMark + `"}){clientMutationId}}`}, ""},
		{"graphql read", []string{"api", "graphql", "-f", "query=query{viewer{login}}", "-f", "body=x"},
			"", []string{"api", "graphql", "-f", "query=query{viewer{login}}", "-f", "body=x"}, ""},
		{"pr comment", []string{"pr", "comment", "57", "--body", "Pushed."},
			"", []string{"pr", "comment", "57", "--body", "Pushed." + mark}, ""},
		{"pr comment body file", []string{"pr", "comment", "57", "-F", file},
			"", []string{"pr", "comment", "57", "--body", "Done in 1a2b3c4: from a file." + mark}, ""},
		{"issue comment joined", []string{"issue", "comment", "57", "--body=Pushed."},
			"", []string{"issue", "comment", "57", "--body", "Pushed." + mark}, ""},
		{"pr review", []string{"pr", "review", "57", "--comment", "-b", "Answered."},
			"", []string{"pr", "review", "57", "--comment", "-b", "Answered." + mark}, ""},
		{"edit last", []string{"pr", "comment", "57", "--edit-last", "--body", "Typo."},
			"", []string{"pr", "comment", "57", "--edit-last", "--body", "Typo."}, ""},
		// PR #66, Greptile: the body read before --edit-last left the real gh an empty standard input.
		{"edit last, piped body", []string{"pr", "comment", "57", "--body-file", "-", "--edit-last"},
			"Correction", []string{"pr", "comment", "57", "--body-file", "-", "--edit-last"}, ""},
		// PR #66, Greptile: the mark went between the first two quotes of a block string.
		{"graphql block string", []string{"api", "graphql", "-f", `query=mutation{addComment(input:{subjectId:"P1",body:"""Done "x".` + "\n" + `"""}){clientMutationId}}`},
			"", []string{"api", "graphql", "-f", `query=mutation{addComment(input:{subjectId:"P1",body:"""Done "x".` + mark + `"""}){clientMutationId}}`}, ""},
		// PR #66, Greptile (cycle 2): a mark at column zero kept the block's shared indentation in the body.
		{"graphql block string indented", []string{"api", "graphql", "-f", "query=mutation{addComment(input:{subjectId:\"P1\",body:\"\"\"\n    Done.\n\n        code\n    \"\"\"}){clientMutationId}}"},
			"", []string{"api", "graphql", "-f", "query=mutation{addComment(input:{subjectId:\"P1\",body:\"\"\"\n    Done.\n\n        code\n\n    " + ReplyMark + "\"\"\"}){clientMutationId}}"}, ""},
		// PR #66, Greptile (cycle 2): a parenthesis or a quote in a comment left the posting field unread, unmarked.
		{"graphql comment", []string{"api", "graphql", "-f", "query=mutation{addComment(input:{subjectId:\"P1\", # body:\"no\" (first thread\nbody:\"Done.\"}){clientMutationId}}"},
			"", []string{"api", "graphql", "-f", "query=mutation{addComment(input:{subjectId:\"P1\", # body:\"no\" (first thread\nbody:\"Done.\\n\\n" + ReplyMark + "\"}){clientMutationId}}"}, ""},
		// PR #66, Greptile: an edit beside a posting field in the same mutation may be the developer's comment.
		{"graphql edit beside", []string{"api", "graphql", "-f", `query=mutation{a:updateIssueComment(input:{id:"C1",body:"Typo addComment(x)."}){clientMutationId} b:addComment(input:{subjectId:"P1",body:"Done."}){clientMutationId}}`},
			"", []string{"api", "graphql", "-f", `query=mutation{a:updateIssueComment(input:{id:"C1",body:"Typo addComment(x)."}){clientMutationId} b:addComment(input:{subjectId:"P1",body:"Done.\n\n` + ReplyMark + `"}){clientMutationId}}`}, ""},
		{"graphql edit variable beside", []string{"api", "graphql", "-f", `query=mutation($body:String!){updateIssueComment(input:{id:"C1",body:$body}){clientMutationId} addComment(input:{subjectId:"P1",body:"Done."}){clientMutationId}}`, "-f", "body=Typo."},
			"", []string{"api", "graphql", "-f", `query=mutation($body:String!){updateIssueComment(input:{id:"C1",body:$body}){clientMutationId} addComment(input:{subjectId:"P1",body:"Done.\n\n` + ReplyMark + `"}){clientMutationId}}`, "-f", "body=Typo."}, ""},
		{"other command", []string{"pr", "view", "57", "--json", "body"},
			"", []string{"pr", "view", "57", "--json", "body"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, input, err := GitHub(c.args, strings.NewReader(c.stdin))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("args:\n%q\nwant:\n%q", got, c.want)
			}
			if string(input) != c.wantInput {
				t.Errorf("input %q, want %q", input, c.wantInput)
			}
		})
	}
	if _, _, err := GitHub([]string{"pr", "comment", "57", "--body-file", filepath.Join(dir, "missing")}, nil); err == nil {
		t.Error("a missing body file: no error")
	}
}

// TestGitHubGraphQLPayload: a GraphQL payload gets the mark in the variables a posting field takes, as its body or as
// its input object, and not in the ones an edit takes.
func TestGitHubGraphQLPayload(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, payload string
		want          map[string]string // variable path: body
	}{
		{"input object",
			`{"query":"mutation($in:AddCommentInput!){addComment(input:$in){clientMutationId}}","variables":{"in":{"body":"Done."},"input":{"body":"x"}}}`,
			map[string]string{"in": "Done." + mark, "input": "x"}},
		{"body variable, edit beside",
			`{"query":"mutation($b:String!,$e:String!){addComment(input:{subjectId:\"P1\",body:$b}){clientMutationId} updateIssueComment(input:{id:\"C1\",body:$e}){clientMutationId}}","variables":{"b":"Done.","e":"Typo."}}`,
			map[string]string{"b": "Done." + mark, "e": "Typo."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, input, err := GitHub([]string{"api", "graphql", "--input", "-"}, strings.NewReader(c.payload))
			if err != nil {
				t.Fatal(err)
			}
			var got struct{ Variables map[string]any }
			if err := json.Unmarshal(input, &got); err != nil {
				t.Fatalf("payload %s: %v", input, err)
			}
			for v, want := range c.want {
				body, _ := got.Variables[v].(string)
				if m, ok := got.Variables[v].(map[string]any); ok {
					body, _ = m["body"].(string)
				}
				if body != want {
					t.Errorf("%s: body %q, want %q", v, body, want)
				}
			}
		})
	}
}

// TestMain_GitHub: Djinn's gh asks no admission, runs the real gh in its place with the body marked, and feeds a
// marked payload to the real gh on its standard input.
//
// Not parallel: it sets PATH and GH_PAYLOAD (t.Setenv), which a parallel test may not.
func TestMain_GitHub(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no wrapper on Windows")
	}
	path := os.Getenv("PATH") // Before mainEnv sets it.
	r, _, _, admitted, found := mainEnv(t, "gh", []string{"pr", "comment", "57", "-b", "Pushed."}, EnvAdmit, "1")
	if r == nil || r.path != filepath.Join(found, "gh") || !slices.Equal(r.args, []string{"gh", "pr", "comment", "57", "-b", "Pushed." + mark}) {
		t.Fatalf("ran %+v", r)
	}
	if len(admitted) != 0 {
		t.Errorf("gh admitted: %q", admitted)
	}

	root, bin, payload := filepath.Join(t.TempDir(), "wrappers"), t.TempDir(), filepath.Join(t.TempDir(), "payload.json")
	in := filepath.Join(t.TempDir(), "in.json")
	if err := os.WriteFile(in, []byte(`{"body":"Done."}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\ncat > \"$GH_PAYLOAD\"\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", Path(root, bin+string(os.PathListSeparator)+path, false))
	t.Setenv("GH_PAYLOAD", payload)
	code := Main(root, "gh", []string{"api", "repos/o/r/pulls/57/comments/1/replies", "--input", in}, os.Stderr, nil,
		func(string, []string, []string) error { t.Error("exec'd: the payload needs a child"); return nil })
	b, _ := os.ReadFile(payload)
	if code != 3 || string(b) != `{"body":"Done.\n\n`+ReplyMark+`"}` {
		t.Errorf("code %d, payload %s", code, b)
	}
}
