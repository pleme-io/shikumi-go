package presence_test

import (
	"context"
	"testing"

	shikumi "github.com/pleme-io/shikumi-go"
	"github.com/pleme-io/shikumi-go/presence"
)

type appCfg struct {
	Name     string                 `yaml:"name"`
	Presence presence.ModelPresence `yaml:"presence"`
}

func sessionLayer() presence.DiscoveryLayer {
	features := map[string]presence.FeatureGate{"report.narrative": {Needs: presence.FeatureGateNeeds{List: []string{"claude"}}}}
	env := func(name string) (string, bool) {
		return map[string]string{presence.SessionEnv: "1"}[name], name == presence.SessionEnv
	}
	return presence.LayerWith(presence.PresenceConfig{Features: features}, env, func(string) presence.FileState { return presence.FileState{} })
}

func check(t *testing.T, p presence.ModelPresence) {
	t.Helper()
	if !p.Enabled || len(p.Hosts) != 3 || p.Hosts[2].State != presence.PresenceStateDeclared {
		t.Fatalf("presence not loaded: %+v", p)
	}
	if _, ok := p.Features["report.narrative"]; !ok {
		t.Fatalf("dotted feature name lost: %+v", p.Features)
	}
}

func TestLoaderLoadExposesPresence(t *testing.T) {
	got, err := shikumi.For[appCfg]("presence-app").Discovered(sessionLayer()).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	check(t, got.Presence)
}

func TestLoaderFoldCreditsDiscovered(t *testing.T) {
	res, err := shikumi.For[appCfg]("presence-app").Discovered(sessionLayer()).ResolveProgressive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	check(t, res.Get().Presence)
	if p, ok := res.Prov().ProvenanceOf(presence.Key); !ok || p.Tier != shikumi.TierDiscovered {
		t.Fatalf("presence want Discovered provenance, got %v ok=%v", p, ok)
	}
}
