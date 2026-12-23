// Package plan implements the services of plan.v1 on the store: projects, wishes and questions. Tasks, which run
// workers, are served by the harness package.
package plan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/server"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/locales"
	"github.com/empowill/djinn/wishicons"
)

// Entities are the messages the store keeps: those of plan.v1, and what each command of a project costs.
func Entities() []proto.Message {
	return []proto.Message{
		&planv1.Project{}, &planv1.Wish{}, &planv1.Task{}, &planv1.TaskEvent{}, &planv1.Question{}, &planv1.Block{},
		&planv1.InboxItem{}, &planv1.PluggedSource{}, &machinev1.CommandCost{}, &planv1.Tilasm{}, &planv1.Lead{},
		&planv1.LeadEvent{}, &planv1.TilasmComment{}, &planv1.SourceRun{}, &planv1.LeadBatch{}, &planv1.TilasmSend{},
		&planv1.DeclinedSource{}, &planv1.ConfigWatch{}, &planv1.ConfigChange{}, &planv1.GateWait{}, &planv1.PromptSize{},
	}
}

// actor is who sent a command, as the journal records it. Every caller is the local user until agents get an
// identity of their own.
const actor = "local"

// Pusher pushes a wish's branches, all or only one, computes how far each branch it pushes in a project is out of
// sync with its remote, forgets one that landed, pulls those behind their remote, and finds a project's reference branch: from name, its main_branch setting, the branch and the
// ref Djinn merges it from (refs/remotes/origin/main), or why the repository holds none.
type Pusher interface {
	Push(ctx context.Context, wishID, projectID, branch string) (*planv1.IntegrationPush, error)
	Syncs(ctx context.Context, project *planv1.Project) ([]*planv1.ProjectSync, error)
	ForgetSync(ctx context.Context, project *planv1.Project, branch string) error
	Pull(ctx context.Context, project *planv1.Project, branch string) ([]*planv1.BranchPull, error)
	Reference(ctx context.Context, project *planv1.Project, name string) (branch, ref string, err error)
}

// Option sets what the plan services reach beyond the store.
type Option func(*options)

type options struct {
	iterated        []IterateHook
	leads           Leads
	pages           *Pages
	language        string
	home            string
	nameMax         func(string) int
	watchers        SpawnWatcher
	workers         WishWorkers
	answered        []AnswerHook
	show            func(wishID, tilasmID string) bool
	url             func(id string) string
	enlight         []func(context.Context, *planv1.Question, string)
	load            func() djinnv1.LoadNotch
	loadBroadcaster *func(djinnv1.LoadNotch)
	leadBroadcaster *func()
	leadFailed      error
	pusher          Pusher
	launch          LaunchPlan
	fillModels      func(context.Context, []*planv1.Task)
	clock           func() time.Time
	ifritWaits      IfritWaits
	overlaps        Overlaps
	usage           func() []*planv1.AccountUsage
	recheck         func(context.Context)
	publisher       *Publisher
}

// WithPublisher gives TilasmService.Publish what publishes a tilasm on claude.ai.
func WithPublisher(p *Publisher) Option { return func(o *options) { o.publisher = p } }

// WithLeadFailed gives LeadService.Get why the lead could not start before the services ran, as djinn up resumes it:
// the window shows it beside Lead until Lead starts it.
func WithLeadFailed(err error) Option {
	return func(o *options) { o.leadFailed = err }
}

// WithPusher gives ProjectService the pusher for pushing and computing sync status.
func WithPusher(p Pusher) Option {
	return func(o *options) { o.pusher = p }
}

// WithShowTilasm gives TilasmService.Open the window: show shows a tilasm in its wish's Tilasms tab, and tells whether
// a native window came to the front.
func WithShowTilasm(show func(wishID, tilasmID string) bool) Option {
	return func(o *options) { o.show = show }
}

// WithTilasmURL gives TilasmService.Get the local http address of a tilasm's files, by its identifier: the http
// server's, or the window's tilasm server's on Linux; empty while Djinn serves neither.
func WithTilasmURL(url func(id string) string) Option { return func(o *options) { o.url = url } }

// WithWorkers gives the wishes their workers: a paused wish stops them (Wishes.Workers).
func WithWorkers(w WishWorkers) Option { return func(o *options) { o.workers = w } }

// WithLanguage writes the texts Djinn puts in the plan for the developer, such as the question that routes a
// request, in language; English by default.
func WithLanguage(language string) Option { return func(o *options) { o.language = language } }

// WithHome gives the services Djinn's data folder: each developer's own settings of a project, and the tilasms' files.
func WithHome(home string) Option { return func(o *options) { o.home = home } }

// WithLeads gives the wishes the terminals of their leads, for WishService.Resume.
func WithLeads(l Leads) Option { return func(o *options) { o.leads = l } }

// WithAnswered calls f with a question once its answer is stored: the harness starts again the worker a yes
// allows to edit. With WithLeads, the wish's lead is told next (Wishes.Answered), with what f did.
func WithAnswered(f AnswerHook) Option {
	return func(o *options) { o.answered = append(o.answered, f) }
}

// WithEnlightened calls f with a question and the developer's note once a request to investigate it is stored: the
// harness starts its investigator. With WithLeads, the wish's lead is told next (Wishes.Enlightened).
func WithEnlightened(f func(context.Context, *planv1.Question, string)) Option {
	return func(o *options) { o.enlight = append(o.enlight, f) }
}

// WithLoad gives the wishes Djinn's current load notch, for WishService.Watch.
func WithLoad(load func() djinnv1.LoadNotch) Option { return func(o *options) { o.load = load } }

// WithLoadBroadcaster gives the caller what notifies the open Watch streams of a load notch change.
func WithLoadBroadcaster(b *func(djinnv1.LoadNotch)) Option {
	return func(o *options) { o.loadBroadcaster = b }
}

// WithLeadBroadcaster gives the caller what tells the open Watch streams that the choice the lead shows in its
// terminal came, changed or went (Wishes.ChangeLead).
func WithLeadBroadcaster(b *func()) Option {
	return func(o *options) { o.leadBroadcaster = b }
}

// WithFillModels sets the function that fills forecast models on tasks for Watch.
func WithFillModels(f func(context.Context, []*planv1.Task)) Option {
	return func(o *options) { o.fillModels = f }
}

// WithClock gives the plan services their clock; tests set a fake one.
func WithClock(now func() time.Time) Option {
	return func(o *options) { o.clock = now }
}

// WithIfritWaits tells the briefs who waits for the gates the lit ifrits hold.
func WithIfritWaits(waits IfritWaits) Option {
	return func(o *options) { o.ifritWaits = waits }
}

// WithUsage gives LeadService.Accounts the usage limits of each sign-in, as the workers' harness knows them.
func WithUsage(usage func() []*planv1.AccountUsage) Option {
	return func(o *options) { o.usage = usage }
}

// WithRecheck lets LeadService.Accounts check again at once the sign-ins set aside as signed out
// (harness.RecheckSignIns).
func WithRecheck(recheck func(context.Context)) Option {
	return func(o *options) { o.recheck = recheck }
}

// WithOverlaps gives a wish's brief its Overlaps section: the open tasks that touch the same files.
func WithOverlaps(overlaps Overlaps) Option {
	return func(o *options) { o.overlaps = overlaps }
}

// WithNameMax lets the project view check that Claude Code can keep the sessions of each project's workers, with the
// file system's longest name nameMax measures (fsx.NameMax).
func WithNameMax(nameMax func(string) int) Option {
	return func(o *options) { o.nameMax = nameMax }
}

// Handlers returns the Connect handlers of the plan services, by path prefix.
func Handlers(s *store.Store, opts ...Option) map[string]http.Handler {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	out := map[string]http.Handler{}
	// The models the agents listed, so that a task spawned before the Circle opens may name one (circle_models.go).
	LoadLiveModels(o.home)
	opt := connect.WithInterceptors(WorkerGuard, Validate)
	p, h := planv1connect.NewProjectServiceHandler(&Projects{Store: s, Home: o.home, Pusher: o.pusher, NameMax: o.nameMax}, opt)
	out[p] = h
	wishes := &Wishes{Store: s, Leads: o.leads, Pages: o.pages, Language: o.language, Watchers: o.watchers,
		Workers: o.workers, Home: o.home, Load: o.load, FillModels: o.fillModels, Clock: o.clock, IfritWaits: o.ifritWaits,
		Overlaps: o.overlaps}
	if o.loadBroadcaster != nil {
		*o.loadBroadcaster = wishes.ChangeLoad
	}
	if o.leadBroadcaster != nil {
		*o.leadBroadcaster = wishes.ChangeLead
	}
	wishes.leadFailure.set(o.leadFailed)
	var told Told
	if o.leads != nil {
		told = wishes.Answered // The lead learns each answer, after the harness, and what it did.
	}
	p, h = planv1connect.NewWishServiceHandler(wishes, opt)
	out[p] = h
	if o.leads != nil {
		o.enlight = append(o.enlight, wishes.Enlightened) // The lead learns each request to investigate, after the harness.
	}
	questions := &Questions{Store: s, Answered: o.answered, Told: told, Enlightened: o.enlight, Settle: wishes.settle,
		Workers: o.workers, LaunchPlan: o.launch, Iterated: o.iterated, Home: wishes.home, Now: wishes.now}
	if o.leads != nil {
		questions.Wishes = wishes                               // The lead learns of an iteration no mockup task took on.
		questions.NoteEdited = wishes.NoteEdited                // The lead learns an answer's new note, once.
		questions.Woke = append(questions.Woke, wishes.Woke)    // And a question woken by hand, to check it.
		questions.Asked = append(questions.Asked, wishes.Asked) // And a worker's blocking question, to answer it if it may.
	}
	// Its request holds the files an answer hands the lead, as Tell's.
	p, h = planv1connect.NewQuestionServiceHandler(questions, opt, connect.WithReadMaxBytes(maxTellBytes))
	out[p] = h
	p, h = planv1connect.NewBlockServiceHandler(&Blocks{Store: s}, opt)
	out[p] = h
	marks := &Marks{Store: s, Answered: o.answered, Told: told, Settle: wishes.settle}
	if o.leads != nil {
		marks.Approved = wishes.Approved // The lead learns that the developer approved its decision, or a worker's.
	}
	p, h = planv1connect.NewMarkServiceHandler(marks, opt)
	out[p] = h
	p, h = planv1connect.NewSkillServiceHandler(&Skills{Store: s, Home: wishes.home()}, opt)
	out[p] = h
	p, h = planv1connect.NewInboxServiceHandler(&Inbox{Wishes: wishes}, opt)
	out[p] = h
	// Its request holds the files a message hands the lead (Tell): up to 10 of 20 MB each.
	p, h = planv1connect.NewLeadServiceHandler(&LeadService{Wishes: wishes, Usage: o.usage, Recheck: o.recheck}, opt,
		connect.WithReadMaxBytes(maxTellBytes))
	out[p] = h
	tilasms := &Tilasms{Store: s, Home: o.home, Show: o.show, URL: o.url, Marks: marks, Wake: wishes.Queued, Questions: questions,
		Publisher: o.publisher}
	p, h = planv1connect.NewTilasmServiceHandler(tilasms, opt)
	out[p] = h
	out[server.TilasmPrefix] = tilasms.Files()
	return out
}

