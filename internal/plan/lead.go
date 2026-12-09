package plan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"connectrpc.com/connect"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/fsx"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/lead/notes"
)

// Leads runs the terminal of a wish's lead and shows it in the window: djinn up provides it, on its terminals and its
// window.
type Leads interface {
	// Open runs line through the user's shell in the terminal called name, in dir, or attaches to that terminal if
	// it runs; an empty line runs the shell itself, and an empty dir the home folder. It refuses to start a program
	// while a terminal of another name runs a command line that holds exclusive. It returns the command line and
	// the folder of the terminal.
	Open(name, line, dir, exclusive string) (command []string, directory string, attached bool, err error)
	// Show brings the window to the front, on the wish and the terminal.
	Show(wishID, terminal string)
	// Say types line into the running terminal called name, then Enter, once the person is not typing there. It
	// returns at once; the lines go out in order.
	Say(name, line string) error
	// SayText is Say for a text the person wrote: its line breaks stay line breaks for a program that takes a
	// paste. It tells whether the text waits for the person, typing there or before a choice on screen.
	SayText(name, text string) (waiting bool, err error)
	// Running tells whether the terminal called name runs.
	Running(name string) bool
	// Exit is how the program of the terminal called name ended, kept until a program starts there again; nil while
	// it runs, or when none ran.
	Exit(name string) *planv1.LeadExit
	// Command is the command line of the running terminal called name; nil when none runs.
	Command(name string) []string
	// Close hangs up the running terminal called name, as closing it in the window does; none runs, nothing.
	Close(name string)
	// Prompt is the choice the program of the terminal called name shows now, as read from its screen: an approval,
	// a folder to trust. Nil when it shows none, or runs nothing.
	Prompt(name string) *planv1.LeadPrompt
	// Choose picks the option index (from 0) of the choice the terminal called name shows, as its keys would. It
	// returns ErrNoChoice, typing nothing, when the screen no longer shows the choice of title, lines and options.
	Choose(name, title string, lines, options []string, index int) error
}

// ErrNoChoice says that the lead's terminal no longer shows the choice the window showed: answered there, or changed.
var ErrNoChoice = errors.New("the lead no longer shows this choice")

// LeadTerminal is the name of the terminal of the lead.
const LeadTerminal = "lead"

// LeadCommands are the safe commands a lead session is pre-authorized to run without prompting the developer:
// Djinn's own CLI and read-only Git commands.
var LeadCommands = []string{
	"djinn",
	"git status",
	"git log",
	"git diff",
	"git show",
	"git branch",
}

// claudeLeadTools is the --allowedTools value passed to claude when launching or resuming a lead session:
// safe file reads and LeadCommands.
const claudeLeadTools = "Read,Glob,Grep,Bash(djinn *),Bash(git status *),Bash(git log *),Bash(git diff *),Bash(git show *),Bash(git branch *)"

// LeadAgyProjectID is the id of the Antigravity project Djinn writes for the lead session.
const LeadAgyProjectID = "djinn-lead"

// runsLead tells whether command, the command line of the lead's terminal, runs lead and not something else, a
// shell perhaps, where a line typed to the lead would run as a command.
func runsLead(command []string, lead *planv1.Lead) bool {
	running := strings.Join(command, " ")
	if id := lead.GetSessionId(); id != "" {
		return strings.Contains(running, id)
	}
	return strings.Contains(running, "agy") // An antigravity lead without a session: agy --continue, or agy -i.
}

// leadProvider is the agent of a recorded lead: claude when the record names none.
func leadProvider(lead *planv1.Lead) planv1.Provider {
	if p := lead.GetProvider(); p != planv1.Provider_PROVIDER_UNSPECIFIED {
		return p
	}
	return planv1.Provider_PROVIDER_CLAUDE
}

// hasLead reports whether lead records a resumable lead session or workspace.
func hasLead(lead *planv1.Lead) bool {
	if lead == nil || lead.GetDirectory() == "" {
		return false
	}
	return lead.GetSessionId() != "" || lead.GetProvider() == planv1.Provider_PROVIDER_ANTIGRAVITY
}

