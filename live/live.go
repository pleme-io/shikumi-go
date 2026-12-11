package live

import (
	"bytes"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type ReloadClass int

const (
	Hot ReloadClass = iota
	Rebind
	Restart
	Process
)

func (c ReloadClass) String() string {
	switch c {
	case Rebind:
		return "rebind"
	case Restart:
		return "restart"
	case Process:
		return "process"
	default:
		return "hot"
	}
}

func ParseClass(s string) (ReloadClass, bool) {
	switch s {
	case "hot":
		return Hot, true
	case "rebind":
		return Rebind, true
	case "restart":
		return Restart, true
	case "process":
		return Process, true
	}
	return Hot, false
}

type Fields map[string]string

func (f Fields) Fields() Fields { return f }

func (f Fields) Clone() Fields {
	out := make(Fields, len(f))
	for k, v := range f {
		out[k] = v
	}
	return out
}

type Snapshot interface {
	Fields() Fields
}

type FieldRule struct {
	Prefix     string
	Class      ReloadClass
	Component  string
	Secret     bool
	Hysteresis float64
	Banded     bool
}

func PathUnder(path, prefix string) bool {
	return prefix == "" || path == prefix ||
		(len(path) > len(prefix) && strings.HasPrefix(path, prefix) && path[len(prefix)] == '.')
}

type Schema struct {
	Rules []FieldRule
}

func (s Schema) RuleFor(path string) *FieldRule {
	var best *FieldRule
	for i := range s.Rules {
		r := &s.Rules[i]
		if PathUnder(path, r.Prefix) && (best == nil || len(r.Prefix) >= len(best.Prefix)) {
			best = r
		}
	}
	return best
}

func (s Schema) ClassOf(path string) ReloadClass {
	if r := s.RuleFor(path); r != nil {
		return r.Class
	}
	return Hot
}

func (s Schema) ComponentOf(path string) string {
	if r := s.RuleFor(path); r != nil && r.Component != "" {
		return r.Component
	}
	if i := strings.IndexByte(path, '.'); i >= 0 {
		return path[:i]
	}
	return path
}

func (s Schema) IsSecret(path string) bool {
	r := s.RuleFor(path)
	return r != nil && r.Secret
}

func (s Schema) WithinBand(path, from, to string) bool {
	r := s.RuleFor(path)
	if r == nil || !r.Banded {
		return false
	}
	a, e1 := strconv.ParseFloat(from, 64)
	b, e2 := strconv.ParseFloat(to, 64)
	if e1 != nil || e2 != nil {
		return false
	}
	return math.Abs(a-b) < r.Hysteresis
}

type EffectKind int

const (
	EffRebind EffectKind = iota
	EffRestart
	EffProcess
	EffIntent
)

type Effect struct {
	Kind    EffectKind
	Target  string
	Payload string
}

func Intent(kind, payload string) Effect {
	return Effect{Kind: EffIntent, Target: kind, Payload: payload}
}

func (e Effect) String() string {
	switch e.Kind {
	case EffRebind:
		return "rebind:" + e.Target
	case EffRestart:
		return "restart:" + e.Target
	case EffProcess:
		return "process:" + e.Target
	default:
		return "intent:" + e.Target + ":" + e.Payload
	}
}

func (e Effect) less(o Effect) bool {
	if e.Kind != o.Kind {
		return e.Kind < o.Kind
	}
	if e.Target != o.Target {
		return e.Target < o.Target
	}
	return e.Payload < o.Payload
}

type EffectKey struct {
	Generation uint64
	Subscriber string
	Ordinal    uint32
}

type Keyed struct {
	Key    EffectKey
	Effect Effect
}

func (k Keyed) String() string {
	return fmt.Sprintf("%d/%s/%d:%s", k.Key.Generation, k.Key.Subscriber, k.Key.Ordinal, k.Effect)
}

type State = any

type Input[S Snapshot] struct {
	Generation uint64
	Snapshot   S
	Prev       State
	HasPrev    bool
	Deps       map[string]State
	Changed    []string
}

type StepFunc[S Snapshot] func(in Input[S]) (State, []Effect, error)

type Reducer[S Snapshot] struct {
	Name  string
	After []string
	Reads []string
	Step  StepFunc[S]
}

func (r Reducer[S]) readsAny(changed []string) bool {
	if len(r.Reads) == 0 {
		return true
	}
	for _, c := range changed {
		for _, p := range r.Reads {
			if PathUnder(c, p) {
				return true
			}
		}
	}
	return false
}

type RegisterKind string

const (
	RegDuplicate RegisterKind = "duplicate"
	RegUnknown   RegisterKind = "unknown"
	RegCycle     RegisterKind = "cycle"
	RegInitial   RegisterKind = "initial"
	RegValidate  RegisterKind = "validate"
)

type RegisterError struct {
	Kind   RegisterKind
	Names  []string
	Reason string
}

func (e *RegisterError) Error() string {
	switch e.Kind {
	case RegDuplicate:
		return fmt.Sprintf("reducer %s is registered twice", e.Names[0])
	case RegUnknown:
		return fmt.Sprintf("reducer %s runs after %s, which is not registered", e.Names[0], e.Names[1])
	case RegCycle:
		return "reducers form a cycle among: " + strings.Join(e.Names, ", ")
	case RegInitial:
		return fmt.Sprintf("reducer %s refused the initial config: %s", e.Names[0], e.Reason)
	default:
		return "the initial config is invalid: " + e.Reason
	}
}

type Stage string

const (
	StageValidate  Stage = "validate"
	StagePrepare   Stage = "prepare"
	StageRate      Stage = "rate"
	StageReentrant Stage = "reentrant"
)

type Plan struct {
	Generation uint64
	Changed    []string
	Class      ReloadClass
	Ran        []string
	Effects    []Keyed
}

type OutcomeKind string

const (
	Committed OutcomeKind = "committed"
	DryRun    OutcomeKind = "dry_run"
	Unchanged OutcomeKind = "unchanged"
	Refused   OutcomeKind = "refused"
)

type Outcome struct {
	Kind       OutcomeKind
	Plan       *Plan
	Generation uint64
	Stage      Stage
	Subscriber string
	Reason     string
}

type Change struct {
	Path     string
	From, To *string
}

type LogRecord struct {
	Generation uint64
	Cause      string
	At         time.Time
	Diff       []Change
	Outcome    Outcome
}

type Generation[S Snapshot] struct {
	N        uint64
	Snapshot S
	States   map[string]State
	Cause    string
}

type Options struct {
	Enabled         bool
	PrepareBudget   time.Duration
	MaxApplies      int
	MaxAppliesEvery time.Duration
}

func DefaultOptions() Options {
	return Options{Enabled: true, PrepareBudget: 2 * time.Second}
}

type Builder[S Snapshot] struct {
	schema   Schema
	reducers []Reducer[S]
	options  Options
	resolve  func(S) (S, error)
	validate []func(S) error
}

func NewBuilder[S Snapshot](schema Schema) *Builder[S] {
	return &Builder[S]{schema: schema, options: DefaultOptions()}
}

func (b *Builder[S]) Reducer(r Reducer[S]) *Builder[S] {
	b.reducers = append(b.reducers, r)
	return b
}

func (b *Builder[S]) Enabled(on bool) *Builder[S] {
	b.options.Enabled = on
	return b
}

func (b *Builder[S]) Options(o Options) *Builder[S] {
	b.options = o
	return b
}

func (b *Builder[S]) Resolve(f func(S) (S, error)) *Builder[S] {
	b.resolve = f
	return b
}

func (b *Builder[S]) Validate(f func(S) error) *Builder[S] {
	b.validate = append(b.validate, f)
	return b
}

func (b *Builder[S]) check(s S) error {
	for _, v := range b.validate {
		if err := v(s); err != nil {
			return err
		}
	}
	return nil
}

func topoOrder[S Snapshot](rs []Reducer[S]) ([]int, error) {
	index := map[string]int{}
	for i, r := range rs {
		if _, dup := index[r.Name]; dup {
			return nil, &RegisterError{Kind: RegDuplicate, Names: []string{r.Name}}
		}
		index[r.Name] = i
	}
	indeg := make([]int, len(rs))
	next := make([][]int, len(rs))
	for i, r := range rs {
		for _, d := range r.After {
			j, ok := index[d]
			if !ok {
				return nil, &RegisterError{Kind: RegUnknown, Names: []string{r.Name, d}}
			}
			indeg[i]++
			next[j] = append(next[j], i)
		}
	}
	var ready []int
	for i := range rs {
		if indeg[i] == 0 {
			ready = append(ready, i)
		}
	}
	less := func(a, b int) bool {
		if rs[a].Name != rs[b].Name {
			return rs[a].Name < rs[b].Name
		}
		return a < b
	}
	order := make([]int, 0, len(rs))
	for len(ready) > 0 {
		sort.Slice(ready, func(x, y int) bool { return less(ready[x], ready[y]) })
		i := ready[0]
		ready = ready[1:]
		order = append(order, i)
		for _, k := range next[i] {
			indeg[k]--
			if indeg[k] == 0 {
				ready = append(ready, k)
			}
		}
	}
	if len(order) < len(rs) {
		var left []string
		for i := range rs {
			if indeg[i] > 0 {
				left = append(left, rs[i].Name)
			}
		}
		sort.Strings(left)
		return nil, &RegisterError{Kind: RegCycle, Names: left}
	}
	return order, nil
}

func depsOf[S Snapshot](r Reducer[S], states map[string]State) map[string]State {
	out := map[string]State{}
	for _, d := range r.After {
		if s, ok := states[d]; ok {
			out[d] = s
		}
	}
	return out
}

func runStep[S Snapshot](r Reducer[S], in Input[S], budget time.Duration) (st State, fx []Effect, err error) {
	start := time.Now()
	func() {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("panicked: %v", p)
			}
		}()
		st, fx, err = r.Step(in)
	}()
	if err == nil && budget > 0 && time.Since(start) > budget {
		return nil, nil, fmt.Errorf("timed out: over %dms", budget.Milliseconds())
	}
	return st, fx, err
}

