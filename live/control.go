package live

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

var Sealed = []string{"credential", "approval", "destroy", "replace", "capability", "security_policy"}

var Tiers = []string{"value", "rule", "program"}

type Tier string

const (
	TierValue   Tier = "value"
	TierRule    Tier = "rule"
	TierProgram Tier = "program"
)

func ParseTier(s string) (Tier, bool) {
	switch s {
	case "value", "rule", "program":
		return Tier(s), true
	}
	return "", false
}

type Ceiling struct {
	Ranged bool
	Lo, Hi float64
	OneOf  []string
}

func ParseCeiling(text string) (Ceiling, bool) {
	t := strings.TrimSpace(text)
	if t == "" {
		return Ceiling{}, false
	}
	if lo, hi, ok := strings.Cut(t, ".."); ok {
		a, e1 := strconv.ParseFloat(strings.TrimSpace(lo), 64)
		b, e2 := strconv.ParseFloat(strings.TrimSpace(hi), 64)
		if e1 == nil && e2 == nil {
			return Ceiling{Ranged: true, Lo: a, Hi: b}, a <= b
		}
	}
	var set []string
	for _, s := range strings.Split(t, "|") {
		set = append(set, strings.TrimSpace(s))
	}
	return Ceiling{OneOf: set}, true
}

func (c Ceiling) Admits(value string) error {
	if c.Ranged {
		v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return fmt.Errorf("%s is not a number", value)
		}
		if v < c.Lo || v > c.Hi {
			return fmt.Errorf("%v is outside %v..%v", v, c.Lo, c.Hi)
		}
		return nil
	}
	for _, s := range c.OneOf {
		if s == value {
			return nil
		}
	}
	return fmt.Errorf("%s is not one of %s", value, strings.Join(c.OneOf, "|"))
}

type ControlSpec struct {
	Name          string
	Path          string
	Tier          string
	Kind          string
	Agent         bool
	Ceiling       string
	RevertSignal  string
	Shadow        bool
	ShadowSamples uint32
	Harness       string
	Catalog       string
	Sandbox       string
}

type Grant struct {
	Principal string   `json:"principal"`
	SignedBy  string   `json:"signed_by"`
	Controls  []string `json:"controls"`
}

type Op string

const (
	OpLt Op = "lt"
	OpLe Op = "le"
	OpGt Op = "gt"
	OpGe Op = "ge"
	OpEq Op = "eq"
	OpNe Op = "ne"
	OpIn Op = "in"
)

func Holds(f Fields, path string, op Op, want string) bool {
	got, ok := f[path]
	if !ok {
		return false
	}
	num := func() (float64, float64, bool) {
		a, e1 := strconv.ParseFloat(strings.TrimSpace(got), 64)
		b, e2 := strconv.ParseFloat(strings.TrimSpace(want), 64)
		return a, b, e1 == nil && e2 == nil
	}
	switch op {
	case OpEq:
		return got == want
	case OpNe:
		return got != want
	case OpIn:
		for _, w := range strings.Split(want, "|") {
			if w == got {
				return true
			}
		}
		return false
	case OpLt:
		a, b, ok := num()
		return ok && a < b
	case OpLe:
		a, b, ok := num()
		return ok && a <= b
	case OpGt:
		a, b, ok := num()
		return ok && a > b
	case OpGe:
		a, b, ok := num()
		return ok && a >= b
	}
	return false
}

type Check struct {
	Name        string
	OnCandidate bool
	OnLive      bool
	Pred        func(Fields) error
}

func FieldCheck(name string, onCandidate, onLive bool, path string, op Op, value string) Check {
	return Check{Name: name, OnCandidate: onCandidate, OnLive: onLive, Pred: func(f Fields) error {
		if Holds(f, path, op, value) {
			return nil
		}
		got, ok := f[path]
		if !ok {
			got = "nothing"
		}
		return fmt.Errorf("%s %s %s does not hold (got %s)", path, op, value, got)
	}}
}

func (k Check) On() []string {
	out := []string{}
	if k.OnCandidate {
		out = append(out, "candidate")
	}
	if k.OnLive {
		out = append(out, "live")
	}
	return out
}

type SurfaceSpec struct {
	Controls     []ControlSpec
	Capabilities []Grant
	Checks       []Check
	KillSwitch   string
}

type CatalogEntry struct {
	ID       string
	Reviewed bool
	Harness  bool
	Sandbox  []string
}