// Validate checks every unary request against the rules of its proto, as the command line did before sending it.
var Validate = connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if m, ok := req.Any().(proto.Message); ok {
			if err := protovalidate.Validate(m); err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
		}
		return next(ctx, req)
	}
})

// write journals req, then runs fn, in one transaction. Store errors become Connect errors.
func write(ctx context.Context, s *store.Store, spec connect.Spec, req proto.Message, fn func(*store.Tx) error) error {
	return Status(s.Tx(ctx, func(tx *store.Tx) error {
		if err := tx.Journal(CallerActor(ctx), spec.Procedure, req); err != nil {
			return err
		}
		return fn(tx)
	}))
}

// Status gives a Connect code to the errors of the store.
func Status(err error) error {
	var cerr *connect.Error
	switch {
	case err == nil, errors.As(err, &cerr):
		return err
	case errors.Is(err, store.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, store.ErrDuplicate):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, ErrNoProject):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// Projects implements ProjectService.
type Projects struct {
	planv1connect.UnimplementedProjectServiceHandler
	Store *store.Store
	// Home is Djinn's data folder, which holds the developer's own settings of each project; empty: none are read.
	Home   string
	Pusher Pusher
	// NameMax measures the longest file name the file system holding a path takes (fsx.NameMax); nil: Djinn does not
	// check that Claude Code can keep its workers' sessions (sessionNotices).
	NameMax func(string) int
}

// fillProject adds to project what is computed on every read, and returns what Djinn finds in its configuration:
// project.to_fix counts the things to fix, project.first_fix says the first.
func (p *Projects) fillProject(ctx context.Context, project *planv1.Project, wantRef bool) (Settings, []*planv1.ProjectNotice, *planv1.ProjectReference) {
	filled := p.fillProjectFiles(ctx, project, wantRef)
	return filled.settings, filled.notices, filled.ref
}

// projectFilled is what fillProject reads of a project: its settings, the files they come from, where Djinn reads its
// configuration, its notices and its reference branch.
type projectFilled struct {
	settings  Settings
	repo, dev *planv1.ProjectSettings
	config    Config
	notices   []*planv1.ProjectNotice
	ref       *planv1.ProjectReference
}

// fillProjectFiles is fillProject, with the files the settings come from and where Djinn reads the configuration.
func (p *Projects) fillProjectFiles(ctx context.Context, project *planv1.Project, wantRef bool) projectFilled {
	if project == nil {
		return projectFilled{}
	}
	cfg := ProjectConfig(p.Home, project)
	files := readSettingsFilesConfig(p.Home, project, cfg)
	repo, dev, _, _ := loadSettingsFiles(files)
	settings := ResolveSettings(repo, dev)
	project.Push = settings.Push
	project.PushStrategy = settings.PushStrategy

	if p.Pusher != nil {
		if syncs, err := p.Pusher.Syncs(ctx, project); err == nil {
			project.Syncs = syncs
		}
	}
	notices, ref := p.projectNoticesWith(ctx, project, cfg, files, settings, wantRef)
	project.ToFix = countToFix(notices)
	project.FirstFix = firstFix(notices)
	return projectFilled{settings: settings, repo: repo, dev: dev, config: cfg, notices: notices, ref: ref}
}

func (p *Projects) wishForProject(ctx context.Context, projectID, wishNameOrID string) (*planv1.Wish, error) {
	if wishNameOrID != "" {
		if w, err := store.Get[*planv1.Wish](ctx, p.Store, wishNameOrID); err == nil {
			return w, nil
		}
		all, err := store.List[*planv1.Wish](ctx, p.Store, nil)
		if err != nil {
			return nil, err
		}
		for _, w := range all {
			if strings.EqualFold(w.GetId(), wishNameOrID) || strings.EqualFold(w.GetTitle(), wishNameOrID) {
				return w, nil
			}
		}
		return nil, fmt.Errorf("no wish %q", wishNameOrID)
	}

	wishes, err := store.List[*planv1.Wish](ctx, p.Store, nil)
	if err != nil {
		return nil, err
	}
	var bestActive, bestPaused, bestOther *planv1.Wish
	for _, w := range wishes {
		if !slices.Contains(w.GetProjectIds(), projectID) {
			continue
		}
		switch w.GetState() {
		case planv1.WishState_WISH_STATE_ACTIVE:
			if bestActive == nil || w.GetRank() < bestActive.GetRank() {
				bestActive = w
			}
		case planv1.WishState_WISH_STATE_PAUSED:
			if bestPaused == nil || (w.GetCreateTime() != nil && bestPaused.GetCreateTime() != nil && w.GetCreateTime().AsTime().After(bestPaused.GetCreateTime().AsTime())) {
				bestPaused = w
			}
		default:
			if bestOther == nil || (w.GetCreateTime() != nil && bestOther.GetCreateTime() != nil && w.GetCreateTime().AsTime().After(bestOther.GetCreateTime().AsTime())) {
				bestOther = w
			}
		}
	}
	if bestActive != nil {
		return bestActive, nil
	}
	if bestPaused != nil {
		return bestPaused, nil
	}
	return bestOther, nil
}

func (p *Projects) Add(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceAddRequest],
) (*connect.Response[planv1.ProjectServiceAddResponse], error) {
	dir, err := canonical(req.Msg.GetDirectory())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("directory: %w", err))
	}
	name := req.Msg.GetName()
	if name == "" {
		name = filepath.Base(dir)
	}
	remote := remoteOf(dir)
	project := &planv1.Project{
		Id: store.NewID(), Name: name, Directory: dir, Git: inGit(dir), Remote: remote, CreateTime: timestamppb.Now(),
	}
	err = write(ctx, p.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		same, err := store.List[*planv1.Project](ctx, tx, store.Where{"directory": dir})
		if err != nil {
			return err
		}
		if len(same) > 0 {
			return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf(
				"project %s already has this folder, case ignored: %s", same[0].GetName(), same[0].GetDirectory()))
		}
		// A project an imported wish named, still without a folder, is attached rather than added twice.
		if waiting, err := unattached(ctx, tx, remote, name); err != nil || waiting != nil {
			if err != nil {
				return err
			}
			waiting.Directory, waiting.Git = dir, project.GetGit()
			if waiting.GetRemote() == "" {
				waiting.Remote = remote
			}
			project = waiting
			return tx.Put(project)
		}
		// The unique index refuses a duplicate name anyway; checking first says which project has it.
		if same, err = store.List[*planv1.Project](ctx, tx, store.Where{"name": name}); err != nil {
			return err
		}
		if len(same) > 0 {
			return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf(
				"project %s already has this name, case ignored: %s", same[0].GetName(), same[0].GetDirectory()))
		}
		return tx.Put(project)
	})
	if err != nil {
		return nil, err
	}
	p.fillProject(ctx, project, false)
	return connect.NewResponse(&planv1.ProjectServiceAddResponse{Project: project}), nil
}

func (p *Projects) List(
	ctx context.Context, _ *connect.Request[planv1.ProjectServiceListRequest],
) (*connect.Response[planv1.ProjectServiceListResponse], error) {
	projects, err := store.List[*planv1.Project](ctx, p.Store, nil)
	if err != nil {
		return nil, Status(err)
	}
	// Each project's state takes a few git commands, a second or more each on a loaded Windows machine: the projects
	// fill side by side, or the window waits for their sum before it shows the wishes.
	var wg sync.WaitGroup
	for _, project := range projects {
		wg.Go(func() { p.fillProject(ctx, project, false) })
	}
	wg.Wait()
	return connect.NewResponse(&planv1.ProjectServiceListResponse{Projects: projects}), nil
}