// resumeLine is the command line that resumes the lead's session, as its agent's command line takes it. The session
// identifier was checked against a pattern without spaces or quotes: the line goes through the user's shell as it is.
func resumeLine(lead *planv1.Lead) (string, error) {
	switch lead.GetProvider() {
	case planv1.Provider_PROVIDER_CLAUDE, planv1.Provider_PROVIDER_UNSPECIFIED:
		if lead.GetSessionId() == "" {
			return "", errors.New("a claude lead needs a session id")
		}
		tools, _ := quoteArg(runtime.GOOS, claudeLeadTools)
		return "claude --resume " + lead.GetSessionId() + " --allowedTools " + tools, nil
	case planv1.Provider_PROVIDER_CODEX:
		if lead.GetSessionId() == "" {
			return "", errors.New("a codex lead needs a session id")
		}
		return "codex resume " + lead.GetSessionId(), nil
	case planv1.Provider_PROVIDER_ANTIGRAVITY:
		if id := lead.GetSessionId(); id != "" {
			return "agy --conversation " + id + " --project " + LeadAgyProjectID, nil
		}
		return "agy --continue --project " + LeadAgyProjectID, nil
	}
	return "", fmt.Errorf("a %s lead cannot be resumed in a terminal: only claude, codex and antigravity",
		strings.ToLower(strings.TrimPrefix(lead.GetProvider().String(), "PROVIDER_")))
}

// LeadService implements planv1connect.LeadServiceHandler.
type LeadService struct {
	Wishes   *Wishes
	UserHome string
	Path     string
	// Usage is what Djinn knows of each sign-in's usage limits (harness.Usage); nil where djinn up runs no workers.
	Usage func() []*planv1.AccountUsage
	// Recheck checks again at once the sign-ins set aside as signed out (harness.RecheckSignIns); nil where djinn up
	// runs no workers.
	Recheck func(context.Context)
}

func (s *LeadService) Set(
	ctx context.Context, req *connect.Request[planv1.LeadServiceSetRequest],
) (*connect.Response[planv1.LeadServiceSetResponse], error) {
	lead := &planv1.Lead{Id: "lead", Provider: req.Msg.GetProvider(), SessionId: req.Msg.GetSessionId()}
	if lead.Provider == planv1.Provider_PROVIDER_UNSPECIFIED {
		lead.Provider = planv1.Provider_PROVIDER_CLAUDE
	}
	if _, err := resumeLine(lead); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if dir := req.Msg.GetDirectory(); dir != "" {
		var err error
		if lead.Directory, err = canonical(dir); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("directory: %w", err))
		}
		if HoldsHome(lead.Directory) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(
				"directory: %s holds your home folder, where Djinn never runs a lead: start the session in a project", lead.Directory))
		}
	}
	err := write(ctx, s.Wishes.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		if lead.Directory == "" {
			if old, err := store.Get[*planv1.Lead](ctx, tx, "lead"); err == nil && old.GetDirectory() != "" && isFolder(old.GetDirectory()) && !HoldsHome(old.GetDirectory()) {
				lead.Directory = old.GetDirectory()
			} else if lead.Directory, err = FirstProjectFolder(ctx, tx); err != nil && !errors.Is(err, ErrNoProject) {
				return err
			}
		}
		if lead.Directory == "" {
			return connect.NewError(connect.CodeInvalidArgument, errors.New(
				"none of Djinn's projects has a folder here: give the folder the session runs in with --directory"))
		}
		return tx.Put(lead)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.LeadServiceSetResponse{Lead: lead}), nil
}

// leadFailure is why the last LeadService.Resume could not start the lead, as it answered, until one starts or
// attaches to it: the window shows it beside Lead, whatever page is open. Like the lead's terminal, Djinn keeps it in
// memory only.
type leadFailure struct {
	mu   sync.Mutex
	text string
}