type Verb string

const (
	VerbSet     Verb = "set"
	VerbPropose Verb = "propose"
	VerbPromote Verb = "promote"
	VerbInstall Verb = "install"
	VerbKill    Verb = "kill"
	VerbRevive  Verb = "revive"
)

type Action struct {
	Actor     string
	Verb      Verb
	Control   string
	Value     string
	Nonce     uint64
	Signature string
}

func (a Action) Message() string {
	return fmt.Sprintf("%s\n%s\n%s\n%s\n%d", a.Actor, a.Verb, a.Control, a.Value, a.Nonce)
}

type Verifier interface {
	Verify(actor, message, signature string) bool
}

type Gate string

const (
	GateIdentity   Gate = "identity"
	GateReplay     Gate = "replay"
	GateKill       Gate = "kill"
	GateControl    Gate = "control"
	GateCapability Gate = "capability"
	GateTier       Gate = "tier"
	GateCeiling    Gate = "ceiling"
	GateShadow     Gate = "shadow"
	GateCatalog    Gate = "catalog"
	GateHarness    Gate = "harness"
	GateSandbox    Gate = "sandbox"
	GateKensa      Gate = "kensa"
	GatePrepare    Gate = "prepare"
	GateLiveCheck  Gate = "live_check"
	GateSignal     Gate = "signal"
)

var Gates = []Gate{GateIdentity, GateReplay, GateKill, GateControl, GateCapability, GateTier, GateCeiling,
	GateShadow, GateCatalog, GateHarness, GateSandbox, GateKensa, GatePrepare, GateLiveCheck, GateSignal}

type Kind string

const (
	KindCommitted Kind = "committed"
	KindShadowed  Kind = "shadowed"
	KindRefused   Kind = "refused"
	KindReverted  Kind = "reverted"
	KindUnchanged Kind = "unchanged"
	KindKilled    Kind = "killed"
	KindRevived   Kind = "revived"
)

type Receipt struct {
	Seq        uint64
	Generation uint64
	Actor      string
	Verb       string
	Control    string
	Value      string
	Kind       Kind
	Gate       Gate
	Reason     string
	Page       bool
}

type Refusal struct {
	Entry string
	Why   string
}

type control struct {
	spec    ControlSpec
	tier    Tier
	ceiling *Ceiling
}

type shadow struct {
	value    string
	samples  uint32
	diverged bool
}

type Controller[S Snapshot] struct {
	machine     *Machine[S]
	controls    []control
	grants      []Grant
	checks      []Check
	killSwitch  string
	agentWrites string
	catalog     map[string]CatalogEntry
	verifier    Verifier
	apply       func(S, string, string) (S, error)
	clone       func(S) S
	Sink        func(Receipt)
	OnCommit    func(S)

	mu        sync.Mutex
	killedAll bool
	killed    map[string]bool
	nonces    map[string]uint64
	shadows   map[string]*shadow
	good      *Generation[S]
	sinceGood []string
	receipts  []Receipt
}

