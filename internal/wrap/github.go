package wrap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

// ReplyMark ends every comment a worker posts on a pull request: GitHub shows nothing of it, and the babysit watcher
// (.agents/skills/babysit-pr/watch.sh), which reads the comments under the developer's login, Djinn's too, says none
// that holds it. Left to the worker, it was forgotten (PR #57, 08/12/2026: W1569's three answers woke W1571 for
// nothing): Djinn's gh adds it (GitHub).
const ReplyMark = "<!-- djinn:reply -->"

// marked is body ending with ReplyMark on a line of its own, an empty line before it; body as it is when it holds it.
func marked(body string) string {
	if strings.Contains(body, ReplyMark) {
		return body
	}
	return strings.TrimRight(body, " \t\r\n") + "\n\n" + ReplyMark
}

// commentPath matches the REST endpoints that post a comment on a pull request or an issue: a comment of the
// conversation (issues/<n>/comments), a comment on a line (pulls/<n>/comments), an answer in its thread
// (pulls/<n>/comments/<id>/replies), a review (pulls/<n>/reviews) and its submission (reviews/<id>/events).
var commentPath = regexp.MustCompile(`(?:^|/)(?:pulls|issues)/[^/]+/(?:comments(?:/[^/]+/replies)?|reviews(?:/[^/]+/events)?)/?$`)

// commentMutation matches a GraphQL mutation that posts a comment's body on a pull request or an issue.
var commentMutation = regexp.MustCompile(`\b(?:addPullRequestReviewThreadReply|addPullRequestReviewComment|addPullRequestReviewThread|addPullRequestReview|submitPullRequestReview|addComment)\b`)

// posting are the GraphQL fields commentMutation names: the arguments of one of them are the only ones marked.
var posting = map[string]bool{
	"addPullRequestReviewThreadReply": true, "addPullRequestReviewComment": true, "addPullRequestReviewThread": true,
	"addPullRequestReview": true, "submitPullRequestReview": true, "addComment": true,
}

// GitHub rewrites the arguments of gh (args, the command name left out) so that a comment it posts on a pull request
// ends with ReplyMark, whatever the worker wrote: gh pr comment, gh issue comment and gh pr review with a body
// (--body, or --body-file, read and passed as --body), and gh api posting a body to a comment's endpoint (commentPath:
// -f, -F, --raw-field or --field body=, a file after @ read and passed as text) or a GraphQL mutation that posts one
// (commentMutation: a body variable, or a body written in the query, a field's that posts: an edit in the same mutation
// is not marked). An edit (PATCH, --edit-last) is left as it is:
// it may be the developer's own comment. A JSON payload (--input) gets the mark in its body, or in its GraphQL
// variables' and query's; it comes back as input, the standard input to run gh with, its --input then reading it.
// stdin is the worker's standard input, read for a file named -.
func GitHub(args []string, stdin io.Reader) (out []string, input []byte, err error) {
	if len(args) < 2 {
		return args, nil, nil
	}
	read := func(name string) (string, error) {
		var b []byte
		var err error
		if name == "-" {
			b, err = io.ReadAll(stdin)
		} else {
			b, err = os.ReadFile(name)
		}
		if err != nil {
			return "", fmt.Errorf("gh: read the body: %w", err)
		}
		return string(b), nil
	}
	switch {
	case args[0] == "api":
		return api(args, read)
	case args[0]+" "+args[1] == "pr comment", args[0]+" "+args[1] == "issue comment", args[0]+" "+args[1] == "pr review":
		return discussion(args, read)
	}
	return args, nil, nil
}

// discussion rewrites gh pr comment, gh issue comment or gh pr review so that its body ends with the mark.
func discussion(args []string, read func(string) (string, error)) ([]string, []byte, error) {
	// An edit is seen before any body is read: a body file - read would leave the real gh an empty standard input.
	if slices.Contains(args, "--edit-last") || slices.Contains(args, "--delete-last") {
		return args, nil, nil
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, joined := strings.Cut(a, "=")
		switch {
		case (a == "-b" || a == "--body") && i+1 < len(args):
			out = append(out, a, marked(args[i+1]))
			i++
		case joined && name == "--body":
			out = append(out, "--body", marked(value))
		case (a == "-F" || a == "--body-file") && i+1 < len(args):
			body, err := read(args[i+1])
			if err != nil {
				return nil, nil, err
			}
			out = append(out, "--body", marked(body))
			i++
		case joined && name == "--body-file":
			body, err := read(value)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, "--body", marked(body))
		default:
			out = append(out, a)
		}
	}
	return out, nil, nil
}

// apiValued are the flags of gh api that take a value, as their own argument when not joined by =.
var apiValued = map[string]bool{
	"-X": true, "--method": true, "-H": true, "--header": true, "-f": true, "--raw-field": true, "-F": true,
	"--field": true, "--input": true, "-q": true, "--jq": true, "-t": true, "--template": true, "--hostname": true,
	"--cache": true, "-p": true, "--preview": true,
}