func (p *Projects) Show(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceShowRequest],
) (*connect.Response[planv1.ProjectServiceShowResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	filled := p.fillProjectFiles(ctx, project, true)
	settings := filled.settings
	out := &planv1.ProjectServiceShowResponse{
		Project: project, Settings: SettingRows(filled.repo, filled.dev), Setup: settings.Setup, Checks: settings.Checks,
		WatchCommands: settings.WatchCommands, ServeCommands: settings.ServeCommands, Notices: filled.notices,
		Reference: filled.ref, WorkersBrief: settings.ChecksBrief(),
		Instructions: ResolveInstructions(ReadMachineInstructions(p.Home), filled.repo.GetInstructions(),
			filled.dev.GetInstructions()),
	}
	if dir := filled.config.Dir; dir != "" {
		// What cannot be read here is said by the notices already: the page shows nothing of it.
		if perms, _, err := ReadPermissions(cmp.Or(filled.config.ReferenceDir, dir)); err == nil {
			out.Permissions = perms
		}
		if read, err := ReadProjectConfig(dir); err == nil {
			out.Containers = read.Config.GetContainers()
		}
	}
	out.RepositoryFile, out.DeveloperFile = settingsFiles(p.Home, project)
	if watches, err := store.List[*planv1.ConfigWatch](ctx, p.Store, store.Where{"project_id": project.GetId()}); err == nil && len(watches) > 0 {
		out.Watch = watches[0]
	}
	if changes, err := ProjectChanges(ctx, p.Store, project.GetId()); err == nil {
		out.Changes = changes[:min(len(changes), configChangesShow)]
	}
	return connect.NewResponse(out), nil
}

func (p *Projects) Push(
	ctx context.Context, req *connect.Request[planv1.ProjectServicePushRequest],
) (*connect.Response[planv1.ProjectServicePushResponse], error) {
	if p.Pusher == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("push is unavailable"))
	}
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	branch, wishName := req.Msg.GetBranch(), req.Msg.GetWish()
	if branch != "" && wishName == "" {
		// The branch says whose it is.
		syncs, err := p.Pusher.Syncs(ctx, project)
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		for _, sync := range syncs {
			if sync.GetBranch() == branch {
				wishName = sync.GetWishId()
			}
		}
	}
	wish, err := p.wishForProject(ctx, project.GetId(), wishName)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if wish == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("no wish for project %s", project.GetName()))
	}
	push, err := p.Pusher.Push(ctx, wish.GetId(), project.GetId(), branch)
	if errors.Is(err, ErrUpToDate) {
		return connect.NewResponse(&planv1.ProjectServicePushResponse{UpToDate: true}), nil
	}
	if err != nil {
		var cerr *connect.Error
		if errors.As(err, &cerr) {
			return nil, cerr
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&planv1.ProjectServicePushResponse{Push: push}), nil
}

func (p *Projects) SetPush(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceSetPushRequest],
) (*connect.Response[planv1.ProjectServiceSetPushResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	err = write(ctx, p.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		return SaveDeveloperPush(p.Home, project.GetId(), req.Msg.GetPush())
	})
	if err != nil {
		return nil, Status(err)
	}
	p.fillProject(ctx, project, false)
	return connect.NewResponse(&planv1.ProjectServiceSetPushResponse{Project: project}), nil
}

func (p *Projects) PushStrategy(
	ctx context.Context, req *connect.Request[planv1.ProjectServicePushStrategyRequest],
) (*connect.Response[planv1.ProjectServicePushStrategyResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	if req.Msg.Strategy != nil && req.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_UNSPECIFIED {
		err = write(ctx, p.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
			if req.Msg.GetStrategy() == planv1.PushStrategy_PUSH_STRATEGY_AZIMA {
				if err := refuseProjectSwitchToAzima(ctx, tx, project.GetId()); err != nil {
					return err
				}
			}
			return SaveDeveloperPushStrategy(p.Home, project.GetId(), req.Msg.GetStrategy())
		})
		if err != nil {
			return nil, Status(err)
		}
	}
	repo, dev, _, _ := loadSettings(p.Home, project)
	settings := ResolveSettings(repo, dev)
	return connect.NewResponse(&planv1.ProjectServicePushStrategyResponse{
		Strategy: settings.PushStrategy,
		Source:   settings.PushStrategyFrom,
	}), nil
}

// Allow shows the watcher and serve commands the developer allows in a project for themselves, or allows one, or takes
// one back: in their own settings file, never in the repository.
func (p *Projects) Allow(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceAllowRequest],
) (*connect.Response[planv1.ProjectServiceAllowResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	out := &planv1.ProjectServiceAllowResponse{DeveloperFile: DeveloperSettingsFile(p.Home, project.GetId())}
	if req.Msg.Watch != nil && req.Msg.Serve != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("--watch or --serve: one command at a time"))
	}
	dev, err := ReadSettings(out.DeveloperFile)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	out.WatchCommands, out.ServeCommands = dev.GetWatchCommands(), dev.GetServeCommands()
	if req.Msg.Watch == nil && req.Msg.Serve == nil {
		if req.Msg.GetRevoke() {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("--revoke takes back the command --watch or --serve names"))
		}
		return connect.NewResponse(out), nil
	}
	err = write(ctx, p.Store, req.Spec(), req.Msg, func(*store.Tx) error {
		var err error
		if req.Msg.Serve != nil {
			out.ServeCommands, err = AllowServe(p.Home, project.GetId(), req.Msg.GetServe(), req.Msg.GetRevoke())
		} else {
			out.WatchCommands, err = AllowWatch(p.Home, project.GetId(), req.Msg.GetWatch(), req.Msg.GetRevoke())
		}
		if err != nil {
			return connect.NewError(connect.CodeFailedPrecondition, err)
		}
		return nil
	})
	if err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(out), nil
}

// Gates shows the gates a project declares in its djinn.yaml, as Djinn applies them on this machine, or turns one
// off or back on for the developer: in their own settings file, never in the repository.
func (p *Projects) Gates(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceGatesRequest],
) (*connect.Response[planv1.ProjectServiceGatesResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	if req.Msg.Off != nil && req.Msg.On != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("--off or --on: one gate at a time"))
	}
	if req.Msg.Off != nil || req.Msg.On != nil {
		err = write(ctx, p.Store, req.Spec(), req.Msg, func(*store.Tx) error {
			if req.Msg.Off != nil && !slices.ContainsFunc(declaredGates(p.Home, project), func(g *djinnv1.ProjectGate) bool {
				return g.GetName() == req.Msg.GetOff()
			}) {
				return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the project declares no gate %s", req.Msg.GetOff()))
			}
			if _, err := GatesOff(p.Home, project.GetId(), cmp.Or(req.Msg.GetOff(), req.Msg.GetOn()), req.Msg.On != nil); err != nil {
				return connect.NewError(connect.CodeFailedPrecondition, err)
			}
			return nil
		})
		if err != nil {
			return nil, Status(err)
		}
	}
	config := ProjectConfig(p.Home, project)
	gates := projectGatesIn(p.Home, project, config.Dir)
	return connect.NewResponse(&planv1.ProjectServiceGatesResponse{
		Gates: gates.Gates, File: gates.File, GatesOff: gates.Off, Warnings: gates.Warnings, OffGates: gates.OffGates,
		DeveloperFile: DeveloperSettingsFile(p.Home, project.GetId()),
		Read:          gatesReadLine(config, gates.File), Ref: config.Ref, Commit: config.Commit,
		ConfigBranch: config.ConfigBranch, ConfigBranchMissing: config.ConfigBranchMissing(),
	}), nil
}

// gatesReadLine is the line djinn project gates gives first (W191): where Djinn read the project's gates, config, and the
// file it found there, file, or that it found none; then what the developer's config_branch changes. An empty answer
// could not tell no config_branch from no file from a branch gone (W189).
func gatesReadLine(config Config, file string) string {
	if config.Dir == "" {
		return "The project has no folder on this machine: Djinn reads no gate."
	}
	where := "in the project's folder " + config.Folder
	if config.FromReference() {
		where = "on " + config.Ref + " (" + abbrev(config.Commit) + ")"
	}
	var b strings.Builder
	if file == "" {
		fmt.Fprintf(&b, "No %s nor %s %s: the project declares no gate.", ProjectConfigFiles[0],
			filepath.ToSlash(ProjectConfigFiles[1]), where)
	} else {
		fmt.Fprintf(&b, "Read %s %s.", file, where)
	}
	switch {
	case config.ConfigBranchMissing():
		fmt.Fprintf(&b, " Your config_branch %s is not on the remote (merged and deleted, or not fetched yet): Djinn "+
			"reads the reference branch instead.", config.ConfigBranch)
	case config.ConfigBranch != "":
		fmt.Fprintf(&b, " It is your config_branch %s, to try it before it merges; the reference branch is %s.",
			config.ConfigBranch, cmp.Or(config.ReferenceRef, "the project's folder"))
	default:
		b.WriteString(" You name no config_branch.")
	}
	return b.String()
}

// abbrev is commit cut to 10 characters, as a line names it.
func abbrev(commit string) string {
	if len(commit) > 10 {
		return commit[:10]
	}
	return commit
}

// declaredGates are the valid gates project declares, those turned off among them.
func declaredGates(home string, project *planv1.Project) []*djinnv1.ProjectGate {
	dir := ConfigDir(home, project)
	if dir == "" {
		return nil
	}
	read, _ := ReadProjectConfig(dir)
	return read.Config.GetGates()
}

// ForgetSync forgets the sync of a branch with nothing to push: the project's syncs leave it out until it moves.
func (p *Projects) ForgetSync(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceForgetSyncRequest],
) (*connect.Response[planv1.ProjectServiceForgetSyncResponse], error) {
	if p.Pusher == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("push is unavailable"))
	}
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	switch err := p.Pusher.ForgetSync(ctx, project, req.Msg.GetBranch()); {
	case errors.Is(err, store.ErrNotFound):
		return nil, connect.NewError(connect.CodeNotFound, err)
	case err != nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&planv1.ProjectServiceForgetSyncResponse{}), nil
}