func (b *Builder[S]) Build(initial S, cause string) (*Machine[S], error) {
	order, err := topoOrder(b.reducers)
	if err != nil {
		return nil, err
	}
	rs := make([]Reducer[S], len(order))
	for k, i := range order {
		rs[k] = b.reducers[i]
	}
	if b.resolve != nil {
		if initial, err = b.resolve(initial); err != nil {
			return nil, &RegisterError{Kind: RegValidate, Reason: err.Error()}
		}
	}
	if err := b.check(initial); err != nil {
		return nil, &RegisterError{Kind: RegValidate, Reason: err.Error()}
	}
	fields := initial.Fields().Clone()
	changed := make([]string, 0, len(fields))
	for k := range fields {
		changed = append(changed, k)
	}
	sort.Strings(changed)
	states := map[string]State{}
	if b.options.Enabled {
		for _, r := range rs {
			st, _, err := runStep(r, Input[S]{Snapshot: initial, Deps: depsOf(r, states), Changed: changed}, 0)
			if err != nil {
				return nil, &RegisterError{Kind: RegInitial, Names: []string{r.Name}, Reason: err.Error()}
			}
			states[r.Name] = st
		}
	}
	m := &Machine[S]{
		schema:   b.schema,
		reducers: rs,
		options:  b.options,
		resolve:  b.resolve,
		validate: b.check,
		fields:   fields,
	}
	m.current.Store(&Generation[S]{N: 0, Snapshot: initial, States: states, Cause: cause})
	return m, nil
}

