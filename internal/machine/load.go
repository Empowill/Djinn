package machine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	djinnv1connect "github.com/empowill/djinn/gen/go/djinn/v1/djinnv1connect"
	uiv1 "github.com/empowill/djinn/gen/go/ui/v1"
	"github.com/empowill/djinn/internal/fsx"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/plan"
)

const settingsFile = "settings.json"

// WorkerMemoryFunc returns the engaged memory (sum of peak forecasts) and actual resident memory of running workers.
type WorkerMemoryFunc func(ctx context.Context, p Policy) (engaged, actual uint64, err error)

var loadWatchInterval = time.Second

// SetWatchInterval sets the minimum interval between Watch stream messages for tests.
func SetWatchInterval(d time.Duration) func() {
	old := loadWatchInterval
	loadWatchInterval = d
	return func() { loadWatchInterval = old }
}

// ReadNotch reads the operating load notch from settings.json in home.
// It returns LOAD_NOTCH_MEDIUM if the file does not exist, cannot be read, or notch is unspecified.
// An old saved "light" maps to Medium.
func ReadNotch(home string) djinnv1.LoadNotch {
	if home == "" {
		return djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	data, err := os.ReadFile(filepath.Join(home, settingsFile))
	if err != nil {
		return djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	var settings uiv1.Settings
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, &settings); err != nil {
		return djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	if settings.Load == nil || *settings.Load == djinnv1.LoadNotch_LOAD_NOTCH_UNSPECIFIED {
		return djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	if *settings.Load == djinnv1.LoadNotch_LOAD_NOTCH_LIGHT {
		return djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	return *settings.Load
}

// ReadIfritIdle reads the minutes without the developer before Djinn puts an ifrit out from settings.json in home
// (ui.v1.Settings.ifrit_idle_minutes). It returns 0 when the file does not say, or says a value out of 5 to 240.
func ReadIfritIdle(home string) uint32 {
	if home == "" {
		return 0
	}
	data, err := os.ReadFile(filepath.Join(home, settingsFile))
	if err != nil {
		return 0
	}
	var settings uiv1.Settings
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, &settings); err != nil {
		return 0
	}
	if m := settings.GetIfritIdleMinutes(); m >= 5 && m <= 240 {
		return m
	}
	return 0
}

// ReadHeavy reads when a command is heavy from settings.json in home (ui.v1.Settings.heavy_command_memory_mib and
// heavy_command_cpu_seconds): past memory bytes of peak memory, or cpu of CPU time. Either is 0 when the file does
// not say: the gates keep their default.
func ReadHeavy(home string) (memory uint64, cpu time.Duration) {
	if home == "" {
		return 0, 0
	}
	data, err := os.ReadFile(filepath.Join(home, settingsFile))
	if err != nil {
		return 0, 0
	}
	var settings uiv1.Settings
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, &settings); err != nil {
		return 0, 0
	}
	return uint64(settings.GetHeavyCommandMemoryMib()) << 20, time.Duration(settings.GetHeavyCommandCpuSeconds()) * time.Second
}

// ReadAloneLimit reads how long a command holds its gate alone, or the heavy turn, before it is made shared, from
// settings.json in home (ui.v1.Settings.gate_alone_limit_minutes); 0 when the file does not set it or cannot be read:
// the default then.
func ReadAloneLimit(home string) time.Duration {
	if home == "" {
		return 0
	}
	data, err := os.ReadFile(filepath.Join(home, settingsFile))
	if err != nil {
		return 0
	}
	var settings uiv1.Settings
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, &settings); err != nil {
		return 0
	}
	return time.Duration(settings.GetGateAloneLimitMinutes()) * time.Minute
}

// ReadLeadDriven tells whether settings.json in home says that Djinn drives the lead (ui.v1.Settings.lead_driven,
// decision Q31, Q51): true unless the file says false.
func ReadLeadDriven(home string) bool {
	if home == "" {
		return true
	}
	data, err := os.ReadFile(filepath.Join(home, settingsFile))
	if err != nil {
		return true
	}
	var settings uiv1.Settings
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, &settings); err != nil {
		return true
	}
	if settings.LeadDriven == nil {
		return true
	}
	return settings.GetLeadDriven()
}

