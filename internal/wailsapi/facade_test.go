package wailsapi

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/nativebridge"
)

func TestFourMethods(t *testing.T) {
	typ := reflect.TypeOf(&Facade{})
	want := []string{"CancelRequest", "Invoke", "Subscribe", "Unsubscribe"}
	if typ.NumMethod() != len(want) {
		t.Fatal(typ.NumMethod())
	}
	for i, n := range want {
		if typ.Method(i).Name != n {
			t.Fatal(typ.Method(i).Name)
		}
	}
}
func TestRegistryDispatch(t *testing.T) {
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	d.Register("getIdentity", func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200, Body: map[string]any{"value": 1}}, nil
	})
	f := New(d, nil, nil)
	for _, op := range []string{"getIdentity", "redeemPairingInvitation", "unknown"} {
		r, e := d.Invoke(context.Background(), apicore.Request{RequestID: "id", OperationID: op, Input: json.RawMessage(`{}`), Transport: "wails", Principal: apicore.LocalPrincipal()})
		want, _ := nativebridge.EncodeCompletion("id", r, e)
		b, err := f.Invoke(context.Background(), `{"requestId":"id","operationId":"`+op+`","input":{}}`)
		if err != nil || b != string(want) {
			t.Fatalf("%s %v want %s", b, err, want)
		}
	}
}

func TestCancellation(t *testing.T){
 d,e:=apicore.NewDispatcher(apicore.Options{});if e!=nil{t.Fatal(e)}
 entered:=make(chan struct{});release:=make(chan struct{});d.Register("getIdentity",func(ctx context.Context,r *apicore.Request)(apicore.Result,error){close(entered);<-release;return apicore.Result{Status:200},nil})
 f:=New(d,nil,nil);done:=make(chan string,1);go func(){b,_:=f.Invoke(context.Background(),`{"requestId":"cancel","operationId":"getIdentity","input":{}}`);done<-b}()
 <-entered;if !f.CancelRequest("cancel"){t.Fatal("cancel")};b:=<-done;var v struct{Error struct{Code string `json:"code"`} `json:"error"`};json.Unmarshal([]byte(b),&v);if v.Error.Code!="cancelled"{t.Fatal(b)};if f.CancelRequest("cancel"){t.Fatal("late cancellation")};close(release)
}
