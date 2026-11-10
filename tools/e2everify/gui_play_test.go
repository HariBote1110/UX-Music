package main

import "testing"

func TestSequenceCountReadsDecimalStrings(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want int
	}{{"1", 1}, {"0", 0}, {"42", 42}, {nil, 0}} {
		got, err := sequenceCount(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("sequenceCount(%v) = %d, %v; want %d, nil", tc.in, got, err, tc.want)
		}
	}
}

func TestSequenceCountRejectsNonDecimalValues(t *testing.T) {
	for _, in := range []any{"x", "", float64(1)} {
		if _, err := sequenceCount(in); err == nil {
			t.Fatalf("sequenceCount(%v) must fail", in)
		}
	}
}
