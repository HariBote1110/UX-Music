//go:build !baseline

package main

import "go.senan.xyz/taglib"

func read(p string) error { _, e := taglib.ReadTags(p); return e }