func contains(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

func admit(spec ControlSpec, refusals *[]Refusal) (control, bool) {
	entry := "control/" + spec.Name
	tier, ok := ParseTier(spec.Tier)
	if !ok {
		*refusals = append(*refusals, Refusal{entry, "tier"})
		return control{}, false
	}
	if spec.Agent {
		var why []string
		if contains(Sealed, spec.Kind) {
			why = append(why, "sealed")
		}
		switch tier {
		case TierValue:
			if _, ok := ParseCeiling(spec.Ceiling); !ok {
				why = append(why, "ceiling")
			}
			if strings.TrimSpace(spec.RevertSignal) == "" {
				why = append(why, "revert_signal")
			}
		case TierRule:
			if !spec.Shadow {
				why = append(why, "shadow")
			}
			if strings.TrimSpace(spec.RevertSignal) == "" {
				why = append(why, "revert_signal")
			}
		case TierProgram:
			for _, kv := range [][2]string{{"harness", spec.Harness}, {"catalog", spec.Catalog}, {"sandbox", spec.Sandbox}} {
				if strings.TrimSpace(kv[1]) == "" {
					why = append(why, kv[0])
				}
			}
		}
		for _, w := range why {
			*refusals = append(*refusals, Refusal{entry, w})
		}
		if len(why) > 0 {
			spec.Agent = false
		}
	}
	c := control{spec: spec, tier: tier}
	if ce, ok := ParseCeiling(spec.Ceiling); ok {
		c.ceiling = &ce
	}
	return c, true
}

func BuildController[S Snapshot](
	b *Builder[S], initial S, cause string, surface SurfaceSpec, catalog []CatalogEntry,
	verifier Verifier, apply func(S, string, string) (S, error), clone func(S) S,
) (*Controller[S], []Refusal, error) {
	var refusals []Refusal
	var controls []control
	for _, spec := range surface.Controls {
		dup := false
		for _, c := range controls {
			if c.spec.Name == spec.Name {
				dup = true
			}
		}
		if dup {
			refusals = append(refusals, Refusal{"control/" + spec.Name, "duplicate"})
			continue
		}
		if spec.Path == "" {
			spec.Path = spec.Name
		}
		if spec.ShadowSamples == 0 {
			spec.ShadowSamples = 3
		}
		if c, ok := admit(spec, &refusals); ok {
			controls = append(controls, c)
		}
	}
	agentWritable := func(n string) bool {
		for _, c := range controls {
			if c.spec.Name == n && c.spec.Agent {
				return true
			}
		}
		return false
	}
	var grants []Grant
	for _, g := range surface.Capabilities {
		entry := "capability/" + g.Principal
		if !strings.HasPrefix(g.Principal, "agent:") {
			refusals = append(refusals, Refusal{entry, "principal"})
			continue
		}
		if strings.TrimSpace(g.SignedBy) == "" {
			refusals = append(refusals, Refusal{entry, "signed_by"})
			continue
		}
		kept := []string{}
		for _, n := range g.Controls {
			if agentWritable(n) {
				kept = append(kept, n)
			} else {
				refusals = append(refusals, Refusal{entry, "grant:" + n})
			}
		}
		grants = append(grants, Grant{Principal: g.Principal, SignedBy: g.SignedBy, Controls: kept})
	}
	agentWrites := ""
	anyAgent := false
	for _, c := range controls {
		anyAgent = anyAgent || c.spec.Agent
	}
	if anyAgent {
		var why []string
		if len(grants) == 0 {
			why = append(why, "capabilities")
		}
		cand, live := false, false
		for _, k := range surface.Checks {
			cand = cand || k.OnCandidate
			live = live || k.OnLive
		}
		if !cand {
			why = append(why, "check:candidate")
		}
		if !live {
			why = append(why, "check:live")
		}
		if strings.TrimSpace(surface.KillSwitch) == "" {
			why = append(why, "kill_switch")
		}
		for _, w := range why {
			refusals = append(refusals, Refusal{"surface", w})
		}
		agentWrites = strings.Join(why, ",")
	}
	checks := append([]Check(nil), surface.Checks...)
	b.Validate(func(s S) error {
		f := s.Fields()
		for _, k := range checks {
			if k.OnCandidate {
				if err := k.Pred(f); err != nil {
					return fmt.Errorf("kensa %s: %w", k.Name, err)
				}
			}
		}
		return nil
	})
	m, err := b.Build(initial, cause)
	if err != nil {
		return nil, refusals, err
	}
	cat := map[string]CatalogEntry{}
	for _, e := range catalog {
		cat[e.ID] = e
	}
	return &Controller[S]{
		machine: m, controls: controls, grants: grants, checks: checks, killSwitch: surface.KillSwitch,
		agentWrites: agentWrites, catalog: cat, verifier: verifier, apply: apply, clone: clone,
		killed: map[string]bool{}, nonces: map[string]uint64{}, shadows: map[string]*shadow{}, good: m.Current(),
	}, refusals, nil
}

func (c *Controller[S]) Machine() *Machine[S] { return c.machine }

func (c *Controller[S]) AgentWrites() error {
	if c.agentWrites == "" {
		return nil
	}
	return fmt.Errorf("%s", c.agentWrites)
}

func (c *Controller[S]) Receipts() []Receipt {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Receipt(nil), c.receipts...)
}

func (c *Controller[S]) AttestedGood() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.good.N
}

func (c *Controller[S]) find(name string) *control {
	for i := range c.controls {
		if c.controls[i].spec.Name == name {
			return &c.controls[i]
		}
	}
	return nil
}