// WriteNotch writes the operating load notch to settings.json in home, preserving other settings.
func WriteNotch(home string, notch djinnv1.LoadNotch) error {
	if home == "" {
		return nil
	}
	if notch == djinnv1.LoadNotch_LOAD_NOTCH_LIGHT {
		notch = djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	settings := &uiv1.Settings{}
	path := filepath.Join(home, settingsFile)
	if data, err := os.ReadFile(path); err == nil {
		_ = (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, settings)
	}
	settings.Load = &notch
	data, err := (protojson.MarshalOptions{Multiline: true}).Marshal(settings)
	if err != nil {
		return err
	}
	return fsx.WriteAtomic(path, data, 0o600)
}

// LoadOption configures loadService.
type LoadOption func(*loadService)

// WithLoadRunningWorkers sets a function returning the count of currently running workers.
func WithLoadRunningWorkers(running func() int) LoadOption {
	return func(s *loadService) {
		s.runningWorkers = running
	}
}

// WithLoadPausedWorkers sets a function returning the count of currently paused workers.
func WithLoadPausedWorkers(paused func() int) LoadOption {
	return func(s *loadService) {
		s.pausedWorkers = paused
	}
}

// WithLoadForcedWorkers sets a function returning how many running workers were started or resumed by hand.
func WithLoadForcedWorkers(forced func() int) LoadOption {
	return func(s *loadService) {
		s.forcedWorkers = forced
	}
}

// WithLoadLowerPauses sets a function telling whether lowering the notch pauses the workers above it.
func WithLoadLowerPauses(pauses func() bool) LoadOption {
	return func(s *loadService) {
		s.lowerPauses = pauses
	}
}

// WithLoadWorkerForecast sets a function returning the measured forecast per worker in bytes.
func WithLoadWorkerForecast(forecast func() uint64) LoadOption {
	return func(s *loadService) {
		s.workerForecast = forecast
	}
}

// WithLoadAutoController sets a custom AutoController on the load service.
func WithLoadAutoController(ac *AutoController) LoadOption {
	return func(s *loadService) {
		s.auto = ac
	}
}

// WithLoadClock sets the clock function used for auto mode.
func WithLoadClock(clock func() time.Time) LoadOption {
	return func(s *loadService) {
		s.clock = clock
	}
}

// WithLoadStreamer provides a function that can be called to stream load changes.
func WithLoadStreamer(attach func(func(ctx context.Context, send func(*djinnv1.LoadServiceWatchResponse) error) error)) LoadOption {
	return func(s *loadService) {
		if attach != nil {
			attach(s.Stream)
		}
	}
}

// WithLoadOutside sets what reads the load outside Djinn for auto mode (SeriesRecorder.Outside); without it, auto
// mode holds its notch.
func WithLoadOutside(source OutsideSource) LoadOption {
	return func(s *loadService) {
		s.outside = source
	}
}

// WithLoadTickInterval sets the auto mode's beat (<= 0 disables the background beat); AutoBeat by default.
func WithLoadTickInterval(d time.Duration) LoadOption {
	return func(s *loadService) {
		s.tickInterval = d
	}
}

// LoadHandler returns the Connect handler of LoadService and its path prefix.
func LoadHandler(
	home string,
	m *Monitor,
	setPolicy func(Policy),
	broadcast func(djinnv1.LoadNotch),
	workerMemory WorkerMemoryFunc,
	opts ...LoadOption,
) (string, http.Handler) {
	savedNotch := ReadNotch(home)
	s := &loadService{
		home:         home,
		monitor:      m,
		setPolicy:    setPolicy,
		broadcast:    broadcast,
		workerMemory: workerMemory,
		subs:         make(map[chan struct{}]struct{}),
		tickInterval: AutoBeat,
		stopAuto:     make(chan struct{}),
		brake:        brakeOf(home),
	}
	for _, opt := range opts {
		opt(s)
	}

	if s.auto == nil {
		autoOpts := []AutoOption{
			WithAutoOnChange(func(effective djinnv1.LoadNotch) {
				s.applyNotch(effective)
				s.notifyWatchers()
			}),
		}
		if s.clock != nil {
			autoOpts = append(autoOpts, WithAutoClock(s.clock))
		}
		if s.outside != nil {
			autoOpts = append(autoOpts, WithAutoOutside(s.outside))
		}
		s.auto = NewAutoController(savedNotch, autoOpts...)
	} else {
		oldOnChange := s.auto.onChange
		s.auto.onChange = func(effective djinnv1.LoadNotch) {
			s.applyNotch(effective)
			s.notifyWatchers()
			if oldOnChange != nil {
				oldOnChange(effective)
			}
		}
	}

	if s.auto.IsAuto() {
		s.applyNotch(s.auto.Effective())
	}

	if s.tickInterval > 0 {
		go s.runAutoLoop()
	}

	return djinnv1connect.NewLoadServiceHandler(s, connect.WithInterceptors(plan.Validate))
}

type loadService struct {
	djinnv1connect.UnimplementedLoadServiceHandler
	home           string
	monitor        *Monitor
	setPolicy      func(Policy)
	broadcast      func(djinnv1.LoadNotch)
	workerMemory   WorkerMemoryFunc
	runningWorkers func() int
	pausedWorkers  func() int
	forcedWorkers  func() int
	lowerPauses    func() bool
	workerForecast func() uint64

	auto         *AutoController
	clock        func() time.Time
	outside      OutsideSource
	tickInterval time.Duration
	stopAuto     chan struct{}

	// settingMu orders the changes of the load setting with its readings: a change moves the auto mode's state and the
	// monitor's policy together under it, and read reads both under it, so that no message says the chosen notch of
	// one setting with the notch in effect of another (W30).
	settingMu sync.Mutex
	// changeMu orders the changes of the load setting with what they send: a change holds it from its write to its
	// last message to the scheduler and the windows, so that of two changes at once the scheduler gets the last one
	// last (W41). The scheduler and the windows may read the setting under it, not change it.
	changeMu sync.Mutex
	// betweenReads, when set, runs in read between the auto mode's state and the policy: a test sets the notch there.
	betweenReads func()

	mu   sync.Mutex
	subs map[chan struct{}]struct{}

	brakeMu sync.Mutex   // guards brake
	brake   BrakeSetting // the memory brake's threshold (brake.go)
}

func (s *loadService) runAutoLoop() {
	defer logx.Crash("load auto")
	ticker := time.NewTicker(s.tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopAuto:
			return
		case <-ticker.C:
			s.Tick()
		}
	}
}

