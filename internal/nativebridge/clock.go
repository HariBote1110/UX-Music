package nativebridge

import (
	"math"
	"sync"
	"sync/atomic"
)

// ClockValue has the same fixed-width layout as the 56-byte C clock.
type ClockValue struct {
	ABIVersion, StructSize   uint32
	Generation, Sequence     uint64
	Position, Duration, Rate float64
	Observed                 int64
}

// Clock requires one serialised publisher; readers never take a lock.
type Clock struct {
	sequence, generation, position, duration, rate atomic.Uint64
	observed                                       atomic.Int64
}

func (c *Clock) Publish(v ClockValue) {
	c.sequence.Add(1)
	c.generation.Store(v.Generation)
	c.position.Store(math.Float64bits(v.Position))
	c.duration.Store(math.Float64bits(v.Duration))
	c.rate.Store(math.Float64bits(v.Rate))
	c.observed.Store(v.Observed)
	c.sequence.Add(1)
}
func (c *Clock) Read() ClockValue {
	for {
		seq := c.sequence.Load()
		if seq%2 != 0 {
			continue
		}
		v := ClockValue{1, 56, c.generation.Load(), seq, math.Float64frombits(c.position.Load()), math.Float64frombits(c.duration.Load()), math.Float64frombits(c.rate.Load()), c.observed.Load()}
		if c.sequence.Load() == seq {
			return v
		}
	}
}

type FFT struct {
	mu         sync.RWMutex
	generation uint64
	values     []float32
	rms        float64
}

func (f *FFT) Publish(g uint64, v []float32, rms float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.generation = g
	f.values = append(f.values[:0], v...)
	f.rms = rms
}
func (f *FFT) Read(out []float32) (uint64, int, float64, int32) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if len(out) < len(f.values) {
		return f.generation, len(f.values), f.rms, BufferTooSmall
	}
	copy(out, f.values)
	return f.generation, len(f.values), f.rms, OK
}