// Pull brings a branch Djinn pushes, or every one, up to its remote's when it is behind it: a fast-forward only.
func (p *Projects) Pull(
	ctx context.Context, req *connect.Request[planv1.ProjectServicePullRequest],
) (*connect.Response[planv1.ProjectServicePullResponse], error) {
	if p.Pusher == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("pull is unavailable"))
	}
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	pulls, err := p.Pusher.Pull(ctx, project, req.Msg.GetBranch())
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, connect.NewError(connect.CodeNotFound, err)
	case err != nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&planv1.ProjectServicePullResponse{Pulls: pulls}), nil
}

// Branches lists the local branches of a project's repository, the latest commit first, without the branches of
// Djinn's tasks: where a wish's work may land.
func (p *Projects) Branches(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceBranchesRequest],
) (*connect.Response[planv1.ProjectServiceBranchesResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	out := &planv1.ProjectServiceBranchesResponse{}
	dir := project.GetDirectory()
	if !project.GetGit() || dir == "" {
		return connect.NewResponse(out), nil
	}
	out.CheckedOut = CheckedOutBranch(ctx, dir)
	out.Reference, _ = ReferenceName(ctx, p.Home, project)
	if req.Msg.GetReference() {
		if remote := remoteName(ctx, dir); remote != "" {
			if out.Branches, err = remoteBranches(ctx, dir, remote); err != nil {
				return nil, connect.NewError(connect.CodeFailedPrecondition, err)
			}
			return connect.NewResponse(out), nil
		}
	}
	refs, err := gitOut(ctx, dir, "for-each-ref", "--sort=-committerdate", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	tasks, err := store.List[*planv1.Task](ctx, p.Store, nil)
	if err != nil {
		return nil, Status(err)
	}
	workers := map[string]bool{}
	for _, t := range tasks {
		if t.GetBranch() != "" && strings.EqualFold(t.GetProjectId(), project.GetId()) && !IsAzima(t) {
			workers[strings.ToLower(t.GetBranch())] = true
		}
	}
	for _, b := range strings.Fields(refs) {
		if !workers[strings.ToLower(b)] {
			out.Branches = append(out.Branches, b)
		}
	}
	return connect.NewResponse(out), nil
}

// remoteBranches are the branches of remote as the repository in dir last fetched them, without the remote's name,
// the latest commit first: its HEAD left out.
func remoteBranches(ctx context.Context, dir, remote string) ([]string, error) {
	refs, err := gitOut(ctx, dir, "for-each-ref", "--sort=-committerdate", "--format=%(refname)", "refs/remotes/"+remote+"/")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ref := range strings.Fields(refs) {
		if b := strings.TrimPrefix(ref, "refs/remotes/"+remote+"/"); b != "HEAD" {
			out = append(out, b)
		}
	}
	return out, nil
}

// SetBranch writes the reference branch the developer chooses for a project as main_branch in their own settings
// file, or takes it back with unset: never in the repository. With config, the branch Djinn reads the configuration
// on instead, as config_branch. A branch the repository does not hold is refused.
func (p *Projects) SetBranch(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceSetBranchRequest],
) (*connect.Response[planv1.ProjectServiceSetBranchResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	branch := req.Msg.GetBranch()
	switch {
	case branch == "" && !req.Msg.GetUnset():
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name a branch, or take yours back with --unset"))
	case branch != "" && req.Msg.GetUnset():
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a branch or --unset: not both"))
	case !project.GetGit() || project.GetDirectory() == "":
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("project %s is no Git repository on this machine: it has no reference branch", project.GetName()))
	case p.Pusher == nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the reference branch is unavailable"))
	}
	if branch != "" {
		if _, _, err := p.Pusher.Reference(ctx, project, branch); err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
	}
	save := SaveDeveloperMainBranch
	if req.Msg.GetConfig() {
		save = SaveDeveloperConfigBranch
	}
	err = write(ctx, p.Store, req.Spec(), req.Msg, func(*store.Tx) error {
		if err := save(p.Home, project.GetId(), branch); err != nil {
			return connect.NewError(connect.CodeFailedPrecondition, err)
		}
		return nil
	})
	if err != nil {
		return nil, Status(err)
	}
	settings, _ := LoadSettings(p.Home, project)
	return connect.NewResponse(&planv1.ProjectServiceSetBranchResponse{
		Reference:     p.projectReference(ctx, project, settings.MainBranch, settings.MainBranchFrom),
		DeveloperFile: DeveloperSettingsFile(p.Home, project.GetId()),
	}), nil
}

func (p *Projects) Acknowledge(
	ctx context.Context, req *connect.Request[planv1.ProjectServiceAcknowledgeRequest],
) (*connect.Response[planv1.ProjectServiceAcknowledgeResponse], error) {
	project, err := ProjectNamed(ctx, p.Store, req.Msg.GetProject())
	if err != nil {
		return nil, Status(err)
	}
	which := req.Msg.GetChange()
	if which != "" && len(which) < 7 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name a change by its identifier, or 7 characters of its commit at least"))
	}
	var seen []*planv1.ConfigChange
	err = write(ctx, p.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		changes, err := ProjectChanges(ctx, tx, project.GetId())
		if err != nil {
			return err
		}
		found := false
		for _, c := range changes {
			if which != "" && !strings.EqualFold(c.GetId(), which) && !strings.HasPrefix(c.GetCommit(), strings.ToLower(which)) {
				continue
			}
			found = true
			if !Waits(c) {
				continue
			}
			c.SeenTime = timestamppb.Now()
			if err := tx.Put(c); err != nil {
				return err
			}
			seen = append(seen, c)
		}
		if which != "" && !found {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("no change %s in the journal of %s", which, project.GetName()))
		}
		return nil
	})
	if err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.ProjectServiceAcknowledgeResponse{Changes: seen}), nil
}

// refuseProjectSwitchToAzima refuses making per azima the push strategy of the project projectID while a wish of it
// that takes the project's strategy, not granted, has azimas that wait for each other (RefuseSwitchToAzima), or work
// the switch would strand (RefuseStranding).
func refuseProjectSwitchToAzima(ctx context.Context, tx *store.Tx, projectID string) error {
	wishes, err := store.List[*planv1.Wish](ctx, tx, nil)
	if err != nil {
		return err
	}
	for _, w := range wishes {
		if w.GetPushStrategy() != planv1.PushStrategy_PUSH_STRATEGY_UNSPECIFIED || w.GetState() == planv1.WishState_WISH_STATE_GRANTED ||
			!slices.Contains(w.GetProjectIds(), projectID) {
			continue
		}
		tasks, err := store.List[*planv1.Task](ctx, tx, store.Where{"wish_id": w.GetId()})
		if err != nil {
			return err
		}
		if deps := AzimaDependencies(tasks); len(deps) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
				"per azima refused: the azimas of wish %q depend on each other (%s)", w.GetTitle(), AzimaDependenciesText(deps)))
		}
		if err := RefuseStranding(w, tasks, planv1.PushStrategy_PUSH_STRATEGY_AZIMA); err != nil {
			return err
		}
	}
	return nil
}

// unattached returns the project without a folder that has this remote, or else this name, case ignored; nil
// when there is none.
func unattached(ctx context.Context, tx *store.Tx, remote, name string) (*planv1.Project, error) {
	all, err := store.List[*planv1.Project](ctx, tx, store.Where{"directory": ""})
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if sameRemote(p.GetRemote(), remote) {
			return p, nil
		}
	}
	for _, p := range all {
		if strings.EqualFold(p.GetName(), name) {
			return p, nil
		}
	}
	return nil, nil
}

// canonical returns the absolute path of the folder dir, with its symbolic links resolved.
func canonical(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%q is not an absolute path", dir)
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", dir)
	}
	return filepath.Clean(dir), nil
}

// inGit tells whether dir is inside a Git repository: dir or a parent holds .git, a directory or, in a worktree
// or a submodule, a file.
func inGit(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// Wishes implements WishService.
type Wishes struct {
	planv1connect.UnimplementedWishServiceHandler
	Store *store.Store
	// Leads runs the leads' terminals; nil where djinn up does not serve them, and Resume is then unavailable.
	Leads Leads
	// Pages renders the wishes' pages and keeps the synced ones up to date; nil where djinn up does not run them,
	// and Sync is then unavailable.
	Pages *Pages
	// Language of the texts Djinn writes in the plan for the developer; English when empty.
	Language string
	// Watchers starts the watcher of a wish made from a template; nil where djinn up does not run tasks, and the
	// lead is then told to start it.
	Watchers SpawnWatcher
	// Workers stops the workers of a paused wish, and wakes the scheduler for an active one; nil where djinn up does
	// not run tasks.
	Workers WishWorkers
	// Home is Djinn's data folder, which holds the tilasms' files; empty: a wish with tilasms neither exports nor
	// imports.
	Home string
	// Load reports Djinn's current load notch; nil where djinn up does not run machine monitoring.
	Load func() djinnv1.LoadNotch
	// FillModels fills forecast models on tasks for Watch.
	FillModels func(context.Context, []*planv1.Task)
	// Clock gives the wishes their time; nil uses time.Now.
	Clock func() time.Time
	// IfritWaits says who waits for the gates the lit ifrits hold, in the briefs; nil where djinn up runs no gates.
	IfritWaits IfritWaits
	// Overlaps writes a wish's Overlaps section, from its tasks' worktrees; nil where djinn up runs no tasks.
	Overlaps Overlaps

	watch       watchers    // the open Watch streams
	leadFailure leadFailure // why the lead's last start failed, for LeadService.Get
}

func (w *Wishes) now() time.Time {
	if w == nil || w.Clock == nil {
		return time.Now()
	}
	return w.Clock()
}

func (w *Wishes) Make(
	ctx context.Context, req *connect.Request[planv1.WishServiceMakeRequest],
) (*connect.Response[planv1.WishServiceMakeResponse], error) {
	var wish *planv1.Wish
	err := write(ctx, w.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		wish, err = makeWish(ctx, tx, req.Msg, w.Home, w.Language)
		return err
	})
	if err != nil {
		return nil, err
	}
	if req.Msg.GetPrompt() != "" {
		// The one lead names a wish made from a request, and plans it.
		e := &planv1.LeadEvent{
			Kind: planv1.LeadEventKind_LEAD_EVENT_KIND_REQUEST, WishId: wish.GetId(),
			Text: MadeLine(wish, req.Msg.GetTitle() == ""),
		}
		if err := w.Notify(ctx, e); err != nil {
			logx.L().Error("tell the lead about a wish made from a request", "wish", wish.GetId(), "err", err)
		}
	}
	return connect.NewResponse(&planv1.WishServiceMakeResponse{Wish: wish}), nil
}

