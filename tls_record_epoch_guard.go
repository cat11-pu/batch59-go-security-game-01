package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while sealing and opening record epochs.
var (
	ErrInvalidConfig  = errors.New("invalid epoch config")
	ErrInvalidKey     = errors.New("invalid key id")
	ErrRecordTooLarge = errors.New("record too large")
	ErrRecordBudget   = errors.New("record budget exhausted")
	ErrEpochOrder     = errors.New("epoch order violation")
	ErrKeyReuse       = errors.New("key id already used")
	ErrReplay         = errors.New("replayed record sequence")
	ErrSequenceGap    = errors.New("record sequence gap")
	ErrOldEpoch       = errors.New("record epoch no longer accepted")
	ErrBadSnapshot    = errors.New("malformed epoch snapshot")
)

// EpochConfig carries the record size, sequence budget and overlap allowance.
type EpochConfig struct {
	MaxRecordBytes   int
	MaxRecordsPerKey int
	OverlapRecords   int
}

// KeyState is the observable state of one direction and epoch.
type KeyState struct {
	Epoch        int
	KeyID        string
	NextSequence uint64
	Records      uint64
	Allowance    int
}

// RecordSeal identifies one sealed or observed record.
type RecordSeal struct {
	Epoch    int
	Sequence uint64
	Length   int
}

type epochState struct {
	epoch   int
	keyID   string
	nextSeq uint64
	records uint64
}

func (e epochState) public(allowance int) KeyState {
	return KeyState{
		Epoch:        e.epoch,
		KeyID:        e.keyID,
		NextSequence: e.nextSeq,
		Records:      e.records,
		Allowance:    allowance,
	}
}

// TlsRecordEpochGuard owns both directions, the retained receive epoch and keys.
type TlsRecordEpochGuard struct {
	cfg EpochConfig
	mu  sync.Mutex

	send epochState
	recv epochState

	prev          epochState
	hasPrev       bool
	prevAllowance int

	used  map[string]struct{}
	count int
}

// NewTlsRecordEpochGuard validates the limits and initial key identifiers.
func NewTlsRecordEpochGuard(cfg EpochConfig, sendKey, recvKey string) (*TlsRecordEpochGuard, error) {
	if cfg.MaxRecordBytes <= 0 || cfg.MaxRecordsPerKey <= 0 || cfg.OverlapRecords < 0 {
		return nil, ErrInvalidConfig
	}
	if sendKey == "" || recvKey == "" || sendKey == recvKey {
		return nil, ErrInvalidKey
	}
	g := &TlsRecordEpochGuard{
		cfg:  cfg,
		send: epochState{epoch: 0, keyID: sendKey},
		recv: epochState{epoch: 0, keyID: recvKey},
		used: map[string]struct{}{sendKey: {}, recvKey: {}},
	}
	return g, nil
}

// Config returns the limits the guard was built with.
func (g *TlsRecordEpochGuard) Config() EpochConfig {
	return g.cfg
}

// SendKey returns the current send direction state.
func (g *TlsRecordEpochGuard) SendKey() KeyState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.send.public(0)
}

// RecvKey returns the current receive direction state.
func (g *TlsRecordEpochGuard) RecvKey() KeyState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.recv.public(0)
}

// Seal assigns the next send sequence to one record.
func (g *TlsRecordEpochGuard) Seal(length int) (RecordSeal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if length < 1 || length > g.cfg.MaxRecordBytes {
		return RecordSeal{}, ErrRecordTooLarge
	}
	if g.send.records >= uint64(g.cfg.MaxRecordsPerKey) {
		return RecordSeal{}, ErrRecordBudget
	}
	rec := RecordSeal{Epoch: g.send.epoch, Sequence: g.send.nextSeq, Length: length}
	g.send.nextSeq++
	g.send.records++
	g.count++
	return rec, nil
}

// Open validates and accepts one received record.
func (g *TlsRecordEpochGuard) Open(rec RecordSeal) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case rec.Epoch == g.recv.epoch:
		return g.acceptLocked(&g.recv, rec.Sequence, nil)
	case g.hasPrev && rec.Epoch == g.prev.epoch:
		if g.prevAllowance <= 0 {
			return ErrOldEpoch
		}
		return g.acceptLocked(&g.prev, rec.Sequence, func() { g.prevAllowance-- })
	case rec.Epoch < g.recv.epoch:
		return ErrOldEpoch
	default:
		return ErrEpochOrder
	}
}

