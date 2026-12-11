package live

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

const liveVectorsSHA256 = "652a2217c809841f4937946e5c6a04067d3207669cc814dc5efcb90299ffb3f6"

type probe struct {
	g     uint64
	slice string
	deps  string
	re    string
}

func (p probe) render() string {
	return fmt.Sprintf("g=%d;slice=%s;deps=%s;re=%s", p.g, p.slice, p.deps, p.re)
}

type vReducer struct {
	Name      string            `json:"name"`
	After     []string          `json:"after"`
	Reads     []string          `json:"reads"`
	FailOn    map[string]string `json:"fail_on"`
	PanicOn   map[string]string `json:"panic_on"`
	SlowOn    map[string]string `json:"slow_on"`
	ReenterOn map[string]string `json:"reenter_on"`
	Emit      []struct {
		Kind string `json:"kind"`
		From string `json:"from"`
	} `json:"emit"`
}

type vRule struct {
	Prefix     string   `json:"prefix"`
	Class      string   `json:"class"`
	Component  string   `json:"component"`
	Secret     bool     `json:"secret"`
	Hysteresis *float64 `json:"hysteresis"`
}

type vExpect struct {
	Outcome        string             `json:"outcome"`
	Generation     *uint64            `json:"generation"`
	Stage          string             `json:"stage"`
	Subscriber     string             `json:"subscriber"`
	ReasonPrefix   string             `json:"reason_prefix"`
	Ran            *[]string          `json:"ran"`
	Changed        *[]string          `json:"changed"`
	Class          string             `json:"class"`
	Effects        *[]string          `json:"effects"`
	LiveGeneration *uint64            `json:"live_generation"`
	States         map[string]*string `json:"states"`
	HasStates      bool               `json:"-"`
	LogDiff        *[][]string        `json:"log_diff"`
}

type vStep struct {
	Submit Fields          `json:"submit"`
	DryRun bool            `json:"dry_run"`
	AtMs   uint64          `json:"at_ms"`
	Expect json.RawMessage `json:"expect"`
}

type vCase struct {
	Name    string `json:"name"`
	Schema  []vRule
	Options struct {
		Enabled         *bool             `json:"enabled"`
		PrepareBudgetMs *uint64           `json:"prepare_budget_ms"`
		MaxApplies      []uint64          `json:"max_applies"`
		ValidateRefuse  map[string]string `json:"validate_refuse"`
	} `json:"options"`
	Reducers      []vReducer `json:"reducers"`
	Initial       Fields     `json:"initial"`
	Steps         []vStep    `json:"steps"`
	Order         []string   `json:"order"`
	RegisterError *struct {
		Kind  string   `json:"kind"`
		Names []string `json:"names"`
	} `json:"register_error"`
}

func hits(when map[string]string, f Fields) bool {
	for k, v := range when {
		if f[k] == v {
			return true
		}
	}
	return false
}

func mkProbe(spec vReducer, handle **Machine[Fields], budget time.Duration) Reducer[Fields] {
	return Reducer[Fields]{Name: spec.Name, After: spec.After, Reads: spec.Reads, Step: func(in Input[Fields]) (State, []Effect, error) {
		if hits(spec.FailOn, in.Snapshot) {
			return nil, nil, errors.New("fail: probe refused")
		}
		if hits(spec.PanicOn, in.Snapshot) {
			panic("probe panic")
		}
		if hits(spec.SlowOn, in.Snapshot) {
			time.Sleep(budget * 4)
		}
		re := "-"
		if hits(spec.ReenterOn, in.Snapshot) && *handle != nil {
			if o := (*handle).Submit(in.Snapshot, "reenter"); o.Kind == Refused {
				re = "refused:" + string(o.Stage)
			}
		}
		var slice []string
		keys := make([]string, 0, len(in.Snapshot))
		for k := range in.Snapshot {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ok := len(spec.Reads) == 0
			for _, r := range spec.Reads {
				ok = ok || PathUnder(k, r)
			}
			if ok {
				slice = append(slice, k+"="+in.Snapshot[k])
			}
		}
		var deps []string
		for _, d := range spec.After {
			if p, ok := in.Deps[d].(probe); ok {
				deps = append(deps, fmt.Sprintf("%s@%d", d, p.g))
			}
		}
		sort.Strings(deps)
		ds := "-"
		if len(deps) > 0 {
			ds = strings.Join(deps, ",")
		}
		var fx []Effect
		for _, e := range spec.Emit {
			fx = append(fx, Intent(e.Kind, in.Snapshot[e.From]))
		}
		return probe{g: in.Generation, slice: strings.Join(slice, ","), deps: ds, re: re}, fx, nil
	}}
}

func readVectors(t *testing.T, path, pin string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != pin {
		t.Fatalf("%s changed: recopy it from pleme-hotswap and update every pin", path)
	}
	return raw
}

func TestEveryLiveVectorHolds(t *testing.T) {
	raw := readVectors(t, "../conformance/live/vectors.json", liveVectorsSHA256)
	var doc struct {
		Cases []vCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) < 18 {
		t.Fatalf("only %d cases", len(doc.Cases))
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) { runLiveCase(t, c) })
	}
}

