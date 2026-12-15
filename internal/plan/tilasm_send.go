package plan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/store"
)

// The send of a tilasm's comments (L08, step 6, decision Q29): every draft at once, with a comment on the whole tilasm
// written above the buttons, and the developer's choice, launch or iterate. A launch answers the open question that
// links the tilasm with the option its recommendation names: without a comment as its approval does, with comments by
// an answer whose note cites the send, its plan launched with them (W13, tilasm_answer.go). An iterate send on a
// tilasm that a mockup option of the open question linking it iterates on (W268), or a launch whose option is that
// one, records that question's iteration round instead: the mockup task reads the comments, as when the developer
// answers that option. Any other send is one lead event. A tilasm held takes no send.

func (t *Tilasms) SendComments(
	ctx context.Context, req *connect.Request[planv1.TilasmServiceSendCommentsRequest],
) (*connect.Response[planv1.TilasmServiceSendCommentsResponse], error) {
	m := req.Msg
	res := &planv1.TilasmServiceSendCommentsResponse{}
	var answered, iterating *planv1.Question
	var iteration *planv1.Round
	var then func(context.Context)
	queued := false
	err := write(ctx, t.Store, req.Spec(), m, func(tx *store.Tx) error {
		tilasm, err := store.Get[*planv1.Tilasm](ctx, tx, m.GetTilasmId())
		if err != nil {
			return err
		}
		holds, err := tilasmHolds(ctx, tx, tilasm.GetWishId(), []*planv1.Tilasm{tilasm})
		if err != nil {
			return err
		}
		if h := holds[tilasm.GetId()]; h != nil {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New(HoldText(tilasm, h)))
		}
		all, err := store.List[*planv1.TilasmComment](ctx, tx, store.Where{"tilasm_id": tilasm.GetId()})
		if err != nil {
			return err
		}
		now := timestamppb.Now()
		var drafts []*planv1.TilasmComment
		for _, c := range all {
			if c.GetState() == planv1.CommentState_COMMENT_STATE_DRAFT {
				drafts = append(drafts, c)
			}
		}
		slices.SortFunc(drafts, func(a, b *planv1.TilasmComment) int { return strings.Compare(a.GetId(), b.GetId()) })
		if text := strings.TrimSpace(m.GetText()); text != "" {
			whole := &planv1.TilasmComment{
				Id: store.NewID(), TilasmId: tilasm.GetId(), WishId: tilasm.GetWishId(), Text: text,
				Version: latestVersion(tilasm), State: planv1.CommentState_COMMENT_STATE_DRAFT, CreateTime: now, UpdateTime: now,
			}
			if whole.Code, err = nextCommentCode(ctx, tx, tilasm); err != nil {
				return err
			}
			drafts = append(drafts, whole)
		}
		if len(drafts) == 0 && m.GetChoice() == planv1.SendChoice_SEND_CHOICE_ITERATE {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(
				"%s has no comment to iterate on: say what to change", tilasm.GetCode()))
		}
		question, err := linkingQuestion(ctx, tx, tilasm)
		if err != nil {
			return err
		}
		send := &planv1.TilasmSend{
			Id: store.NewID(), TilasmId: tilasm.GetId(), WishId: tilasm.GetWishId(), Choice: m.GetChoice(),
			QuestionId: question.GetId(), CreateTime: now,
		}
		if send.Number, err = nextSend(ctx, tx, tilasm, all); err != nil {
			return err
		}
		for _, c := range drafts {
			c.State, c.Send, c.SendTime = planv1.CommentState_COMMENT_STATE_SENT, send.GetNumber(), now
			if err := tx.Put(c); err != nil {
				return err
			}
		}
		if err := tx.Put(send); err != nil {
			return err
		}
		res.Send, res.Comments = send, drafts
		if len(drafts) == 0 && question != nil {
			// No comment: launch is the developer's yes to the question, as a click on its recommendation.
			if t.Marks == nil {
				return connect.NewError(connect.CodeUnimplemented, errors.New("this server answers no question"))
			}
			mark := &planv1.Mark{Kind: planv1.MarkKind_MARK_KIND_APPROVED, Actor: CallerActor(ctx), CreateTime: now}
			if then, err = t.Marks.approve(ctx, tx, question, mark); err != nil {
				return err
			}
			question.Marks = setMark(question.GetMarks(), mark, false)
			answered, res.Answered = question, question.GetCode()
			return tx.Put(question)
		}
		rec, recommended := Recommended(question)
		launch := m.GetChoice() == planv1.SendChoice_SEND_CHOICE_LAUNCH
		if p := MockupOption(question, tilasm.GetId()); p != nil && t.Questions != nil &&
			(!launch || recommended && rec == p.GetOption()) {
			// Iterate, or Launch on the option that iterates: an iteration round that reads the send (W268, W13).
			if launch {
				send.Choice = planv1.SendChoice_SEND_CHOICE_ITERATE
				if err := tx.Put(send); err != nil {
					return err
				}
			}
			if iteration, err = iterationRound(ctx, tx, question, p, "", send.GetNumber()); err != nil {
				return err
			}
			iteration.TilasmId, iteration.Version = tilasm.GetId(), latestVersion(tilasm)
			question.Rounds = append(question.Rounds, iteration)
			iterating, res.Iterated = question, question.GetCode()
			return tx.Put(question)
		}
		if question != nil && launch && recommended && t.Marks != nil {
			// Launch with comments answers the question with the option Launch names, its note citing the send (W13):
			// its plan launches with them, the lead has nothing to tie by hand.
			question.Answer = &planv1.Answer{Choice: rec, Note: SendNote(tilasm, send, drafts), CreateTime: now,
				Actor: planv1.Closer_CLOSER_DEVELOPER, SendId: send.GetId()}
			if err := sendWithAnswer(ctx, tx, question); err != nil {
				return err
			}
			if then, err = settled(ctx, t.Marks.Settle, tx, question); err != nil {
				return err
			}
			answered, res.Answered = question, question.GetCode()
			return tx.Put(question)
		}
		queued = true
		return tx.Put(&planv1.LeadEvent{
			Id: store.NewID(), CreateTime: now, Kind: planv1.LeadEventKind_LEAD_EVENT_KIND_COMMENTS,
			WishId: tilasm.GetWishId(), Code: tilasm.GetCode(), Text: SendLine(tilasm, send, drafts, question),
		})
	})
	if err != nil {
		return nil, err
	}
	if answered != nil {
		t.Marks.approved(ctx, answered, then)
	}
	if iterating != nil {
		res.Iterate = t.Questions.iterated(ctx, iterating, iteration)
	}
	if queued && t.Wake != nil {
		t.Wake()
	}
	return connect.NewResponse(res), nil
}