// MadeLine is the line that tells the lead a wish was made from a request: it names it when its title is
// provisional, and plans it from its brief, which holds the request whole. Short enough for a digest's line.
func MadeLine(wish *planv1.Wish, provisional bool) string {
	if provisional {
		return fmt.Sprintf("Djinn: a wish was made from a request: name it, djinn wish rename %s \"<title>\", then plan "+
			"it from its brief, which holds the request.", wish.GetId())
	}
	return fmt.Sprintf("Djinn: a wish was made from a request: plan it from djinn wish brief %s, which holds the "+
		"request whole.", wish.GetId())
}

// makeWish stores the wish req asks for in tx: last by rank among the active ones, or first among the paused ones,
// with its request in a creation block. Its texts are in language. The caller journals the command, whose identifier the wish takes.
func makeWish(ctx context.Context, tx *store.Tx, req *planv1.WishServiceMakeRequest, home, language string) (*planv1.Wish, error) {
	title := req.GetTitle()
	if title == "" {
		title = locales.T(language, "wish.provisional_title", nil)
	}
	wish := &planv1.Wish{
		// Reuse the creation command's UUID to identify it exactly after a rename or export, with no extra field.
		Id: tx.JournalID(), Title: title, CreateTime: timestamppb.Now(),
		PushStrategy: req.GetPushStrategy(),
	}
	put := func() error {
		if err := tx.Put(wish); err != nil {
			return err
		}
		if prompt := req.GetPrompt(); prompt != "" {
			return tx.Put(&planv1.Block{
				Id: store.NewID(), WishId: wish.GetId(), Kind: creationKind,
				Title: locales.T(language, "wish.original_request", nil), Content: prompt,
				MediaType: "text/markdown", Position: gap,
				CreateTime: wish.GetCreateTime(), UpdateTime: wish.GetCreateTime(),
			})
		}
		return nil
	}
	for _, id := range req.GetProjectIds() {
		project, err := store.Get[*planv1.Project](ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(wish.GetProjectIds(), project.GetId()) {
			wish.ProjectIds = append(wish.ProjectIds, project.GetId())
		}
	}
	if err := integrationBranches(ctx, tx, home, wish); err != nil {
		return nil, err
	}
	// A wish made paused comes first among the paused ones.
	paused := func() (*planv1.Wish, error) {
		wish.State = planv1.WishState_WISH_STATE_PAUSED
		if err := setAside(ctx, tx, wish); err != nil {
			return nil, err
		}
		return wish, put()
	}
	if req.GetPaused() {
		return paused()
	}
	actives, err := ActiveWishes(ctx, tx)
	if err != nil {
		return nil, err
	}
	if len(actives) >= MaxActive {
		// Three wishes are active: the new one waits, paused, until you make it active.
		return paused()
	}
	if err := renumber(tx, actives); err != nil {
		return nil, err
	}
	wish.State, wish.Rank = planv1.WishState_WISH_STATE_ACTIVE, int32(len(actives)+1)
	return wish, put()
}

func (w *Wishes) List(
	ctx context.Context, _ *connect.Request[planv1.WishServiceListRequest],
) (*connect.Response[planv1.WishServiceListResponse], error) {
	wishes, err := store.List[*planv1.Wish](ctx, w.Store, nil)
	if err != nil {
		return nil, Status(err)
	}
	wishes = sorted(wishes)
	if err := fill(ctx, w.Store, wishes...); err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.WishServiceListResponse{Wishes: wishes}), nil
}

// Allow gives the wish's workers a right in one of its projects, or takes it back with ALLOWANCE_NONE.
func (w *Wishes) Allow(
	ctx context.Context, req *connect.Request[planv1.WishServiceAllowRequest],
) (*connect.Response[planv1.WishServiceAllowResponse], error) {
	var wish *planv1.Wish
	err := write(ctx, w.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		if wish, err = store.Get[*planv1.Wish](ctx, tx, req.Msg.GetWishId()); err != nil {
			return err
		}
		id := req.Msg.GetProjectId()
		ids := wish.GetProjectIds()
		switch {
		case id == "" && len(ids) != 1:
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(
				"the wish has %d projects: name one with --project-id", len(ids)))
		case id == "":
			id = ids[0]
		}
		i := slices.IndexFunc(ids, func(p string) bool { return strings.EqualFold(p, id) })
		if i < 0 {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("project %s is not one of the wish's projects", id))
		}
		id = ids[i]
		wish.Allowances = slices.DeleteFunc(wish.Allowances, func(a *planv1.ProjectAllowance) bool { return a.GetProjectId() == id })
		if mode := req.Msg.GetMode(); mode != planv1.Allowance_ALLOWANCE_NONE {
			wish.Allowances = append(wish.Allowances, &planv1.ProjectAllowance{ProjectId: id, Allowance: mode})
		}
		return tx.Put(wish)
	})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, w.Store, wish); err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.WishServiceAllowResponse{Wish: wish}), nil
}

// Describe sets the wish's description, in place of what it had; empty takes it back to the title.
func (w *Wishes) Describe(
	ctx context.Context, req *connect.Request[planv1.WishServiceDescribeRequest],
) (*connect.Response[planv1.WishServiceDescribeResponse], error) {
	var wish *planv1.Wish
	err := write(ctx, w.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		if wish, err = store.Get[*planv1.Wish](ctx, tx, req.Msg.GetWishId()); err != nil {
			return err
		}
		wish.Description = strings.TrimSpace(req.Msg.GetText())
		if wish.Description == strings.TrimSpace(wish.GetTitle()) {
			wish.Description = "" // The title stands for it already.
		}
		return tx.Put(wish)
	})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, w.Store, wish); err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.WishServiceDescribeResponse{Wish: wish}), nil
}

// Rename sets the wish's title, in place of what it had.
func (w *Wishes) Rename(
	ctx context.Context, req *connect.Request[planv1.WishServiceRenameRequest],
) (*connect.Response[planv1.WishServiceRenameResponse], error) {
	title := strings.TrimSpace(req.Msg.GetTitle())
	if title == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("title is required"))
	}
	var wish *planv1.Wish
	err := write(ctx, w.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		if wish, err = store.Get[*planv1.Wish](ctx, tx, req.Msg.GetWishId()); err != nil {
			return err
		}
		wish.Title = title
		return tx.Put(wish)
	})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, w.Store, wish); err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.WishServiceRenameResponse{Wish: wish}), nil
}

// Icon sets the wish's icon, a name of the bank, in place of what it had; empty takes it back to its mark. A name
// outside the bank is refused, with how to find one.
func (w *Wishes) Icon(
	ctx context.Context, req *connect.Request[planv1.WishServiceIconRequest],
) (*connect.Response[planv1.WishServiceIconResponse], error) {
	name := strings.ToLower(strings.TrimSpace(req.Msg.GetName()))
	if name != "" && !wishicons.Known(name) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(
			"%q is not an icon of the bank: djinn wish icons --search <word> lists those that fit a word", name))
	}
	var wish *planv1.Wish
	err := write(ctx, w.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		if wish, err = store.Get[*planv1.Wish](ctx, tx, req.Msg.GetWishId()); err != nil {
			return err
		}
		wish.Icon = name
		return tx.Put(wish)
	})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, w.Store, wish); err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.WishServiceIconResponse{Wish: wish}), nil
}

// Icons lists the bank of wish icons, or the icons whose words hold every word searched.
func (w *Wishes) Icons(
	_ context.Context, req *connect.Request[planv1.WishServiceIconsRequest],
) (*connect.Response[planv1.WishServiceIconsResponse], error) {
	var icons []*planv1.WishIcon
	for _, icon := range wishicons.Search(req.Msg.GetSearch()) {
		icons = append(icons, &planv1.WishIcon{Name: icon.Name, Family: icon.Family, Words: icon.En, WordsFr: icon.Fr})
	}
	return connect.NewResponse(&planv1.WishServiceIconsResponse{Icons: icons}), nil
}

// AddProject adds a project, named or by identifier, to the wish, with its integration branch there as Make records
// one: the project's reference branch. A project already in the wish is refused.
func (w *Wishes) AddProject(
	ctx context.Context, req *connect.Request[planv1.WishServiceAddProjectRequest],
) (*connect.Response[planv1.WishServiceAddProjectResponse], error) {
	var wish *planv1.Wish
	err := write(ctx, w.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		if wish, err = store.Get[*planv1.Wish](ctx, tx, req.Msg.GetWishId()); err != nil {
			return err
		}
		project, err := ProjectNamed(ctx, tx, req.Msg.GetProjectId())
		if err != nil {
			return err
		}
		if slices.ContainsFunc(wish.GetProjectIds(), func(id string) bool { return strings.EqualFold(id, project.GetId()) }) {
			return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("project %s is already in wish %q",
				project.GetName(), wish.GetTitle()))
		}
		wish.ProjectIds = append(wish.ProjectIds, project.GetId())
		integrationBranch(ctx, w.Home, wish, project)
		return tx.Put(wish)
	})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, w.Store, wish); err != nil {
		return nil, Status(err)
	}
	return connect.NewResponse(&planv1.WishServiceAddProjectResponse{Wish: wish}), nil
}

