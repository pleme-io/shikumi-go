package shikumi

import (
	"context"
	"fmt"
	"reflect"
	"testing"
)

type discoCfg struct {
	Tenant string `yaml:"tenant"`
	Port   int    `yaml:"port"`
	Region string `yaml:"region" env:"REGION, default=us-east-1"`
	Zone   string `yaml:"zone"`
	Probe  struct {
		Kind  string `yaml:"kind"`
		Depth int    `yaml:"depth"`
	} `yaml:"probe"`
	Found discoFound `yaml:"found"`
}

type discoFound struct {
	Name  string
	Count int
}

func discoLayer(m map[string]any) DiscoveryLayer {
	return DiscoveryLayerFunc{N: "test", Fn: func(context.Context) map[string]any { return m }}
}

func pipelineNames[Root any](l *Loader[Root], path string) []string {
	var names []string
	for _, layer := range l.pipeline(path) {
		names = append(names, layer.Name())
	}
	return names
}

func TestLoadFoldsDiscoveryLayers(t *testing.T) {
	got, err := For[discoCfg]("disco").
		Discovered(discoLayer(map[string]any{"tenant": "detected", "probe": map[string]any{"kind": "passive"}})).
		Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Tenant != "detected" || got.Probe.Kind != "passive" {
		t.Fatalf("classic Load ignored discovery: %+v", got)
	}
}

func TestLoadDiscoveryPrecedence(t *testing.T) {
	path := writeFile(t, "disco.yaml", "zone: from-file\n")
	t.Setenv("DISCO_PORT", "9000")
	got, err := For[discoCfg]("disco").
		Path(path).
		EnvPrefix("DISCO_").
		Defaults(discoCfg{Tenant: "operator"}).
		Discovered(discoLayer(map[string]any{
			"tenant": "detected",
			"port":   7000,
			"region": "detected-region",
			"zone":   "detected-zone",
			"probe":  map[string]any{"kind": "detected-kind", "depth": 3},
		})).
		Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]bool{
		"defaults beat discovery":     got.Tenant == "operator",
		"env beats discovery":         got.Port == 9000,
		"tag default beats discovery": got.Region == "us-east-1",
		"file beats discovery":        got.Zone == "from-file",
		"discovery fills kind":        got.Probe.Kind == "detected-kind",
		"discovery fills depth":       got.Probe.Depth == 3,
	}
	for name, ok := range checks {
		if !ok {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

func TestLoadDiscoveryZeroDefaultDoesNotShadow(t *testing.T) {
	got, err := For[discoCfg]("disco").
		Defaults(discoCfg{Port: 8080}).
		Discovered(discoLayer(map[string]any{"tenant": "detected", "port": 1})).
		Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Tenant != "detected" || got.Port != 8080 {
		t.Fatalf("zero default shadowed discovery or set default lost: %+v", got)
	}
}

func TestLoadDiscoveryTypedLeaf(t *testing.T) {
	leaf := discoFound{Name: "socket", Count: 2}
	got, err := For[discoCfg]("disco").
		Discovered(discoLayer(map[string]any{"found": leaf})).
		Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Found, leaf) {
		t.Fatalf("typed leaf lost: %+v", got.Found)
	}
}

func TestStoreReloadFoldsDiscoveryLayers(t *testing.T) {
	path := writeFile(t, "disco.yaml", "zone: z\n")
	s, err := For[discoCfg]("disco").
		Path(path).
		Discovered(discoLayer(map[string]any{"tenant": "detected"})).
		LoadStore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); got.Tenant != "detected" || got.Zone != "z" {
		t.Fatalf("store reload ignored discovery: %+v", got)
	}
}

func TestLoadWithoutDiscoveryLayersIsUnchanged(t *testing.T) {
	path := writeFile(t, "disco.yaml", "zone: from-file\nprobe:\n  depth: 4\n")
	t.Setenv("DISCO_PORT", "9000")
	build := func() *Loader[discoCfg] {
		return For[discoCfg]("disco").Path(path).EnvPrefix("DISCO_").Defaults(discoCfg{Tenant: "operator"})
	}
	plain := build()
	registeredNone := build().Discovered()
	if got, want := pipelineNames(registeredNone, path), []string{"defaults", "env", "file"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pipeline changed with no discovery layers: %v", got)
	}
	if !reflect.DeepEqual(pipelineNames(plain, path), pipelineNames(registeredNone, path)) {
		t.Fatal("pipeline differs")
	}
	a, errA := plain.Load(context.Background())
	b, errB := registeredNone.Load(context.Background())
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	if fmt.Sprintf("%#v", a) != fmt.Sprintf("%#v", b) {
		t.Fatalf("Load output differs:\n%#v\n%#v", a, b)
	}
	if a.Tenant != "operator" || a.Port != 9000 || a.Zone != "from-file" || a.Probe.Depth != 4 || a.Region != "us-east-1" {
		t.Fatalf("baseline drift: %+v", a)
	}
}

func TestResolveProgressiveKeepsDiscoveredLeaf(t *testing.T) {
	res, err := For[discoCfg]("disco").
		Defaults(discoCfg{Tenant: "operator"}).
		Discovered(discoLayer(map[string]any{"zone": "detected", "tenant": "detected"})).
		ResolveProgressive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Get().Zone != "detected" || res.Get().Tenant != "operator" {
		t.Fatalf("fold value wrong: %+v", res.Get())
	}
	if p, ok := res.Prov().ProvenanceOf("zone"); !ok || p.Tier != TierDiscovered {
		t.Fatalf("zone want Discovered, got %v ok=%v", p, ok)
	}
	if p, ok := res.Prov().ProvenanceOf("tenant"); !ok || p.Tier != TierDefault {
		t.Fatalf("tenant want Default, got %v ok=%v", p, ok)
	}
}

func TestResolveProgressiveWithoutDiscoveryUnchanged(t *testing.T) {
	res, err := For[discoCfg]("disco").
		Defaults(discoCfg{Tenant: "operator"}).
		ResolveProgressive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ConfigTierKind{
		"tenant": TierDefault, "region": TierDefault, "port": TierBare, "zone": TierBare,
	}
	for key, tier := range want {
		if p, ok := res.Prov().ProvenanceOf(key); !ok || p.Tier != tier {
			t.Fatalf("%s want %v, got %v ok=%v", key, tier, p, ok)
		}
	}
	if got := fmt.Sprintf("%+v", res.Get()); got != fmt.Sprintf("%+v", discoCfg{Tenant: "operator", Region: "us-east-1"}) {
		t.Fatalf("value drift: %s", got)
	}
}
