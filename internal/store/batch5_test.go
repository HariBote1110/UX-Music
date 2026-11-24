package store

import "testing"

func TestSaveRejectsNamesThatEscapeTheStoreRoot(t *testing.T) {
	s := &Store{}
	for _, name := range []string{"", ".", "..", "../outside", "a/b", "/abs"} {
		if err := s.Save(name, map[string]interface{}{"ok": true}); err == nil {
			t.Fatalf("Save(%q) accepted a name that escapes the store root", name)
		}
	}
}