// AllowanceOf is the right wish allows its workers in the project projectID: ALLOWANCE_NONE when it allows none.
func AllowanceOf(wish *planv1.Wish, projectID string) planv1.Allowance {
	for _, a := range wish.GetAllowances() {
		if strings.EqualFold(a.GetProjectId(), projectID) && a.GetAllowance() != planv1.Allowance_ALLOWANCE_UNSPECIFIED {
			return a.GetAllowance()
		}
	}
	return planv1.Allowance_ALLOWANCE_NONE
}

// Questions implements QuestionService.
type Questions struct {
	planv1connect.UnimplementedQuestionServiceHandler
	Store *store.Store
	// Answered are called with a question once its answer is stored.
	Answered []AnswerHook
	// Told, when set, is called next, with what they did.
	Told Told
	// NoteEdited, when set, is called with a question whose answer kept its choice and changed its note only, with
	// the note it had: the hooks do not run again, the lead hears of the note.
	NoteEdited func(ctx context.Context, q *planv1.Question, was string)
	// Enlightened are called with a question once a request to investigate it is stored, with its note.
	Enlightened []func(ctx context.Context, q *planv1.Question, note string)
	// Woke are called with a question woken by hand once it is stored (Sleep): the scheduler tells of the others.
	Woke []func(ctx context.Context, q *planv1.Question)
	// Asked are called with a question once it is stored: the lead hears of a blocking one (Wishes.Asked).
	Asked []func(ctx context.Context, q *planv1.Question)
	// Settle, when set, acts on an answer in the transaction that stores it, and returns what follows once it is
	// stored, if anything: a question that routes a request files it, or makes its wish.
	Settle Settle
	// Workers tells whether a task is running.
	Workers WishWorkers
	// LaunchPlan, when set, launches the task an answered question's option planned (Launch).
	LaunchPlan LaunchPlan
	// Iterated are called with a question once an iteration round is stored on it: the harness starts its mockup
	// task, and says its code.
	Iterated []IterateHook
	// Wishes, when set, tells the lead of an iteration no mockup task took on.
	Wishes *Wishes
	// Home is Djinn's data folder, where the files handed with an answer are kept (KeepFiles); Now stamps them. Nil:
	// no folder, and time.Now.
	Home func() string
	Now  func() time.Time
}

// AnswerHook is called with a question once its answer is stored. It says what it did with the answer, for the
// wish's lead: "Djinn started W12: …"; "" when the answer is the lead's to act on.
type AnswerHook func(ctx context.Context, q *planv1.Question) string

// Told tells the wish's lead that q was answered, did saying what the hooks did with the answer; was is the answer it
// replaced, when the developer changed their choice, or nil.
type Told func(ctx context.Context, q *planv1.Question, was *planv1.Answer, did string)

// afterAnswer calls hooks with q, its answer stored, then told, when set, with what they did; was is the answer it
// replaced, or nil.
func afterAnswer(ctx context.Context, hooks []AnswerHook, told Told, q *planv1.Question, was *planv1.Answer) {
	var did []string
	for _, f := range hooks {
		if d := f(ctx, proto.CloneOf(q)); d != "" {
			did = append(did, d)
		}
	}
	if told != nil {
		if was != nil {
			was = proto.CloneOf(was)
		}
		told(ctx, proto.CloneOf(q), was, strings.Join(did, "; "))
	}
}

// Settle acts on the answer of q in tx, the transaction that stores it, and may change q before it is stored. It
// returns what follows once the answer is stored, if anything.
type Settle func(ctx context.Context, tx *store.Tx, q *planv1.Question) (func(context.Context), error)

// settled runs settle on q when there is one.
func settled(ctx context.Context, settle Settle, tx *store.Tx, q *planv1.Question) (func(context.Context), error) {
	if settle == nil {
		return nil, nil
	}
	return settle(ctx, tx, q)
}

// MoveOptions are the options of a move asked without any: done (A), or not yet (B). A plan given without an option
// goes under Done, and a yes or a no answers Done or Not yet.
var MoveOptions = []string{"Done", "Not yet"}

// defaultMove tells whether q is a move with the default options MoveOptions.
func defaultMove(q *planv1.Question) bool {
	return q.GetMove() && slices.Equal(q.GetOptions(), MoveOptions)
}

// maxCode is the last code a wish can give: the codes follow ^Q[0-9]{2,3}$.
const maxCode = 999

func (q *Questions) Ask(
	ctx context.Context, req *connect.Request[planv1.QuestionServiceAskRequest],
) (*connect.Response[planv1.QuestionServiceAskResponse], error) {
	m := req.Msg
	question := &planv1.Question{
		Id: store.NewID(), WishId: req.Msg.GetWishId(), Text: req.Msg.GetText(), Options: req.Msg.GetOptions(),
		Context: m.GetContext(), Recommendation: req.Msg.GetRecommendation(), CreateTime: timestamppb.Now(),
		Icon: req.Msg.GetIcon(), TaskId: req.Msg.GetTaskId(), Before: strings.TrimSpace(req.Msg.GetBefore()),
		Move: req.Msg.GetMove(), Wait: req.Msg.GetWait(),
	}
	if question.GetMove() && len(question.GetOptions()) == 0 {
		question.Options = slices.Clone(MoveOptions) // Decision Q888 B: the window shows them as choices.
	}
	if err := checkIcon(question.GetIcon()); err != nil {
		return nil, err
	}
	caller := CallerFromContext(ctx)
	if question.GetWait() && (caller == nil || question.GetTaskId() == "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New(
			"--wait is for a worker, about its own task: a question of the lead or the developer blocks no worker"))
	}
	var linkWarnings []string // A tilasm link that names no tilasm, left as written.
	err := write(ctx, q.Store, req.Spec(), m, func(tx *store.Tx) error {
		if _, err := store.Get[*planv1.Wish](ctx, tx, question.GetWishId()); err != nil {
			return err
		}
		if err := taskOfWish(ctx, tx, question.GetWishId(), question.GetTaskId()); err != nil {
			return err
		}
		var err error
		if question.AboutTaskId, err = aboutTask(ctx, tx, question.GetWishId(), req.Msg.GetAbout()); err != nil {
			return err
		}
		if err := setPlans(ctx, tx, question, m.GetPlan(), false); err != nil {
			return err
		}
		if caller != nil && question.GetTaskId() != "" {
			task, err := store.Get[*planv1.Task](ctx, tx, question.GetTaskId())
			if err != nil {
				return err
			}
			if err := askedBy(ctx, tx, task, question, question.GetWait()); err != nil {
				return err
			}
			if question.GetWait() && question.GetAboutTaskId() == "" {
				question.AboutTaskId = task.GetId() // The window shows it with the task that waits for it.
			}
		}
		if len(m.GetSleepUntil()) > 0 {
			if err := sleepUntil(ctx, tx, question, m.GetSleepUntil(), question.GetCreateTime().AsTime()); err != nil {
				return err
			}
		}
		if linkWarnings, err = linkTilasms(ctx, tx, question); err != nil {
			return err
		}
		if err := Ask(ctx, tx, question); err != nil {
			return err
		}
		return setHolds(ctx, tx, question, m.GetHolds())
	})
	if err != nil {
		return nil, err
	}
	for _, f := range q.Asked {
		f(ctx, proto.CloneOf(question))
	}
	return connect.NewResponse(&planv1.QuestionServiceAskResponse{
		Question: question, Warnings: append(ContextWarnings(question.GetContext()), linkWarnings...),
	}), nil
}

func (q *Questions) taskRuns(t *planv1.Task) bool {
	if working(t) {
		return true
	}
	if q.Workers != nil && q.Workers.HasRun(t.GetId()) {
		return true
	}
	return false
}

// NextQuestionCode is the code of a new question of the wish wishID: Q01, Q02…
// The number after the highest one its questions have or its retired codes had (Wish.retired_codes),
// so that a code is never given twice, deleted or moved.
func NextQuestionCode(ctx context.Context, r store.Reader, wishID string) (string, error) {
	wish, err := store.Get[*planv1.Wish](ctx, r, wishID)
	if err != nil {
		return "", err
	}
	asked, err := store.List[*planv1.Question](ctx, r, store.Where{"wish_id": wishID})
	if err != nil {
		return "", err
	}
	last := 0
	for _, a := range asked {
		var n int
		if _, err := fmt.Sscanf(a.GetCode(), "Q%d", &n); err == nil && n > last {
			last = n
		}
	}
	for _, code := range wish.GetRetiredCodes() {
		var n int
		if _, err := fmt.Sscanf(code, "Q%d", &n); err == nil && n > last {
			last = n
		}
	}
	if last >= maxCode {
		return "", connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("this wish has used its %d question codes", maxCode))
	}
	return fmt.Sprintf("Q%02d", last+1), nil
}

// Ask stores question, new, in tx with the next code of its wish. The caller journals the command that asks it.
func Ask(ctx context.Context, tx *store.Tx, question *planv1.Question) error {
	code, err := NextQuestionCode(ctx, tx, question.GetWishId())
	if err != nil {
		return err
	}
	question.Code = code
	return tx.Put(question)
}