// nextSend is the number of a tilasm's next send: past those it made, and those its comments carry.
func nextSend(ctx context.Context, r store.Reader, tilasm *planv1.Tilasm, comments []*planv1.TilasmComment) (int32, error) {
	sends, err := store.List[*planv1.TilasmSend](ctx, r, store.Where{"tilasm_id": tilasm.GetId()})
	if err != nil {
		return 0, err
	}
	last := int32(0)
	for _, s := range sends {
		last = max(last, s.GetNumber())
	}
	for _, c := range comments {
		last = max(last, c.GetSend())
	}
	return last + 1, nil
}

// SendLine is what a send tells the lead, in a line a digest keeps whole: the version read, how many comments on
// what, the developer's choice, and the command that reads them, which names the wish: a code is in several. question
// is the open question that links the tilasm, or nil.
func SendLine(tilasm *planv1.Tilasm, send *planv1.TilasmSend, comments []*planv1.TilasmComment, question *planv1.Question) string {
	code := tilasm.GetCode()
	head := fmt.Sprintf("Djinn: %s v%d, ", code, latestVersion(tilasm))
	if len(comments) == 0 {
		return head + "launch its work: no comment, and no open question links it (djinn tilasm get " + code + " --wish " +
			tilasm.GetWishId() + ")."
	}
	var choice string
	switch {
	case send.GetChoice() == planv1.SendChoice_SEND_CHOICE_ITERATE:
		choice = "iterate: its next version with them"
	case question != nil:
		choice = "launch " + question.GetCode() + " with them"
	default:
		choice = "launch its work with them, no open question links it"
	}
	read := fmt.Sprintf(": djinn tilasm comments %s --wish %s --send %d", code, tilasm.GetWishId(), send.GetNumber())
	count := fmt.Sprintf("%d comments", len(comments))
	if len(comments) == 1 {
		count = "1 comment"
	}
	line := head + count + " (" + commentKinds(comments) + "), " + choice + read
	if utf8.RuneCountInString(strings.TrimPrefix(line, "Djinn: "+code+" ")) > digestLineMax {
		line = head + count + ", " + choice + read // What they are on waits in the command.
	}
	return line
}