// Tick is the auto mode's beat: it reads the load outside Djinn and steps the notch in effect when it stayed past a
// mark long enough (AutoController.Tick).
func (s *loadService) Tick() (bool, djinnv1.LoadNotch) {
	if s.auto == nil {
		return false, djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	return s.auto.Tick()
}

// applyNotch gives the monitor, the scheduler and the windows the policy of the notch in effect. The auto mode's notch
// is read again under settingMu: a beat's notch a Set came after is not applied over it.
func (s *loadService) applyNotch(effective djinnv1.LoadNotch) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	s.settingMu.Lock()
	p, effective := s.policyLocked(effective)
	s.settingMu.Unlock()
	s.publish(p, effective)
}

// policyLocked sets the monitor's policy to the notch in effect, the auto mode's when there is one, and returns both;
// settingMu held.
func (s *loadService) policyLocked(effective djinnv1.LoadNotch) (Policy, djinnv1.LoadNotch) {
	if s.auto != nil {
		effective = s.auto.Effective()
	}
	p := NotchPolicy(effective)
	if s.auto != nil && s.auto.IsAuto() {
		p.Auto = true
	}
	if s.monitor != nil {
		// Preserve any runtime overrides from flags (Workers, WorkerMemory, WorkerMemoryGuard).
		current := s.monitor.Policy()
		p.Workers = current.Workers
		p.WorkerMemory = current.WorkerMemory
		p.WorkerMemoryGuard = current.WorkerMemoryGuard
		s.monitor.SetPolicy(p)
	}
	return p, effective
}

// publish gives the scheduler and the windows the policy p of the notch in effect, outside settingMu: they may read
// the setting again. changeMu held.
func (s *loadService) publish(p Policy, effective djinnv1.LoadNotch) {
	if s.setPolicy != nil {
		s.setPolicy(p)
	}
	if s.broadcast != nil {
		s.broadcast(effective)
	}
}

func (s *loadService) notifyWatchers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// setting is one reading of the load setting: the policy the scheduler runs, the machine it weighs and the auto mode's
// state. A message is made of one reading, so that a Set between two readings never mixes two settings in it (a
// notch Medium with the slots of High, W27).
type setting struct {
	policy            Policy
	snap              Snapshot
	effective, chosen djinnv1.LoadNotch
	auto              bool
	reason            *djinnv1.LoadAutoReason
}