func (q *Questions) Answer(
	ctx context.Context, req *connect.Request[planv1.QuestionServiceAnswerRequest],
) (*connect.Response[planv1.QuestionServiceAnswerResponse], error) {
	var question *planv1.Question
	var then func(context.Context)
	// was is the answer this one replaces; same, an answer it repeats, changes nothing; edited, one that changes its
	// note only (incident Q253: a window that kept the card open sent the same answer 37 times, the lead got each).
	var was *planv1.Answer
	var same, edited bool
	var iteration *planv1.Round
	// The files handed with the answer are kept in the wish's folder, not in the journal: it names them only.
	journaled := proto.Message(req.Msg)
	if len(req.Msg.GetFiles()) > 0 {
		named := proto.CloneOf(req.Msg)
		for _, f := range named.GetFiles() {
			f.Data, f.Agent = nil, nil
		}
		journaled = named
	}
	err := write(ctx, q.Store, req.Spec(), journaled, func(tx *store.Tx) error {
		var err error
		if question, err = find(ctx, tx, req.Msg.GetQuestion(), req.Msg.GetWishId()); err != nil {
			return err
		}
		if question.GetWithdrawal() != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("question %s was withdrawn", question.GetCode()))
		}
		if question.GetRoute() != nil && question.GetAnswer() != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
				"question %s has routed its request already: route it again (djinn wish route) to send it elsewhere",
				question.GetCode()))
		}
		choice, err := resolve(question, req.Msg.GetChoice())
		if err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		by := req.Msg.GetBy()
		taskID := req.Msg.GetTaskId()
		leadID := req.Msg.GetLead()
		if by == planv1.Closer_CLOSER_PLAN_FILE {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a plan file does not answer questions"))
		}
		actor := by
		if taskID != "" {
			actor = planv1.Closer_CLOSER_UNSPECIFIED
			if err := taskOfWish(ctx, tx, question.GetWishId(), taskID); err != nil {
				return err
			}
		} else if actor == planv1.Closer_CLOSER_UNSPECIFIED {
			if leadID != "" {
				actor = planv1.Closer_CLOSER_LEAD
			} else {
				actor = planv1.Closer_CLOSER_DEVELOPER
			}
		}
		// The lines that name the files handed with the answer, kept in the wish's folder (KeepFiles).
		files, err := KeepFiles(ctx, tx, q.home(), q.now(), question.GetWishId(), req.Msg.GetFiles())
		if err != nil {
			return err
		}
		if p := Iterates(question, choice); p != nil {
			// An option that plans a mockup, within its rounds: no answer, an iteration (W268). Its files go with the
			// note, to the mockup task.
			note := withFiles(req.Msg.GetNote(), strings.Join(files, "\n"))
			if iteration, err = iterationRound(ctx, tx, question, p, note, 0); err != nil {
				return err
			}
			if actor == planv1.Closer_CLOSER_DEVELOPER {
				if err := sendWithIteration(ctx, tx, question, iteration); err != nil { // Its drafts go with it (W13).
					return err
				}
			}
			question.Rounds = append(question.Rounds, iteration)
			return tx.Put(question)
		}
		was = question.GetAnswer()
		if was.GetChoice() == choice && was.GetActor() == actor && was.GetTaskId() == taskID {
			if was.GetNote() == req.Msg.GetNote() && len(files) == 0 {
				same = true
				return errSameAnswer // Nothing to store, not even the command.
			}
			// The note changes, or files join those the answer has.
			edited = true
			question.Answer = proto.CloneOf(was)
			question.Answer.Note = req.Msg.GetNote()
			for _, line := range files {
				if !slices.Contains(question.Answer.Files, line) {
					question.Answer.Files = append(question.Answer.Files, line)
				}
			}
			return tx.Put(question)
		}
		question.Answer = &planv1.Answer{
			Choice:     choice,
			Note:       req.Msg.GetNote(),
			CreateTime: timestamppb.Now(),
			Actor:      actor,
			TaskId:     taskID,
			Files:      files,
		}
		if err := sendWithAnswer(ctx, tx, question); err != nil { // The drafts on its tilasms go with it (W13).
			return err
		}
		if then, err = settled(ctx, q.Settle, tx, question); err != nil {
			return err
		}
		return tx.Put(question)
	})
	switch {
	case same:
		return connect.NewResponse(&planv1.QuestionServiceAnswerResponse{Question: question}), nil
	case err != nil:
		return nil, err
	case iteration != nil:
		q.iterated(ctx, question, iteration)
		if fresh, err := store.Get[*planv1.Question](ctx, q.Store, question.GetId()); err == nil {
			question = fresh // Its round names the mockup task that took it on.
		}
		return connect.NewResponse(&planv1.QuestionServiceAnswerResponse{Question: question}), nil
	case edited:
		if q.NoteEdited != nil {
			q.NoteEdited(ctx, proto.CloneOf(question), was.GetNote())
		}
		return connect.NewResponse(&planv1.QuestionServiceAnswerResponse{Question: question}), nil
	}
	if then != nil {
		then(ctx)
	}
	afterAnswer(ctx, q.Answered, q.Told, question, was)
	if len(question.GetPlans()) > 0 {
		// The harness may have launched a plan: the answer shows its task.
		if fresh, err := store.Get[*planv1.Question](ctx, q.Store, question.GetId()); err == nil {
			question = fresh
		}
	}
	return connect.NewResponse(&planv1.QuestionServiceAnswerResponse{Question: question}), nil
}

// home is Djinn's data folder, where the files handed with an answer are kept; "" when there is none.
func (q *Questions) home() string {
	if q.Home == nil {
		return ""
	}
	return q.Home()
}

// now is the time that stamps the files handed with an answer.
func (q *Questions) now() time.Time {
	if q.Now == nil {
		return time.Now()
	}
	return q.Now()
}

// errSameAnswer rolls back an answer that repeats the one a question has.
var errSameAnswer = errors.New("the question has this answer already")

// find resolves a reference to a question: its id, or its code within wishID, or within every wish when the code
// is used by one only, or by one open question only (W481: the lead types Q05 for the one it waits on).
func find(ctx context.Context, tx store.Reader, ref *planv1.QuestionRef, wishID string) (*planv1.Question, error) {
	return findAmong(ctx, tx, ref, wishID, openQuestion)
}

// findAmong is find, a code in several wishes taken for the only question of them that fits: open for find, answered
// for djinn question launch.
func findAmong(
	ctx context.Context, tx store.Reader, ref *planv1.QuestionRef, wishID string, fits func(*planv1.Question) bool,
) (*planv1.Question, error) {
	if id := ref.GetId(); id != "" {
		return store.Get[*planv1.Question](ctx, tx, id)
	}
	where := store.Where{"code": ref.GetCode()}
	if wishID != "" {
		where["wish_id"] = wishID
	}
	found, err := store.List[*planv1.Question](ctx, tx, where)
	if err != nil {
		return nil, err
	}
	switch len(found) {
	case 0:
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no question %s", ref.GetCode()))
	case 1:
		return found[0], nil
	}
	if fitting := slices.DeleteFunc(slices.Clone(found), func(q *planv1.Question) bool { return !fits(q) }); len(fitting) == 1 {
		return fitting[0], nil
	}
	return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
		"%d wishes have a question %s: run it again with %s", len(found), ref.GetCode(),
		WishFlags(ctx, tx, "--wish-id", wishesOf(found))))
}

// resolve checks that choice answers question, and returns the choice to keep: yes without options, or the letter
// of one of its options. On options that say yes and no, yes and no pick them, and the answer keeps the letter.
func resolve(question *planv1.Question, choice planv1.Choice) (planv1.Choice, error) {
	options := question.GetOptions()
	n := len(options)
	if n == 0 {
		if choice != planv1.Choice_CHOICE_YES {
			return 0, fmt.Errorf("question %s has no options: answer yes", question.GetCode())
		}
		return choice, nil
	}
	letters := fmt.Sprintf("answer with a letter from a to %c", 'a'+n-1)
	if defaultMove(question) && (choice == planv1.Choice_CHOICE_YES || choice == planv1.Choice_CHOICE_NO) {
		return map[planv1.Choice]planv1.Choice{
			planv1.Choice_CHOICE_YES: planv1.Choice_CHOICE_A, planv1.Choice_CHOICE_NO: planv1.Choice_CHOICE_B,
		}[choice], nil
	}
	if choice == planv1.Choice_CHOICE_YES || choice == planv1.Choice_CHOICE_NO {
		key, word := "answer.yes", "yes"
		if choice == planv1.Choice_CHOICE_NO {
			key, word = "answer.no", "no"
		}
		if letter, ok := saying(options, key); ok {
			return letter, nil
		}
		return 0, fmt.Errorf("no option of question %s says %s: %s", question.GetCode(), word, letters)
	}
	if choice < planv1.Choice_CHOICE_A || choice > planv1.Choice_CHOICE_D || int(choice-planv1.Choice_CHOICE_A) >= n {
		return 0, fmt.Errorf("question %s has %d options: %s", question.GetCode(), n, letters)
	}
	return choice, nil
}

// saying is the letter of the one option whose first word means key in a language of Djinn: "Yes: it starts
// again" says yes, in English or in another catalog's word. None, or two, and there is no such option.
func saying(options []string, key string) (planv1.Choice, bool) {
	found := -1
	for i, option := range options {
		option = strings.TrimSpace(option)
		word := option
		if end := strings.IndexFunc(option, func(r rune) bool { return !unicode.IsLetter(r) }); end >= 0 {
			word = option[:end]
		}
		if !locales.Means(word, key) {
			continue
		}
		if found >= 0 {
			return 0, false
		}
		found = i
	}
	if found < 0 {
		return 0, false
	}
	return planv1.Choice_CHOICE_A + planv1.Choice(found), true
}