type Machine[S Snapshot] struct {
	schema   Schema
	reducers []Reducer[S]
	options  Options
	resolve  func(S) (S, error)
	validate func(S) error
	current  atomic.Pointer[Generation[S]]
	tx       sync.Mutex
	holder   atomic.Int64
	mu       sync.Mutex
	fields   Fields
	log      []LogRecord
	applies  []time.Time
}

func goid() int64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		n, _ := strconv.ParseInt(string(b[:i]), 10, 64)
		return n
	}
	return -1
}

func (m *Machine[S]) Current() *Generation[S] { return m.current.Load() }

func (m *Machine[S]) Generation() uint64 { return m.Current().N }

func (m *Machine[S]) Schema() Schema { return m.schema }

func (m *Machine[S]) Enabled() bool { return m.options.Enabled }

func (m *Machine[S]) Order() []string {
	out := make([]string, len(m.reducers))
	for i, r := range m.reducers {
		out[i] = r.Name
	}
	return out
}

func (m *Machine[S]) Log() []LogRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]LogRecord(nil), m.log...)
}

func (m *Machine[S]) Submit(candidate S, cause string) Outcome {
	return m.transact(candidate, cause, time.Now(), false)
}

func (m *Machine[S]) SubmitAt(candidate S, cause string, now time.Time) Outcome {
	return m.transact(candidate, cause, now, false)
}

