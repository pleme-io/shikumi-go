package live

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"testing"
)

const controlVectorsSHA256 = "545e72a91d0f8615705305a8cf2ce5b36491dca86998e722fa868cc467bba793"

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

type keyTable map[string]string

func (k keyTable) Verify(actor, message, signature string) bool {
	key, ok := k[actor]
	return ok && shaHex(key+"\n"+message) == signature
}

type cControl struct {
	Name          string  `json:"name"`
	Path          string  `json:"path"`
	Tier          string  `json:"tier"`
	Kind          string  `json:"kind"`
	Agent         bool    `json:"agent"`
	Ceiling       string  `json:"ceiling"`
	RevertSignal  string  `json:"revert_signal"`
	Shadow        bool    `json:"shadow"`
	ShadowSamples *uint32 `json:"shadow_samples"`
	Harness       string  `json:"harness"`
	Catalog       string  `json:"catalog"`
	Sandbox       string  `json:"sandbox"`
}

type cCheck struct {
	Name  string   `json:"name"`
	On    []string `json:"on"`
	Path  string   `json:"path"`
	Op    string   `json:"op"`
	Value string   `json:"value"`
}

type cExpect struct {
	Kind       string  `json:"kind"`
	Gate       string  `json:"gate"`
	Generation *uint64 `json:"generation"`
	Page       *bool   `json:"page"`
	Cause      string  `json:"cause"`
	Fields     Fields  `json:"fields"`
	Outcome    string  `json:"outcome"`
	Samples    *uint32 `json:"samples"`
	Error      bool    `json:"error"`
}

type cStep struct {
	Act *struct {
		Actor   string `json:"actor"`
		Verb    string `json:"verb"`
		Control string `json:"control"`
		Value   string `json:"value"`
		Nonce   uint64 `json:"nonce"`
		Sign    string `json:"sign"`
	} `json:"act"`
	File    Fields `json:"file"`
	Observe *struct {
		Control string `json:"control"`
		OK      bool   `json:"ok"`
	} `json:"observe"`
	Tick   *struct{}       `json:"tick"`
	Signal string          `json:"signal"`
	Expect json.RawMessage `json:"expect"`
	Fields Fields          `json:"fields"`
}

type cCase struct {
	Name    string  `json:"name"`
	Schema  []vRule `json:"schema"`
	Initial Fields  `json:"initial"`
	Surface struct {
		Controls     []cControl `json:"controls"`
		Capabilities []Grant    `json:"capabilities"`
		Checks       []cCheck   `json:"checks"`
		KillSwitch   string     `json:"kill_switch"`
	} `json:"surface"`
	Catalog []struct {
		ID       string   `json:"id"`
		Reviewed bool     `json:"reviewed"`
		Harness  bool     `json:"harness"`
		Sandbox  []string `json:"sandbox"`
	} `json:"catalog"`
	Register struct {
		Refusals []struct {
			Entry string `json:"entry"`
			Why   string `json:"why"`
		} `json:"refusals"`
		AgentWrites string `json:"agent_writes"`
	} `json:"register"`
	Steps    []cStep `json:"steps"`
	Receipts []struct {
		Seq     uint64 `json:"seq"`
		Kind    string `json:"kind"`
		Gate    string `json:"gate"`
		Actor   string `json:"actor"`
		Control string `json:"control"`
		Value   string `json:"value"`
	} `json:"receipts"`
	Declaration json.RawMessage `json:"declaration"`
	Gaps        []string        `json:"gaps"`
}