// commentKinds says what comments are on: 1 general, 3 on passages, 1 on an element.
func commentKinds(comments []*planv1.TilasmComment) string {
	var whole, passages, elements int
	for _, c := range comments {
		a := c.GetAnchor()
		switch {
		case a.GetExact() != "":
			passages++
		case a.GetElementId() != "" || a.GetPath() != "" || a.GetFingerprint() != "":
			elements++
		default:
			whole++
		}
	}
	var parts []string
	if whole > 0 {
		parts = append(parts, fmt.Sprintf("%d general", whole))
	}
	if passages == 1 {
		parts = append(parts, "1 on a passage")
	} else if passages > 1 {
		parts = append(parts, fmt.Sprintf("%d on passages", passages))
	}
	if elements == 1 {
		parts = append(parts, "1 on an element")
	} else if elements > 1 {
		parts = append(parts, fmt.Sprintf("%d on elements", elements))
	}
	return strings.Join(parts, ", ")
}

// linkingQuestion is the open question of the tilasm's wish that links it, the latest asked; nil when none does.
func linkingQuestion(ctx context.Context, r store.Reader, tilasm *planv1.Tilasm) (*planv1.Question, error) {
	questions, err := store.List[*planv1.Question](ctx, r, store.Where{"wish_id": tilasm.GetWishId()})
	if err != nil {
		return nil, err
	}
	open, _ := linkingQuestions(questions)
	return open[strings.ToLower(tilasm.GetId())], nil
}

// linkingQuestions are the open questions among questions, then the answered ones, by the tilasms they link, in lower
// case: the latest asked when several link one. One walk for every tilasm: the questions times the tilasms is out of
// reach in a large wish (W1971).
func linkingQuestions(questions []*planv1.Question) (open, answered map[string]*planv1.Question) {
	open, answered = map[string]*planv1.Question{}, map[string]*planv1.Question{}
	for _, q := range questions {
		in := open
		if q.GetAnswer() != nil {
			in = answered
		} else if !openQuestion(q) {
			continue
		}
		for _, text := range append([]string{q.GetText(), q.GetContext(), q.GetRecommendation()}, q.GetOptions()...) {
			for _, id := range linkedTilasms(text) {
				if was := in[id]; was == nil || q.GetId() > was.GetId() {
					in[id] = q
				}
			}
		}
	}
	return open, answered
}

// linkedTilasms are the identifiers of the tilasms text links by their djinn:// links, in lower case.
func linkedTilasms(text string) []string {
	if !strings.Contains(text, "://") {
		return nil // Most texts: not worth a copy in lower case.
	}
	var ids []string
	for _, after := range strings.Split(strings.ToLower(text), TilasmLink(""))[1:] {
		if len(after) >= uuidLen {
			ids = append(ids, after[:uuidLen])
		}
	}
	return ids
}

// uuidLen is the length of an identifier, a UUID.
const uuidLen = 36

// tilasmSends are what an iterate or a launch send on each tilasm of the wish wishID does now, from its open
// question; a tilasm that no open question links is not in it.
func tilasmSends(ctx context.Context, r store.Reader, wishID string, tilasms []*planv1.Tilasm) ([]*planv1.TilasmSends, error) {
	if len(tilasms) == 0 {
		return nil, nil
	}
	questions, err := store.List[*planv1.Question](ctx, r, store.Where{"wish_id": wishID})
	if err != nil {
		return nil, err
	}
	var out []*planv1.TilasmSends
	open, _ := linkingQuestions(questions)
	for _, tilasm := range tilasms {
		if s := tilasmSend(tilasm, open[strings.ToLower(tilasm.GetId())]); s != nil {
			out = append(out, s)
		}
	}
	return out, nil
}

