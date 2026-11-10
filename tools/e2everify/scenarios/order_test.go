package scenarios

import "testing"

func TestOrderScenariosPutsFinalLastInNameOrder(t *testing.T) {
	list := []Scenario{
		{Name: "99-shutdown", Final: true},
		{Name: "80-pairing"},
		{Name: "10-library"},
	}
	normal, final := orderScenarios(list)
	if len(normal) != 2 || normal[0].Name != "10-library" || normal[1].Name != "80-pairing" {
		t.Fatalf("normal = %v, want 10-library then 80-pairing", names(normal))
	}
	if len(final) != 1 || final[0].Name != "99-shutdown" {
		t.Fatalf("final = %v, want 99-shutdown", names(final))
	}
}

func names(list []Scenario) []string {
	out := make([]string, 0, len(list))
	for _, sc := range list {
		out = append(out, sc.Name)
	}
	return out
}