// set records the outcome of a start, err nil for a success, and tells whether that changes what LeadService.Get says.
func (f *leadFailure) set(err error) bool {
	text := ""
	if err != nil {
		text = err.Error()
		var ce *connect.Error
		if errors.As(err, &ce) {
			text = ce.Message()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	changed := f.text != text
	f.text = text
	return changed
}

func (f *leadFailure) get() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.text
}

// Resume starts the lead, or attaches to it, and keeps why it could not: the window shows it until Lead is clicked
// again.
func (s *LeadService) Resume(
	ctx context.Context, req *connect.Request[planv1.LeadServiceResumeRequest],
) (*connect.Response[planv1.LeadServiceResumeResponse], error) {
	res, err := s.resume(ctx, req)
	if s.Wishes.leadFailure.set(err) {
		s.Wishes.ChangeLead()
	}
	return res, err
}

func (s *LeadService) resume(
	ctx context.Context, req *connect.Request[planv1.LeadServiceResumeRequest],
) (*connect.Response[planv1.LeadServiceResumeResponse], error) {
	if d := s.Wishes.drive(); d != nil {
		return s.resumeDriven(ctx, req, d)
	}
	if s.Wishes.Leads == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this server runs no terminal"))
	}
	lead, err := store.Get[*planv1.Lead](ctx, s.Wishes.Store, "lead")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, Status(err)
	}
	res := &planv1.LeadServiceResumeResponse{Lead: lead, Terminal: LeadTerminal}
	var line, dir, exclusive string
	var started *planv1.Lead // the lead a brief starts, recorded once its terminal runs
	// A session recorded in the home folder is not resumed: Djinn never runs a lead there, and claude finds a
	// session only from the folder it was made in. A new lead starts from the brief, in a project.
	atHome := hasLead(lead) && HoldsHome(lead.GetDirectory())
	// A lead of another agent than the recorded one cannot open its session: it starts from the brief, which says
	// how to take the wish over.
	other := req.Msg.GetProvider() != planv1.Provider_PROVIDER_UNSPECIFIED &&
		req.Msg.GetProvider() != leadProvider(lead)
	if hasLead(lead) && !atHome && !other {
		if line, dir, err = sessionLine(lead); err != nil {
			return nil, err
		}
		if leadProvider(lead) == planv1.Provider_PROVIDER_ANTIGRAVITY {
			if err := writeLeadAgyProject(dir, s.Wishes.home()); err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
		}
		exclusive = lead.GetSessionId()
	} else {
		if dir, err = FirstProjectFolder(ctx, s.Wishes.Store); err != nil {
			return nil, Status(err)
		}
		provider := req.Msg.GetProvider()
		if atHome && provider == planv1.Provider_PROVIDER_UNSPECIFIED {
			provider = lead.GetProvider()
		}
		var note string
		if line, dir, started, note, err = s.Wishes.newLead(ctx, provider, dir); err != nil {
			return nil, err
		}
		if atHome {
			leadDescr := "The lead's session " + lead.GetSessionId()
			if lead.GetProvider() == planv1.Provider_PROVIDER_ANTIGRAVITY && lead.GetSessionId() == "" {
				leadDescr = "The lead"
			}
			note = fmt.Sprintf("%s was recorded in %s, the home folder, where Djinn never runs a "+
				"lead. ", leadDescr, lead.GetDirectory()) + note
		}
		res.Note, exclusive = note, started.GetSessionId()
	}
	res.Command, res.Directory, res.Attached, err = s.Wishes.Leads.Open(res.GetTerminal(), line, dir, exclusive)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	running := strings.Join(res.GetCommand(), " ")
	switch {
	case res.GetAttached() && started != nil:
		res.Note = fmt.Sprintf("The lead's terminal already runs %s: exit it there, then resume again to start a lead "+
			"from the brief.", running)
	case res.GetAttached() && line != "" && !strings.Contains(running, line) && (exclusive == "" || !strings.Contains(running, exclusive)):
		res.Note = fmt.Sprintf("The lead's terminal already runs %s, not %s: exit it there, then resume again.",
			running, line)
	case !res.GetAttached() && hasLead(started):
		// The new lead runs: its session is the lead from now on, for the next resume.
		if err := s.Wishes.recordLead(ctx, started); err != nil {
			return nil, err
		}
		res.Lead = started
	}
	if wishID := req.Msg.GetWishId(); wishID != "" {
		if wish, err := store.Get[*planv1.Wish](ctx, s.Wishes.Store, wishID); err == nil {
			line := fmt.Sprintf("Focus on the wish %s (%s): djinn wish brief %s", wish.GetTitle(), wish.GetId(), wish.GetId())
			_ = s.Wishes.Leads.Say(res.GetTerminal(), line)
		}
	}
	s.Wishes.Leads.Show(req.Msg.GetWishId(), res.GetTerminal())
	return connect.NewResponse(res), nil
}

