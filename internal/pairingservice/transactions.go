package pairingservice

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

type receipt struct {
	Hash     string          `json:"hash"`
	Response json.RawMessage `json:"response,omitempty"`
	Error    string          `json:"error,omitempty"`
	KeyRef   string          `json:"keyRef,omitempty"`
	Sealed   []byte          `json:"sealed,omitempty"`
}
type transaction struct {
	repository.CommitRequest
	resultError *apicore.APIError
	after       func()
}

func receiptCipher(key []byte) (cipher.AEAD, error) {
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(block)
}
func (s *Service) seal(r *receipt) error {
	if s.options.Secrets == nil {
		return apicore.InternalError()
	}
	key, e := s.random(32)
	if e != nil {
		return e
	}
	id, e := s.random(16)
	if e != nil {
		return e
	}
	r.KeyRef = "receipt_" + hashBytes(id)[:32]
	gcm, e := receiptCipher(key)
	if e != nil {
		return failure(e)
	}
	nonce, e := s.random(gcm.NonceSize())
	if e != nil {
		return e
	}
	r.Sealed = gcm.Seal(nonce, nonce, r.Response, []byte(r.Hash))
	r.Response = nil
	return failure(s.options.Secrets.Put(r.KeyRef, key))
}
func (s *Service) unseal(r receipt) ([]byte, error) {
	if r.KeyRef == "" {
		return r.Response, nil
	}
	if s.options.Secrets == nil {
		return nil, apicore.InternalError()
	}
	key, e := s.options.Secrets.Get(r.KeyRef)
	if e != nil {
		return nil, failure(e)
	}
	gcm, e := receiptCipher(key)
	if e != nil {
		return nil, failure(e)
	}
	if len(r.Sealed) < gcm.NonceSize() {
		return nil, apicore.InternalError()
	}
	b, e := gcm.Open(nil, r.Sealed[:gcm.NonceSize()], r.Sealed[gcm.NonceSize():], []byte(r.Hash))
	return b, failure(e)
}
func mutate[T any](ctx context.Context, s *Service, c application.Caller, op string, input any, build func(repository.Snapshot, string, *transaction) (T, error)) (T, error) {
	var zero T
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	subject := []string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, c.RequestID}
	key := "pairingservice:" + digest(subject)
	hash := digest(struct {
		Operation string
		Input     any
	}{op, input})
	limited := false
	for attempt := 0; attempt < 8; attempt++ {
		if e := ctx.Err(); e != nil {
			return zero, failure(e)
		}
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		saved, ok := snap.Receipt(key)
		if e = snap.Err(); e != nil {
			snap.Close()
			return zero, failure(e)
		}
		if ok {
			snap.Close()
			var r receipt
			if json.Unmarshal(saved.Response, &r) != nil {
				return zero, apicore.InternalError()
			}
			if r.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			if r.Error != "" {
				constructor := apicore.ErrorConstructors[r.Error]
				if constructor == nil {
					return zero, apicore.InternalError()
				}
				return zero, constructor()
			}
			b, e := s.unseal(r)
			if e != nil {
				return zero, e
			}
			var out T
			if json.Unmarshal(b, &out) != nil {
				return zero, apicore.InternalError()
			}
			return out, nil
		}
		if !limited && (op == "startPairingSession" || op == "confirmPairingSession" || op == "redeemPairingInvitation") {
			if e = s.limit(ctx); e != nil {
				snap.Close()
				return zero, e
			}
			limited = true
		}
		revision, e := next(snap.Revision())
		if e != nil {
			snap.Close()
			return zero, e
		}
		tx := &transaction{CommitRequest: repository.CommitRequest{ExpectedRevision: snap.Revision()}}
		out, e := build(snap, revision, tx)
		if e == nil {
			e = failure(snap.Err())
		}
		snap.Close()
		if e != nil {
			return zero, failure(e)
		}
		r := receipt{Hash: hash, Response: raw(out)}
		if tx.resultError != nil {
			r.Error = tx.resultError.Code
			r.Response = nil
		}
		if op == "createPairingInvitation" {
			if e = s.seal(&r); e != nil {
				return zero, e
			}
		}
		tx.Receipts = []repository.Receipt{{Key: key, Response: raw(r)}}
		_, e = s.options.Repository.Commit(ctx, tx.CommitRequest)
		if errors.Is(e, repository.ErrRevisionConflict) {
			if r.KeyRef != "" {
				_ = s.options.Secrets.Delete(r.KeyRef)
			}
			continue
		}
		if e != nil {
			return zero, failure(e)
		}
		if tx.after != nil {
			tx.after()
		}
		if tx.resultError != nil {
			return zero, tx.resultError
		}
		return out, nil
	}
	return zero, apicore.ResourceBusy()
}