// tilasmSend is what an iterate or a launch send on tilasm does now, from q, the open question that links it; nil
// without one.
func tilasmSend(tilasm *planv1.Tilasm, q *planv1.Question) *planv1.TilasmSends {
	if q == nil {
		return nil
	}
	s := &planv1.TilasmSends{TilasmId: tilasm.GetId(), Question: q.GetCode()}
	if p := MockupOption(q, tilasm.GetId()); p != nil {
		s.IterateOption = choiceLetter(p.GetOption())
		s.Round = int32(Tour(q))
		s.Rounds = int32(MockupRounds(p))
	}
	if rec, ok := Recommended(q); ok {
		s.LaunchOption = choiceLetter(rec)
		if p := planOf(q, rec); p != nil {
			s.LaunchTitle = p.GetTitle()
			if len(p.GetAfter()) == 0 && len(p.GetBlocks()) == 0 {
				switch p.GetKind() {
				case planv1.TaskKind_TASK_KIND_MOCKUP:
					if Iterates(q, rec) != nil {
						s.LaunchKind = "mockup"
					}
				case planv1.TaskKind_TASK_KIND_INVESTIGATION:
					s.LaunchKind = "investigation"
				default:
					s.LaunchKind = "work"
				}
			}
		}
	}
	return s
}

// openQuestion tells a question that waits for an answer: neither answered nor withdrawn.
func openQuestion(q *planv1.Question) bool { return q.GetAnswer() == nil && q.GetWithdrawal() == nil }

// questionLinksTilasm tells whether q links any tilasm.
func questionLinksTilasm(q *planv1.Question) bool {
	for _, s := range append([]string{q.GetText(), q.GetContext(), q.GetRecommendation()}, q.GetOptions()...) {
		if strings.Contains(strings.ToLower(s), "djinn://tilasm/") {
			return true
		}
	}
	return false
}

// holdingStatus are the statuses of a task that runs or is planned: it holds the tilasms it works on.
var holdingStatus = []planv1.TaskStatus{
	planv1.TaskStatus_TASK_STATUS_PENDING, planv1.TaskStatus_TASK_STATUS_RUNNING, planv1.TaskStatus_TASK_STATUS_WAITING,
	planv1.TaskStatus_TASK_STATUS_PAUSED, planv1.TaskStatus_TASK_STATUS_RESUMING, planv1.TaskStatus_TASK_STATUS_INTERRUPTED,
}

// tilasmPut finds the tilasms a task's words put again: --code L01.
var tilasmPut = regexp.MustCompile(`(?i)--code[ =](L[0-9]+)\b`)

// tilasmGiven finds the link of each tilasm a task is given, as TilasmContext writes it.
var tilasmGiven = regexp.MustCompile(`(?i)- link: djinn://tilasm/([0-9a-f-]{36})\n`)

// tilasmTasks are the codes of the first tasks among tasks, a wish's that run or are planned, that work on each
// tilasm, as their prompts name it: puts by the tilasm's code when the lead's words put its next version (--code L01),
// works by its identifier, in lower case, when the task is given it (--tilasm L01, its link). The text of the tilasms
// given, which may quote other codes, is not looked at, only their links.
func tilasmTasks(tasks []*planv1.Task) (puts, works map[string]string) {
	puts, works = map[string]string{}, map[string]string{}
	first := func(in map[string]string, key string, task *planv1.Task) {
		if _, ok := in[key]; !ok {
			in[key] = task.GetCode()
		}
	}
	for _, task := range tasks {
		words, given, _ := strings.Cut(task.GetPrompt(), "\n"+tilasmContextHead)
		for _, m := range tilasmPut.FindAllStringSubmatch(words, -1) {
			first(puts, strings.ToUpper(m[1]), task)
		}
		for _, id := range linkedTilasms(words) {
			first(works, id, task)
		}
		for _, m := range tilasmGiven.FindAllStringSubmatch(given, -1) {
			first(works, strings.ToLower(m[1]), task)
		}
	}
	return puts, works
}