func (q *Questions) List(
	ctx context.Context, req *connect.Request[planv1.QuestionServiceListRequest],
) (*connect.Response[planv1.QuestionServiceListResponse], error) {
	where := store.Where{}
	if id := req.Msg.GetWishId(); id != "" {
		where["wish_id"] = id
	}
	all, err := store.List[*planv1.Question](ctx, q.Store, where)
	if err != nil {
		return nil, Status(err)
	}
	since := req.Msg.GetSince()
	var matching []*planv1.Question
	for _, question := range all {
		if req.Msg.GetOpen() && (question.GetAnswer() != nil || question.GetWithdrawal() != nil) {
			continue
		}
		if since != nil && question.GetCreateTime().AsTime().Before(since.AsTime()) {
			continue
		}
		matching = append(matching, question)
	}
	page, nextToken, total, err := Paginate(matching, req.Msg.GetPageSize(), req.Msg.GetPageToken())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.QuestionServiceListResponse{
		Questions:     page,
		NextPageToken: nextToken,
		Total:         total,
	}), nil
}

// Get returns one question as it stands: its rounds keep who asked to investigate and why, not what each revision
// replaced, which can weigh many times the question.
func (q *Questions) Get(
	ctx context.Context, req *connect.Request[planv1.QuestionServiceGetRequest],
) (*connect.Response[planv1.QuestionServiceGetResponse], error) {
	question, err := find(ctx, q.Store, req.Msg.GetQuestion(), req.Msg.GetWishId())
	if err != nil {
		return nil, Status(err)
	}
	for _, r := range question.GetRounds() {
		r.Context, r.Options, r.Recommendation = "", nil, ""
	}
	return connect.NewResponse(&planv1.QuestionServiceGetResponse{Question: question}), nil
}

// Move moves an open question to another wish, optionally along with tasks that name it as their decision.
func (q *Questions) Move(
	ctx context.Context, req *connect.Request[planv1.QuestionServiceMoveRequest],
) (*connect.Response[planv1.QuestionServiceMoveResponse], error) {
	var movedQuestion *planv1.Question
	var movedTasks []*planv1.Task
	err := write(ctx, q.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		sourceQuestion, err := find(ctx, tx, req.Msg.GetQuestion(), req.Msg.GetWishId())
		if err != nil {
			return err
		}
		if sourceQuestion.GetAnswer() != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("question %s is decided: ask a new one", sourceQuestion.GetCode()))
		}
		if sourceQuestion.GetWithdrawal() != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("question %s was withdrawn", sourceQuestion.GetCode()))
		}
		targetWish, err := ResolveWish(ctx, tx, req.Msg.GetWish())
		if err != nil {
			return err
		}
		if targetWish.GetId() == sourceQuestion.GetWishId() {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("question %s is already in %s", sourceQuestion.GetCode(), targetWish.GetTitle()))
		}
		sourceWish, err := store.Get[*planv1.Wish](ctx, tx, sourceQuestion.GetWishId())
		if err != nil {
			return err
		}

		oldCode := sourceQuestion.GetCode()
		newCode, err := NextQuestionCode(ctx, tx, targetWish.GetId())
		if err != nil {
			return err
		}

		// Tasks naming this question with --decision
		var following []*planv1.Task
		if req.Msg.GetFollow() {
			tasks, err := store.List[*planv1.Task](ctx, tx, store.Where{"wish_id": sourceWish.GetId()})
			if err != nil {
				return err
			}
			for _, t := range tasks {
				if strings.EqualFold(t.GetDecision(), oldCode) || t.GetDecision() == sourceQuestion.GetId() {
					if q.taskRuns(t) {
						return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("task %s runs: wait for it to end", t.GetCode()))
					}
					following = append(following, t)
				}
			}
		}

		// Retire old question code in source wish
		if !slices.Contains(sourceWish.GetRetiredCodes(), oldCode) {
			sourceWish.RetiredCodes = append(sourceWish.RetiredCodes, oldCode)
		}

		// Prepare target tasks and taken codes for following tasks
		targetTasks, err := store.List[*planv1.Task](ctx, tx, store.Where{"wish_id": targetWish.GetId()})
		if err != nil {
			return err
		}
		takenCodes := make(map[string]bool)
		for _, c := range targetWish.GetRetiredCodes() {
			takenCodes[strings.ToUpper(c)] = true
		}
		for _, tt := range targetTasks {
			takenCodes[strings.ToUpper(tt.GetCode())] = true
		}

		validTargetTaskIDs := make(map[string]bool, len(targetTasks)+len(following))
		for _, tt := range targetTasks {
			validTargetTaskIDs[tt.GetId()] = true
		}
		for _, ft := range following {
			validTargetTaskIDs[ft.GetId()] = true
		}

		nextNum := func(letter string) string {
			last := 0
			for c := range takenCodes {
				var n int
				if _, err := fmt.Sscanf(c, letter+"%d", &n); err == nil && n > last {
					last = n
				}
			}
			code := fmt.Sprintf("%s%d", letter, last+1)
			takenCodes[strings.ToUpper(code)] = true
			return code
		}

		if err := tx.Change(sourceQuestion); err != nil {
			return err
		}
		for _, t := range following {
			if err := tx.Change(t); err != nil {
				return err
			}
			oldTaskCode := t.GetCode()
			if !slices.Contains(sourceWish.GetRetiredCodes(), oldTaskCode) {
				sourceWish.RetiredCodes = append(sourceWish.RetiredCodes, oldTaskCode)
			}
			if takenCodes[strings.ToUpper(t.GetCode())] {
				letter := "W"
				if IsAzima(t) {
					letter = "T"
				}
				if len(t.GetCode()) > 0 {
					r := rune(t.GetCode()[0])
					if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
						letter = strings.ToUpper(string(r))
					}
				}
				t.Code = nextNum(letter)
			} else {
				takenCodes[strings.ToUpper(t.GetCode())] = true
			}
			t.WishId = targetWish.GetId()
			t.Decision = newCode

			var validDeps []string
			for _, depID := range t.GetDependsOn() {
				if validTargetTaskIDs[depID] {
					validDeps = append(validDeps, depID)
				}
			}
			t.DependsOn = validDeps

			if t.GetPartOf() != "" && !validTargetTaskIDs[t.GetPartOf()] {
				t.PartOf = ""
			}
		}

		// Cycle check in target wish
		allTargetTasks := append(slices.Clone(targetTasks), following...)
		for _, t := range following {
			if cycle := ClosesCycle(t, t.GetDependsOn(), t.GetPartOf(), allTargetTasks); cycle != "" {
				return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("task %s closes a cycle: %s", t.GetCode(), cycle))
			}
		}

		// Save source wish (with retired codes)
		if err := tx.Put(sourceWish); err != nil {
			return err
		}

		// Save question in target wish
		sourceQuestion.WishId = targetWish.GetId()
		sourceQuestion.Code = newCode
		if err := tx.Put(sourceQuestion); err != nil {
			return err
		}

		// Save following tasks
		for _, t := range following {
			if err := tx.Put(t); err != nil {
				return err
			}
		}

		// Trace decision block in source wish's decision log
		if _, err := PutBlock(ctx, tx, &planv1.BlockServicePutRequest{
			WishId:  sourceWish.GetId(),
			Kind:    "decision",
			Title:   fmt.Sprintf("moved to %s as %s", targetWish.GetTitle(), newCode),
			Content: sourceQuestion.GetText(),
			Icon:    sourceQuestion.GetIcon(),
		}); err != nil {
			return err
		}

		movedQuestion = sourceQuestion
		movedTasks = following
		return nil
	})
	if err != nil {
		return nil, err
	}
	if q.Workers != nil && len(movedTasks) > 0 {
		q.Workers.Wake()
	}
	return connect.NewResponse(&planv1.QuestionServiceMoveResponse{
		Question: movedQuestion,
		Tasks:    movedTasks,
	}), nil
}

// Withdraw closes an open question without an answer.
func (q *Questions) Withdraw(
	ctx context.Context, req *connect.Request[planv1.QuestionServiceWithdrawRequest],
) (*connect.Response[planv1.QuestionServiceWithdrawResponse], error) {
	var question *planv1.Question
	err := write(ctx, q.Store, req.Spec(), req.Msg, func(tx *store.Tx) error {
		var err error
		if question, err = find(ctx, tx, req.Msg.GetQuestion(), req.Msg.GetWishId()); err != nil {
			return err
		}
		if question.GetAnswer() != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("question %s is decided: ask a new one", question.GetCode()))
		}
		if question.GetWithdrawal() != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("question %s was withdrawn", question.GetCode()))
		}
		by := req.Msg.GetBy()
		taskID := req.Msg.GetTaskId()
		leadID := req.Msg.GetLead()
		if by == planv1.Closer_CLOSER_PLAN_FILE {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a plan file does not withdraw questions"))
		}
		actor := by
		if taskID != "" {
			actor = planv1.Closer_CLOSER_UNSPECIFIED
			if err := taskOfWish(ctx, tx, question.GetWishId(), taskID); err != nil {
				return err
			}
		} else if actor == planv1.Closer_CLOSER_UNSPECIFIED {
			if leadID != "" {
				actor = planv1.Closer_CLOSER_LEAD
			} else {
				actor = planv1.Closer_CLOSER_DEVELOPER
			}
		}
		question.Withdrawal = &planv1.Withdrawal{
			Note:       req.Msg.GetNote(),
			CreateTime: timestamppb.Now(),
			Actor:      actor,
			TaskId:     taskID,
		}
		return tx.Put(question)
	})
	if err != nil {
		return nil, err
	}
	if q.Workers != nil {
		q.Workers.CloseOutrun(question.GetWishId(), question.GetCode())
	}
	return connect.NewResponse(&planv1.QuestionServiceWithdrawResponse{Question: question}), nil
}
