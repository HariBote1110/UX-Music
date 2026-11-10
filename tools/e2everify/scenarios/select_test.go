package scenarios

import (
	"testing"
)

func TestSelectScenariosOnlyReadOnlyInCopyMode(t *testing.T) {
	list := []Scenario{
		{Name: "05-parity", ReadOnly: true},
		{Name: "10-write"},
		{Name: "20-final-write", Final: true},
		{Name: "30-final-read", Final: true, ReadOnly: true},
	}
	normal, final := selectScenarios(list, true)
	if len(normal) != 1 || normal[0].Name != "05-parity" {
		t.Errorf("copy mode normal = %v, want only 05-parity", scenarioNames(normal))
	}
	if len(final) != 1 || final[0].Name != "30-final-read" {
		t.Errorf("copy mode final = %v, want only 30-final-read", scenarioNames(final))
	}

	normal, final = selectScenarios(list, false)
	if len(normal) != 2 || len(final) != 2 {
		t.Errorf("synthetic mode: normal %v final %v; want all scenarios kept", scenarioNames(normal), scenarioNames(final))
	}
}

func scenarioNames(list []Scenario) []string {
	out := make([]string, 0, len(list))
	for _, sc := range list {
		out = append(out, sc.Name)
	}
	return out
}