func (c *Controller[S]) record(g uint64, actor, verb, ctl, value string, kind Kind, gate Gate, reason string, page bool) Receipt {
	if k := c.find(ctl); k != nil && c.machine.Schema().IsSecret(k.spec.Path) {
		value = "<redacted>"
	}
	r := Receipt{Seq: uint64(len(c.receipts)) + 1, Generation: g, Actor: actor, Verb: verb, Control: ctl, Value: value,
		Kind: kind, Gate: gate, Reason: reason, Page: page}
	c.receipts = append(c.receipts, r)
	if c.Sink != nil {
		c.Sink(r)
	}
	return r
}

func (c *Controller[S]) refuse(a Action, gate Gate, reason string) Receipt {
	return c.record(c.machine.Generation(), a.Actor, string(a.Verb), a.Control, a.Value, KindRefused, gate, reason, false)
}

func (c *Controller[S]) killedByConfig() bool {
	if c.killSwitch == "" {
		return false
	}
	v, ok := c.machine.Current().Snapshot.Fields()[c.killSwitch]
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "false", "off", "0", "no":
		return true
	}
	return false
}

func (c *Controller[S]) Killed(actor string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.killedAll || c.killed[actor] || c.killedByConfig()
}

func (c *Controller[S]) Act(a Action) Receipt {
	c.mu.Lock()
	defer c.mu.Unlock()
	isAgent := strings.HasPrefix(a.Actor, "agent:")
	isOperator := strings.HasPrefix(a.Actor, "operator:")
	if !isAgent && !isOperator {
		return c.refuse(a, GateIdentity, "a principal is agent:<name> or operator:<name>")
	}
	if a.Signature == "" {
		return c.refuse(a, GateIdentity, "an anonymous action is refused")
	}
	if !c.verifier.Verify(a.Actor, a.Message(), a.Signature) {
		return c.refuse(a, GateIdentity, "the signature does not verify for "+a.Actor)
	}
	if n, ok := c.nonces[a.Actor]; ok && a.Nonce <= n {
		return c.refuse(a, GateReplay, fmt.Sprintf("nonce %d is not past the last one seen", a.Nonce))
	}
	c.nonces[a.Actor] = a.Nonce
	switch a.Verb {
	case VerbKill:
		return c.kill(a)
	case VerbRevive:
		return c.revive(a, isOperator)
	}
	if isAgent && (c.killedAll || c.killed[a.Actor] || c.killedByConfig()) {
		return c.refuse(a, GateKill, "agent writes are switched off")
	}
	ctl := c.find(a.Control)
	if ctl == nil {
		return c.refuse(a, GateControl, a.Control+" is not a declared control")
	}
	if isAgent {
		if c.agentWrites != "" {
			return c.refuse(a, GateCapability, "the surface refuses agent writes: "+c.agentWrites)
		}
		granted := false
		if ctl.spec.Agent {
			for _, g := range c.grants {
				if g.Principal == a.Actor && contains(g.Controls, ctl.spec.Name) {
					granted = true
				}
			}
		}
		if !granted {
			return c.refuse(a, GateCapability, a.Actor+" holds no grant for "+ctl.spec.Name)
		}
		fits := (ctl.tier == TierValue && a.Verb == VerbSet) ||
			(ctl.tier == TierRule && (a.Verb == VerbPropose || a.Verb == VerbPromote)) ||
			(ctl.tier == TierProgram && a.Verb == VerbInstall)
		if !fits {
			how := map[Tier]string{TierValue: "set", TierRule: "propose, then promote", TierProgram: "install"}[ctl.tier]
			return c.refuse(a, GateTier, fmt.Sprintf("an agent writes a %s control by %s", ctl.tier, how))
		}
		if ctl.tier == TierValue && ctl.ceiling != nil {
			if err := ctl.ceiling.Admits(a.Value); err != nil {
				return c.refuse(a, GateCeiling, err.Error())
			}
		}
	} else {
		fits := a.Verb == VerbSet ||
			(ctl.tier == TierRule && (a.Verb == VerbPropose || a.Verb == VerbPromote)) ||
			(ctl.tier == TierProgram && a.Verb == VerbInstall)
		if !fits {
			return c.refuse(a, GateTier, fmt.Sprintf("%s does not apply to a %s control", a.Verb, ctl.tier))
		}
	}
	if a.Verb == VerbInstall && a.Value != "off" {
		e, ok := c.catalog[a.Value]
		switch {
		case !ok:
			return c.refuse(a, GateCatalog, a.Value+" is not in the catalog")
		case !e.Reviewed:
			return c.refuse(a, GateCatalog, e.ID+" is not reviewed")
		case !e.Harness:
			return c.refuse(a, GateHarness, e.ID+" has not passed the harness")
		}
		allowed := map[string]bool{}
		for _, s := range strings.Split(ctl.spec.Sandbox, ",") {
			if s = strings.TrimSpace(s); s != "" {
				allowed[s] = true
			}
		}
		var extra []string
		for _, s := range e.Sandbox {
			if !allowed[s] {
				extra = append(extra, s)
			}
		}
		if len(extra) > 0 {
			return c.refuse(a, GateSandbox, fmt.Sprintf("%s asks for %s beyond the sandbox", e.ID, strings.Join(extra, ",")))
		}
	}
	if a.Verb == VerbPromote {
		s, ok := c.shadows[ctl.spec.Name]
		switch {
		case !ok:
			return c.refuse(a, GateShadow, "nothing is in shadow")
		case s.value != a.Value:
			return c.refuse(a, GateShadow, "the promoted value is not the one in shadow")
		case s.diverged:
			delete(c.shadows, ctl.spec.Name)
			return c.refuse(a, GateShadow, "the shadow diverged")
		case s.samples < ctl.spec.ShadowSamples:
			return c.refuse(a, GateShadow, fmt.Sprintf("the shadow has %d of %d samples", s.samples, ctl.spec.ShadowSamples))
		}
	}
	cur := c.machine.Current()
	cand, err := c.apply(cur.Snapshot, ctl.spec.Path, a.Value)
	if err != nil {
		return c.refuse(a, GatePrepare, err.Error())
	}
	f := cand.Fields()
	for _, k := range c.checks {
		if k.OnCandidate {
			if err := k.Pred(f); err != nil {
				return c.refuse(a, GateKensa, k.Name+": "+err.Error())
			}
		}
	}
	if a.Verb == VerbPropose {
		o := c.machine.DryRun(cand)
		if o.Kind == Refused {
			return c.refuse(a, GatePrepare, o.Reason)
		}
		c.shadows[ctl.spec.Name] = &shadow{value: a.Value}
		return c.record(cur.N, a.Actor, string(a.Verb), a.Control, a.Value, KindShadowed, "", "", false)
	}
	o := c.machine.Submit(cand, a.Actor)
	switch o.Kind {
	case Committed:
		if a.Verb == VerbPromote {
			delete(c.shadows, ctl.spec.Name)
		}
		if isAgent {
			c.sinceGood = append(c.sinceGood, ctl.spec.Name)
		}
		if c.OnCommit != nil {
			c.OnCommit(cand)
		}
		return c.record(o.Generation, a.Actor, string(a.Verb), a.Control, a.Value, KindCommitted, "", "", false)
	case Unchanged:
		return c.record(o.Generation, a.Actor, string(a.Verb), a.Control, a.Value, KindUnchanged, "", "", false)
	default:
		return c.refuse(a, GatePrepare, o.Reason)
	}
}

