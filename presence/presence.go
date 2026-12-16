package presence

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
)

const Key = "presence"

const (
	SessionEnv    = "CLAUDECODE"
	DefaultModel  = "claude-opus-5-5"
	reasonKey     = "key file unreadable"
	reasonRoutes  = "routes file unreadable"
	reasonInvalid = "routes file invalid"
)

type FileState struct {
	Exists   bool
	Readable bool
	Read     func() ([]byte, error)
}

func Stat(path string) FileState {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return FileState{}
	}
	if err != nil || info.IsDir() {
		return FileState{Exists: true}
	}
	f, err := os.Open(path)
	if err != nil {
		return FileState{Exists: true}
	}
	_ = f.Close()
	return FileState{Exists: true, Readable: true, Read: func() ([]byte, error) { return os.ReadFile(path) }}
}

func Detect(cfg PresenceConfig, env func(string) (string, bool), stat func(path string) FileState) ModelPresence {
	if env == nil {
		env = os.LookupEnv
	}
	if stat == nil {
		stat = Stat
	}
	cfg = cfg.WithDefaults()
	probes := ProbeSettings{Passive: true}
	if cfg.Probes != nil {
		probes.Passive = cfg.Probes.Passive
	}
	out := ModelPresence{
		Enabled:  *cfg.Enabled,
		Probes:   probes,
		Hosts:    []HostPresence{},
		Features: copyFeatures(cfg.Features),
	}
	if !out.Enabled {
		return out
	}
	if cfg.Socket == nil {
		cfg.Socket = &SocketProbeConfig{}
	}
	if cfg.Claude == nil {
		cfg.Claude = &ClaudeProbeConfig{}
	}
	if cfg.ClaudeCodeSession == nil {
		cfg.ClaudeCodeSession = &SessionProbeConfig{}
	}
	socket := cfg.Socket.WithDefaults()
	claude := cfg.Claude.WithDefaults()
	session := cfg.ClaudeCodeSession.WithDefaults()
	if *socket.Enabled {
		out.Hosts = append(out.Hosts, passiveOr(probes, ModelHostSocket, func() HostPresence { return probeSocket(socket, env, stat) }))
	}
	if *claude.Enabled {
		out.Hosts = append(out.Hosts, passiveOr(probes, ModelHostClaude, func() HostPresence { return probeClaude(claude, stat) }))
	}
	if *session.Enabled {
		out.Hosts = append(out.Hosts, passiveOr(probes, ModelHostClaudeCodeSession, func() HostPresence { return probeSession(env) }))
	}
	return out
}

func passiveOr(probes ProbeSettings, host ModelHost, probe func() HostPresence) HostPresence {
	if !probes.Passive {
		return HostPresence{Host: host, State: PresenceStateOff}
	}
	return probe()
}

func probeSocket(cfg SocketProbeConfig, env func(string) (string, bool), stat func(string) FileState) HostPresence {
	if cfg.RoutesFile != nil && *cfg.RoutesFile != "" {
		path := *cfg.RoutesFile
		if state := stat(path); state.Exists {
			source := &PresenceSource{Kind: PresenceSourceKindFile, Ref: path}
			if !state.Readable || state.Read == nil {
				return blind(ModelHostSocket, nil, source, reasonRoutes)
			}
			data, err := state.Read()
			if err != nil {
				return blind(ModelHostSocket, nil, source, reasonRoutes)
			}
			routes, err := DecodeRoutesFile(data)
			if err != nil {
				return blind(ModelHostSocket, nil, source, reasonInvalid)
			}
			return HostPresence{Host: ModelHostSocket, State: PresenceStateDeclared, Grades: routeGrades(routes), Source: source}
		}
	}
	if cfg.EndpointEnv != nil && *cfg.EndpointEnv != "" {
		if value, ok := env(*cfg.EndpointEnv); ok && value != "" {
			return HostPresence{
				Host:   ModelHostSocket,
				State:  PresenceStateDeclared,
				Grades: []string{},
				Source: &PresenceSource{Kind: PresenceSourceKindEnv, Ref: *cfg.EndpointEnv},
			}
		}
	}
	return HostPresence{Host: ModelHostSocket, State: PresenceStateAbsent}
}

func routeGrades(routes RoutesFile) []string {
	grades := []string{}
	for _, row := range routes.Routes.List {
		for _, grade := range row.Grades {
			if !slices.Contains(grades, grade) {
				grades = append(grades, grade)
			}
		}
	}
	slices.Sort(grades)
	return grades
}

