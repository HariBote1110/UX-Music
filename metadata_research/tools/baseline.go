//go:build baseline

package main

import "os"

func readProbe(path string) error {
	f, e := os.Open(path)
	if e == nil {
		e = f.Close()
	}
	return e
}
func writeProbe(path string) error { return readProbe(path) }
func experiment(args []string)     {}
