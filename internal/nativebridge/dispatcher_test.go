package nativebridge

import (
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
)

type fakeReceiver struct{}

func (fakeReceiver) Empty()                               {}
func (fakeReceiver) Echo(s string, n int) (string, error) { return s, nil }
func (fakeReceiver) Value() int                           { return 7 }
func (fakeReceiver) Fail() error                          { return errors.New("failure") }
func (fakeReceiver) Succeed() error                       { return nil }
func (fakeReceiver) Crash()                               { panic("crash") }
func (fakeReceiver) Hidden() bool                         { return true }
func (fakeReceiver) Variadic(_ ...string)                 {}

func decodeEnvelope(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var value map[string]json.RawMessage
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	if string(value["apiVersion"]) != "1" {
		t.Fatalf("version: %s", data)
	}
	return value
}
func expectResult(t *testing.T, d *Dispatcher, name, args, want string) {
	t.Helper()
	got := decodeEnvelope(t, d.Call(name, []byte(args)))
	if string(got["result"]) != want {
		t.Fatalf("%s: %s", name, got["result"])
	}
}
func expectCode(t *testing.T, d *Dispatcher, name, args, code string) {
	t.Helper()
	got := decodeEnvelope(t, d.Call(name, []byte(args)))
	var e struct{ Code string }
	if err := json.Unmarshal(got["error"], &e); err != nil || e.Code != code {
		t.Fatalf("%s: %s", name, got["error"])
	}
}
func TestDispatcherCalls(t *testing.T) {
	d := NewDispatcher(fakeReceiver{}, "Hidden")
	expectResult(t, d, "Empty", "[]", "null")
	expectResult(t, d, "Echo", `["hello",2]`, `"hello"`)
	expectResult(t, d, "Value", "[]", "7")
	expectResult(t, d, "Succeed", "[]", "null")
	expectCode(t, d, "Fail", "[]", "method_error")
	expectCode(t, d, "Crash", "[]", "panic")
	expectCode(t, d, "Missing", "[]", "unknown_method")
	expectCode(t, d, "Hidden", "[]", "unknown_method")
	expectCode(t, d, "Echo", "[]", "bad_arguments")
	expectCode(t, d, "Echo", `[true,2]`, "bad_arguments")
	expectCode(t, d, "Echo", `{}`, "bad_arguments")
	expectCode(t, d, "Empty", `null`, "bad_arguments")
	expectCode(t, d, "Variadic", `["a"]`, "bad_arguments")
}
func TestDispatcherCatalogue(t *testing.T) {
	d := NewDispatcher(fakeReceiver{}, "Hidden")
	var envelope struct {
		Result []struct {
			Name   string
			NumIn  int
			NumOut int
		}
	}
	if err := json.Unmarshal(d.Catalogue(), &envelope); err != nil {
		t.Fatal(err)
	}
	count := reflect.TypeOf(fakeReceiver{}).NumMethod() - 1
	if len(envelope.Result) != count {
		t.Fatalf("count %d want %d", len(envelope.Result), count)
	}
	for i, m := range envelope.Result {
		if m.Name == "Hidden" {
			t.Fatal("excluded method")
		}
		if i > 0 && envelope.Result[i-1].Name >= m.Name {
			t.Fatal("unsorted")
		}
		if m.Name == "Echo" && (m.NumIn != 2 || m.NumOut != 2) {
			t.Fatalf("Echo: %+v", m)
		}
	}
}
func TestDispatcherConcurrent(t *testing.T) {
	d := NewDispatcher(fakeReceiver{})
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if string(d.Call("Value", nil)) != `{"apiVersion":1,"result":7}` {
					t.Error("unexpected response")
				}
			}
		}()
	}
	wg.Wait()
}

type shapeReceiver struct{ called *bool }

func (r shapeReceiver) Triple() (int, int, int) { *r.called = true; return 1, 2, 3 }
func (r shapeReceiver) Pair() (int, int)        { *r.called = true; return 1, 2 }

// A method whose return shape cannot be mapped onto a response must be
// rejected without being invoked: its side effects must not happen for a
// call that can only report failure.
func TestDispatcherUnsupportedShapesAreNotInvoked(t *testing.T) {
	called := false
	d := NewDispatcher(shapeReceiver{&called})
	expectCode(t, d, "Triple", "[]", "method_error")
	expectCode(t, d, "Pair", "[]", "method_error")
	if called {
		t.Fatal("method with an unsupported return shape was invoked")
	}
}
