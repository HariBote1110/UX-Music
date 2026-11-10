package matrix

import (
	"reflect"
	"testing"
)

func TestCalledWaiversReportsWaivedOperationsThatWereCalled(t *testing.T) {
	waivers := map[string]string{"readRelay": "reason a", "rotateCredential": "reason b"}
	calls := map[string]int{"readRelay": 2, "rotateCredential": 0}
	got := CalledWaivers(waivers, calls)
	want := []string{"readRelay"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CalledWaivers = %v, want %v", got, want)
	}
}

func TestCalledWaiversIsEmptyWhenNoWaivedOperationWasCalled(t *testing.T) {
	waivers := map[string]string{"readRelay": "reason"}
	if got := CalledWaivers(waivers, nil); len(got) != 0 {
		t.Fatalf("CalledWaivers = %v, want none", got)
	}
}