func (g *TlsRecordEpochGuard) acceptLocked(st *epochState, seq uint64, onAccept func()) error {
	if seq < st.nextSeq {
		return ErrReplay
	}
	if seq > st.nextSeq {
		return ErrSequenceGap
	}
	st.nextSeq++
	st.records++
	g.count++
	if onAccept != nil {
		onAccept()
	}
	return nil
}

// UpdateSendKey installs the next send epoch and resets its sequence.
func (g *TlsRecordEpochGuard) UpdateSendKey(epoch int, keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if epoch != g.send.epoch+1 {
		return ErrEpochOrder
	}
	if err := g.checkKeyLocked(keyID); err != nil {
		return err
	}
	g.send = epochState{epoch: epoch, keyID: keyID}
	g.used[keyID] = struct{}{}
	return nil
}

// UpdateRecvKey installs the next receive epoch and retains the previous one.
func (g *TlsRecordEpochGuard) UpdateRecvKey(epoch int, keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if epoch != g.recv.epoch+1 {
		return ErrEpochOrder
	}
	if err := g.checkKeyLocked(keyID); err != nil {
		return err
	}
	g.prev = g.recv
	g.hasPrev = true
	g.prevAllowance = g.cfg.OverlapRecords
	g.recv = epochState{epoch: epoch, keyID: keyID}
	g.used[keyID] = struct{}{}
	return nil
}

func (g *TlsRecordEpochGuard) checkKeyLocked(keyID string) error {
	if keyID == "" {
		return ErrKeyReuse
	}
	if _, ok := g.used[keyID]; ok {
		return ErrKeyReuse
	}
	return nil
}

// PreviousRecv returns the retained receive epoch and whether one exists.
func (g *TlsRecordEpochGuard) PreviousRecv() (KeyState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.hasPrev {
		return KeyState{}, false
	}
	return g.prev.public(g.prevAllowance), true
}

// RecordCount returns the number of sealed and accepted records.
func (g *TlsRecordEpochGuard) RecordCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.count
}

type snapEpoch struct {
	Epoch   int    `json:"epoch"`
	KeyID   string `json:"key_id"`
	NextSeq uint64 `json:"next_seq"`
	Records uint64 `json:"records"`
}

type snapshot struct {
	Version       int       `json:"version"`
	Send          snapEpoch `json:"send"`
	Recv          snapEpoch `json:"recv"`
	HasPrev       bool      `json:"has_prev"`
	Prev          snapEpoch `json:"prev"`
	PrevAllowance int       `json:"prev_allowance"`
	Used          []string  `json:"used"`
	Count         int       `json:"count"`
}

const snapshotVersion = 1

func toSnapEpoch(e epochState) snapEpoch {
	return snapEpoch{Epoch: e.epoch, KeyID: e.keyID, NextSeq: e.nextSeq, Records: e.records}
}

func (e snapEpoch) state() epochState {
	return epochState{epoch: e.Epoch, keyID: e.KeyID, nextSeq: e.NextSeq, records: e.Records}
}

// Snapshot exports both directions, the retained epoch and used key ids.
func (g *TlsRecordEpochGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	used := make([]string, 0, len(g.used))
	for id := range g.used {
		used = append(used, id)
	}
	sort.Strings(used)
	snap := snapshot{
		Version:       snapshotVersion,
		Send:          toSnapEpoch(g.send),
		Recv:          toSnapEpoch(g.recv),
		HasPrev:       g.hasPrev,
		Prev:          toSnapEpoch(g.prev),
		PrevAllowance: g.prevAllowance,
		Used:          used,
		Count:         g.count,
	}
	return json.Marshal(snap)
}

// Restore replaces the guard state from a snapshot.
func (g *TlsRecordEpochGuard) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion || snap.Send.KeyID == "" || snap.Recv.KeyID == "" ||
		snap.Count < 0 || snap.PrevAllowance < 0 || (snap.HasPrev && snap.Prev.KeyID == "") {
		return ErrBadSnapshot
	}
	used := make(map[string]struct{}, len(snap.Used))
	for _, id := range snap.Used {
		if id == "" {
			return ErrBadSnapshot
		}
		used[id] = struct{}{}
	}
	if _, ok := used[snap.Send.KeyID]; !ok {
		return ErrBadSnapshot
	}
	if _, ok := used[snap.Recv.KeyID]; !ok {
		return ErrBadSnapshot
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.send = snap.Send.state()
	g.recv = snap.Recv.state()
	g.hasPrev = snap.HasPrev
	g.prev = snap.Prev.state()
	g.prevAllowance = snap.PrevAllowance
	g.used = used
	g.count = snap.Count
	return nil
}