// Tell types what the developer writes in the lead's terminal, as their own words: the lead must run there, never a
// shell, where the text would run as a command. About a wish, the text starts by naming it. While Djinn drives the
// lead, the text is an event of its queue instead, for the next batch.
func (s *LeadService) Tell(
	ctx context.Context, req *connect.Request[planv1.LeadServiceTellRequest],
) (*connect.Response[planv1.LeadServiceTellResponse], error) {
	d := s.Wishes.drive()
	if s.Wishes.Leads == nil && d == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this server runs no terminal"))
	}
	text := strings.TrimSpace(req.Msg.GetText())
	files := req.Msg.GetFiles()
	if text == "" && len(files) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("text: nothing to say"))
	}
	if id := req.Msg.GetWishId(); id != "" {
		wish, err := store.Get[*planv1.Wish](ctx, s.Wishes.Store, id)
		if err != nil {
			return nil, Status(err)
		}
		text = strings.TrimSpace(fmt.Sprintf("About wish %s (%s): %s", wish.GetTitle(), wish.GetId(), text))
	}
	if d != nil {
		// The event names its wish: its text stays the developer's own words, then a line per file.
		lines, err := s.Wishes.keepFiles(ctx, req.Msg.GetWishId(), files)
		if err != nil {
			return nil, err
		}
		if err := s.Wishes.tellDriven(ctx, req.Msg.GetWishId(), withFiles(strings.TrimSpace(req.Msg.GetText()), lines)); err != nil {
			return nil, err
		}
		return connect.NewResponse(&planv1.LeadServiceTellResponse{}), nil
	}
	lead, err := store.Get[*planv1.Lead](ctx, s.Wishes.Store, "lead")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, Status(err)
	}
	command := s.Wishes.Leads.Command(LeadTerminal)
	switch {
	case !hasLead(lead):
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(
			"no lead is recorded: djinn lead resume starts one"))
	case command == nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(
			"the lead does not run: djinn lead resume starts it"))
	case !runsLead(command, lead):
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"the lead's terminal runs %s, not the lead: exit it there, then djinn lead resume", strings.Join(command, " ")))
	}
	lines, err := s.Wishes.keepFiles(ctx, req.Msg.GetWishId(), files)
	if err != nil {
		return nil, err
	}
	waiting, err := s.Wishes.Leads.SayText(LeadTerminal, withFiles(text, lines))
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the lead's terminal: %w", err))
	}
	return connect.NewResponse(&planv1.LeadServiceTellResponse{Waiting: waiting}), nil
}

// withFiles is a message to the lead, text, ended by the lines that name the files handed with it.
func withFiles(text, lines string) string {
	if lines == "" {
		return text
	}
	if text == "" {
		return lines
	}
	return text + "\n" + lines
}

// MaxLeadSayRunes is the longest text LeadService.Say puts in the window's bubble: one sentence on one line, an
// acknowledgement (T70). What is longer belongs in a question or a report block.
const MaxLeadSayRunes = 160