func TestEveryControlVectorHolds(t *testing.T) {
	raw := readVectors(t, "../conformance/control/vectors.json", controlVectorsSHA256)
	var doc struct {
		Sealed []string `json:"sealed"`
		Tiers  []string `json:"tiers"`
		Gates  []string `json:"gates"`
		Keys   keyTable `json:"keys"`
		Cases  []cCase  `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc.Sealed, Sealed) || !reflect.DeepEqual(doc.Tiers, Tiers) {
		t.Fatalf("sealed or tiers drifted from the contract")
	}
	gates := []string{}
	for _, g := range Gates {
		gates = append(gates, string(g))
	}
	if !reflect.DeepEqual(doc.Gates, gates) {
		t.Fatalf("gates drifted: %v", gates)
	}
	if len(doc.Cases) < 29 {
		t.Fatalf("only %d cases", len(doc.Cases))
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) { runControlCase(t, c, doc.Keys) })
	}
}

func checkReceipt(t *testing.T, tag string, r Receipt, e cExpect, g uint64) {
	t.Helper()
	if e.Kind != "" && string(r.Kind) != e.Kind {
		t.Fatalf("%s: kind %s, want %s (%s)", tag, r.Kind, e.Kind, r.Reason)
	}
	if string(r.Gate) != e.Gate {
		t.Fatalf("%s: gate %q, want %q (%s)", tag, r.Gate, e.Gate, r.Reason)
	}
	if e.Generation != nil && g != *e.Generation {
		t.Fatalf("%s: generation %d, want %d", tag, g, *e.Generation)
	}
	if e.Page != nil && r.Page != *e.Page {
		t.Fatalf("%s: page %v", tag, r.Page)
	}
}

func runControlCase(t *testing.T, c cCase, keys keyTable) {
	var schema Schema
	for _, r := range c.Schema {
		cl, _ := ParseClass(r.Class)
		schema.Rules = append(schema.Rules, FieldRule{Prefix: r.Prefix, Class: cl, Secret: r.Secret})
	}
	var sur SurfaceSpec
	for _, k := range c.Surface.Controls {
		cs := ControlSpec{Name: k.Name, Path: k.Path, Tier: k.Tier, Kind: k.Kind, Agent: k.Agent, Ceiling: k.Ceiling,
			RevertSignal: k.RevertSignal, Shadow: k.Shadow, Harness: k.Harness, Catalog: k.Catalog, Sandbox: k.Sandbox}
		if k.ShadowSamples != nil {
			cs.ShadowSamples = *k.ShadowSamples
		}
		sur.Controls = append(sur.Controls, cs)
	}
	sur.Capabilities = c.Surface.Capabilities
	for _, k := range c.Surface.Checks {
		sur.Checks = append(sur.Checks, FieldCheck(k.Name, contains(k.On, "candidate"), contains(k.On, "live"), k.Path, Op(k.Op), k.Value))
	}
	sur.KillSwitch = c.Surface.KillSwitch
	var cat []CatalogEntry
	for _, e := range c.Catalog {
		cat = append(cat, CatalogEntry{ID: e.ID, Reviewed: e.Reviewed, Harness: e.Harness, Sandbox: e.Sandbox})
	}
	ctl, refusals, err := BuildController(NewBuilder[Fields](schema), c.Initial, "initial", sur, cat, keys, func(f Fields, p, v string) (Fields, error) {
		return SetField(f, p, v), nil
	}, Fields.Clone)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range refusals {
		got = append(got, r.Entry+" "+r.Why)
	}
	want := []string{}
	for _, r := range c.Register.Refusals {
		want = append(want, r.Entry+" "+r.Why)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refusals %v, want %v", got, want)
	}
	aw := "ok"
	if err := ctl.AgentWrites(); err != nil {
		aw = err.Error()
	}
	if aw != c.Register.AgentWrites {
		t.Fatalf("agent writes %s, want %s", aw, c.Register.AgentWrites)
	}
	m := ctl.Machine()
	for i, s := range c.Steps {
		tag := fmt.Sprintf("step %d", i)
		var e cExpect
		null := string(s.Expect) == "null" || len(s.Expect) == 0
		if !null {
			if err := json.Unmarshal(s.Expect, &e); err != nil {
				t.Fatal(err)
			}
		}
		switch {
		case s.Act != nil:
			a := Action{Actor: s.Act.Actor, Verb: Verb(s.Act.Verb), Control: s.Act.Control, Value: s.Act.Value, Nonce: s.Act.Nonce}
			key, has := "", false
			switch s.Act.Sign {
			case "good":
				key, has = keys[a.Actor]
			case "bad":
				key, has = "k-wrong", true
			}
			if has {
				a.Signature = shaHex(key + "\n" + a.Message())
			}
			r := ctl.Act(a)
			checkReceipt(t, tag, r, e, m.Generation())
			if e.Cause != "" && m.Current().Cause != e.Cause {
				t.Fatalf("%s: cause %s", tag, m.Current().Cause)
			}
		case s.File != nil:
			next := m.Current().Snapshot.Clone()
			for k, v := range s.File {
				next[k] = v
			}
			o := m.Submit(next, "file")
			if string(o.Kind) != e.Outcome || m.Generation() != *e.Generation {
				t.Fatalf("%s: file %s at %d, want %s at %d", tag, o.Kind, m.Generation(), e.Outcome, *e.Generation)
			}
		case s.Observe != nil:
			n, err := ctl.Observe(s.Observe.Control, s.Observe.OK)
			if e.Error {
				if err == nil {
					t.Fatalf("%s: observe should fail", tag)
				}
			} else if err != nil || n != *e.Samples {
				t.Fatalf("%s: samples %d %v", tag, n, err)
			}
		default:
			var r *Receipt
			if s.Tick != nil {
				r = ctl.Tick()
			} else {
				r = ctl.Signal(s.Signal)
			}
			switch {
			case r == nil && null:
			case r != nil && !null:
				checkReceipt(t, tag, *r, e, m.Generation())
			default:
				t.Fatalf("%s: got %+v, want %s", tag, r, s.Expect)
			}
		}
		want := e.Fields
		if want == nil {
			want = s.Fields
		}
		live := m.Current().Snapshot
		for k, v := range want {
			if live[k] != v {
				t.Fatalf("%s: field %s = %s, want %s", tag, k, live[k], v)
			}
		}
	}
	if c.Receipts != nil {
		rs := ctl.Receipts()
		if len(rs) != len(c.Receipts) {
			t.Fatalf("receipts %d, want %d", len(rs), len(c.Receipts))
		}
		for i, w := range c.Receipts {
			r := rs[i]
			if r.Seq != w.Seq || string(r.Kind) != w.Kind || string(r.Gate) != w.Gate || r.Actor != w.Actor || r.Control != w.Control || r.Value != w.Value {
				t.Fatalf("receipt %d: %+v, want %+v", i, r, w)
			}
		}
	}
	if len(c.Declaration) > 0 {
		js, err := ctl.Declaration().JSON()
		if err != nil {
			t.Fatal(err)
		}
		var got, want any
		_ = json.Unmarshal(js, &got)
		_ = json.Unmarshal(c.Declaration, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("declaration %s\nwant %s", js, c.Declaration)
		}
		if gaps := ctl.Declaration().Gaps(); !reflect.DeepEqual(gaps, c.Gaps) {
			t.Fatalf("gaps %v, want %v", gaps, c.Gaps)
		}
	}
}