func (m *Machine[S]) DryRun(candidate S) Outcome {
	return m.transact(candidate, "dry-run", time.Now(), true)
}

func (m *Machine[S]) appendLog(g uint64, cause string, diff []Change, o Outcome) {
	m.mu.Lock()
	m.log = append(m.log, LogRecord{Generation: g, Cause: cause, At: time.Now(), Diff: diff, Outcome: o})
	m.mu.Unlock()
}

func (m *Machine[S]) refuse(g uint64, stage Stage, sub, reason, cause string, diff []Change, record bool) Outcome {
	o := Outcome{Kind: Refused, Generation: g, Stage: stage, Subscriber: sub, Reason: reason}
	if record {
		m.appendLog(g, cause, diff, o)
	}
	return o
}

func (m *Machine[S]) transact(candidate S, cause string, now time.Time, dry bool) Outcome {
	me := goid()
	if m.holder.Load() == me {
		return Outcome{Kind: Refused, Generation: m.Generation() + 1, Stage: StageReentrant,
			Reason: "a reducer may not submit config during a transaction"}
	}
	m.tx.Lock()
	m.holder.Store(me)
	defer func() {
		m.holder.Store(0)
		m.tx.Unlock()
	}()
	base := m.Current()
	next := base.N + 1
	record := !dry
	if m.resolve != nil {
		c, err := m.resolve(candidate)
		if err != nil {
			return m.refuse(next, StageValidate, "", err.Error(), cause, nil, record)
		}
		candidate = c
	}
	if m.validate != nil {
		if err := m.validate(candidate); err != nil {
			return m.refuse(next, StageValidate, "", err.Error(), cause, nil, record)
		}
	}
	p, sub, reason, diff := m.prepare(base, candidate, next)
	if p == nil && sub == "" && reason == "" {
		return Outcome{Kind: Unchanged, Generation: base.N}
	}
	if p == nil {
		return m.refuse(next, StagePrepare, sub, reason, cause, diff, record)
	}
	if dry {
		return Outcome{Kind: DryRun, Plan: &p.plan, Generation: next}
	}
	if m.options.MaxApplies > 0 {
		m.mu.Lock()
		kept := m.applies[:0]
		for _, t := range m.applies {
			if now.Sub(t) < m.options.MaxAppliesEvery {
				kept = append(kept, t)
			}
		}
		m.applies = kept
		if len(m.applies) >= m.options.MaxApplies {
			m.mu.Unlock()
			return m.refuse(next, StageRate, "",
				fmt.Sprintf("more than %d applies in %dms", m.options.MaxApplies, m.options.MaxAppliesEvery.Milliseconds()),
				cause, p.diff, record)
		}
		m.applies = append(m.applies, now)
		m.mu.Unlock()
	}
	m.current.Store(&Generation[S]{N: next, Snapshot: p.snapshot, States: p.states, Cause: cause})
	m.mu.Lock()
	m.fields = p.fields
	m.mu.Unlock()
	o := Outcome{Kind: Committed, Plan: &p.plan, Generation: next}
	m.appendLog(next, cause, p.diff, o)
	return o
}

