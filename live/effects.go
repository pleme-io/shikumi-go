package live

import (
	"fmt"
	"time"
)

type EffectsReport struct {
	Applied     []EffectKey
	Skipped     []EffectKey
	Failed      []EffectKey
	Reasons     []string
	Quarantined map[string]uint64
}

type Effector struct {
	Threshold   uint32
	outbox      []Keyed
	done        map[EffectKey]bool
	failures    map[string]uint32
	quarantined map[string]uint64
}

func NewEffector(threshold uint32) *Effector {
	if threshold < 1 {
		threshold = 1
	}
	return &Effector{Threshold: threshold, done: map[EffectKey]bool{}, failures: map[string]uint32{}, quarantined: map[string]uint64{}}
}

func (e *Effector) Enqueue(fx []Keyed) {
	for _, k := range fx {
		if e.done[k.Key] {
			continue
		}
		dup := false
		for _, o := range e.outbox {
			if o.Key == k.Key {
				dup = true
				break
			}
		}
		if !dup {
			e.outbox = append(e.outbox, k)
		}
	}
}

func (e *Effector) Pending() []Keyed { return append([]Keyed(nil), e.outbox...) }

func (e *Effector) Quarantined() map[string]uint64 { return e.quarantined }

func (e *Effector) Release(subscriber string) {
	delete(e.quarantined, subscriber)
	delete(e.failures, subscriber)
}

func (e *Effector) Drain(apply func(Keyed) error) EffectsReport {
	rep := EffectsReport{Quarantined: map[string]uint64{}}
	var keep []Keyed
	for _, k := range e.outbox {
		if e.done[k.Key] {
			rep.Skipped = append(rep.Skipped, k.Key)
			continue
		}
		if _, q := e.quarantined[k.Key.Subscriber]; q {
			rep.Skipped = append(rep.Skipped, k.Key)
			keep = append(keep, k)
			continue
		}
		var err error
		func() {
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("panicked: %v", p)
				}
			}()
			err = apply(k)
		}()
		if err == nil {
			e.done[k.Key] = true
			delete(e.failures, k.Key.Subscriber)
			rep.Applied = append(rep.Applied, k.Key)
			continue
		}
		e.failures[k.Key.Subscriber]++
		if e.failures[k.Key.Subscriber] >= e.Threshold {
			e.quarantined[k.Key.Subscriber] = k.Key.Generation
			rep.Quarantined[k.Key.Subscriber] = k.Key.Generation
		}
		rep.Failed = append(rep.Failed, k.Key)
		rep.Reasons = append(rep.Reasons, err.Error())
		keep = append(keep, k)
	}
	e.outbox = keep
	return rep
}

type Coalescer[S any] struct {
	Window time.Duration
	latest *S
	at     time.Time
}

func NewCoalescer[S any](window time.Duration) *Coalescer[S] { return &Coalescer[S]{Window: window} }

func (c *Coalescer[S]) Offer(candidate S, now time.Time) {
	c.latest = &candidate
	c.at = now
}

func (c *Coalescer[S]) Ready(now time.Time) (S, bool) {
	var zero S
	if c.latest == nil || now.Sub(c.at) < c.Window {
		return zero, false
	}
	s := *c.latest
	c.latest = nil
	return s, true
}
