package nativebridge

import (
	"sync"
	"testing"
	"unsafe"
)

func TestClockCoherence(t *testing.T) {
	if unsafe.Sizeof(ClockValue{}) != 56 {
		t.Fatal(unsafe.Sizeof(ClockValue{}))
	}
	var c Clock
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10000; j++ {
				v := c.Read()
				if v.Sequence%2 != 0 || v.Duration != 2*v.Position || v.Rate != 3*v.Position || v.Generation != uint64(v.Position) {
					t.Errorf("torn snapshot %+v", v)
					return
				}
			}
		}()
	}
	for i := 1; i < 10000; i++ {
		c.Publish(ClockValue{Generation: uint64(i), Position: float64(i), Duration: float64(i) * 2, Rate: float64(i) * 3})
	}
	wg.Wait()
}
func TestFFTBounds(t *testing.T) {
	var f FFT
	f.Publish(3, []float32{1, 2, 3}, 0.5)
	small := []float32{9, 9}
	g, n, r, rc := f.Read(small)
	if g != 3 || n != 3 || r != 0.5 || rc != BufferTooSmall || small[0] != 9 {
		t.Fatal(g, n, r, rc, small)
	}
	out := make([]float32, 4)
	_, n, _, rc = f.Read(out)
	if rc != OK || n != 3 || out[2] != 3 {
		t.Fatal(out, n, rc)
	}
}
