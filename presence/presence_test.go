package presence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	vectorDir      = "../conformance/model-socket"
	presenceSHA256 = "aa95852fbb21b5937d1d309d3223883d25beaa40e8b6d37dedffb3f4edd9d7c1"
	gateSHA256     = "c3031cc51e980b8f46ca8dd6d800384362a032eb248c62dbab71fdc7d8276afc"
	canary         = "planted-canary-not-a-key"
)

type presenceCase struct {
	ID     string                     `json:"id"`
	Config json.RawMessage            `json:"config"`
	Env    map[string]string          `json:"env"`
	Files  map[string]json.RawMessage `json:"files"`
	Expect json.RawMessage            `json:"expect"`
}

type gateCase struct {
	ID       string          `json:"id"`
	Presence json.RawMessage `json:"presence"`
	Feature  json.RawMessage `json:"feature"`
	Expect   GateValue       `json:"expect"`
}

func readVectors(t *testing.T, name, pin string, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(vectorDir, name))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != pin {
		t.Fatalf("%s drifted from the pinned contract copy: %s", name, got)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

func fakeEnv(t *testing.T, env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if name == "ANTHROPIC_API_KEY" {
			t.Errorf("probe looked up %s", name)
		}
		v, ok := env[name]
		return v, ok
	}
}

func fakeFiles(t *testing.T, files map[string]json.RawMessage) func(string) FileState {
	return func(path string) FileState {
		raw, ok := files[path]
		if !ok {
			return FileState{}
		}
		var word string
		if json.Unmarshal(raw, &word) == nil {
			switch word {
			case "unreadable":
				return FileState{Exists: true}
			case "readable":
				return FileState{Exists: true, Readable: true, Read: func() ([]byte, error) {
					t.Errorf("bytes of %s were read", path)
					return nil, fmt.Errorf("refused")
				}}
			}
		}
		return FileState{Exists: true, Readable: true, Read: func() ([]byte, error) { return raw, nil }}
	}
}

func TestPresenceVectors(t *testing.T) {
	var doc struct {
		Cases []presenceCase `json:"cases"`
	}
	readVectors(t, "presence.json", presenceSHA256, &doc)
	if len(doc.Cases) == 0 {
		t.Fatal("no presence cases")
	}
	for _, c := range doc.Cases {
		t.Run(c.ID, func(t *testing.T) {
			cfg, err := DecodePresenceConfig(c.Config)
			if err != nil {
				t.Fatal(err)
			}
			want, err := DecodeModelPresence(c.Expect)
			if err != nil {
				t.Fatal(err)
			}
			got := Detect(cfg, fakeEnv(t, c.Env), fakeFiles(t, c.Files))
			if !reflect.DeepEqual(got, want) {
				gj, _ := json.Marshal(got)
				t.Fatalf("got  %s\nwant %s", gj, c.Expect)
			}
			assertNoCanary(t, got)
		})
	}
	t.Logf("presence vectors: %d", len(doc.Cases))
}

func TestGateVectors(t *testing.T) {
	var doc struct {
		Cases []gateCase `json:"cases"`
	}
	readVectors(t, "gate.json", gateSHA256, &doc)
	if len(doc.Cases) == 0 {
		t.Fatal("no gate cases")
	}
	for _, c := range doc.Cases {
		t.Run(c.ID, func(t *testing.T) {
			p, err := DecodeModelPresence(c.Presence)
			if err != nil {
				t.Fatal(err)
			}
			f, err := DecodeFeatureGate(c.Feature)
			if err != nil {
				t.Fatal(err)
			}
			if got := Gate(f, p); got != c.Expect {
				t.Fatalf("got %s want %s", got, c.Expect)
			}
		})
	}
	t.Logf("gate vectors: %d", len(doc.Cases))
}

