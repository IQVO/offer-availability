package http

import "log/slog"

// Signal is a DEGRADED indicator of /readyz, kept apart from the dependencies:
// a dependency that fails makes the service not ready (503), a stale Signal
// only makes it degraded (ADR 0017). Check reads local data only and must be
// cheap (it runs on every probe): stale says the thing is behind or stuck,
// detail says by how much and why, for the log.
type Signal struct {
	Name  string
	Check func() (stale bool, detail string)
}

// WithSignals registers the degraded indicators and returns g. Call it before
// the gate serves; a signal without a name or a Check is dropped. nil-safe.
func (g *Readiness) WithSignals(signals ...Signal) *Readiness {
	if g == nil {
		return nil
	}
	for _, s := range signals {
		if s.Name != "" && s.Check != nil {
			g.signals = append(g.signals, s)
		}
	}
	return g
}

// Degraded returns the names of the signals that are stale right now, in
// registration order; nil when none is (or there is no gate). It is NOT part
// of the verdict: /readyz stays 200 while it is non-empty, because reads come
// from the local database and every replica of a consumer group lags together,
// so a 503 would drop all pods at once and a catch-up would flap them.
//
// Each probe is also the moment a change is noticed: ONE WARN when a signal
// turns stale, ONE INFO when it recovers, nothing while it stays as it is.
func (g *Readiness) Degraded() []string {
	if g == nil || len(g.signals) == 0 {
		return nil
	}
	g.sigMu.Lock()
	defer g.sigMu.Unlock()
	if g.sigState == nil {
		g.sigState = make(map[string]bool, len(g.signals))
	}
	var stale []string
	for _, s := range g.signals {
		isStale, detail := s.Check()
		if isStale {
			stale = append(stale, s.Name)
		}
		if isStale == g.sigState[s.Name] {
			continue
		}
		g.sigState[s.Name] = isStale
		if isStale {
			slog.Warn("readiness: degraded, still ready", "signal", s.Name, "detail", logReplacer.Replace(detail))
		} else {
			slog.Info("readiness: signal recovered", "signal", s.Name)
		}
	}
	return stale
}