// Say puts a reply or a decision the lead took alone on the wish, as a block of kind "reply" or "decided" from the
// lead: the wish's stream brings it to the window's bubble held to the Lamp pill.
func (s *LeadService) Say(
	ctx context.Context, req *connect.Request[planv1.LeadServiceSayRequest],
) (*connect.Response[planv1.LeadServiceSayResponse], error) {
	if CallerFromContext(ctx) != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New(
			"only the lead speaks in the Lamp's bubble: a worker cannot call djinn lead say"))
	}
	text := strings.TrimSpace(req.Msg.GetText())
	if text == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("text: nothing to say"))
	}
	if n, lines := utf8.RuneCountInString(text), strings.Count(text, "\n")+1; n > MaxLeadSayRunes || lines > 1 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(
			"the bubble takes one sentence, an acknowledgement: at most %d characters on one line, and this text has "+
				"%d characters on %d lines; ask a question (`djinn question ask`) or write a block "+
				"(`djinn block put %s --kind report`) for what is longer",
			MaxLeadSayRunes, n, lines, req.Msg.GetWishId()))
	}
	kind := "reply"
	if req.Msg.GetDecided() {
		kind = "decided"
	}
	var block *planv1.Block
	err := write(ctx, s.Wishes.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		block, err = PutBlock(ctx, tx, &planv1.BlockServicePutRequest{
			WishId:  req.Msg.GetWishId(),
			Kind:    kind,
			Content: text,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.LeadServiceSayResponse{Block: block}), nil
}

// Choose answers the choice the lead's agent shows in its terminal, as its keys would: the window's answer to an
// approval. The lead's terminal never runs a shell (P9), so the keys go to the agent.
func (s *LeadService) Choose(
	ctx context.Context, req *connect.Request[planv1.LeadServiceChooseRequest],
) (*connect.Response[planv1.LeadServiceChooseResponse], error) {
	if s.Wishes.Leads == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this server runs no terminal"))
	}
	if s.Wishes.Leads.Command(LeadTerminal) == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(
			"the lead does not run: djinn lead resume starts it"))
	}
	m := req.Msg
	err := s.Wishes.Leads.Choose(LeadTerminal, m.GetTitle(), m.GetLines(), m.GetOptions(), int(m.GetOption())-1)
	switch {
	case errors.Is(err, ErrNoChoice):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	case err != nil:
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("the lead's terminal: %w", err))
	}
	return connect.NewResponse(&planv1.LeadServiceChooseResponse{}), nil
}

func (s *LeadService) Get(
	ctx context.Context, req *connect.Request[planv1.LeadServiceGetRequest],
) (*connect.Response[planv1.LeadServiceGetResponse], error) {
	lead, err := store.Get[*planv1.Lead](ctx, s.Wishes.Store, "lead")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, Status(err)
	}
	home := s.Wishes.home()
	res := &planv1.LeadServiceGetResponse{Lead: lead, StartError: s.Wishes.leadFailure.get(), Circle: ReadCircle(home)}
	if s.Usage != nil {
		for _, u := range s.Usage() {
			if u.GetSignedOutTime() != nil {
				res.SignedOut = append(res.SignedOut, u) // A line each in the window's attention bar.
			}
		}
	}
	if d := s.Wishes.drive(); d != nil {
		// No terminal: the lead is the batches Djinn drives, and why the last one failed twice, if it did.
		res.Driven, res.Batch, res.StartError, res.Limit = true, d.Batch(), d.Failure(), d.LeadLimit()
		res.Seat, res.Accounts, res.Pinned = ReadLeadSeat(home), ReadAccounts(home), LeadPinned(home)
		res.Journal, _ = LeadJournal(ctx, s.Wishes.Store, nil, 10)
		// The lead is where its batches run: the window marks that agent in the lead's menu.
		res.Lead = &planv1.Lead{Id: "lead", Provider: res.GetSeat().GetProvider(),
			SessionId: res.GetBatch().GetSessionId(), Directory: LeadFolder(home)}
		return connect.NewResponse(res), nil
	}
	// The choice the lead shows comes with it: the window shows it in its attention bar, whatever page is open. So
	// does how it ended, beside Lead, until Lead starts it again.
	if s.Wishes.Leads != nil {
		if s.Wishes.Leads.Command(LeadTerminal) != nil {
			res.Prompt = s.Wishes.Leads.Prompt(LeadTerminal)
		}
		res.Exit = s.Wishes.Leads.Exit(LeadTerminal)
	}
	return connect.NewResponse(res), nil
}

func (s *LeadService) Brief(
	ctx context.Context, req *connect.Request[planv1.LeadServiceBriefRequest],
) (*connect.Response[planv1.LeadServiceBriefResponse], error) {
	home := s.Wishes.home()
	brief, err := globalBrief(ctx, s.Wishes.Store, home, req.Msg.GetWishes(), s.Wishes.ifritWaits())
	if err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.LeadServiceBriefResponse{Text: brief}), nil
}

