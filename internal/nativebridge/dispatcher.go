package nativebridge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

type methodEntry struct {
	method reflect.Value
	typ    reflect.Type
}

// Deprecated: removed in Phase 5 cutover
type Dispatcher struct {
	methods   map[string]methodEntry
	catalogue []byte
}
type catalogueEntry struct {
	Name   string `json:"name"`
	NumIn  int    `json:"numIn"`
	NumOut int    `json:"numOut"`
}

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// Deprecated: removed in Phase 5 cutover
func NewDispatcher(receiver any, excluded ...string) *Dispatcher {
	d := &Dispatcher{methods: make(map[string]methodEntry)}
	if receiver == nil {
		d.catalogue = Success([]catalogueEntry{})
		return d
	}
	value := reflect.ValueOf(receiver)
	typ := value.Type()
	omit := make(map[string]bool, len(excluded))
	for _, name := range excluded {
		omit[name] = true
	}
	entries := make([]catalogueEntry, 0, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		m := typ.Method(i)
		if omit[m.Name] {
			continue
		}
		bound := value.Method(i)
		d.methods[m.Name] = methodEntry{bound, bound.Type()}
		entries = append(entries, catalogueEntry{m.Name, bound.Type().NumIn(), bound.Type().NumOut()})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	d.catalogue = Success(entries)
	return d
}

// Deprecated: removed in Phase 5 cutover
func (d *Dispatcher) Catalogue() []byte { return d.catalogue }

// Deprecated: removed in Phase 5 cutover
func (d *Dispatcher) Call(method string, argsJSON []byte) (response []byte) {
	defer func() {
		if v := recover(); v != nil {
			response = Failure(CodePanic, fmt.Sprint(v))
		}
	}()
	entry, ok := d.methods[method]
	if !ok {
		return Failure(CodeUnknownMethod, "unknown method: "+method)
	}
	argsJSON = bytes.TrimSpace(argsJSON)
	if len(argsJSON) == 0 {
		argsJSON = []byte("[]")
	}
	if argsJSON[0] != '[' {
		return Failure(CodeBadArguments, "arguments must be a JSON array")
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(argsJSON, &raw); err != nil {
		return Failure(CodeBadArguments, err.Error())
	}
	if entry.typ.IsVariadic() || len(raw) != entry.typ.NumIn() {
		return Failure(CodeBadArguments, "wrong argument count or variadic method")
	}
	// Reject unsupported return shapes before invoking: a method whose
	// result could only be discarded must not run its side effects first.
	if !supportedReturns(entry.typ) {
		return Failure(CodeMethodError, "unsupported return shape")
	}
	args := make([]reflect.Value, len(raw))
	for i, arg := range raw {
		v := reflect.New(entry.typ.In(i))
		if err := json.Unmarshal(arg, v.Interface()); err != nil {
			return Failure(CodeBadArguments, err.Error())
		}
		args[i] = v.Elem()
	}
	results := entry.method.Call(args)
	switch len(results) {
	case 0:
		return Success(nil)
	case 1:
		if entry.typ.Out(0).Implements(errorType) {
			if err := returnedError(results[0]); err != nil {
				return Failure(CodeMethodError, err.Error())
			}
			return Success(nil)
		}
		return Success(results[0].Interface())
	case 2:
		if entry.typ.Out(1).Implements(errorType) {
			if err := returnedError(results[1]); err != nil {
				return Failure(CodeMethodError, err.Error())
			}
			return Success(results[0].Interface())
		}
	}
	return Failure(CodeMethodError, "unsupported return shape")
}

// supportedReturns reports whether Call can map the method's results onto a
// response: no results, a single result of any kind, or a value plus an error.
func supportedReturns(t reflect.Type) bool {
	switch t.NumOut() {
	case 0, 1:
		return true
	case 2:
		return t.Out(1).Implements(errorType)
	}
	return false
}

func returnedError(value reflect.Value) error {
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		if value.IsNil() {
			return nil
		}
	}
	return value.Interface().(error)
}
