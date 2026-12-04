package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading origin authorizations, revoking them and
// validating route announcements.
var (
	ErrInvalidConfig         = errors.New("invalid config")
	ErrInvalidRequest        = errors.New("invalid request")
	ErrTableNotLoaded        = errors.New("authorization table not loaded")
	ErrTableRevoked          = errors.New("authorization table revoked")
	ErrAuthorizationExists   = errors.New("authorization already exists")
	ErrAuthorizationRevoked  = errors.New("authorization revoked")
	ErrAuthorizationQuota    = errors.New("authorization quota exhausted")
	ErrAuthorizationNotFound = errors.New("authorization not found")
	ErrBadSnapshot           = errors.New("malformed origin validator snapshot")
)

// Verdicts returned for one validated route announcement.
const (
	VerdictValid   = "valid"
	VerdictInvalid = "invalid"
	VerdictUnknown = "unknown"
)

// States of the origin authorization table.
const (
	TableNotLoaded = "not_loaded"
	TableLoaded    = "loaded"
	TableRevoked   = "revoked"
)

// ValidatorConfig carries the bound on the number of authorizations kept in
// the table. A non-positive value is rejected.
type ValidatorConfig struct {
	MaxAuthorizations int
}

// RouteOriginAuthorization is one authorization record: a prefix, the longest
// prefix length it covers, the origin AS it authorizes and its validity window.
// MaxLength zero means only the prefix itself is covered.
type RouteOriginAuthorization struct {
	Prefix    string
	MaxLength int
	OriginAS  uint32
	NotBefore time.Time
	NotAfter  time.Time
}

// Announcement is one route announcement to validate.
type Announcement struct {
	Prefix   string
	OriginAS uint32
}

// ValidationResult is the verdict for one announcement together with the
// authorization record that decided it.
type ValidationResult struct {
	Prefix        string
	OriginAS      uint32
	Verdict       string
	MatchedPrefix string
	MatchedAS     uint32
	Reason        string
}

// TableStatus reports the table state, generation, current record count and
// number of revoked keys.
type TableStatus struct {
	State          string
	Generation     int
	Authorizations int
	Revoked        int
}

// BgpOriginValidator owns the route origin authorization table used to check
// announcements. All time comes from SetNow.
type BgpOriginValidator struct {
	cfg ValidatorConfig
	now time.Time
	mu  sync.Mutex
}

// NewBgpOriginValidator builds an empty validator with the given limits.
func NewBgpOriginValidator(cfg ValidatorConfig) *BgpOriginValidator {
	return &BgpOriginValidator{cfg: cfg}
}

// Config returns the limits the validator was built with.
func (v *BgpOriginValidator) Config() ValidatorConfig {
	return v.cfg
}

// SetNow moves the module clock used for validity windows and expiry checks.
func (v *BgpOriginValidator) SetNow(now time.Time) {
	v.now = now
}

// LoadTable replaces the whole authorization table and enters the loaded
// state. Replacing a loaded table is allowed; a revoked table is terminal.
func (v *BgpOriginValidator) LoadTable(roas []RouteOriginAuthorization) error {
	return errNotImplemented
}

// AddAuthorization appends one authorization record to a loaded table.
func (v *BgpOriginValidator) AddAuthorization(roa RouteOriginAuthorization) error {
	return errNotImplemented
}

// RevokeAuthorization removes one exact authorization and records its key as
// permanently revoked.
func (v *BgpOriginValidator) RevokeAuthorization(prefix string, maxLength int, originAS uint32) error {
	return errNotImplemented
}

// RevokeTable moves a loaded table to the terminal revoked state and returns
// the number of records that were revoked.
func (v *BgpOriginValidator) RevokeTable() (int, error) {
	return 0, errNotImplemented
}

// TableStatus returns the table state, generation, record count and revoked
// key count.
func (v *BgpOriginValidator) TableStatus() TableStatus {
	return TableStatus{}
}

// Authorizations returns a copy of the current records in a deterministic
// order.
func (v *BgpOriginValidator) Authorizations() []RouteOriginAuthorization {
	return nil
}

// AuthorizationCount returns the number of records currently in the table.
func (v *BgpOriginValidator) AuthorizationCount() int {
	return 0
}

// Validate checks one announcement against the most specific covering
// authorization and returns valid, invalid or unknown.
func (v *BgpOriginValidator) Validate(announcement Announcement) (ValidationResult, error) {
	return ValidationResult{}, errNotImplemented
}

// ValidateBatch validates announcements in input order and returns results in
// the same order.
func (v *BgpOriginValidator) ValidateBatch(announcements []Announcement) ([]ValidationResult, error) {
	return nil, errNotImplemented
}

// SweepExpired removes records that reached their expiry instant and returns
// how many were removed.
func (v *BgpOriginValidator) SweepExpired() int {
	return 0
}

// Snapshot exports the table state, configuration, records and revoked keys.
func (v *BgpOriginValidator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole validator state from a snapshot.
func (v *BgpOriginValidator) Restore(data []byte) error {
	return errNotImplemented
}