func runLiveCase(t *testing.T, c vCase) {
	budget := 2000 * time.Millisecond
	if c.Options.PrepareBudgetMs != nil {
		budget = time.Duration(*c.Options.PrepareBudgetMs) * time.Millisecond
	}
	opts := Options{Enabled: true, PrepareBudget: budget}
	if c.Options.Enabled != nil {
		opts.Enabled = *c.Options.Enabled
	}
	if len(c.Options.MaxApplies) == 2 {
		opts.MaxApplies = int(c.Options.MaxApplies[0])
		opts.MaxAppliesEvery = time.Duration(c.Options.MaxApplies[1]) * time.Millisecond
	}
	var schema Schema
	for _, r := range c.Schema {
		cl, ok := ParseClass(r.Class)
		if !ok {
			t.Fatalf("class %s", r.Class)
		}
		fr := FieldRule{Prefix: r.Prefix, Class: cl, Component: r.Component, Secret: r.Secret}
		if r.Hysteresis != nil {
			fr.Hysteresis, fr.Banded = *r.Hysteresis, true
		}
		schema.Rules = append(schema.Rules, fr)
	}
	var handle *Machine[Fields]
	b := NewBuilder[Fields](schema).Options(opts)
	for _, r := range c.Reducers {
		b.Reducer(mkProbe(r, &handle, budget))
	}
	if len(c.Options.ValidateRefuse) > 0 {
		b.Validate(func(f Fields) error {
			if hits(c.Options.ValidateRefuse, f) {
				return errors.New("invalid")
			}
			return nil
		})
	}
	m, err := b.Build(c.Initial, "initial")
	if c.RegisterError != nil {
		var re *RegisterError
		if !errors.As(err, &re) {
			t.Fatalf("registration must fail, got %v", err)
		}
		if string(re.Kind) != c.RegisterError.Kind || !reflect.DeepEqual(re.Names, c.RegisterError.Names) {
			t.Fatalf("register error %s %v, want %s %v", re.Kind, re.Names, c.RegisterError.Kind, c.RegisterError.Names)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	handle = m
	if c.Order != nil && !reflect.DeepEqual(m.Order(), c.Order) {
		t.Fatalf("order %v, want %v", m.Order(), c.Order)
	}
	base := time.Now()
	for n, s := range c.Steps {
		var e vExpect
		if err := json.Unmarshal(s.Expect, &e); err != nil {
			t.Fatal(err)
		}
		var probeE struct {
			States json.RawMessage `json:"states"`
		}
		_ = json.Unmarshal(s.Expect, &probeE)
		var o Outcome
		if s.DryRun {
			o = m.DryRun(s.Submit)
		} else {
			o = m.SubmitAt(s.Submit, "vector", base.Add(time.Duration(s.AtMs)*time.Millisecond))
		}
		tag := fmt.Sprintf("step %d", n)
		if string(o.Kind) != e.Outcome {
			t.Fatalf("%s: outcome %s (%s %s), want %s", tag, o.Kind, o.Stage, o.Reason, e.Outcome)
		}
		if (e.Outcome == "committed" || e.Outcome == "dry_run") && o.Plan == nil {
			t.Fatalf("%s: no plan", tag)
		}
		if e.Generation != nil && o.Generation != *e.Generation {
			t.Fatalf("%s: generation %d, want %d", tag, o.Generation, *e.Generation)
		}
		if o.Kind == Refused {
			if e.Stage != "" && string(o.Stage) != e.Stage {
				t.Fatalf("%s: stage %s, want %s", tag, o.Stage, e.Stage)
			}
			if e.Subscriber != "" && o.Subscriber != e.Subscriber {
				t.Fatalf("%s: subscriber %s, want %s", tag, o.Subscriber, e.Subscriber)
			}
			if e.ReasonPrefix != "" && !strings.HasPrefix(o.Reason, e.ReasonPrefix) {
				t.Fatalf("%s: reason %s", tag, o.Reason)
			}
		}
		if p := o.Plan; p != nil {
			norm := func(x []string) []string {
				if x == nil {
					return []string{}
				}
				return x
			}
			if e.Ran != nil && !reflect.DeepEqual(norm(p.Ran), norm(*e.Ran)) {
				t.Fatalf("%s: ran %v, want %v", tag, p.Ran, *e.Ran)
			}
			if e.Changed != nil && !reflect.DeepEqual(norm(p.Changed), norm(*e.Changed)) {
				t.Fatalf("%s: changed %v, want %v", tag, p.Changed, *e.Changed)
			}
			if e.Class != "" && p.Class.String() != e.Class {
				t.Fatalf("%s: class %s, want %s", tag, p.Class, e.Class)
			}
			if e.Effects != nil {
				got := []string{}
				for _, k := range p.Effects {
					got = append(got, k.String())
				}
				if !reflect.DeepEqual(got, norm(*e.Effects)) {
					t.Fatalf("%s: effects %v, want %v", tag, got, *e.Effects)
				}
			}
		}
		if e.LiveGeneration != nil && m.Generation() != *e.LiveGeneration {
			t.Fatalf("%s: live generation %d, want %d", tag, m.Generation(), *e.LiveGeneration)
		}
		if len(probeE.States) > 0 && string(probeE.States) != "null" {
			got := map[string]string{}
			for k, v := range m.Current().States {
				got[k] = v.(probe).render()
			}
			if len(e.States) == 0 && len(got) != 0 {
				t.Fatalf("%s: states %v, want none", tag, got)
			}
			for k, v := range e.States {
				g, ok := got[k]
				if v == nil && ok || v != nil && (!ok || g != *v) {
					t.Fatalf("%s: state %s = %q, want %v", tag, k, g, v)
				}
			}
		}
		if e.LogDiff != nil {
			log := m.Log()
			rec := log[len(log)-1]
			got := [][]string{}
			for _, ch := range rec.Diff {
				f, to := "", ""
				if ch.From != nil {
					f = *ch.From
				}
				if ch.To != nil {
					to = *ch.To
				}
				got = append(got, []string{ch.Path, f, to})
			}
			if !reflect.DeepEqual(got, *e.LogDiff) {
				t.Fatalf("%s: log diff %v, want %v", tag, got, *e.LogDiff)
			}
		}
	}
}
