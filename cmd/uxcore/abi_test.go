//go:build !uxm_abi_v2

package main

import (
	"os/exec"
	"testing"
)

func TestABIArchives(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	cmd := exec.Command("sh", "ctest_v2/run.sh")
	b, e := cmd.CombinedOutput()
	t.Log(string(b))
	if e != nil {
		t.Fatal(e)
	}
}
