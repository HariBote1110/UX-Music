package scenarios

import (
	"fmt"
	"net/http"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/tools/e2everify/matrix"
)

// copyAllowedNonGET lists the only non-GET operations that copy mode may send.
// Each entry is justified from the contract: the call may create rows in the
// copied data folder, but it must not touch audio files or anything outside it.
var copyAllowedNonGET = map[string]string{
	"resolveMedia": "POST /v1/media-resolutions: the returned lease only adds a row inside the copied data folder; audio files are read, never written. Needed by the parity media and artwork checks.",
}

// ReadOnlyViolation is the panic value used when copy mode refuses a call.
// The request is never sent; runOne records it as the copy.write-attempted assertion.
type ReadOnlyViolation struct {
	OperationID string
	Method      string
}

func (v *ReadOnlyViolation) Error() string {
	return fmt.Sprintf("copy mode refused %s (%s): only GET, HEAD and the allow-list may be sent", v.OperationID, v.Method)
}

// readOnlyDecision returns nil when copy mode may send the operation, or a
// *ReadOnlyViolation. Unknown operations are refused too.
func readOnlyDecision(opID string) error {
	for _, op := range registry.Operations {
		if op.ID != opID {
			continue
		}
		if op.Method == http.MethodGet || op.Method == http.MethodHead {
			return nil
		}
		if _, ok := copyAllowedNonGET[opID]; ok {
			return nil
		}
		return &ReadOnlyViolation{OperationID: opID, Method: op.Method}
	}
	return &ReadOnlyViolation{OperationID: opID, Method: "unknown"}
}

// SetReadOnly turns copy-mode enforcement on or off for every call through this session.
func (s *Session) SetReadOnly(on bool) { s.readOnly = on }

// ReadOnly reports whether copy-mode enforcement is on.
func (s *Session) ReadOnly() bool { return s.readOnly }

// guardReadOnly panics with a *ReadOnlyViolation before a refused call is sent.
func (s *Session) guardReadOnly(opID string) {
	if !s.readOnly {
		return
	}
	if err := readOnlyDecision(opID); err != nil {
		panic(err)
	}
}

// violationAssertion turns a recovered *ReadOnlyViolation into a failed assertion.
func violationAssertion(r any) (matrix.Assertion, bool) {
	v, ok := r.(*ReadOnlyViolation)
	if !ok {
		return matrix.Assertion{}, false
	}
	return matrix.Assertion{Name: "copy.write-attempted", Pass: false, Message: v.Error()}, true
}
