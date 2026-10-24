//go:build baseline

package main

import "os"

func read(p string) error {
	f, e := os.Open(p)
	if e == nil {
		e = f.Close()
	}
	return e
}
