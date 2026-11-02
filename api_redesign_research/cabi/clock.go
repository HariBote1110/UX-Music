package main

import (
	"math"
	"sync/atomic"
)

type clockValue struct {
	ABIVersion, State        uint32
	Generation, Sequence     uint64
	Position, Duration, Rate float64
	Observed                 int64
}
type clockStore interface {
	write(clockValue)
	read() clockValue
}

func sample(i uint64) clockValue {
	return clockValue{1, uint32(i), i, i * 2, float64(i), 2 * float64(i), 3 * float64(i), int64(i)}
}

// Both strategies require one serialised writer. Readers never acquire a lock.
type seqClock struct {
	sequence                             atomic.Uint64
	version, state                       atomic.Uint32
	generation, position, duration, rate atomic.Uint64
	observed                             atomic.Int64
}

func (s *seqClock) write(v clockValue) {
	s.sequence.Add(1)
	s.version.Store(v.ABIVersion)
	s.state.Store(v.State)
	s.generation.Store(v.Generation)
	s.position.Store(math.Float64bits(v.Position))
	s.duration.Store(math.Float64bits(v.Duration))
	s.rate.Store(math.Float64bits(v.Rate))
	s.observed.Store(v.Observed)
	s.sequence.Add(1)
}
func (s *seqClock) read() clockValue {
	for {
		before := s.sequence.Load()
		if before%2 != 0 {
			continue
		}
		v := clockValue{s.version.Load(), s.state.Load(), s.generation.Load(), before, math.Float64frombits(s.position.Load()), math.Float64frombits(s.duration.Load()), math.Float64frombits(s.rate.Load()), s.observed.Load()}
		if s.sequence.Load() == before {
			return v
		}
	}
}

type pointerClock struct{ value atomic.Pointer[clockValue] }

func newPointerClock() *pointerClock {
	s := &pointerClock{}
	s.value.Store(&clockValue{ABIVersion: 1})
	return s
}
func (s *pointerClock) write(v clockValue) { s.value.Store(&v) }
func (s *pointerClock) read() clockValue   { return *s.value.Load() }