// read reads the load setting once, the auto mode's state and the policy under settingMu. The notch in effect is the
// policy's when the monitor has one: the notch the slots are weighed with, which the auto mode's notch is a step ahead
// of while a beat steps it (Tick, then applyNotch).
func (s *loadService) read() setting {
	r := setting{effective: djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM, chosen: djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM}
	s.settingMu.Lock()
	if s.auto != nil {
		r.auto, r.chosen, r.effective, r.reason = s.auto.state()
	}
	if s.betweenReads != nil {
		s.betweenReads()
	}
	if s.monitor != nil {
		r.policy = s.monitor.Policy()
	}
	s.settingMu.Unlock()
	if s.monitor != nil {
		r.snap = s.monitor.Snapshot()
		if n := r.policy.Notch; n != djinnv1.LoadNotch_LOAD_NOTCH_UNSPECIFIED {
			r.effective = n
			if s.auto == nil {
				r.chosen = n
			}
		}
	}
	return r
}

func (s *loadService) snapshot(ctx context.Context) *djinnv1.LoadServiceWatchResponse {
	r := s.read()
	resp := &djinnv1.LoadServiceWatchResponse{
		Notch:       r.effective,
		Auto:        r.auto,
		ChosenNotch: r.chosen,
		AutoReason:  r.reason,
	}
	if s.monitor != nil {
		// The slots take the measured peak, which they add the margin to: the forecast, its margin in, would count it
		// twice.
		peaks := s.monitor.peaks()
		forecast := r.policy.WorkerForecast(peaks...)
		if s.workerForecast != nil {
			if f := s.workerForecast(); f > 0 {
				forecast = f
			}
		}
		cpuSlots := r.policy.CPUSlots(r.snap)
		memSlots := r.policy.MemorySlots(r.snap, peaks...)
		binding := r.policy.BindingResource(r.snap, peaks...)
		baseSlots := min(cpuSlots, memSlots)

		resp.MemoryTotalBytes = r.snap.MemoryTotal
		resp.MemoryAvailableBytes = r.snap.available()
		resp.WorkerForecastBytes = forecast
		resp.BindingResource = binding
		resp.CpuSlots = int32(cpuSlots)
		resp.MemorySlots = int32(memSlots)
		resp.BaseSlots = int32(baseSlots)
		resp.WorkerPercentile = int32(r.policy.MemoryPercentile())
		resp.WorkerEngagedAt = r.policy.EngagedAt()
	}
	if s.workerMemory != nil {
		engaged, actual, err := s.workerMemory(ctx, r.policy)
		if err == nil {
			resp.EngagedMemoryBytes = engaged
			resp.WorkerMemoryBytes = actual
		}
	}
	w := s.workers(r)
	resp.RunningWorkers, resp.PausedWorkers, resp.ForcedWorkers = w.running, w.paused, w.forced
	resp.Slots, resp.NotchSlots, resp.LowerPauses = w.slots, w.notchSlots, w.lowerPauses
	return resp
}

// workerCounts is what the load bar says of the workers: how many run, are paused or were started by hand, and how
// many the scheduler lets run, now and at each notch.
type workerCounts struct {
	running, paused, forced, slots int32
	notchSlots                     []*djinnv1.LoadNotchSlots
	lowerPauses                    bool
}

// workers counts the workers as the scheduler does: the slots are the monitor's Capacity, weighed on the reading r.
func (s *loadService) workers(r setting) workerCounts {
	var w workerCounts
	if s.runningWorkers != nil {
		w.running = int32(s.runningWorkers())
	}
	if s.pausedWorkers != nil {
		w.paused = int32(s.pausedWorkers())
	}
	if s.forcedWorkers != nil {
		w.forced = int32(s.forcedWorkers())
	}
	if s.lowerPauses != nil {
		w.lowerPauses = s.lowerPauses()
	}
	if s.monitor != nil {
		peaks := s.monitor.peaks()
		slots, _ := r.policy.Slots(r.snap, peaks...)
		w.slots = int32(slots)
		for _, n := range notchSlots(r.policy, r.snap, peaks...) {
			w.notchSlots = append(w.notchSlots, &djinnv1.LoadNotchSlots{Notch: n.Notch, Slots: int32(n.Slots)})
		}
	}
	return w
}

