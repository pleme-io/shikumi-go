package shikumi

import (
	"context"
	"strings"

	"github.com/knadh/koanf/maps"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/v2"
)

type discoveredLayer[Root any] struct {
	loader *Loader[Root]
}

func (d discoveredLayer[Root]) Name() string { return "discovered" }

func (d discoveredLayer[Root]) Apply(ctx context.Context, k *koanf.Koanf) error {
	contributed := DiscoveredFromLayers(ctx, map[string]any{}, d.loader.discoveryLayers)
	var zero Root
	opinions := dictDelta(nestedDict(zero), nestedDict(d.loader.prescribedValue(ctx)))
	kept := withoutOpinions(contributed, opinions)
	if len(kept) == 0 {
		return nil
	}
	flat, _ := maps.Flatten(kept, nil, ".")
	return k.Load(confmap.Provider(flat, "."), nil)
}

func withoutOpinions(contributed, opinions map[string]any) map[string]any {
	out := make(map[string]any, len(contributed))
	for key, value := range contributed {
		opinion, held := lookupFold(opinions, key)
		if !held {
			out[key] = value
			continue
		}
		sub, subIsMap := asDict(value)
		heldMap, heldIsMap := asDict(opinion)
		if subIsMap && heldIsMap {
			if rest := withoutOpinions(sub, heldMap); len(rest) > 0 {
				out[key] = rest
			}
		}
	}
	return out
}

func lookupFold(m map[string]any, key string) (any, bool) {
	if v, ok := m[key]; ok {
		return v, true
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return nil, false
}
