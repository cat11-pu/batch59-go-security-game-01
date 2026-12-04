package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// LeaseMode is the access mode granted by one file lease.
type LeaseMode string

// Supported lease modes.
const (
	LeaseRead  LeaseMode = "read"
	LeaseWrite LeaseMode = "write"
)

// Lease states.
const (
	LeaseActive   = "active"
	LeaseBreaking = "breaking"
	LeaseRevoked  = "revoked"
	LeaseExpired  = "expired"
)

// Sentinel errors reported by the file lease arbiter.
var (
	ErrInvalidConfig = errors.New("invalid lease configuration")
	ErrInvalidFile   = errors.New("invalid leased file")
	ErrFileExists    = errors.New("leased file already registered")
	ErrFileLimit     = errors.New("leased file budget reached")
	ErrUnknownFile   = errors.New("leased file not registered")
	ErrInvalidLease  = errors.New("invalid lease request")
	ErrLeaseBusy     = errors.New("file already has a live lease")
	ErrLeaseLimit    = errors.New("lease budget reached")
	ErrUnknownLease  = errors.New("lease not found or no longer live")
	ErrLeaseExpired  = errors.New("lease already expired")
	ErrNotBreaking   = errors.New("lease is not waiting for a break response")
	ErrInvalidAction = errors.New("invalid break response action")
	ErrBreakExpired  = errors.New("break grace period already elapsed")
	ErrBadSnapshot   = errors.New("malformed lease snapshot")
)

// LeaseRecord is one file lease and its break state.
type LeaseRecord struct {
	ID            string
	FileID        string
	Holder        string
	Mode          LeaseMode
	ExpiresAt     uint64
	State         string
	BreakHolder   string
	BreakWrite    bool
	BreakDeadline uint64
}

// AccessOutcome is the deterministic verdict of one access request.
type AccessOutcome struct {
	Granted       bool
	LeaseID       string
	BreakDeadline uint64
	Reason        string
}

// LeaseConfig carries the hard limits of one arbiter.
type LeaseConfig struct {
	MaxFiles  int
	MaxLeases int
	Grace     uint64
}

// FileLeaseStats reports arbiter counters.
type FileLeaseStats struct {
	Files    int
	Active   int
	Breaking int
	Revoked  int
	Expired  int
	Grants   int
	Breaks   int
	Forced   int
}

// FileLeaseArbiter owns leased files and the break protocol that makes
// conflicting access wait for a bounded grace period.
type FileLeaseArbiter struct {
	cfg LeaseConfig
	mu  sync.Mutex

	files  map[string]struct{}
	leases map[string]LeaseRecord
	live   map[string]string

	nextLeaseID uint64
	grants      int
	breaks      int
	expired     int
	forced      int
}

// NewFileLeaseArbiter validates cfg and returns an empty arbiter.
func NewFileLeaseArbiter(cfg LeaseConfig) (*FileLeaseArbiter, error) {
	if cfg.MaxFiles < 1 || cfg.MaxLeases < 1 || cfg.Grace < 1 {
		return nil, ErrInvalidConfig
	}
	return &FileLeaseArbiter{
		cfg:         cfg,
		files:       make(map[string]struct{}),
		leases:      make(map[string]LeaseRecord),
		live:        make(map[string]string),
		nextLeaseID: 1,
	}, nil
}

// Config returns the limits the arbiter was built with.
func (a *FileLeaseArbiter) Config() LeaseConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterFile registers one file that can be leased.
func (a *FileLeaseArbiter) RegisterFile(id string) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalidFile
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.files[id]; ok {
		return ErrFileExists
	}
	if len(a.files) >= a.cfg.MaxFiles {
		return ErrFileLimit
	}
	a.files[id] = struct{}{}
	return nil
}