// api rewrites gh api so that a comment's body it posts ends with the mark.
func api(args []string, read func(string) (string, error)) ([]string, []byte, error) {
	// A first pass reads the endpoint, the method and the query.
	endpoint, method, query, inputAt := "", "", "", -1
	for i := 1; i < len(args); i++ {
		a := args[i]
		name, value, joined := strings.Cut(a, "=")
		if !strings.HasPrefix(a, "-") || a == "-" {
			if endpoint == "" {
				endpoint = a
			}
			continue
		}
		if !joined || !strings.HasPrefix(a, "--") {
			name = a
			if !apiValued[a] || i+1 >= len(args) {
				continue
			}
			i++
			value = args[i]
		}
		switch name {
		case "-X", "--method":
			method = strings.ToUpper(value)
		case "--input":
			inputAt = i
		case "-f", "--raw-field", "-F", "--field":
			if k, v, _ := strings.Cut(value, "="); k == "query" {
				query = v
			}
		}
	}
	if method != "" && method != "POST" {
		return args, nil, nil
	}
	endpoint, _, _ = strings.Cut(endpoint, "?")
	graphql := endpoint == "graphql"
	if graphql {
		if !commentMutation.MatchString(query) && inputAt < 0 {
			return args, nil, nil
		}
	} else if !commentPath.MatchString(endpoint) {
		return args, nil, nil
	}
	out := make([]string, 0, len(args))
	var input []byte
	for i := 0; i < len(args); i++ {
		a := args[i]
		if i == 0 || !strings.HasPrefix(a, "-") || a == "-" {
			out = append(out, a)
			continue
		}
		name, value, joined := strings.Cut(a, "=")
		if !joined || !strings.HasPrefix(a, "--") {
			name, joined = a, false
			if !apiValued[a] || i+1 >= len(args) {
				out = append(out, a)
				continue
			}
			value = args[i+1]
		}
		next := func() {
			if !joined {
				i++
			}
		}
		switch name {
		case "-f", "--raw-field", "-F", "--field":
			k, v, ok := strings.Cut(value, "=")
			switch {
			case ok && k == "body" && (!graphql || postedVars(query).body["body"]):
				if (name == "-F" || name == "--field") && strings.HasPrefix(v, "@") {
					body, err := read(v[1:])
					if err != nil {
						return nil, nil, err
					}
					v = body
				}
				out = append(out, "-f", "body="+marked(v))
			case ok && k == "query" && graphql:
				out = append(out, "-f", "query="+markQuery(v))
			default:
				out = append(out, name, value)
			}
			next()
		case "--input":
			payload, err := read(value)
			if err != nil {
				return nil, nil, err
			}
			input = markPayload([]byte(payload), graphql)
			out = append(out, "--input", "-")
			next()
		default:
			if joined {
				out = append(out, a)
			} else {
				out = append(out, a, value)
				i++
			}
		}
	}
	return out, input, nil
}

// markQuery adds the mark to each body written in the arguments of a field that posts a comment (posting), as a
// string or a block string; the bodies of other fields (an edit of the developer's comment in the same mutation) and
// a query that does not read are left as they are.
func markQuery(query string) string {
	var b strings.Builder
	at := 0
	for _, r := range postings(query) {
		walk(query, r[0], r[1], func(name string, value, end int) {
			if name != "body" || query[value] != '"' {
				return
			}
			content, stop, _, block, ok := gqlString(query, value)
			if !ok || strings.Contains(query[content:stop], ReplyMark) {
				return
			}
			cut, mark := strings.TrimRight(query[content:stop], " "), `\n\n`+ReplyMark
			if block {
				cut, mark = strings.TrimRight(query[content:stop], " \t\r\n"), "\n\n"+blockIndent(query[content:stop])+ReplyMark
			}
			b.WriteString(query[at:content])
			b.WriteString(cut)
			b.WriteString(mark)
			at = stop
		})
	}
	b.WriteString(query[at:])
	return b.String()
}

// posted are the variables the posting fields of a GraphQL query take: as a body (body: $v), and any (input: $v).
type posted struct{ body, any map[string]bool }

// postedVars reads the variables the posting fields of query take.
func postedVars(query string) posted {
	p := posted{map[string]bool{}, map[string]bool{}}
	for _, r := range postings(query) {
		walk(query, r[0], r[1], func(name string, value, end int) {
			if query[value] != '$' {
				return
			}
			v := query[value+1 : end]
			p.any[v] = true
			if name == "body" {
				p.body[v] = true
			}
		})
	}
	return p
}

// postings are the argument lists, from their ( to their ), of the posting fields of a GraphQL query; none when the
// query does not read (a string or a parenthesis left open).
func postings(q string) [][2]int {
	var out [][2]int
	for i := 0; i < len(q); {
		switch c := q[i]; {
		case c == '"':
			_, _, end, _, ok := gqlString(q, i)
			if !ok {
				return nil
			}
			i = end
		case c == '#':
			i = skipSpace(q, i)
		case isNameStart(c):
			j := nameEnd(q, i)
			name := q[i:j]
			i = skipSpace(q, j)
			if !posting[name] || i >= len(q) || q[i] != '(' {
				continue
			}
			end, ok := closeParen(q, i)
			if !ok {
				return nil
			}
			out = append(out, [2]int{i, end})
			i = end
		default:
			i++
		}
	}
	return out
}

