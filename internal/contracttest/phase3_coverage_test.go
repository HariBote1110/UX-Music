package contracttest

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"ux-music-sidecar/api/generated/registry"
)

var operationInvocations = struct {
	sync.Mutex
	calls map[string]map[transport]int
}{calls: map[string]map[transport]int{}}

func recordInvocation(id string, tr transport) {
	op, ok := registry.Lookup(id)
	if !ok {
		return
	}
	allowed := false
	for _, v := range op.Transports {
		allowed = allowed || v == tr.projection()
	}
	if !allowed {
		return
	}
	operationInvocations.Lock()
	defer operationInvocations.Unlock()
	if operationInvocations.calls[id] == nil {
		operationInvocations.calls[id] = map[transport]int{}
	}
	operationInvocations.calls[id][tr]++
}
func TestMain(m *testing.M) {
	code := m.Run()
	if flag.Lookup("test.run").Value.String() == "" {
		missing := []string{}
		for _, op := range registry.Operations {
			fmt.Printf("operation invocation: %s %v\n", op.ID, operationInvocations.calls[op.ID])
			if len(operationInvocations.calls[op.ID]) == 0 {
				missing = append(missing, op.ID)
			}
		}
		sort.Strings(missing)
		fmt.Printf("operation coverage: %d/%d; missing=%v\n", len(registry.Operations)-len(missing), len(registry.Operations), missing)
		if len(missing) > 0 {
			code = 1
		}
	}
	os.Exit(code)
}
