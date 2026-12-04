package task

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"sync"
	"time"
)

// Sentinel errors reported by the push approval ledger.
var (
	ErrInvalidRequest    = errors.New("invalid push approval request")
	ErrInvalidConfig     = errors.New("invalid push approval config")
	ErrDeviceEnrolled    = errors.New("device already enrolled")
	ErrDeviceNotFound    = errors.New("device not found")
	ErrDeviceRevoked     = errors.New("device revoked")
	ErrDeviceCompromised = errors.New("device marked compromised")
	ErrDeviceQuota       = errors.New("device quota exceeded")
	ErrChallengeNotFound = errors.New("challenge not found")
	ErrChallengeClosed   = errors.New("challenge already closed")
	ErrChallengeExpired  = errors.New("challenge expired")
	ErrMatchCodeMismatch = errors.New("match code mismatch")
	ErrAttemptsExhausted = errors.New("match attempt budget exhausted")
	ErrBadSnapshot       = errors.New("malformed push approval snapshot")
)

// Challenge and device states.
const (
	ChallengePending    = "pending"
	ChallengeLocked     = "locked"
	ChallengeApproved   = "approved"
	ChallengeDenied     = "denied"
	ChallengeExpired    = "expired"
	ChallengeSuperseded = "superseded"
	ChallengeRevoked    = "revoked"

	DeviceActive      = "active"
	DeviceRevoked     = "revoked"
	DeviceCompromised = "compromised"
)

const snapshotVersion = 1

// ApprovalConfig carries the per-account device cap, challenge lifetime and
// match attempt budget.
type ApprovalConfig struct {
	MaxDevicesPerAccount int
	ChallengeTTL         time.Duration
	MaxMatchAttempts     int
}

// DeviceEnrollment is the receipt of one device enrollment.
type DeviceEnrollment struct {
	AccountID  string
	DeviceID   string
	Generation int
	State      string
}

// PushChallenge is one issued login approval challenge.
type PushChallenge struct {
	ChallengeID string
	AccountID   string
	DeviceID    string
	MatchCode   string
	IssuedAt    time.Time
	ExpiresAt   time.Time
}

// ChallengeStatus is the queryable state of one challenge.
type ChallengeStatus struct {
	ChallengeID  string
	AccountID    string
	DeviceID     string
	State        string
	AttemptsUsed int
	AttemptsLeft int
	IssuedAt     time.Time
	ExpiresAt    time.Time
}

// ApprovalResult describes the terminal outcome of one approve or deny call.
type ApprovalResult struct {
	ChallengeID string
	AccountID   string
	DeviceID    string
	State       string
}

// DeviceStatus is the queryable state of one enrolled device.
type DeviceStatus struct {
	AccountID   string
	DeviceID    string
	Generation  int
	State       string
	ChallengeID string
}

// deviceRecord is the enrollment state of one device.
type deviceRecord struct {
	AccountID  string
	DeviceID   string
	Generation int
	State      string
}

// challengeRecord is one login approval push. The plaintext match code is
// never retained; only its digest is kept, and that digest is what snapshots
// serialize.
type challengeRecord struct {
	ID           string
	Seq          uint64
	AccountID    string
	DeviceID     string
	CodeDigest   string
	AttemptsUsed int
	State        string
	IssuedAt     time.Time
	ExpiresAt    time.Time
}

type snapshotFile struct {
	Version      int                 `json:"version"`
	ChallengeSeq uint64              `json:"challenge_seq"`
	Devices      []deviceSnapshot    `json:"devices"`
	Challenges   []challengeSnapshot `json:"challenges"`
}

type deviceSnapshot struct {
	AccountID  string `json:"account_id"`
	DeviceID   string `json:"device_id"`
	Generation int    `json:"generation"`
	State      string `json:"state"`
}

