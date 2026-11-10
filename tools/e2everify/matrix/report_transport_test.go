package matrix

import (
	"bytes"
	"strings"
	"testing"
)

func TestFailTableNamesTheTransportOfTheFailingCall(t *testing.T) {
	r := Report{Operations: []OperationResult{{
		ID: "redeemPairingInvitation", Method: "POST", Path: "/v1/pairing/redeem",
		Classification: Fail,
		Calls:          []Call{{Transport: "lan", Outcome: Fail, Message: "transport: x"}},
	}}}
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, r); err != nil {
		t.Fatalf("WriteMarkdown: %v", err)
	}
	want := "| redeemPairingInvitation | POST /v1/pairing/redeem | lan |"
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("fail table row missing transport; want substring %q in:\n%s", want, buf.String())
	}
}