func (c *Controller[S]) kill(a Action) Receipt {
	switch {
	case a.Control == "all":
		c.killedAll = true
	case strings.HasPrefix(a.Control, "agent:"):
		c.killed[a.Control] = true
	default:
		return c.refuse(a, GateControl, "kill takes all or agent:<name>")
	}
	return c.record(c.machine.Generation(), a.Actor, "kill", a.Control, a.Value, KindKilled, "", "", false)
}

func (c *Controller[S]) revive(a Action, isOperator bool) Receipt {
	if !isOperator {
		return c.refuse(a, GateCapability, "only an operator turns agent writes back on")
	}
	switch {
	case a.Control == "all":
		c.killedAll = false
	case strings.HasPrefix(a.Control, "agent:"):
		delete(c.killed, a.Control)
	default:
		return c.refuse(a, GateControl, "revive takes all or agent:<name>")
	}
	return c.record(c.machine.Generation(), a.Actor, "revive", a.Control, a.Value, KindRevived, "", "", false)
}

func (c *Controller[S]) Observe(name string, ok bool) (uint32, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, found := c.shadows[name]
	if !found {
		return 0, fmt.Errorf("%s has nothing in shadow", name)
	}
	s.samples++
	if !ok {
		s.diverged = true
	}
	return s.samples, nil
}