// Acquire takes the single live lease of one file.
func (a *FileLeaseArbiter) Acquire(fileID, holder string, mode LeaseMode, tick, ttl uint64) (LeaseRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.files[fileID]; !ok {
		return LeaseRecord{}, ErrUnknownFile
	}
	if !validHolder(holder) || tick == 0 || ttl == 0 || !validMode(mode) {
		return LeaseRecord{}, ErrInvalidLease
	}

	a.expireDue(tick)
	if _, ok := a.live[fileID]; ok {
		return LeaseRecord{}, ErrLeaseBusy
	}
	if a.liveCount() >= a.cfg.MaxLeases {
		return LeaseRecord{}, ErrLeaseLimit
	}

	leaseID := a.newLeaseID()
	lease := LeaseRecord{
		ID:        leaseID,
		FileID:    fileID,
		Holder:    holder,
		Mode:      mode,
		ExpiresAt: addTicks(tick, ttl),
		State:     LeaseActive,
	}
	a.leases[leaseID] = lease
	a.live[fileID] = leaseID
	return lease, nil
}

// Renew extends one live lease without changing its break deadline.
func (a *FileLeaseArbiter) Renew(leaseID string, tick, ttl uint64) error {
	if tick == 0 || ttl == 0 {
		return ErrInvalidLease
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	lease, ok := a.leases[leaseID]
	if !ok || lease.State == LeaseRevoked {
		return ErrUnknownLease
	}
	if lease.State == LeaseExpired {
		return ErrLeaseExpired
	}
	if lease.State != LeaseActive && lease.State != LeaseBreaking {
		return ErrUnknownLease
	}
	if tick >= lease.ExpiresAt {
		a.expireLease(leaseID)
		return ErrLeaseExpired
	}

	lease.ExpiresAt = addTicks(tick, ttl)
	a.leases[leaseID] = lease
	return nil
}

// Release yields one live lease immediately.
func (a *FileLeaseArbiter) Release(leaseID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	lease, ok := a.leases[leaseID]
	if !ok || lease.State == LeaseRevoked {
		return ErrUnknownLease
	}
	a.revokeLease(leaseID, false)
	return nil
}

// RequestAccess asks whether one holder may access a file and starts the
// break protocol when a conflicting lease exists.
func (a *FileLeaseArbiter) RequestAccess(fileID, holder string, write bool, tick uint64) (AccessOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.files[fileID]; !ok {
		return AccessOutcome{}, ErrUnknownFile
	}
	if !validHolder(holder) || tick == 0 {
		return AccessOutcome{}, ErrInvalidLease
	}

	a.expireDue(tick)
	leaseID, ok := a.live[fileID]
	if !ok {
		a.grants++
		return AccessOutcome{Granted: true, Reason: "free"}, nil
	}
	lease := a.leases[leaseID]

	if holder == lease.Holder {
		a.grants++
		return AccessOutcome{Granted: true, LeaseID: lease.ID, Reason: "holder"}, nil
	}

	if lease.State == LeaseActive && lease.Mode == LeaseRead && !write {
		a.grants++
		return AccessOutcome{Granted: true, LeaseID: lease.ID, Reason: "shared-read"}, nil
	}

	if lease.State == LeaseBreaking {
		if tick >= lease.BreakDeadline {
			a.revokeLease(leaseID, true)
			a.grants++
			return AccessOutcome{
				Granted:       true,
				LeaseID:       lease.ID,
				BreakDeadline: lease.BreakDeadline,
				Reason:        "forced",
			}, nil
		}
		if lease.Mode == LeaseRead && !write {
			a.grants++
			return AccessOutcome{Granted: true, LeaseID: lease.ID, Reason: "shared-read"}, nil
		}
		return AccessOutcome{
			Granted:       false,
			LeaseID:       lease.ID,
			BreakDeadline: lease.BreakDeadline,
			Reason:        "break-pending",
		}, nil
	}

	lease.State = LeaseBreaking
	lease.BreakHolder = holder
	lease.BreakWrite = write
	lease.BreakDeadline = addTicks(tick, a.cfg.Grace)
	a.leases[leaseID] = lease
	a.breaks++
	return AccessOutcome{
		Granted:       false,
		LeaseID:       lease.ID,
		BreakDeadline: lease.BreakDeadline,
		Reason:        "break-pending",
	}, nil
}

// Respond answers a pending break with either release or downgrade.
func (a *FileLeaseArbiter) Respond(leaseID, action string, tick uint64) error {
	if action != "release" && action != "downgrade" {
		return ErrInvalidAction
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	lease, ok := a.leases[leaseID]
	if !ok || lease.State == LeaseRevoked || lease.State == LeaseExpired {
		return ErrUnknownLease
	}
	if lease.State != LeaseBreaking {
		return ErrNotBreaking
	}
	if tick >= lease.ExpiresAt {
		a.expireLease(leaseID)
		return ErrLeaseExpired
	}
	if tick >= lease.BreakDeadline {
		a.revokeLease(leaseID, true)
		return ErrBreakExpired
	}

	if action == "release" {
		a.revokeLease(leaseID, false)
		return nil
	}
	if lease.Mode != LeaseWrite {
		return ErrInvalidAction
	}

	lease.Mode = LeaseRead
	if !lease.BreakWrite {
		lease.State = LeaseActive
		lease.BreakHolder = ""
		lease.BreakWrite = false
		lease.BreakDeadline = 0
	}
	a.leases[leaseID] = lease
	return nil
}

// Tick advances logical time, expiring leases and forcing overdue breaks.
func (a *FileLeaseArbiter) Tick(tick uint64) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	changed := a.expireDue(tick)
	for id, lease := range a.leases {
		if lease.State == LeaseBreaking && tick >= lease.BreakDeadline {
			a.revokeLease(id, true)
			changed++
		}
	}
	return changed
}

// Lease returns one lease by id.
func (a *FileLeaseArbiter) Lease(id string) (LeaseRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	lease, ok := a.leases[id]
	return lease, ok
}

// Snapshot exports the complete arbiter state.
func (a *FileLeaseArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	files := make([]string, 0, len(a.files))
	for id := range a.files {
		files = append(files, id)
	}
	sort.Strings(files)

	leases := make([]LeaseRecord, 0, len(a.leases))
	for _, lease := range a.leases {
		leases = append(leases, lease)
	}
	sort.Slice(leases, func(i, j int) bool {
		return leases[i].ID < leases[j].ID
	})

	snap := leaseSnapshot{
		Version:     snapshotVersion,
		Files:       files,
		Leases:      leases,
		NextLeaseID: a.nextLeaseID,
		Stats:       a.stats(),
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the complete arbiter state from a snapshot.
func (a *FileLeaseArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap leaseSnapshot
	if err := json.Unmarshal(data, &snap); err != nil || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	files := make(map[string]struct{}, len(snap.Files))
	for _, id := range snap.Files {
		if strings.TrimSpace(id) == "" {
			return ErrBadSnapshot
		}
		if _, exists := files[id]; exists {
			return ErrBadSnapshot
		}
		files[id] = struct{}{}
	}
	if len(files) > a.cfg.MaxFiles || snap.NextLeaseID == 0 {
		return ErrBadSnapshot
	}

	leases := make(map[string]LeaseRecord, len(snap.Leases))
	live := make(map[string]string)
	liveCount := 0
	for _, lease := range snap.Leases {
		if !validSnapshotLease(lease, files) {
			return ErrBadSnapshot
		}
		if _, exists := leases[lease.ID]; exists {
			return ErrBadSnapshot
		}
		if lease.State == LeaseActive || lease.State == LeaseBreaking {
			if _, exists := live[lease.FileID]; exists {
				return ErrBadSnapshot
			}
			live[lease.FileID] = lease.ID
			liveCount++
		}
		leases[lease.ID] = lease
	}
	if liveCount > a.cfg.MaxLeases {
		return ErrBadSnapshot
	}

	expected := FileLeaseStats{Files: len(files)}
	for _, lease := range leases {
		switch lease.State {
		case LeaseActive:
			expected.Active++
		case LeaseBreaking:
			expected.Breaking++
		case LeaseRevoked:
			expected.Revoked++
		case LeaseExpired:
			expected.Expired++
		}
	}
	if !statsValid(snap.Stats) || snap.Stats.Files != expected.Files ||
		snap.Stats.Active != expected.Active || snap.Stats.Breaking != expected.Breaking ||
		snap.Stats.Revoked != expected.Revoked || snap.Stats.Expired < expected.Expired ||
		snap.Stats.Expired > len(leases) ||
		snap.Stats.Forced > snap.Stats.Revoked {
		return ErrBadSnapshot
	}

	a.files = files
	a.leases = leases
	a.live = live
	a.nextLeaseID = snap.NextLeaseID
	a.grants = snap.Stats.Grants
	a.breaks = snap.Stats.Breaks
	a.expired = snap.Stats.Expired
	a.forced = snap.Stats.Forced
	return nil
}

// Stats reports arbiter counters.
func (a *FileLeaseArbiter) Stats() FileLeaseStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats()
}

const (
	maxUint64       = ^uint64(0)
	snapshotVersion = 1
)

type leaseSnapshot struct {
	Version     int            `json:"version"`
	Files       []string       `json:"files"`
	Leases      []LeaseRecord  `json:"leases"`
	NextLeaseID uint64         `json:"next_lease_id"`
	Stats       FileLeaseStats `json:"stats"`
}

func validHolder(holder string) bool {
	return strings.TrimSpace(holder) != ""
}

func validMode(mode LeaseMode) bool {
	return mode == LeaseRead || mode == LeaseWrite
}

func addTicks(tick, delta uint64) uint64 {
	if delta > maxUint64-tick {
		return maxUint64
	}
	return tick + delta
}

func validSnapshotLease(lease LeaseRecord, files map[string]struct{}) bool {
	if strings.TrimSpace(lease.ID) == "" || strings.TrimSpace(lease.Holder) == "" ||
		lease.ExpiresAt == 0 || !validMode(lease.Mode) {
		return false
	}
	if _, ok := files[lease.FileID]; !ok {
		return false
	}
	switch lease.State {
	case LeaseActive:
		// Active leases never carry an outstanding break.
		if lease.BreakHolder != "" || lease.BreakWrite || lease.BreakDeadline != 0 {
			return false
		}
	case LeaseBreaking:
		if strings.TrimSpace(lease.BreakHolder) == "" || lease.BreakDeadline == 0 {
			return false
		}
	case LeaseRevoked, LeaseExpired:
		// Break data may remain for audit and stats after the lease retires.
	default:
		return false
	}
	return true
}

func statsValid(stats FileLeaseStats) bool {
	return stats.Files >= 0 && stats.Active >= 0 && stats.Breaking >= 0 &&
		stats.Revoked >= 0 && stats.Expired >= 0 && stats.Grants >= 0 &&
		stats.Breaks >= 0 && stats.Forced >= 0
}

func (a *FileLeaseArbiter) newLeaseID() string {
	for {
		id := "l" + strconv.FormatUint(a.nextLeaseID, 10)
		a.nextLeaseID++
		if _, exists := a.leases[id]; !exists {
			return id
		}
	}
}

func (a *FileLeaseArbiter) liveCount() int {
	count := 0
	for _, lease := range a.leases {
		if lease.State == LeaseActive || lease.State == LeaseBreaking {
			count++
		}
	}
	return count
}

func (a *FileLeaseArbiter) expireDue(tick uint64) int {
	changed := 0
	for id, lease := range a.leases {
		if (lease.State == LeaseActive || lease.State == LeaseBreaking) && tick >= lease.ExpiresAt {
			lease.State = LeaseExpired
			a.leases[id] = lease
			a.unindex(lease.FileID, id)
			a.expired++
			changed++
		}
	}
	return changed
}

func (a *FileLeaseArbiter) expireLease(leaseID string) {
	lease := a.leases[leaseID]
	lease.State = LeaseExpired
	a.leases[leaseID] = lease
	a.unindex(lease.FileID, leaseID)
	a.expired++
}

func (a *FileLeaseArbiter) revokeLease(leaseID string, forced bool) {
	lease := a.leases[leaseID]
	lease.State = LeaseRevoked
	a.leases[leaseID] = lease
	a.unindex(lease.FileID, leaseID)
	if forced {
		a.forced++
	}
}

func (a *FileLeaseArbiter) unindex(fileID, leaseID string) {
	if current, ok := a.live[fileID]; ok && current == leaseID {
		delete(a.live, fileID)
	}
}

func (a *FileLeaseArbiter) stats() FileLeaseStats {
	stats := FileLeaseStats{
		Files:   len(a.files),
		Grants:  a.grants,
		Breaks:  a.breaks,
		Expired: a.expired,
		Forced:  a.forced,
	}
	for _, lease := range a.leases {
		switch lease.State {
		case LeaseActive:
			stats.Active++
		case LeaseBreaking:
			stats.Breaking++
		case LeaseRevoked:
			stats.Revoked++
		}
	}
	return stats
}