func probeClaude(cfg ClaudeProbeConfig, stat func(string) FileState) HostPresence {
	via := HostPresenceVia(*cfg.Via)
	if cfg.KeyFile == nil || *cfg.KeyFile == "" {
		return HostPresence{Host: ModelHostClaude, State: PresenceStateAbsent, Via: &via}
	}
	path := *cfg.KeyFile
	state := stat(path)
	if !state.Exists {
		return HostPresence{Host: ModelHostClaude, State: PresenceStateAbsent, Via: &via}
	}
	if !state.Readable {
		return blind(ModelHostClaude, &via, &PresenceSource{Kind: PresenceSourceKindFile, Ref: path}, reasonKey)
	}
	source := &PresenceSource{Kind: PresenceSourceKindFile, Ref: path}
	if cfg.KeyRef != nil && *cfg.KeyRef != "" {
		source = &PresenceSource{Kind: PresenceSourceKindSops, Ref: *cfg.KeyRef}
	}
	models := []string{DefaultModel}
	if len(cfg.Models) > 0 {
		models = slices.Clone(cfg.Models)
	}
	return HostPresence{Host: ModelHostClaude, State: PresenceStateDeclared, Via: &via, Models: models, Source: source}
}

func probeSession(env func(string) (string, bool)) HostPresence {
	if value, ok := env(SessionEnv); ok && value == "1" {
		return HostPresence{
			Host:   ModelHostClaudeCodeSession,
			State:  PresenceStateDeclared,
			Source: &PresenceSource{Kind: PresenceSourceKindEnv, Ref: SessionEnv},
		}
	}
	return HostPresence{Host: ModelHostClaudeCodeSession, State: PresenceStateAbsent}
}

func blind(host ModelHost, via *HostPresenceVia, source *PresenceSource, reason string) HostPresence {
	return HostPresence{Host: host, State: PresenceStateBlind, Via: via, Source: source, Reason: &reason}
}

func copyFeatures(in map[string]FeatureGate) map[string]FeatureGate {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]FeatureGate, len(in))
	for name, gate := range in {
		out[name] = gate
	}
	return out
}

func Gate(feature FeatureGate, p ModelPresence) GateValue {
	if !p.Enabled {
		return orClosed(feature.WhenOff)
	}
	for _, host := range p.Hosts {
		if slices.Contains(feature.CloseWhen, host.Host) && signals(host.State) {
			return GateValueClosed
		}
	}
	if word := feature.Needs.Word; word != nil && *word == FeatureGateNeedsWordNone {
		return GateValueOpen
	}
	trust := FeatureGateTrustReachable
	if feature.Trust != nil {
		trust = *feature.Trust
	}
	var requirements [][]HostPresence
	if word := feature.Needs.Word; word != nil && *word == FeatureGateNeedsWordAny {
		var candidates []HostPresence
		for _, host := range p.Hosts {
			if host.Host != ModelHostClaudeCodeSession {
				candidates = append(candidates, host)
			}
		}
		requirements = append(requirements, candidates)
	} else {
		for _, need := range feature.Needs.List {
			requirements = append(requirements, hostsFor(need, p.Hosts))
		}
	}
	if len(requirements) == 0 {
		return GateValueClosed
	}
	matchAny := feature.Match != nil && *feature.Match == FeatureGateMatchAny
	met, blindUnmet := 0, false
	for _, hosts := range requirements {
		if slices.ContainsFunc(hosts, func(h HostPresence) bool { return trusted(h.State, trust) }) {
			met++
			continue
		}
		if slices.ContainsFunc(hosts, func(h HostPresence) bool { return h.State == PresenceStateBlind }) {
			blindUnmet = true
		}
	}
	if (matchAny && met > 0) || (!matchAny && met == len(requirements)) {
		return GateValueOpen
	}
	if blindUnmet {
		return orClosed(feature.WhenBlind)
	}
	return GateValueClosed
}

func hostsFor(need string, hosts []HostPresence) []HostPresence {
	var out []HostPresence
	for _, host := range hosts {
		if string(host.Host) == need || slices.Contains(host.Grades, need) || slices.Contains(host.Models, need) {
			out = append(out, host)
		}
	}
	return out
}

func signals(state PresenceState) bool {
	return state == PresenceStateDeclared || state == PresenceStateReachable
}

func trusted(state PresenceState, trust FeatureGateTrust) bool {
	switch state {
	case PresenceStateReachable:
		return true
	case PresenceStateDeclared:
		return trust == FeatureGateTrustDeclared
	}
	return false
}

func orClosed(v *GateValue) GateValue {
	if v != nil {
		return *v
	}
	return GateValueClosed
}

type DiscoveryLayer struct {
	cfg  PresenceConfig
	env  func(string) (string, bool)
	stat func(string) FileState
}

func Layer(cfg PresenceConfig) DiscoveryLayer {
	return DiscoveryLayer{cfg: cfg}
}

func LayerWith(cfg PresenceConfig, env func(string) (string, bool), stat func(path string) FileState) DiscoveryLayer {
	return DiscoveryLayer{cfg: cfg, env: env, stat: stat}
}

func (l DiscoveryLayer) Name() string { return "model-presence" }

func (l DiscoveryLayer) Discover(context.Context) map[string]any {
	return map[string]any{Key: Detect(l.cfg, l.env, l.stat)}
}