// walk calls f for each argument name: value in q[from:to], at any depth, strings and comments skipped: value is
// where the value starts, end where a variable's name or a string ends.
func walk(q string, from, to int, f func(name string, value, end int)) {
	for i := from; i < to; {
		switch c := q[i]; {
		case c == '"':
			_, _, end, _, ok := gqlString(q, i)
			if !ok {
				return
			}
			i = end
		case c == '#':
			i = skipSpace(q, i)
		case isNameStart(c):
			j := nameEnd(q, i)
			name := q[i:j]
			i = skipSpace(q, j)
			if i >= to || q[i] != ':' {
				continue
			}
			v := skipSpace(q, i+1)
			if v >= to {
				return
			}
			switch q[v] {
			case '$':
				f(name, v, nameEnd(q, v+1))
			case '"':
				if _, _, end, _, ok := gqlString(q, v); ok {
					f(name, v, end)
				}
			}
			i = v
		default:
			i++
		}
	}
}

// gqlString reads the GraphQL string at q[i], a quote: where its content starts and stops, where the string ends,
// whether it is a block string (between triple quotes); ok false when it is not closed.
func gqlString(q string, i int) (content, stop, end int, block, ok bool) {
	if strings.HasPrefix(q[i:], `"""`) {
		for j := i + 3; j+3 <= len(q); j++ {
			switch {
			case strings.HasPrefix(q[j:], `\"""`):
				j += 3
			case strings.HasPrefix(q[j:], `"""`):
				return i + 3, j, j + 3, true, true
			}
		}
		return 0, 0, 0, false, false
	}
	for j := i + 1; j < len(q); j++ {
		switch q[j] {
		case '\\':
			j++
		case '"':
			return i + 1, j, j + 1, false, true
		}
	}
	return 0, 0, 0, false, false
}

// closeParen is where the parenthesis opened at q[i] closes, strings and comments skipped.
func closeParen(q string, i int) (int, bool) {
	depth := 0
	for i < len(q) {
		switch q[i] {
		case '"':
			_, _, end, _, ok := gqlString(q, i)
			if !ok {
				return 0, false
			}
			i = end
			continue
		case '#':
			i = skipSpace(q, i)
			continue
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1, true
			}
		}
		i++
	}
	return 0, false
}

func isNameStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func nameEnd(q string, i int) int {
	for i < len(q) && (isNameStart(q[i]) || q[i] >= '0' && q[i] <= '9') {
		i++
	}
	return i
}

// skipSpace skips what GraphQL ignores between two tokens: white space, commas and comments (# to the end of the line).
func skipSpace(q string, i int) int {
	for i < len(q) {
		switch q[i] {
		case ' ', '\t', '\r', '\n', ',':
			i++
		case '#':
			for i < len(q) && q[i] != '\n' && q[i] != '\r' {
				i++
			}
		default:
			return i
		}
	}
	return i
}

// blockIndent is the indentation GraphQL removes from the lines of a block string after the first: the shortest of
// those not blank, as written. The mark's line takes it, so that adding the mark does not keep the body indented.
func blockIndent(raw string) string {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(raw), "\n")
	indent, found := "", false
	for _, l := range lines[1:] {
		rest := strings.TrimLeft(l, " \t")
		if rest == "" {
			continue
		}
		if p := l[:len(l)-len(rest)]; !found || len(p) < len(indent) {
			indent, found = p, true
		}
	}
	return indent
}

// markPayload adds the mark to a JSON payload: its body for a REST endpoint; for GraphQL, each body written in the
// arguments of a field that posts a comment, and each variable such a field takes as its body or as an input
// object's. A payload that does not read is left as it is.
func markPayload(payload []byte, graphql bool) []byte {
	var m map[string]any
	if json.Unmarshal(payload, &m) != nil {
		return payload
	}
	if graphql {
		query, _ := m["query"].(string)
		if !commentMutation.MatchString(query) {
			return payload
		}
		m["query"] = markQuery(query)
		if vars, ok := m["variables"].(map[string]any); ok {
			p := postedVars(query)
			for v, value := range vars {
				switch value := value.(type) {
				case string:
					if p.body[v] {
						vars[v] = marked(value)
					}
				case map[string]any:
					// A mutation's input object: addComment(input: $in), {"in": {"body": ...}}.
					if p.any[v] {
						markBody(value)
					}
				}
			}
		}
	} else if !markBody(m) {
		return payload
	}
	// The mark kept as it is written, not escaped as HTML: it is what the watcher looks for.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(m) != nil {
		return payload
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// markBody adds the mark to m's body, when it is a string; it says whether it was one.
func markBody(m map[string]any) bool {
	body, ok := m["body"].(string)
	if ok {
		m["body"] = marked(body)
	}
	return ok
}