func assertNoCanary(t *testing.T, values ...any) {
	t.Helper()
	for _, v := range values {
		j, _ := json.Marshal(v)
		for _, rendered := range []string{string(j), fmt.Sprintf("%v", v), fmt.Sprintf("%+v", v), fmt.Sprintf("%#v", v)} {
			if strings.Contains(rendered, canary) {
				t.Fatalf("canary leaked: %s", rendered)
			}
		}
	}
}

func TestPlantedKeyNeverSurfaces(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", canary)
	dir := t.TempDir()
	key := filepath.Join(dir, "api-key")
	if err := os.WriteFile(key, []byte(canary), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodePresenceConfig([]byte(`{"claude":{"keyFile":"` + key + `"}}`))
	if err != nil {
		t.Fatal(err)
	}
	p := Detect(cfg, nil, nil)
	layer := Layer(cfg)
	assertNoCanary(t, p, layer, layer.Discover(context.Background()), Gate(FeatureGate{}, p))
	if p.Hosts[1].Host != ModelHostClaude || p.Hosts[1].State != PresenceStateDeclared {
		t.Fatalf("readable key file not declared: %+v", p.Hosts[1])
	}
}

func TestEnvKeyAloneIsAbsent(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", canary)
	p := Detect(PresenceConfig{}, nil, func(string) FileState { return FileState{} })
	for _, h := range p.Hosts {
		if h.Host == ModelHostClaude && h.State != PresenceStateAbsent {
			t.Fatalf("env key became a presence source: %+v", h)
		}
	}
	assertNoCanary(t, p)
}

func TestFeatureAbsentMeansNoKey(t *testing.T) {
	p := Detect(PresenceConfig{}, fakeEnv(t, nil), func(string) FileState { return FileState{} })
	j, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(j, &raw); err != nil {
		t.Fatal(err)
	}
	if _, has := raw["features"]; has {
		t.Fatalf("features key present with no features configured: %s", j)
	}
	if p.Features != nil {
		t.Fatalf("features not nil: %#v", p.Features)
	}
}

func TestDefaultStat(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte(`{"routes":[{"grades":["ergo"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := Stat(filepath.Join(dir, "missing")); s.Exists {
		t.Fatal("missing file exists")
	}
	if s := Stat(dir); !s.Exists || s.Readable {
		t.Fatalf("directory state wrong: %+v", s)
	}
	if s := Stat(file); !s.Exists || !s.Readable {
		t.Fatalf("file state wrong: %+v", s)
	}
	routes := file
	p := Detect(PresenceConfig{Socket: &SocketProbeConfig{RoutesFile: &routes}}, fakeEnv(t, nil), nil)
	if h := p.Hosts[0]; h.State != PresenceStateDeclared || !reflect.DeepEqual(h.Grades, []string{"ergo"}) {
		t.Fatalf("routes file not read: %+v", h)
	}
}

func TestPassiveOffReportsOff(t *testing.T) {
	p := Detect(PresenceConfig{Probes: &ProbeSettings{Passive: false}}, fakeEnv(t, map[string]string{SessionEnv: "1"}), nil)
	if len(p.Hosts) != 3 {
		t.Fatalf("hosts: %+v", p.Hosts)
	}
	for _, h := range p.Hosts {
		if h.State != PresenceStateOff {
			t.Fatalf("passive off still probed: %+v", h)
		}
	}
}

func TestLayerExposesOneKey(t *testing.T) {
	layer := LayerWith(PresenceConfig{}, fakeEnv(t, map[string]string{SessionEnv: "1"}), func(string) FileState { return FileState{} })
	got := layer.Discover(context.Background())
	if len(got) != 1 {
		t.Fatalf("want one key, got %v", got)
	}
	p, ok := got[Key].(ModelPresence)
	if !ok {
		t.Fatalf("key %q holds %T", Key, got[Key])
	}
	if p.Hosts[2].State != PresenceStateDeclared {
		t.Fatalf("session not declared: %+v", p.Hosts[2])
	}
}
