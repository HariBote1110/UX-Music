package application

import (
	"context"
	"errors"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
)

var (
	ErrNotFound    = errors.New("resource not found")
	ErrConflict    = errors.New("revision conflict")
	ErrBusy        = errors.New("resource busy")
	ErrUnavailable = errors.New("capability unavailable")
)

type ConflictError struct{ CurrentRevision string }

func (e *ConflictError) Error() string { return ErrConflict.Error() }
func (e *ConflictError) Unwrap() error { return ErrConflict }

type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return ErrUnavailable.Error() }
func (e *UnavailableError) Unwrap() error { return ErrUnavailable }

func unavailable(reason string) *apicore.APIError {
	e := apicore.CapabilityUnavailable()
	e.Details = apitypes.CapabilityErrorDetails{Kind: "capability", Reason: reason}
	return e
}

func mapError(err error) *apicore.APIError {
	var apiError *apicore.APIError
	if errors.As(err, &apiError) {
		return apiError
	}
	var conflict *ConflictError
	if errors.As(err, &conflict) {
		e := apicore.RevisionConflict()
		e.CurrentRevision = conflict.CurrentRevision
		return e
	}
	var repoConflict *repository.RevisionConflictError
	if errors.As(err, &repoConflict) {
		e := apicore.RevisionConflict()
		e.CurrentRevision = repoConflict.CurrentRevision
		return e
	}
	var unavailability *UnavailableError
	if errors.As(err, &unavailability) {
		reason := unavailability.Reason
		if reason == "" {
			reason = "unavailable"
		}
		return unavailable(reason)
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return apicore.NotFound()
	case errors.Is(err, ErrConflict), errors.Is(err, repository.ErrRevisionConflict):
		return apicore.RevisionConflict()
	case errors.Is(err, ErrBusy):
		return apicore.ResourceBusy()
	case errors.Is(err, ErrUnavailable):
		return unavailable("unavailable")
	case errors.Is(err, context.Canceled):
		return apicore.Cancelled()
	case errors.Is(err, context.DeadlineExceeded):
		return apicore.DeadlineExceeded()
	default:
		return apicore.InternalError()
	}
}