type prepared[S Snapshot] struct {
	snapshot S
	fields   Fields
	diff     []Change
	plan     Plan
	states   map[string]State
}

func (m *Machine[S]) redact(path string, v *string) *string {
	if v == nil || !m.schema.IsSecret(path) {
		return v
	}
	r := "<redacted>"
	return &r
}

func (m *Machine[S]) prepare(base *Generation[S], candidate S, next uint64) (*prepared[S], string, string, []Change) {
	m.mu.Lock()
	old := m.fields.Clone()
	m.mu.Unlock()
	nf := candidate.Fields().Clone()
	set := map[string]bool{}
	for k := range old {
		set[k] = true
	}
	for k := range nf {
		set[k] = true
	}
	paths := make([]string, 0, len(set))
	for k := range set {
		paths = append(paths, k)
	}
	sort.Strings(paths)
	var changed []string
	var diff []Change
	for _, p := range paths {
		a, aok := old[p]
		b, bok := nf[p]
		if aok == bok && a == b {
			continue
		}
		if aok && bok && m.schema.WithinBand(p, a, b) {
			nf[p] = a
			continue
		}
		changed = append(changed, p)
		var ap, bp *string
		if aok {
			ap = &a
		}
		if bok {
			bp = &b
		}
		diff = append(diff, Change{Path: p, From: m.redact(p, ap), To: m.redact(p, bp)})
	}
	if len(changed) == 0 {
		return nil, "", "", nil
	}
	states := map[string]State{}
	for k, v := range base.States {
		states[k] = v
	}
	var ran []string
	var effects []Keyed
	if m.options.Enabled {
		moved := map[string]bool{}
		for _, r := range m.reducers {
			due := r.readsAny(changed)
			for _, d := range r.After {
				if moved[d] {
					due = true
				}
			}
			if !due {
				continue
			}
			prev, has := base.States[r.Name]
			in := Input[S]{Generation: next, Snapshot: candidate, Prev: prev, HasPrev: has, Deps: depsOf(r, states), Changed: changed}
			st, fx, err := runStep(r, in, m.options.PrepareBudget)
			if err != nil {
				return nil, r.Name, err.Error(), diff
			}
			for i, e := range fx {
				effects = append(effects, Keyed{Key: EffectKey{Generation: next, Subscriber: r.Name, Ordinal: uint32(i)}, Effect: e})
			}
			states[r.Name] = st
			moved[r.Name] = true
			ran = append(ran, r.Name)
		}
	}
	class := Hot
	var machineFx []Effect
	seen := map[string]bool{}
	var processFields []string
	for _, p := range changed {
		c := m.schema.ClassOf(p)
		if c > class {
			class = c
		}
		var e Effect
		switch c {
		case Rebind:
			e = Effect{Kind: EffRebind, Target: m.schema.ComponentOf(p)}
		case Restart:
			e = Effect{Kind: EffRestart, Target: m.schema.ComponentOf(p)}
		case Process:
			processFields = append(processFields, p)
			continue
		default:
			continue
		}
		if !seen[e.String()] {
			seen[e.String()] = true
			machineFx = append(machineFx, e)
		}
	}
	if len(processFields) > 0 {
		machineFx = append(machineFx, Effect{Kind: EffProcess, Target: strings.Join(processFields, ",")})
	}
	sort.Slice(machineFx, func(i, j int) bool { return machineFx[i].less(machineFx[j]) })
	all := make([]Keyed, 0, len(machineFx)+len(effects))
	for i, e := range machineFx {
		all = append(all, Keyed{Key: EffectKey{Generation: next, Subscriber: "machine", Ordinal: uint32(i)}, Effect: e})
	}
	all = append(all, effects...)
	return &prepared[S]{
		snapshot: candidate,
		fields:   nf,
		diff:     diff,
		plan:     Plan{Generation: next, Changed: changed, Class: class, Ran: ran, Effects: all},
		states:   states,
	}, "", "", nil
}