// Notes is the index of the lead's notes, or notes whole: one, several named a,b, or all of them. They are built into
// djinn, read only.
func (s *LeadService) Notes(
	ctx context.Context, req *connect.Request[planv1.LeadServiceNotesRequest],
) (*connect.Response[planv1.LeadServiceNotesResponse], error) {
	var names []string
	for name := range strings.SplitSeq(req.Msg.GetName(), ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	if req.Msg.GetAll() {
		if len(names) > 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New(
				"--all prints every note: give it no name"))
		}
		all, err := notes.Notes()
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		texts := make([]string, len(all))
		for i, n := range all {
			texts[i] = n.Text()
		}
		return connect.NewResponse(&planv1.LeadServiceNotesResponse{Text: strings.Join(texts, "\n")}), nil
	}
	if len(names) == 0 {
		index, err := notes.Index()
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		return connect.NewResponse(&planv1.LeadServiceNotesResponse{Text: index}), nil
	}
	var texts, missing []string
	for _, name := range names {
		note, ok := notes.Find(name)
		if !ok {
			missing = append(missing, strconv.Quote(name))
			continue
		}
		texts = append(texts, note.Text())
	}
	if len(missing) > 0 {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf(
			"the lead has no note %s: djinn lead notes lists them", strings.Join(missing, ", ")))
	}
	return connect.NewResponse(&planv1.LeadServiceNotesResponse{Text: strings.Join(texts, "\n")}), nil
}

// sessionLine is the command line that resumes the session of the lead, and the folder it runs in.
func sessionLine(lead *planv1.Lead) (line, dir string, err error) {
	if line, err = resumeLine(lead); err != nil {
		return "", "", connect.NewError(connect.CodeFailedPrecondition, err)
	}
	dir = lead.GetDirectory()
	if !isFolder(dir) {
		if lead.GetProvider() == planv1.Provider_PROVIDER_ANTIGRAVITY && lead.GetSessionId() == "" {
			return "", "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
				"the lead's folder %q is not on this machine: djinn lead set --provider antigravity --directory <folder> gives it",
				dir))
		}
		return "", "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"the lead's folder %q is not on this machine: djinn lead set %s --directory <folder> gives it",
			dir, lead.GetSessionId()))
	}
	if HoldsHome(dir) {
		return "", "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"the lead's folder %s holds your home folder, where Djinn never runs a lead: djinn lead resume starts "+
				"a new one in a project", dir))
	}
	return line, dir, nil
}

// ErrNoProject says that no project has a folder on this machine: a lead has nowhere to start, and Djinn never starts
// one in the home folder.
var ErrNoProject = errors.New("no project has a folder on this machine, and Djinn never starts a lead in your home " +
	"folder: create a project first (djinn project add <folder>, or + beside Projects in the window)")

// FirstProjectFolder is the folder of the first of Djinn's projects, in the order the window lists them, that has
// one on this machine, outside the home folder's own. ErrNoProject when none has: where the window's terminal opens
// by default, and a new lead without a project of its own.
func FirstProjectFolder(ctx context.Context, r store.Reader) (string, error) {
	projects, err := store.List[*planv1.Project](ctx, r, nil)
	if err != nil {
		return "", err
	}
	for _, p := range projects {
		if dir := p.GetDirectory(); isFolder(dir) && !HoldsHome(dir) {
			return dir, nil
		}
	}
	return "", ErrNoProject
}

// isFolder reports whether dir is an absolute path to a folder of this machine.
func isFolder(dir string) bool {
	info, err := os.Stat(dir)
	return dir != "" && filepath.IsAbs(dir) && err == nil && info.IsDir()
}