// tilasmHolds are why the tilasms of the wish wishID take no send for now, by identifier; a tilasm free is not in it.
// In this order: a task that puts its next version, or one given it, runs or is planned; its work was launched, by a
// send or by answering the question that links it; a send waits for the Djinn to read it.
func tilasmHolds(ctx context.Context, r store.Reader, wishID string, tilasms []*planv1.Tilasm) (map[string]*planv1.TilasmHold, error) {
	out := map[string]*planv1.TilasmHold{}
	if len(tilasms) == 0 {
		return out, nil
	}
	where := store.Where{"wish_id": wishID}
	tasks, err := store.List[*planv1.Task](ctx, r, where)
	if err != nil {
		return nil, err
	}
	tasks = slices.DeleteFunc(tasks, func(task *planv1.Task) bool {
		switch Kind(task) {
		case planv1.TaskKind_TASK_KIND_AZIMA, planv1.TaskKind_TASK_KIND_IFRIT, planv1.TaskKind_TASK_KIND_INVESTIGATION:
			return true
		}
		return !slices.Contains(holdingStatus, task.GetStatus())
	})
	slices.SortFunc(tasks, func(a, b *planv1.Task) int { return CompareCodes(a.GetCode(), b.GetCode()) })
	questions, err := store.List[*planv1.Question](ctx, r, where)
	if err != nil {
		return nil, err
	}
	sends, err := store.List[*planv1.TilasmSend](ctx, r, where)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(sends, func(a, b *planv1.TilasmSend) int { return cmp.Compare(a.GetNumber(), b.GetNumber()) })
	waiting, err := waitingEvents(ctx, r)
	if err != nil {
		return nil, err
	}
	uses := useTilasms(tasks, questions, sends, waiting)
	for _, tilasm := range tilasms {
		if h := uses.hold(tilasm); h != nil {
			h.TilasmId = tilasm.GetId()
			out[tilasm.GetId()] = h
		}
	}
	return out, nil
}

// tilasmUses is what a wish does with its tilasms, read once for all of them: each map by a tilasm's identifier, in
// lower case, unless it says otherwise.
type tilasmUses struct {
	puts, works map[string]string // the codes of the tasks on it (tilasmTasks), puts by the tilasm's code
	iterates    map[string]string // the code of the mockup task an open question's round iterates on it with
	open        map[string]*planv1.Question
	answered    map[string]*planv1.Question
	questions   map[string]string             // the questions' codes, by identifier
	launches    map[string]*planv1.TilasmSend // the first send that launched its work
	last        map[string]int32              // the number of its last send
	unread      map[string]bool               // by its code: a comments event waits for the Djinn
}

// useTilasms reads the uses of a wish's tilasms from its tasks that run or are planned, by code, its questions, its
// sends by number, and the lead's events waiting.
func useTilasms(
	tasks []*planv1.Task, questions []*planv1.Question, sends []*planv1.TilasmSend, waiting []*planv1.LeadEvent,
) *tilasmUses {
	u := &tilasmUses{
		iterates: map[string]string{}, questions: map[string]string{}, launches: map[string]*planv1.TilasmSend{},
		last: map[string]int32{}, unread: map[string]bool{},
	}
	u.puts, u.works = tilasmTasks(tasks)
	u.open, u.answered = linkingQuestions(questions)
	codes := map[string]string{}
	for _, task := range tasks {
		codes[task.GetId()] = task.GetCode()
	}
	for _, q := range questions {
		u.questions[q.GetId()] = q.GetCode()
		if r := Iterating(q); r != nil {
			id := strings.ToLower(r.GetTilasmId())
			if code, ok := codes[r.GetTaskId()]; ok && u.iterates[id] == "" {
				u.iterates[id] = code
			}
		}
	}
	for _, s := range sends {
		id := strings.ToLower(s.GetTilasmId())
		u.last[id] = s.GetNumber()
		if s.GetChoice() == planv1.SendChoice_SEND_CHOICE_LAUNCH && u.launches[id] == nil {
			u.launches[id] = s
		}
	}
	for _, e := range waiting {
		if e.GetKind() == planv1.LeadEventKind_LEAD_EVENT_KIND_COMMENTS {
			u.unread[e.GetWishId()+" "+e.GetCode()] = true
		}
	}
	return u
}

// hold is why tilasm takes no send for now; nil when it takes one.
func (u *tilasmUses) hold(tilasm *planv1.Tilasm) *planv1.TilasmHold {
	id := strings.ToLower(tilasm.GetId())
	if code, ok := u.puts[strings.ToUpper(tilasm.GetCode())]; ok {
		return &planv1.TilasmHold{Reason: planv1.TilasmHoldReason_TILASM_HOLD_REASON_REWORK, Code: code}
	}
	// A mockup task that iterates on it for an open question puts its next version (W268): the round names it.
	if code, ok := u.iterates[id]; ok {
		return &planv1.TilasmHold{Reason: planv1.TilasmHoldReason_TILASM_HOLD_REASON_REWORK, Code: code}
	}
	if code, ok := u.works[id]; ok {
		return &planv1.TilasmHold{Reason: planv1.TilasmHoldReason_TILASM_HOLD_REASON_WORK, Code: code}
	}
	if s := u.launches[id]; s != nil {
		return &planv1.TilasmHold{Reason: planv1.TilasmHoldReason_TILASM_HOLD_REASON_LAUNCHED,
			Code: u.questions[s.GetQuestionId()], Send: s.GetNumber()}
	}
	if q := u.answered[id]; q != nil && u.open[id] == nil {
		return &planv1.TilasmHold{Reason: planv1.TilasmHoldReason_TILASM_HOLD_REASON_LAUNCHED, Code: q.GetCode()}
	}
	if u.unread[tilasm.GetWishId()+" "+tilasm.GetCode()] {
		return &planv1.TilasmHold{Reason: planv1.TilasmHoldReason_TILASM_HOLD_REASON_SENT, Send: u.last[id]}
	}
	return nil
}

