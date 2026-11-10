package scenarios

import (
	"context"
	"strings"
	"testing"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func fakeScenario(name string, log *[]string) Scenario {
	return Scenario{Name: name, Run: func(context.Context, *Session, fixture.Manifest) []matrix.Assertion {
		*log = append(*log, name)
		return []matrix.Assertion{{Name: name + ".ok", Pass: true, Message: "ran"}}
	}}
}

func TestRunScenariosRunsInNameOrderWithoutReorderingInput(t *testing.T) {
	var order []string
	list := []Scenario{
		fakeScenario("30-lyrics", &order),
		fakeScenario("10-library", &order),
		fakeScenario("20-playlists", &order),
	}
	got := runScenarios(context.Background(), nil, fixture.Manifest{}, list)

	want := []string{"10-library", "20-playlists", "30-lyrics"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("run order = %v, want %v", order, want)
	}
	if len(got) != 3 {
		t.Fatalf("assertions = %d, want 3", len(got))
	}
	if list[0].Name != "30-lyrics" {
		t.Fatal("runScenarios must not reorder the caller's slice")
	}
}

func TestRunScenariosRecoversPanicAndContinues(t *testing.T) {
	var order []string
	list := []Scenario{
		{Name: "10-boom", Run: func(context.Context, *Session, fixture.Manifest) []matrix.Assertion {
			panic("kaboom")
		}},
		fakeScenario("20-after", &order),
	}
	got := runScenarios(context.Background(), nil, fixture.Manifest{}, list)

	if strings.Join(order, ",") != "20-after" {
		t.Fatalf("scenario after a panic did not run: %v", order)
	}
	var panicked *matrix.Assertion
	for i := range got {
		if got[i].Name == "10-boom.panic" {
			panicked = &got[i]
		}
	}
	if panicked == nil {
		t.Fatalf("no 10-boom.panic assertion in %+v", got)
	}
	if panicked.Pass {
		t.Fatal("a panicking scenario must produce a failed assertion")
	}
	if !strings.Contains(panicked.Message, "kaboom") {
		t.Fatalf("panic message %q does not carry the panic value", panicked.Message)
	}
}

func TestRunScenariosKeepsAssertionsOfPanickingScenarioBeforePanic(t *testing.T) {
	list := []Scenario{{Name: "10-partial", Run: func(context.Context, *Session, fixture.Manifest) []matrix.Assertion {
		panic("late")
	}}}
	got := runScenarios(context.Background(), nil, fixture.Manifest{}, list)
	if len(got) != 1 || got[0].Name != "10-partial.panic" || got[0].Pass {
		t.Fatalf("unexpected assertions %+v", got)
	}
}
