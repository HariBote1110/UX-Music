package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"sort"
	"testing"
)

func TestLayoutGolden(t *testing.T) {
	b, e := os.ReadFile("layout.golden.json")
	if e != nil {
		t.Fatal(e)
	}
	var want map[string]uint64
	if e = json.Unmarshal(b, &want); e != nil {
		t.Fatal(e)
	}
	if got := cLayout(); !reflect.DeepEqual(want, got) {
		t.Fatalf("golden=%v cgo=%v", want, got)
	}
}
func TestGeneratedHeader(t *testing.T) {
	if e := os.MkdirAll("build", 0755); e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command("go", "build", "-buildmode=c-archive", "-o", "build/libuxm.a", ".")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v\n%s", e, b)
	}
	manual, e := os.ReadFile("uxm_spike.h")
	if e != nil {
		t.Fatal(e)
	}
	generated, e := os.ReadFile("build/libuxm.h")
	if e != nil {
		t.Fatal(e)
	}
	symbols := func(b []byte) []string {
		re := regexp.MustCompile(`\b(uxm_[a-z_]+)\s*\(`)
		var names []string
		for _, m := range re.FindAllSubmatch(b, -1) {
			names = append(names, string(m[1]))
		}
		sort.Strings(names)
		return names
	}
	if !reflect.DeepEqual(symbols(manual), symbols(generated)) {
		t.Fatal("export set differs")
	}
	// Including both declarations catches const, width, argument and callback drift.
	cmd = exec.Command("clang", "-I.", "-std=c11", "-Wall", "-Wextra", "-Werror", "-fsyntax-only", "ctest/headers.c")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v\n%s", e, b)
	}
}
