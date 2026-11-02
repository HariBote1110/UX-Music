package apicore

import (
	"encoding/json"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
)

type APIError struct {
	Code               string
	Message            string
	Retryable          bool
	Details            any
	RetryAfter         time.Duration
	RequiredCapability string
	ResourceID         string
	CurrentRevision    string
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

// HTTPStatus returns zero for completion/event codes without an HTTP status.
func (e *APIError) HTTPStatus() int {
	c, err := loadContract()
	if err != nil {
		return 500
	}
	if status := c.statuses[e.Code]; status != nil {
		return *status
	}
	return 0
}

func (e *APIError) ErrorDTO() apitypes.ApiError {
	dto := apitypes.ApiError{Code: apitypes.ErrorCode(e.Code), Message: e.Message, Retryable: e.Retryable}
	if e.RequiredCapability != "" {
		v := e.RequiredCapability
		dto.RequiredCapability = &v
	}
	if e.ResourceID != "" {
		v := e.ResourceID
		dto.ResourceId = &v
	}
	if e.CurrentRevision != "" {
		v := apitypes.Revision(e.CurrentRevision)
		dto.CurrentRevision = &v
	}
	if e.RetryAfter > 0 {
		v := int(e.RetryAfter / time.Millisecond)
		dto.RetryAfterMilliseconds = &v
	}
	if e.Details != nil {
		raw, err := json.Marshal(e.Details)
		if err == nil {
			var details apitypes.ErrorDetails
			if json.Unmarshal(raw, &details) == nil {
				dto.Details = &details
			}
		}
	}
	return dto
}

func (e *APIError) ToDTO(requestID string) apitypes.FailureResponse {
	major := apitypes.FailureResponseApiMajor(1)
	result := apitypes.FailureResponse{ApiMajor: &major, Error: e.ErrorDTO()}
	if requestID != "" {
		result.RequestId = &requestID
	}
	return result
}

// ErrorConstructors enumerates the supported typed errors for contract checks.
var ErrorConstructors = map[string]func() *APIError{
	"cancelled":                Cancelled,
	"capability_unavailable":   CapabilityUnavailable,
	"credential_expired":       CredentialExpired,
	"cursor_expired":           CursorExpired,
	"deadline_exceeded":        DeadlineExceeded,
	"dependency_unavailable":   DependencyUnavailable,
	"insufficient_storage":     InsufficientStorage,
	"internal_error":           InternalError,
	"invalid_request":          InvalidRequest,
	"media_format_unavailable": MediaFormatUnavailable,
	"method_not_allowed":       MethodNotAllowed,
	"not_found":                NotFound,
	"not_started":              NotStarted,
	"payload_too_large":        PayloadTooLarge,
	"permission_denied":        PermissionDenied,
	"precondition_failed":      PreconditionFailed,
	"range_not_supported":      RangeNotSupported,
	"range_unsatisfiable":      RangeUnsatisfiable,
	"rate_limited":             RateLimited,
	"resource_busy":            ResourceBusy,
	"resync_required":          ResyncRequired,
	"revision_conflict":        RevisionConflict,
	"unauthenticated":          Unauthenticated,
}

func Cancelled() *APIError { return &APIError{Code: "cancelled", Message: "cancelled"} }
func CapabilityUnavailable() *APIError {
	return &APIError{Code: "capability_unavailable", Message: "capability unavailable"}
}
func CredentialExpired() *APIError {
	return &APIError{Code: "credential_expired", Message: "credential expired"}
}
func CursorExpired() *APIError { return &APIError{Code: "cursor_expired", Message: "cursor expired"} }
func DeadlineExceeded() *APIError {
	return &APIError{Code: "deadline_exceeded", Message: "deadline exceeded"}
}
func DependencyUnavailable() *APIError {
	return &APIError{Code: "dependency_unavailable", Message: "dependency unavailable"}
}
func InsufficientStorage() *APIError {
	return &APIError{Code: "insufficient_storage", Message: "insufficient storage"}
}
func InternalError() *APIError { return &APIError{Code: "internal_error", Message: "internal error"} }
func InvalidRequest() *APIError {
	return &APIError{Code: "invalid_request", Message: "invalid request"}
}
func MediaFormatUnavailable() *APIError {
	return &APIError{Code: "media_format_unavailable", Message: "media format unavailable"}
}
func MethodNotAllowed() *APIError {
	return &APIError{Code: "method_not_allowed", Message: "method not allowed"}
}
func NotFound() *APIError   { return &APIError{Code: "not_found", Message: "not found"} }
func NotStarted() *APIError { return &APIError{Code: "not_started", Message: "not started"} }
func PayloadTooLarge() *APIError {
	return &APIError{Code: "payload_too_large", Message: "payload too large"}
}
func PermissionDenied() *APIError {
	return &APIError{Code: "permission_denied", Message: "permission denied"}
}
func PreconditionFailed() *APIError {
	return &APIError{Code: "precondition_failed", Message: "precondition failed"}
}
func RangeNotSupported() *APIError {
	return &APIError{Code: "range_not_supported", Message: "range not supported"}
}
func RangeUnsatisfiable() *APIError {
	return &APIError{Code: "range_unsatisfiable", Message: "range unsatisfiable"}
}
func RateLimited() *APIError  { return &APIError{Code: "rate_limited", Message: "rate limited"} }
func ResourceBusy() *APIError { return &APIError{Code: "resource_busy", Message: "resource busy"} }
func ResyncRequired() *APIError {
	return &APIError{Code: "resync_required", Message: "resync required"}
}
func RevisionConflict() *APIError {
	return &APIError{Code: "revision_conflict", Message: "revision conflict"}
}
func Unauthenticated() *APIError {
	return &APIError{Code: "unauthenticated", Message: "unauthenticated"}
}