type challengeSnapshot struct {
	ID           string    `json:"id"`
	Seq          uint64    `json:"seq"`
	AccountID    string    `json:"account_id"`
	DeviceID     string    `json:"device_id"`
	CodeDigest   string    `json:"code_digest"`
	AttemptsUsed int       `json:"attempts_used"`
	State        string    `json:"state"`
	IssuedAt     time.Time `json:"issued_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

var knownChallengeStates = map[string]struct{}{
	ChallengePending:    {},
	ChallengeLocked:     {},
	ChallengeApproved:   {},
	ChallengeDenied:     {},
	ChallengeExpired:    {},
	ChallengeSuperseded: {},
	ChallengeRevoked:    {},
}

// PushApprovalLedger owns device enrollments and login approval challenges.
// Every mutating or deciding operation takes the same mutex, so a verdict and
// the session it establishes are committed as one atomic adjudication.
type PushApprovalLedger struct {
	cfg          ApprovalConfig
	now          time.Time
	mu           sync.Mutex
	devices      map[string]map[string]*deviceRecord
	challenges   map[string]*challengeRecord
	challengeSeq uint64
}

// NewPushApprovalLedger builds an empty ledger with the given limits.
func NewPushApprovalLedger(cfg ApprovalConfig) *PushApprovalLedger {
	return &PushApprovalLedger{
		cfg:        cfg,
		devices:    make(map[string]map[string]*deviceRecord),
		challenges: make(map[string]*challengeRecord),
	}
}

// Config returns the limits the ledger was built with.
func (l *PushApprovalLedger) Config() ApprovalConfig {
	return l.cfg
}

// SetNow moves the module clock used for challenge expiry decisions.
func (l *PushApprovalLedger) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

func (l *PushApprovalLedger) configValid() bool {
	return l.cfg.MaxDevicesPerAccount > 0 &&
		l.cfg.ChallengeTTL > 0 &&
		l.cfg.MaxMatchAttempts > 0
}

func isOpenChallengeState(state string) bool {
	return state == ChallengePending || state == ChallengeLocked
}

func challengeResult(ch *challengeRecord) ApprovalResult {
	return ApprovalResult{
		ChallengeID: ch.ID,
		AccountID:   ch.AccountID,
		DeviceID:    ch.DeviceID,
		State:       ch.State,
	}
}

func challengeStatus(ch *challengeRecord, maxAttempts int) ChallengeStatus {
	attemptsLeft := maxAttempts - ch.AttemptsUsed
	if attemptsLeft < 0 {
		attemptsLeft = 0
	}
	return ChallengeStatus{
		ChallengeID:  ch.ID,
		AccountID:    ch.AccountID,
		DeviceID:     ch.DeviceID,
		State:        ch.State,
		AttemptsUsed: ch.AttemptsUsed,
		AttemptsLeft: attemptsLeft,
		IssuedAt:     ch.IssuedAt,
		ExpiresAt:    ch.ExpiresAt,
	}
}

func matchCodeDigest(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func codeMatches(code, digest string) bool {
	if code == "" || digest == "" {
		return false
	}
	actual := matchCodeDigest(code)
	return subtle.ConstantTimeCompare([]byte(actual), []byte(digest)) == 1
}

// generateMatchCode returns a uniform two-digit code (00..99).
func generateMatchCode() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(100))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%02d", value.Int64()), nil
}

// deviceRecordAt returns the device for an account/device pair; the caller
// must hold l.mu.
func (l *PushApprovalLedger) deviceRecordAt(accountID, deviceID string) *deviceRecord {
	byDevice := l.devices[accountID]
	if byDevice == nil {
		return nil
	}
	return byDevice[deviceID]
}

// countedDevices reports slots consumed by active and compromised devices;
// revoked devices do not count toward the per-account cap.
func (l *PushApprovalLedger) countedDevices(accountID string) int {
	count := 0
	for _, device := range l.devices[accountID] {
		if device.State == DeviceActive || device.State == DeviceCompromised {
			count++
		}
	}
	return count
}

// EnrollDevice enrolls a device for one account and returns its generation.
func (l *PushApprovalLedger) EnrollDevice(accountID, deviceID string) (DeviceEnrollment, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.configValid() {
		return DeviceEnrollment{}, ErrInvalidConfig
	}
	if accountID == "" || deviceID == "" {
		return DeviceEnrollment{}, ErrInvalidRequest
	}

	existing := l.deviceRecordAt(accountID, deviceID)
	if existing != nil && existing.State != DeviceRevoked {
		// Active and compromised devices are still live enrollments; a
		// compromised device must be cleared (which revokes it) first.
		return DeviceEnrollment{}, ErrDeviceEnrolled
	}
	if l.countedDevices(accountID) >= l.cfg.MaxDevicesPerAccount {
		return DeviceEnrollment{}, ErrDeviceQuota
	}

	if existing != nil {
		existing.Generation++
		existing.State = DeviceActive
		return DeviceEnrollment{
			AccountID:  accountID,
			DeviceID:   deviceID,
			Generation: existing.Generation,
			State:      existing.State,
		}, nil
	}

	byDevice := l.devices[accountID]
	if byDevice == nil {
		byDevice = make(map[string]*deviceRecord)
		l.devices[accountID] = byDevice
	}
	device := &deviceRecord{
		AccountID:  accountID,
		DeviceID:   deviceID,
		Generation: 1,
		State:      DeviceActive,
	}
	byDevice[deviceID] = device

	return DeviceEnrollment{
		AccountID:  accountID,
		DeviceID:   deviceID,
		Generation: device.Generation,
		State:      device.State,
	}, nil
}

// RevokeDevice revokes an active device and reports closed challenges.
// Revoking an already revoked device is idempotent and reports zero.
func (l *PushApprovalLedger) RevokeDevice(accountID, deviceID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.configValid() {
		return 0, ErrInvalidConfig
	}
	if accountID == "" || deviceID == "" {
		return 0, ErrInvalidRequest
	}

	device := l.deviceRecordAt(accountID, deviceID)
	if device == nil {
		return 0, ErrDeviceNotFound
	}
	if device.State == DeviceRevoked {
		return 0, nil
	}
	if device.State == DeviceCompromised {
		return 0, ErrDeviceCompromised
	}

	device.State = DeviceRevoked
	closed := 0
	for _, challenge := range l.challenges {
		if challenge.AccountID == accountID &&
			challenge.DeviceID == deviceID &&
			isOpenChallengeState(challenge.State) {
			challenge.State = ChallengeRevoked
			closed++
		}
	}
	return closed, nil
}

// ClearCompromise moves a compromised device back to revoked so it can be
// re-enrolled under a new generation.
func (l *PushApprovalLedger) ClearCompromise(accountID, deviceID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.configValid() {
		return ErrInvalidConfig
	}
	if accountID == "" || deviceID == "" {
		return ErrInvalidRequest
	}

	device := l.deviceRecordAt(accountID, deviceID)
	if device == nil {
		return ErrDeviceNotFound
	}
	if device.State == DeviceCompromised {
		device.State = DeviceRevoked
	}
	return nil
}

// Challenge issues a new login approval challenge for an active device. Every
// account keeps at most one open push: the previous open push of the account
// is superseded and its consumed attempt count is preserved.
func (l *PushApprovalLedger) Challenge(accountID, deviceID string) (PushChallenge, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.configValid() {
		return PushChallenge{}, ErrInvalidConfig
	}
	if accountID == "" || deviceID == "" {
		return PushChallenge{}, ErrInvalidRequest
	}

	device := l.deviceRecordAt(accountID, deviceID)
	if device == nil {
		return PushChallenge{}, ErrDeviceNotFound
	}
	switch device.State {
	case DeviceRevoked:
		return PushChallenge{}, ErrDeviceRevoked
	case DeviceCompromised:
		return PushChallenge{}, ErrDeviceCompromised
	}

	for _, challenge := range l.challenges {
		if challenge.AccountID == accountID && isOpenChallengeState(challenge.State) {
			challenge.State = ChallengeSuperseded
		}
	}

	matchCode, err := generateMatchCode()
	if err != nil {
		return PushChallenge{}, err
	}

	l.challengeSeq++
	issuedAt := l.now
	challenge := &challengeRecord{
		ID:         fmt.Sprintf("push-%d", l.challengeSeq),
		Seq:        l.challengeSeq,
		AccountID:  accountID,
		DeviceID:   deviceID,
		CodeDigest: matchCodeDigest(matchCode),
		State:      ChallengePending,
		IssuedAt:   issuedAt,
		ExpiresAt:  issuedAt.Add(l.cfg.ChallengeTTL),
	}
	l.challenges[challenge.ID] = challenge

	return PushChallenge{
		ChallengeID: challenge.ID,
		AccountID:   accountID,
		DeviceID:    deviceID,
		MatchCode:   matchCode,
		IssuedAt:    challenge.IssuedAt,
		ExpiresAt:   challenge.ExpiresAt,
	}, nil
}

// Approve accepts a pending challenge when the match code is correct. The
// state transition to approved and session establishment happen inside the
// same locked critical section, so concurrent and repeated approvals have
// exactly one winner.
func (l *PushApprovalLedger) Approve(challengeID, matchCode string) (ApprovalResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.configValid() {
		return ApprovalResult{}, ErrInvalidConfig
	}

	challenge := l.challenges[challengeID]
	if challenge == nil {
		return ApprovalResult{}, ErrChallengeNotFound
	}

	switch challenge.State {
	case ChallengeApproved, ChallengeDenied, ChallengeSuperseded, ChallengeRevoked:
		return challengeResult(challenge), ErrChallengeClosed
	case ChallengeExpired:
		return challengeResult(challenge), ErrChallengeExpired
	}

	// Expiry is decided against the absolute deadline recorded at issuance.
	if !l.now.Before(challenge.ExpiresAt) {
		challenge.State = ChallengeExpired
		return challengeResult(challenge), ErrChallengeExpired
	}

	// The attempt budget is a hard gate: once locked, no code (even the
	// correct one) can approve until a fresh push is issued.
	if challenge.State == ChallengeLocked || challenge.AttemptsUsed >= l.cfg.MaxMatchAttempts {
		return challengeResult(challenge), ErrAttemptsExhausted
	}

	if matchCode == "" || !codeMatches(matchCode, challenge.CodeDigest) {
		challenge.AttemptsUsed++
		if challenge.AttemptsUsed >= l.cfg.MaxMatchAttempts {
			challenge.State = ChallengeLocked
			return challengeResult(challenge), ErrAttemptsExhausted
		}
		return challengeResult(challenge), ErrMatchCodeMismatch
	}

	challenge.State = ChallengeApproved
	return challengeResult(challenge), nil
}

// Deny rejects a pending challenge and optionally reports the owning device
// as compromised, voiding every open push of that device.
func (l *PushApprovalLedger) Deny(challengeID string, reportFraud bool) (ApprovalResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.configValid() {
		return ApprovalResult{}, ErrInvalidConfig
	}

	challenge := l.challenges[challengeID]
	if challenge == nil {
		return ApprovalResult{}, ErrChallengeNotFound
	}

	switch challenge.State {
	case ChallengeApproved, ChallengeDenied, ChallengeSuperseded, ChallengeRevoked:
		return challengeResult(challenge), ErrChallengeClosed
	case ChallengeExpired:
		return challengeResult(challenge), ErrChallengeExpired
	}

	if !l.now.Before(challenge.ExpiresAt) {
		challenge.State = ChallengeExpired
		return challengeResult(challenge), ErrChallengeExpired
	}

	challenge.State = ChallengeDenied
	result := challengeResult(challenge)

	if reportFraud {
		if device := l.deviceRecordAt(challenge.AccountID, challenge.DeviceID); device != nil &&
			device.State == DeviceActive {
			device.State = DeviceCompromised
		}
		for _, other := range l.challenges {
			if other.AccountID == challenge.AccountID &&
				other.DeviceID == challenge.DeviceID &&
				isOpenChallengeState(other.State) {
				other.State = ChallengeRevoked
			}
		}
	}

	return result, nil
}

// Status returns one challenge by identifier.
func (l *PushApprovalLedger) Status(challengeID string) (ChallengeStatus, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	challenge := l.challenges[challengeID]
	if challenge == nil {
		return ChallengeStatus{}, false
	}
	return challengeStatus(challenge, l.cfg.MaxMatchAttempts), true
}

// ActiveChallenge returns the newest open challenge of one account.
func (l *PushApprovalLedger) ActiveChallenge(accountID string) (ChallengeStatus, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	var newest *challengeRecord
	for _, challenge := range l.challenges {
		if challenge.AccountID != accountID || !isOpenChallengeState(challenge.State) {
			continue
		}
		if newest == nil || challenge.Seq > newest.Seq {
			newest = challenge
		}
	}
	if newest == nil {
		return ChallengeStatus{}, false
	}
	return challengeStatus(newest, l.cfg.MaxMatchAttempts), true
}

// DeviceState returns the enrollment state of one device.
func (l *PushApprovalLedger) DeviceState(accountID, deviceID string) (DeviceStatus, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	device := l.deviceRecordAt(accountID, deviceID)
	if device == nil {
		return DeviceStatus{}, false
	}

	latestChallengeID := ""
	var latestSeq uint64
	for _, challenge := range l.challenges {
		if challenge.AccountID == accountID &&
			challenge.DeviceID == deviceID &&
			challenge.Seq > latestSeq {
			latestSeq = challenge.Seq
			latestChallengeID = challenge.ID
		}
	}

	return DeviceStatus{
		AccountID:   device.AccountID,
		DeviceID:    device.DeviceID,
		Generation:  device.Generation,
		State:       device.State,
		ChallengeID: latestChallengeID,
	}, true
}

// SweepExpired expires due pending or locked challenges and reports how many
// were swept. Terminal challenges never participate.
func (l *PushApprovalLedger) SweepExpired() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	swept := 0
	for _, challenge := range l.challenges {
		if isOpenChallengeState(challenge.State) && !l.now.Before(challenge.ExpiresAt) {
			challenge.State = ChallengeExpired
			swept++
		}
	}
	return swept
}

// Snapshot exports devices, challenges (with match-code digests) and the
// monotonic push sequence.
func (l *PushApprovalLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snapshot := snapshotFile{Version: snapshotVersion, ChallengeSeq: l.challengeSeq}
	for _, byDevice := range l.devices {
		for _, device := range byDevice {
			snapshot.Devices = append(snapshot.Devices, deviceSnapshot{
				AccountID:  device.AccountID,
				DeviceID:   device.DeviceID,
				Generation: device.Generation,
				State:      device.State,
			})
		}
	}
	sort.Slice(snapshot.Devices, func(i, j int) bool {
		if snapshot.Devices[i].AccountID != snapshot.Devices[j].AccountID {
			return snapshot.Devices[i].AccountID < snapshot.Devices[j].AccountID
		}
		return snapshot.Devices[i].DeviceID < snapshot.Devices[j].DeviceID
	})

	for _, challenge := range l.challenges {
		snapshot.Challenges = append(snapshot.Challenges, challengeSnapshot{
			ID:           challenge.ID,
			Seq:          challenge.Seq,
			AccountID:    challenge.AccountID,
			DeviceID:     challenge.DeviceID,
			CodeDigest:   challenge.CodeDigest,
			AttemptsUsed: challenge.AttemptsUsed,
			State:        challenge.State,
			IssuedAt:     challenge.IssuedAt,
			ExpiresAt:    challenge.ExpiresAt,
		})
	}
	sort.Slice(snapshot.Challenges, func(i, j int) bool {
		return snapshot.Challenges[i].Seq < snapshot.Challenges[j].Seq
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode push approval snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot. Any malformed or
// empty payload is rejected with ErrBadSnapshot and leaves the current state
// untouched because validation completes before the replacement.
func (l *PushApprovalLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	devices := make(map[string]map[string]*deviceRecord, len(snapshot.Devices))
	for _, entry := range snapshot.Devices {
		if entry.AccountID == "" || entry.DeviceID == "" || entry.Generation < 1 {
			return ErrBadSnapshot
		}
		switch entry.State {
		case DeviceActive, DeviceRevoked, DeviceCompromised:
		default:
			return ErrBadSnapshot
		}
		byDevice := devices[entry.AccountID]
		if byDevice == nil {
			byDevice = make(map[string]*deviceRecord)
			devices[entry.AccountID] = byDevice
		}
		if _, exists := byDevice[entry.DeviceID]; exists {
			return ErrBadSnapshot
		}
		byDevice[entry.DeviceID] = &deviceRecord{
			AccountID:  entry.AccountID,
			DeviceID:   entry.DeviceID,
			Generation: entry.Generation,
			State:      entry.State,
		}
	}

	challenges := make(map[string]*challengeRecord, len(snapshot.Challenges))
	seenSeq := make(map[uint64]struct{}, len(snapshot.Challenges))
	var maxSeq uint64
	for _, entry := range snapshot.Challenges {
		if entry.ID == "" || entry.Seq == 0 ||
			entry.AccountID == "" || entry.DeviceID == "" ||
			entry.CodeDigest == "" || entry.AttemptsUsed < 0 {
			return ErrBadSnapshot
		}
		if _, known := knownChallengeStates[entry.State]; !known {
			return ErrBadSnapshot
		}
		if _, duplicate := challenges[entry.ID]; duplicate {
			return ErrBadSnapshot
		}
		if _, duplicate := seenSeq[entry.Seq]; duplicate {
			return ErrBadSnapshot
		}
		byDevice := devices[entry.AccountID]
		if byDevice == nil || byDevice[entry.DeviceID] == nil {
			return ErrBadSnapshot
		}
		if entry.ExpiresAt.Before(entry.IssuedAt) {
			return ErrBadSnapshot
		}

		seenSeq[entry.Seq] = struct{}{}
		if entry.Seq > maxSeq {
			maxSeq = entry.Seq
		}
		challenges[entry.ID] = &challengeRecord{
			ID:           entry.ID,
			Seq:          entry.Seq,
			AccountID:    entry.AccountID,
			DeviceID:     entry.DeviceID,
			CodeDigest:   entry.CodeDigest,
			AttemptsUsed: entry.AttemptsUsed,
			State:        entry.State,
			IssuedAt:     entry.IssuedAt,
			ExpiresAt:    entry.ExpiresAt,
		}
	}
	if snapshot.ChallengeSeq < maxSeq {
		return ErrBadSnapshot
	}

	l.devices = devices
	l.challenges = challenges
	l.challengeSeq = snapshot.ChallengeSeq
	return nil
}