// sendOfLine finds the send a comments event names, at the end of its line (SendLine).
var sendOfLine = regexp.MustCompile(`--send ([0-9]+)$`)

// sendReads are the sends on the wish wishID's tilasms that the Djinn read, by tilasm then send: the lead
// acknowledged the comments event that names it, or Djinn no longer keeps that event, a week after it was read. A send
// whose event waits is not in it. A send without a comment queued no such event: it has no card to tell.
func sendReads(ctx context.Context, r store.Reader, wishID string, tilasms []*planv1.Tilasm) ([]*planv1.TilasmSendRead, error) {
	where := store.Where{"wish_id": wishID}
	sends, err := store.List[*planv1.TilasmSend](ctx, r, where)
	if err != nil {
		return nil, err
	}
	events, err := store.List[*planv1.LeadEvent](ctx, r, where)
	if err != nil {
		return nil, err
	}
	type sent struct {
		code string
		send int32
	}
	byLine := map[sent]*planv1.LeadEvent{}
	for _, e := range events {
		m := sendOfLine.FindStringSubmatch(e.GetText())
		if e.GetKind() != planv1.LeadEventKind_LEAD_EVENT_KIND_COMMENTS || m == nil {
			continue
		}
		n, err := strconv.ParseInt(m[1], 10, 32)
		if err != nil {
			continue
		}
		byLine[sent{strings.ToUpper(e.GetCode()), int32(n)}] = e
	}
	codes := map[string]string{}
	for _, tilasm := range tilasms {
		codes[tilasm.GetId()] = strings.ToUpper(tilasm.GetCode())
	}
	var out []*planv1.TilasmSendRead
	for _, s := range sends {
		code, ok := codes[s.GetTilasmId()]
		if !ok {
			continue
		}
		e, kept := byLine[sent{code, s.GetNumber()}]
		if kept && e.GetAckSessionId() == "" {
			continue
		}
		read := &planv1.TilasmSendRead{TilasmId: s.GetTilasmId(), Send: s.GetNumber()}
		if kept {
			read.ReadTime = e.GetAckTime()
		}
		out = append(out, read)
	}
	slices.SortFunc(out, func(a, b *planv1.TilasmSendRead) int {
		return cmp.Or(strings.Compare(a.GetTilasmId(), b.GetTilasmId()), cmp.Compare(a.GetSend(), b.GetSend()))
	})
	return out, nil
}

// HoldText says why a tilasm takes no send, in a sentence: what a refused send answers.
func HoldText(tilasm *planv1.Tilasm, h *planv1.TilasmHold) string {
	code := tilasm.GetCode()
	switch h.GetReason() {
	case planv1.TilasmHoldReason_TILASM_HOLD_REASON_REWORK:
		return fmt.Sprintf("%s puts the next version of %s: comment on that one", h.GetCode(), code)
	case planv1.TilasmHoldReason_TILASM_HOLD_REASON_WORK:
		return fmt.Sprintf("%s was launched: %s works on it", code, h.GetCode())
	case planv1.TilasmHoldReason_TILASM_HOLD_REASON_LAUNCHED:
		if h.GetSend() > 0 {
			return fmt.Sprintf("%s was launched already, by send %d", code, h.GetSend())
		}
		return fmt.Sprintf("%s was launched already: %s is answered", code, h.GetCode())
	case planv1.TilasmHoldReason_TILASM_HOLD_REASON_SENT:
		return fmt.Sprintf("send %d of %s waits for the Djinn to read it", h.GetSend(), code)
	}
	return fmt.Sprintf("%s takes no send for now", code)
}