// HoldsHome reports whether dir is the user's home folder or a folder above it (/, /home, C:\): Djinn never runs a
// lead there. An agent started there asks whether to trust the whole home folder, and reaches all of it.
func HoldsHome(dir string) bool {
	if dir == "" {
		return false
	}
	dir = filepath.Clean(dir)
	if filepath.Dir(dir) == dir {
		return true // A root.
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	rel, err := filepath.Rel(resolve(dir), resolve(home))
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// portableFolder is the lead's folder as an export carries it, with forward slashes whatever the system: the
// scrubber has replaced a project's folder by its name and the home folder by ~; a path still absolute names this
// machine only, and is left out.
func portableFolder(dir string) string {
	if filepath.IsAbs(dir) || strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, `\`) {
		return ""
	}
	return strings.ReplaceAll(dir, `\`, "/")
}

// localFolder puts back this machine's folder in a lead's folder from an export: ~ is the home folder, and a path
// that starts with the name of a project of the export starts from that project's folder here. A folder this
// machine does not have yet is left empty, for djinn lead set to give.
func localFolder(dir string, folders map[string]string) string {
	if dir == "" || filepath.IsAbs(dir) {
		return dir
	}
	first, rest, _ := strings.Cut(strings.ReplaceAll(dir, `\`, "/"), "/")
	var base string
	if first == "~" {
		base, _ = os.UserHomeDir()
	} else {
		base = folders[strings.ToLower(first)]
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, filepath.FromSlash(rest))
}

// AgyProjectsDir is the folder of Antigravity's projects, ~/.gemini/config/projects; tests override it.
var AgyProjectsDir = func() (string, error) {
	if os.Getenv("DJINN_TEST") == "1" {
		if h := os.Getenv("DJINN_HOME"); h != "" {
			return filepath.Join(h, "agy-projects"), nil
		}
		return filepath.Join(os.TempDir(), "djinn-test-agy-projects"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "config", "projects"), nil
}

type leadAgyProjectFile struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	PermissionGrants struct {
		PermissionGrants leadAgyGrants `json:"permissionGrants"`
	} `json:"permissionGrants"`
}

type leadAgyGrants struct {
	Allow []string `json:"allow"`
	Deny  []string `json:"deny,omitempty"`
}

// leadAgyProject builds the Antigravity project configuration for a lead session in dir: pre-authorizing safe
// file reads and LeadCommands while denying secret folders in the user's home.
func leadAgyProject(dir, djinnHome string) leadAgyProjectFile {
	f := leadAgyProjectFile{ID: LeadAgyProjectID, Name: "Djinn lead"}
	g := leadAgyGrants{Allow: []string{}}
	addAllow := func(items ...string) {
		for _, item := range items {
			if item != "" && !slices.Contains(g.Allow, item) {
				g.Allow = append(g.Allow, item)
			}
		}
	}
	cleanDir := ""
	if dir != "" {
		cleanDir = filepath.Clean(dir)
		addAllow("read_file(" + cleanDir + ")")
	}
	if djinnHome != "" {
		addAllow("read_file(" + filepath.Clean(djinnHome) + ")")
	}
	if runtime.GOOS != "windows" {
		addAllow("read_file(/usr)", "read_file(/etc)")
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		cleanHome := filepath.Clean(home)
		addAllow("read_file(" + cleanHome + ")")
		secretNames := []string{
			".ssh",
			".gnupg",
			filepath.Join(".config", "gh"),
			filepath.Join(".config", "gcloud"),
			".aws",
			".netrc",
			".git-credentials",
		}
		for _, s := range secretNames {
			p := filepath.Join(cleanHome, s)
			if cleanDir != "" && (cleanDir == p || strings.HasPrefix(cleanDir, p+string(filepath.Separator))) {
				continue
			}
			g.Deny = append(g.Deny, "read_file("+p+")")
		}
	}
	for _, c := range LeadCommands {
		addAllow("command(" + c + ")")
	}
	f.PermissionGrants.PermissionGrants = g
	return f
}

// writeLeadAgyProject writes the Antigravity project file for the lead session (djinn-lead.json) in AgyProjectsDir.
func writeLeadAgyProject(dir, djinnHome string) error {
	projectsDir, err := AgyProjectsDir()
	if err != nil {
		return fmt.Errorf("agy's projects folder: %w", err)
	}
	f := leadAgyProject(dir, djinnHome)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(projectsDir, 0o700); err != nil {
		return fmt.Errorf("agy's projects folder: %w", err)
	}
	path := filepath.Join(projectsDir, f.ID+".json")
	if err := fsx.WriteAtomic(path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("write agy's lead project: %w", err)
	}
	return nil
}
