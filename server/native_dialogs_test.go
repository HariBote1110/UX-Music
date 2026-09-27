package server

import (
	"context"
	"errors"
	"testing"
	"ux-music-sidecar/internal/nativebridge"
)

func TestNativeDialogProvider(t *testing.T) {
	var broker *nativebridge.DialogBroker
	broker = nativebridge.NewDialogBroker(func(id uint64, kind string, _ []byte) {
		if kind != "openFile" {
			t.Error(kind)
		}
		broker.Resolve(id, []byte(`{"paths":["/tmp/one"]}`))
	}, func() bool { return true })
	path, err := NewNativeDialogProvider(broker).OpenFileDialog(context.Background(), DialogOptions{})
	if err != nil || path != "/tmp/one" {
		t.Fatalf("%s %v", path, err)
	}
	broker = nativebridge.NewDialogBroker(func(id uint64, _ string, _ []byte) { broker.Resolve(id, []byte(`{"cancelled":true}`)) }, func() bool { return true })
	paths, err := NewNativeDialogProvider(broker).OpenMultipleFilesDialog(context.Background(), DialogOptions{})
	if err != nil || paths != nil {
		t.Fatalf("%v %v", paths, err)
	}
	broker = nativebridge.NewDialogBroker(func(id uint64, _ string, _ []byte) { broker.Resolve(id, []byte(`{"error":"denied"}`)) }, func() bool { return true })
	_, err = NewNativeDialogProvider(broker).OpenDirectoryDialog(context.Background(), DialogOptions{})
	if err == nil || err.Error() != "denied" {
		t.Fatal(err)
	}
	broker = nativebridge.NewDialogBroker(nil, func() bool { return false })
	_, err = NewNativeDialogProvider(broker).OpenFileDialog(context.Background(), DialogOptions{})
	if !errors.Is(err, ErrGUIRequired) {
		t.Fatal(err)
	}
}
