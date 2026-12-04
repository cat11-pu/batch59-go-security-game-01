package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while rotating and verifying caller secrets.
var (
	ErrInvalidConfig    = errors.New("invalid secret config")
	ErrInvalidCaller    = errors.New("invalid caller")
	ErrCallerExists     = errors.New("caller already registered")
	ErrCallerBudget     = errors.New("caller budget exhausted")
	ErrSecretInvalid    = errors.New("invalid secret")
	ErrSecretBudget     = errors.New("secret budget exhausted")
	ErrSecretExpired    = errors.New("secret expired")
	ErrSecretRevoked    = errors.New("secret revoked")
	ErrBadSecret        = errors.New("unknown secret")
	ErrRotationConflict = errors.New("rotation conflict")
	ErrRequestConflict  = errors.New("request id reused with another secret")
	ErrInvalidEpoch     = errors.New("unknown secret epoch")
	ErrBadSnapshot      = errors.New("malformed secret snapshot")
)

// Secret states kept for one caller.
const (
	SecretActive   = "active"
	SecretRetiring = "retiring"
	SecretRevoked  = "revoked"
)

// SecretConfig carries the caller and secret limits plus the overlap period.
type SecretConfig struct {
	MaxCallers          int
	MaxSecretsPerCaller int
	GraceTicks          int
}

// SecretRecord is one secret generation without the secret material.
type SecretRecord struct {
	Epoch       int
	State       string
	CreatedTick int
	RetireAt    int
}

// RotationResult reports one committed rotation.
type RotationResult struct {
	CallerID string
	Epoch    int
	Retired  []int
}

// VerifyResult reports the outcome of one secret check.
type VerifyResult struct {
	CallerID string
	Epoch    int
	State    string
	Valid    bool
}

// CallerSecretRotator owns caller registrations, secret generations and memo.
type CallerSecretRotator struct {
	cfg SecretConfig
	mu  sync.Mutex
}

// NewCallerSecretRotator builds an empty rotator with the given limits.
func NewCallerSecretRotator(cfg SecretConfig) *CallerSecretRotator {
	return &CallerSecretRotator{cfg: cfg}
}

// Config returns the limits the rotator was built with.
func (r *CallerSecretRotator) Config() SecretConfig {
	return r.cfg
}

// RegisterCaller adds one caller with an empty secret history.
func (r *CallerSecretRotator) RegisterCaller(id string, tick int) error {
	return errNotImplemented
}

// Rotate adds one new active secret and retires every older usable secret.
func (r *CallerSecretRotator) Rotate(callerID, secret, requestID string, tick int) (RotationResult, error) {
	return RotationResult{}, errNotImplemented
}

// Verify checks one secret against the caller's active and retiring records.
func (r *CallerSecretRotator) Verify(callerID, secret string, tick int) (VerifyResult, error) {
	return VerifyResult{}, errNotImplemented
}

// Revoke marks one secret generation as revoked.
func (r *CallerSecretRotator) Revoke(callerID string, epoch int, tick int) error {
	return errNotImplemented
}

// Prune removes revoked and expired retiring records and reports the count.
func (r *CallerSecretRotator) Prune(tick int) int {
	return 0
}

// ActiveEpochs returns the active and retiring epochs of one caller in order.
func (r *CallerSecretRotator) ActiveEpochs(callerID string) []int {
	return nil
}

// SecretCount returns the number of retained records of one caller.
func (r *CallerSecretRotator) SecretCount(callerID string) int {
	return 0
}

// Callers returns every registered caller identifier in sorted order.
func (r *CallerSecretRotator) Callers() []string {
	return nil
}

// Snapshot exports callers, secret records, next epochs and request results.
func (r *CallerSecretRotator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the rotator state from a snapshot.
func (r *CallerSecretRotator) Restore(data []byte) error {
	return errNotImplemented
}