func (s *loadService) Get(
	_ context.Context, _ *connect.Request[djinnv1.LoadServiceGetRequest],
) (*connect.Response[djinnv1.LoadServiceGetResponse], error) {
	r := s.read()
	resp := &djinnv1.LoadServiceGetResponse{
		Notch:       r.effective,
		Auto:        r.auto,
		ChosenNotch: r.chosen,
		AutoReason:  r.reason,
	}
	brake, fixed := s.brakeNow()
	resp.BrakeMemoryPercent, resp.BrakeMemoryFixed, resp.BrakeOff = int32(brake), fixed, brake == 0
	if s.monitor != nil {
		// The slots take the measured peak, which they add the margin to: the forecast, its margin in, would count it
		// twice.
		peaks := s.monitor.peaks()
		forecast := r.policy.WorkerForecast(peaks...)
		if s.workerForecast != nil {
			if f := s.workerForecast(); f > 0 {
				forecast = f
			}
		}
		cpuSlots := r.policy.CPUSlots(r.snap)
		memSlots := r.policy.MemorySlots(r.snap, peaks...)
		binding := r.policy.BindingResource(r.snap, peaks...)
		baseSlots := min(cpuSlots, memSlots)

		resp.MemoryTotalBytes = r.snap.MemoryTotal
		resp.MemoryAvailableBytes = r.snap.available()
		resp.WorkerForecastBytes = forecast
		resp.BindingResource = binding
		resp.CpuSlots = int32(cpuSlots)
		resp.MemorySlots = int32(memSlots)
		resp.BaseSlots = int32(baseSlots)
		resp.WorkerPercentile = int32(r.policy.MemoryPercentile())
		resp.WorkerEngagedAt = r.policy.EngagedAt()
	}
	w := s.workers(r)
	resp.RunningWorkers, resp.PausedWorkers, resp.ForcedWorkers = w.running, w.paused, w.forced
	resp.Slots, resp.NotchSlots, resp.LowerPauses = w.slots, w.notchSlots, w.lowerPauses
	return connect.NewResponse(resp), nil
}

func (s *loadService) Set(
	_ context.Context, req *connect.Request[djinnv1.LoadServiceSetRequest],
) (*connect.Response[djinnv1.LoadServiceSetResponse], error) {
	notch := req.Msg.GetNotch()
	if notch == djinnv1.LoadNotch_LOAD_NOTCH_UNSPECIFIED {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("notch is required"))
	}
	if notch == djinnv1.LoadNotch_LOAD_NOTCH_LIGHT {
		notch = djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM
	}
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	if err := WriteNotch(s.home, notch); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("write load setting: %w", err))
	}
	effective, chosen := notch, notch
	isAuto := false
	s.settingMu.Lock()
	if s.auto != nil {
		s.auto.SetNotch(notch)
		isAuto, chosen, effective, _ = s.auto.state()
	}
	p, _ := s.policyLocked(effective)
	s.settingMu.Unlock()
	s.publish(p, effective)
	s.notifyWatchers()
	return connect.NewResponse(&djinnv1.LoadServiceSetResponse{
		Notch:       effective,
		Auto:        isAuto,
		ChosenNotch: chosen,
	}), nil
}

func (s *loadService) Stream(
	ctx context.Context, send func(*djinnv1.LoadServiceWatchResponse) error,
) error {
	kick := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[kick] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, kick)
		s.mu.Unlock()
	}()

	interval := loadWatchInterval
	var ticker *time.Ticker
	var tickerC <-chan time.Time
	if interval > 0 {
		ticker = time.NewTicker(interval)
		defer ticker.Stop()
		tickerC = ticker.C
	}

	var lastSent *djinnv1.LoadServiceWatchResponse
	var lastSentAt time.Time
	var delayedTimer *time.Timer
	var delayedC <-chan time.Time
	defer func() {
		if delayedTimer != nil {
			delayedTimer.Stop()
		}
	}()

	sendIfChanged := func() error {
		current := s.snapshot(ctx)
		if !proto.Equal(current, lastSent) {
			if err := send(current); err != nil {
				return err
			}
			lastSent = current
			lastSentAt = time.Now()
		}
		return nil
	}

	checkAndSend := func() error {
		now := time.Now()
		if interval > 0 && lastSent != nil && now.Sub(lastSentAt) < interval {
			if delayedTimer == nil {
				remain := interval - now.Sub(lastSentAt)
				delayedTimer = time.NewTimer(remain)
				delayedC = delayedTimer.C
			}
			return nil
		}
		return sendIfChanged()
	}

	// Send initial state immediately.
	if err := sendIfChanged(); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-delayedC:
			delayedTimer = nil
			delayedC = nil
			if err := sendIfChanged(); err != nil {
				return err
			}
		case <-tickerC:
			if err := checkAndSend(); err != nil {
				return err
			}
		case <-kick:
			if err := checkAndSend(); err != nil {
				return err
			}
		}
	}
}

func (s *loadService) Watch(
	ctx context.Context, _ *connect.Request[djinnv1.LoadServiceWatchRequest],
	stream *connect.ServerStream[djinnv1.LoadServiceWatchResponse],
) error {
	return s.Stream(ctx, stream.Send)
}
