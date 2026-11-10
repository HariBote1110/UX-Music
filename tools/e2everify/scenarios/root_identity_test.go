package scenarios

import "testing"

func TestSameRootIDsComparesIDsInOrderIndependentWay(t *testing.T) {
	before := []libraryRoot{{rootID: "root_a", grantID: "g1"}, {rootID: "root_b", grantID: "g2"}}
	same := []libraryRoot{{rootID: "root_b", grantID: "g2"}, {rootID: "root_a", grantID: "g1"}}
	if !sameRootIDs(before, same) {
		t.Fatal("same ids in another order must count as identical")
	}
}

func TestSameRootIDsDetectsChangedOrMissingIDs(t *testing.T) {
	before := []libraryRoot{{rootID: "root_a"}, {rootID: "root_b"}}
	if sameRootIDs(before, []libraryRoot{{rootID: "root_a"}, {rootID: "root_c"}}) {
		t.Fatal("a replaced root id must not count as identical")
	}
	if sameRootIDs(before, []libraryRoot{{rootID: "root_a"}}) {
		t.Fatal("a dropped root must not count as identical")
	}
}