func (c *Controller[S]) revert(why string, gate Gate, ctl string) Receipt {
	good := c.good
	cur := c.machine.Current()
	if good.N == cur.N {
		return c.record(cur.N, "system", "revert", ctl, "", KindRefused, gate, why+"; no attested-good generation to revert to", true)
	}
	snap := c.clone(good.Snapshot)
	from := strconv.FormatUint(good.N, 10)
	o := c.machine.Submit(snap, "revert:"+string(gate)+":"+why)
	switch o.Kind {
	case Committed, Unchanged:
		c.sinceGood = nil
		c.good = c.machine.Current()
		if o.Kind == Committed && c.OnCommit != nil {
			c.OnCommit(snap)
		}
		k := KindReverted
		if o.Kind == Unchanged {
			k = KindUnchanged
		}
		return c.record(c.machine.Generation(), "system", "revert", ctl, from, k, gate, why, true)
	default:
		return c.record(cur.N, "system", "revert", ctl, from, KindRefused, gate, why+"; the revert was refused: "+o.Reason, true)
	}
}

func (c *Controller[S]) Tick() *Receipt {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur := c.machine.Current()
	f := cur.Snapshot.Fields()
	for _, k := range c.checks {
		if k.OnLive {
			if err := k.Pred(f); err != nil {
				r := c.revert(k.Name+": "+err.Error(), GateLiveCheck, k.Name)
				return &r
			}
		}
	}
	c.good = cur
	c.sinceGood = nil
	return nil
}

func (c *Controller[S]) Signal(name string) *Receipt {
	c.mu.Lock()
	defer c.mu.Unlock()
	hit := false
	for _, n := range c.sinceGood {
		if k := c.find(n); k != nil && k.spec.RevertSignal == name {
			hit = true
		}
	}
	if !hit {
		return nil
	}
	r := c.revert(name, GateSignal, name)
	return &r
}

type DeclaredControl struct {
	Name         string `json:"name"`
	Tier         string `json:"tier"`
	Kind         string `json:"kind"`
	Live         bool   `json:"live"`
	Agent        bool   `json:"agent"`
	Ceiling      string `json:"ceiling,omitempty"`
	RevertSignal string `json:"revert_signal,omitempty"`
	Shadow       *bool  `json:"shadow,omitempty"`
	Harness      string `json:"harness,omitempty"`
	Catalog      string `json:"catalog,omitempty"`
	Sandbox      string `json:"sandbox,omitempty"`
}

type DeclaredCheck struct {
	Name string   `json:"name"`
	On   []string `json:"on"`
}

type Declaration struct {
	Controls     []DeclaredControl `json:"controls"`
	Capabilities []Grant           `json:"capabilities"`
	Checks       []DeclaredCheck   `json:"checks"`
	KillSwitch   string            `json:"kill_switch,omitempty"`
}

func IsLive(c ReloadClass) bool { return c == Hot || c == Rebind }

func (d Declaration) Gaps() []string {
	out := []string{}
	for _, c := range d.Controls {
		if !c.Live {
			out = append(out, "control/"+c.Name)
		}
	}
	return out
}

func (d Declaration) JSON() ([]byte, error) { return json.Marshal(d) }

func (c *Controller[S]) Declaration() Declaration {
	sc := c.machine.Schema()
	d := Declaration{Controls: []DeclaredControl{}, Capabilities: append([]Grant{}, c.grants...), Checks: []DeclaredCheck{}, KillSwitch: c.killSwitch}
	for _, k := range c.controls {
		dc := DeclaredControl{Name: k.spec.Name, Tier: string(k.tier), Kind: k.spec.Kind, Live: IsLive(sc.ClassOf(k.spec.Path)),
			Agent: k.spec.Agent, Ceiling: k.spec.Ceiling, RevertSignal: k.spec.RevertSignal, Harness: k.spec.Harness,
			Catalog: k.spec.Catalog, Sandbox: k.spec.Sandbox}
		if k.tier == TierRule {
			s := k.spec.Shadow
			dc.Shadow = &s
		}
		d.Controls = append(d.Controls, dc)
	}
	for _, k := range c.checks {
		d.Checks = append(d.Checks, DeclaredCheck{Name: k.Name, On: k.On()})
	}
	return d
}

func SetField(f Fields, path, value string) Fields {
	out := f.Clone()
	out[path] = value
	return out
}
