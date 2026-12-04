package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while admitting, preempting and releasing sound instances.
var (
	ErrInvalidRequest = errors.New("invalid voice request")
	ErrVoiceExists    = errors.New("voice identifier already active")
	ErrVoiceNotFound  = errors.New("voice not found")
	ErrVoiceInTail    = errors.New("voice is already releasing")
	ErrNoVoice        = errors.New("no lower priority voice can be preempted")
	ErrGroupBudget    = errors.New("group slot budget exhausted")
	ErrFrameOrder     = errors.New("frame must advance by exactly one")
	ErrBadSnapshot    = errors.New("malformed voice ledger snapshot")
)

// VoiceConfig carries the master voice bound, the group slot bound and the
// budget for simultaneously rendered release tails.
type VoiceConfig struct {
	MaxVoices  int
	MaxGroups  int
	TailBudget int
}

// VoiceRequest asks to start one sound instance in a group.
type VoiceRequest struct {
	VoiceID  string
	Group    string
	Priority int
	Duration int
	Tail     int
	Gain     int
}

// VoiceState is the observable state of one instance.
type VoiceState struct {
	VoiceID    string
	Group      string
	Priority   int
	Phase      string
	StartFrame uint64
	Remaining  int
	TailLeft   int
	Gain       int
}

// StartResult reports the started instance and any instances it displaced.
type StartResult struct {
	Voice   VoiceState
	Evicted []VoiceState
	Frame   uint64
}

// VoiceSlice is one rendered instance in a logical frame.
type VoiceSlice struct {
	VoiceID string
	Group   string
	Gain    int
	Phase   string
}

// TickResult lists the rendered voices and the instances fully reclaimed in
// the current frame.
type TickResult struct {
	Frame  uint64
	Slices []VoiceSlice
	Ended  []string
}

// GroupUsage reports active and tail counts for one group.
type GroupUsage struct {
	Group  string
	Limit  int
	Active int
	Tails  int
}

// VoiceStats reports cumulative counters and the current frame.
type VoiceStats struct {
	Frame     uint64
	Started   int
	Preempted int
	TailCut   int
	Finished  int
	Groups    int
}

const (
	pvPhaseActive = "active"
	pvPhaseTail   = "tail"

	pvSnapshotMagic   = "gsb/batch59-go-game-av-03:polyphony-voice-ledger"
	pvSnapshotVersion = 1
)

// pvVoice is the mutable record of one live instance, active or releasing.
type pvVoice struct {
	ID         string `json:"id"`
	Group      string `json:"group"`
	Priority   int    `json:"priority"`
	Duration   int    `json:"duration"`
	Tail       int    `json:"tail"`
	Gain       int    `json:"gain"`
	StartFrame uint64 `json:"start_frame"`
	Phase      string `json:"phase"`
	Remaining  int    `json:"remaining"`
	TailLeft   int    `json:"tail_left"`
	TailSince  uint64 `json:"tail_since"`
	TailSeq    uint64 `json:"tail_seq"`
}

// pvGroup is one registered group together with its active-voice cap.
type pvGroup struct {
	Name  string `json:"name"`
	Limit int    `json:"limit"`
}

// pvSnapshot is the versioned, self-describing persisted ledger state.
type pvSnapshot struct {
	Magic       string      `json:"magic"`
	Version     int         `json:"version"`
	Config      VoiceConfig `json:"config"`
	Frame       uint64      `json:"frame"`
	MasterLimit int         `json:"master_limit"`
	TailSeq     uint64      `json:"tail_seq"`
	Started     int         `json:"started"`
	Preempted   int         `json:"preempted"`
	TailCut     int         `json:"tail_cut"`
	Finished    int         `json:"finished"`
	Groups      []pvGroup   `json:"groups"`
	Voices      []pvVoice   `json:"voices"`
}

// PolyphonyVoiceLedger owns per-frame voice admission, preemption and release
// tails.
type PolyphonyVoiceLedger struct {
	cfg VoiceConfig
	mu  sync.Mutex

	frame       uint64
	masterLimit int

	groups     map[string]*pvGroup
	groupOrder []string

	voices     map[string]*pvVoice
	voiceOrder []string

	tailSeq uint64

	started   int
	preempted int
	tailCut   int
	finished  int

	// lastEnded holds identifiers reclaimed by the most recent frame advance
	// (plus zero-tail reclaims performed at the current frame).
	lastEnded []string
}

// NewPolyphonyVoiceLedger builds an empty ledger with the given bounds.
func NewPolyphonyVoiceLedger(cfg VoiceConfig) *PolyphonyVoiceLedger {
	return &PolyphonyVoiceLedger{
		cfg:         cfg,
		masterLimit: cfg.MaxVoices,
		groups:      make(map[string]*pvGroup),
		voices:      make(map[string]*pvVoice),
	}
}

// Config returns the bounds the ledger was built with.
func (l *PolyphonyVoiceLedger) Config() VoiceConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// SetMasterLimit changes the total active voice bound.
func (l *PolyphonyVoiceLedger) SetMasterLimit(limit int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit < 1 || limit > l.cfg.MaxVoices {
		return ErrInvalidRequest
	}
	l.masterLimit = limit
	return nil
}

// SetGroupLimit changes one group bound, registering the group when needed.
func (l *PolyphonyVoiceLedger) SetGroupLimit(group string, limit int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if pvBlank(group) || limit < 1 || limit > l.cfg.MaxVoices {
		return ErrInvalidRequest
	}
	if existing, ok := l.groups[group]; ok {
		existing.Limit = limit
		return nil
	}
	// Parameter validation above runs first; registration still needs a free
	// group slot from the configured group budget.
	if len(l.groupOrder) >= l.cfg.MaxGroups {
		return ErrGroupBudget
	}
	l.groups[group] = &pvGroup{Name: group, Limit: limit}
	l.groupOrder = append(l.groupOrder, group)
	return nil
}

// AdvanceFrame moves the ledger to the next logical frame and ages every
// live instance by exactly one frame.
func (l *PolyphonyVoiceLedger) AdvanceFrame(frame uint64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if frame != l.frame+1 {
		return ErrFrameOrder
	}
	l.frame = frame
	l.advanceLifecycleLocked()
	return nil
}

// Start admits one instance, preempting a lower priority voice when the master
// or group active budget is full.
func (l *PolyphonyVoiceLedger) Start(req VoiceRequest) (StartResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := pvValidateRequest(req); err != nil {
		return StartResult{}, err
	}
	if _, exists := l.voices[req.VoiceID]; exists {
		return StartResult{}, ErrVoiceExists
	}

	group, ok := l.groups[req.Group]
	if !ok {
		if len(l.groupOrder) >= l.cfg.MaxGroups {
			return StartResult{}, ErrGroupBudget
		}
		group = &pvGroup{Name: req.Group, Limit: l.cfg.MaxVoices}
		l.groups[req.Group] = group
		l.groupOrder = append(l.groupOrder, req.Group)
	}

	masterActive := l.pvCountPhaseLocked(pvPhaseActive)
	groupActive := l.pvCountGroupActiveLocked(req.Group)
	masterBlocked := masterActive >= l.masterLimit
	groupBlocked := groupActive >= group.Limit

	var victim *pvVoice
	if masterBlocked || groupBlocked {
		// When the group cap is the binding constraint the displaced voice must
		// live in that group; a master-only block allows any active group.
		victim = l.pvPickVictimLocked(req.Priority, req.Group, groupBlocked)
		if victim == nil {
			return StartResult{}, ErrNoVoice
		}
		l.pvBeginTailLocked(victim, victim.Tail)
		l.preempted++
	}

	created := &pvVoice{
		ID:         req.VoiceID,
		Group:      req.Group,
		Priority:   req.Priority,
		Duration:   req.Duration,
		Tail:       req.Tail,
		Gain:       req.Gain,
		StartFrame: l.frame,
		Phase:      pvPhaseActive,
		Remaining:  req.Duration,
	}
	l.voices[created.ID] = created
	l.voiceOrder = append(l.voiceOrder, created.ID)
	l.started++

	result := StartResult{Voice: l.pvStateLocked(created), Frame: l.frame}
	if victim != nil {
		result.Evicted = []VoiceState{l.pvStateLocked(victim)}
	}
	return result, nil
}

// Stop moves an active instance into its release tail.
func (l *PolyphonyVoiceLedger) Stop(voiceID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	voice, ok := l.voices[voiceID]
	if !ok {
		return ErrVoiceNotFound
	}
	if voice.Phase == pvPhaseTail {
		return ErrVoiceInTail
	}
	l.pvBeginTailLocked(voice, voice.Tail)
	return nil
}

// Tick returns the deterministic set of voices rendered in the current frame.
func (l *PolyphonyVoiceLedger) Tick() (TickResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	slices := make([]VoiceSlice, 0, len(l.voices))
	for _, voice := range l.voices {
		slices = append(slices, VoiceSlice{
			VoiceID: voice.ID,
			Group:   voice.Group,
			Gain:    voice.Gain,
			Phase:   voice.Phase,
		})
	}
	sort.Slice(slices, func(i, j int) bool {
		if slices[i].VoiceID != slices[j].VoiceID {
			return slices[i].VoiceID < slices[j].VoiceID
		}
		return slices[i].Group < slices[j].Group
	})

	ended := make([]string, 0, len(l.lastEnded))
	ended = append(ended, l.lastEnded...)
	sort.Strings(ended)

	return TickResult{Frame: l.frame, Slices: slices, Ended: ended}, nil
}

// Voice returns one instance copy.
func (l *PolyphonyVoiceLedger) Voice(voiceID string) (VoiceState, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	voice, ok := l.voices[voiceID]
	if !ok {
		return VoiceState{}, false
	}
	return l.pvStateLocked(voice), true
}

// GroupUsage returns one group copy.
func (l *PolyphonyVoiceLedger) GroupUsage(group string) (GroupUsage, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	registered, ok := l.groups[group]
	if !ok {
		return GroupUsage{}, false
	}
	usage := GroupUsage{Group: group, Limit: registered.Limit}
	for _, voice := range l.voices {
		if voice.Group != group {
			continue
		}
		if voice.Phase == pvPhaseActive {
			usage.Active++
		} else {
			usage.Tails++
		}
	}
	return usage, true
}

// Stats returns cumulative counters and the current frame.
func (l *PolyphonyVoiceLedger) Stats() VoiceStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return VoiceStats{
		Frame:     l.frame,
		Started:   l.started,
		Preempted: l.preempted,
		TailCut:   l.tailCut,
		Finished:  l.finished,
		Groups:    len(l.groupOrder),
	}
}

// Snapshot exports frame, limits, groups, instances and counters.
func (l *PolyphonyVoiceLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snap := pvSnapshot{
		Magic:       pvSnapshotMagic,
		Version:     pvSnapshotVersion,
		Config:      l.cfg,
		Frame:       l.frame,
		MasterLimit: l.masterLimit,
		TailSeq:     l.tailSeq,
		Started:     l.started,
		Preempted:   l.preempted,
		TailCut:     l.tailCut,
		Finished:    l.finished,
		Groups:      make([]pvGroup, 0, len(l.groupOrder)),
		Voices:      make([]pvVoice, 0, len(l.voiceOrder)),
	}
	for _, name := range l.groupOrder {
		snap.Groups = append(snap.Groups, *l.groups[name])
	}
	for _, id := range l.voiceOrder {
		snap.Voices = append(snap.Voices, *l.voices[id])
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot. Every byte is
// decoded and validated into temporary storage first; a malformed payload
// returns ErrBadSnapshot and leaves the live ledger untouched.
func (l *PolyphonyVoiceLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var snap pvSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := pvValidateSnapshot(&snap); err != nil {
		return ErrBadSnapshot
	}

	groups := make(map[string]*pvGroup, len(snap.Groups))
	groupOrder := make([]string, 0, len(snap.Groups))
	for i := range snap.Groups {
		group := snap.Groups[i]
		groups[group.Name] = &pvGroup{Name: group.Name, Limit: group.Limit}
		groupOrder = append(groupOrder, group.Name)
	}

	voices := make(map[string]*pvVoice, len(snap.Voices))
	voiceOrder := make([]string, 0, len(snap.Voices))
	for i := range snap.Voices {
		voiceCopy := snap.Voices[i]
		voices[voiceCopy.ID] = &voiceCopy
		voiceOrder = append(voiceOrder, voiceCopy.ID)
	}

	l.frame = snap.Frame
	l.masterLimit = snap.MasterLimit
	l.tailSeq = snap.TailSeq
	l.groups = groups
	l.groupOrder = groupOrder
	l.voices = voices
	l.voiceOrder = voiceOrder
	l.started = snap.Started
	l.preempted = snap.Preempted
	l.tailCut = snap.TailCut
	l.finished = snap.Finished
	l.lastEnded = nil
	return nil
}

// pvValidateRequest enforces the admission domain rules.
func pvValidateRequest(req VoiceRequest) error {
	if pvBlank(req.VoiceID) || pvBlank(req.Group) {
		return ErrInvalidRequest
	}
	if req.Priority < 0 || req.Priority > 100 {
		return ErrInvalidRequest
	}
	if req.Duration < 1 {
		return ErrInvalidRequest
	}
	if req.Tail < 0 {
		return ErrInvalidRequest
	}
	if req.Gain < 1 || req.Gain > 100 {
		return ErrInvalidRequest
	}
	return nil
}

func pvBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// pvStateLocked projects an internal record into the public state type.
func (l *PolyphonyVoiceLedger) pvStateLocked(voice *pvVoice) VoiceState {
	return VoiceState{
		VoiceID:    voice.ID,
		Group:      voice.Group,
		Priority:   voice.Priority,
		Phase:      voice.Phase,
		StartFrame: voice.StartFrame,
		Remaining:  voice.Remaining,
		TailLeft:   voice.TailLeft,
		Gain:       voice.Gain,
	}
}

func (l *PolyphonyVoiceLedger) pvCountPhaseLocked(phase string) int {
	count := 0
	for _, voice := range l.voices {
		if voice.Phase == phase {
			count++
		}
	}
	return count
}

func (l *PolyphonyVoiceLedger) pvCountGroupActiveLocked(group string) int {
	count := 0
	for _, voice := range l.voices {
		if voice.Group == group && voice.Phase == pvPhaseActive {
			count++
		}
	}
	return count
}

// pvPickVictimLocked selects the deterministic preemption target: lowest
// priority number first, then earliest start frame, then lexicographically
// smallest identifier. Only active voices with a strictly lower priority are
// eligible; when restrictGroup is set the candidate set is limited to group.
func (l *PolyphonyVoiceLedger) pvPickVictimLocked(priority int, group string, restrictGroup bool) *pvVoice {
	var best *pvVoice
	for _, voice := range l.voices {
		if voice.Phase != pvPhaseActive {
			continue
		}
		if voice.Priority >= priority {
			continue
		}
		if restrictGroup && voice.Group != group {
			continue
		}
		if best == nil || pvVictimBefore(voice, best) {
			best = voice
		}
	}
	return best
}

// pvVictimBefore reports whether candidate a outranks b as a preemption victim.
func pvVictimBefore(a, b *pvVoice) bool {
	if a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	if a.StartFrame != b.StartFrame {
		return a.StartFrame < b.StartFrame
	}
	return a.ID < b.ID
}

// pvBeginTailLocked moves an instance into its release tail and enforces the
// hard tail-render budget. A zero-length tail reclaims the instance at once.
// All callers hold l.mu.
func (l *PolyphonyVoiceLedger) pvBeginTailLocked(voice *pvVoice, tailFrames int) {
	voice.Phase = pvPhaseTail
	voice.TailLeft = tailFrames
	voice.TailSince = l.frame
	voice.TailSeq = l.tailSeq
	l.tailSeq++

	if tailFrames <= 0 {
		l.pvFinishLocked(voice)
		return
	}

	for l.pvCountPhaseLocked(pvPhaseTail) > l.cfg.TailBudget {
		oldest := l.pvOldestTailLocked()
		if oldest == nil {
			break
		}
		l.pvCutTailLocked(oldest)
	}
}

// pvOldestTailLocked returns the tail released earliest (entry frame, then
// monotonic entry sequence, then identifier).
func (l *PolyphonyVoiceLedger) pvOldestTailLocked() *pvVoice {
	var oldest *pvVoice
	for _, voice := range l.voices {
		if voice.Phase != pvPhaseTail {
			continue
		}
		if oldest == nil || pvTailOlder(voice, oldest) {
			oldest = voice
		}
	}
	return oldest
}

func pvTailOlder(a, b *pvVoice) bool {
	if a.TailSince != b.TailSince {
		return a.TailSince < b.TailSince
	}
	if a.TailSeq != b.TailSeq {
		return a.TailSeq < b.TailSeq
	}
	return a.ID < b.ID
}

// pvFinishLocked reclaims an instance whose release lifecycle completed.
func (l *PolyphonyVoiceLedger) pvFinishLocked(voice *pvVoice) {
	delete(l.voices, voice.ID)
	l.pvDropOrderLocked(voice.ID)
	l.finished++
	l.lastEnded = append(l.lastEnded, voice.ID)
}

// pvCutTailLocked truncates a tail because the tail render budget is full.
func (l *PolyphonyVoiceLedger) pvCutTailLocked(voice *pvVoice) {
	delete(l.voices, voice.ID)
	l.pvDropOrderLocked(voice.ID)
	l.tailCut++
}

func (l *PolyphonyVoiceLedger) pvDropOrderLocked(id string) {
	for i, candidate := range l.voiceOrder {
		if candidate == id {
			l.voiceOrder = append(l.voiceOrder[:i], l.voiceOrder[i+1:]...)
			return
		}
	}
}

// advanceLifecycleLocked ages every instance one frame: active instances burn
// one duration frame and then enter their tail; tail instances burn one tail
// frame and are reclaimed when the tail is exhausted. The transition frame does
// not consume the newly entered tail's first frame.
func (l *PolyphonyVoiceLedger) advanceLifecycleLocked() {
	l.lastEnded = nil
	order := append([]string(nil), l.voiceOrder...)

	for _, id := range order {
		voice := l.voices[id]
		if voice == nil {
			continue
		}
		switch voice.Phase {
		case pvPhaseActive:
			voice.Remaining--
			if voice.Remaining > 0 {
				continue
			}
			l.pvBeginTailLocked(voice, voice.Tail)
		case pvPhaseTail:
			voice.TailLeft--
			if voice.TailLeft > 0 {
				continue
			}
			l.pvFinishLocked(voice)
		}
	}

	kept := l.voiceOrder[:0]
	for _, id := range order {
		if _, ok := l.voices[id]; ok {
			kept = append(kept, id)
		}
	}
	l.voiceOrder = kept
}

// pvValidateSnapshot performs strict structural and domain validation so a
// corrupted payload is rejected before any live state is replaced.
func pvValidateSnapshot(snap *pvSnapshot) error {
	if snap.Magic != pvSnapshotMagic || snap.Version != pvSnapshotVersion {
		return errors.New("snapshot header mismatch")
	}
	cfg := snap.Config
	if cfg.MaxVoices < 1 || cfg.MaxGroups < 1 || cfg.TailBudget < 0 {
		return errors.New("snapshot config out of range")
	}
	if snap.MasterLimit < 1 || snap.MasterLimit > cfg.MaxVoices {
		return errors.New("snapshot master limit out of range")
	}
	if snap.Started < 0 || snap.Preempted < 0 || snap.TailCut < 0 || snap.Finished < 0 {
		return errors.New("snapshot counters out of range")
	}
	if len(snap.Groups) > cfg.MaxGroups {
		return errors.New("snapshot group budget exceeded")
	}

	groupNames := make(map[string]struct{}, len(snap.Groups))
	for _, group := range snap.Groups {
		if pvBlank(group.Name) || group.Limit < 1 || group.Limit > cfg.MaxVoices {
			return errors.New("snapshot group out of range")
		}
		if _, duplicate := groupNames[group.Name]; duplicate {
			return errors.New("duplicate snapshot group")
		}
		groupNames[group.Name] = struct{}{}
	}

	tailCount := 0
	voiceIDs := make(map[string]struct{}, len(snap.Voices))
	for _, voice := range snap.Voices {
		if pvBlank(voice.ID) {
			return errors.New("snapshot voice id empty")
		}
		if _, duplicate := voiceIDs[voice.ID]; duplicate {
			return errors.New("duplicate snapshot voice")
		}
		voiceIDs[voice.ID] = struct{}{}
		if _, ok := groupNames[voice.Group]; !ok {
			return errors.New("snapshot voice references unknown group")
		}
		if voice.Priority < 0 || voice.Priority > 100 {
			return errors.New("snapshot priority out of range")
		}
		if voice.Gain < 1 || voice.Gain > 100 {
			return errors.New("snapshot gain out of range")
		}
		if voice.Duration < 1 || voice.Tail < 0 {
			return errors.New("snapshot duration out of range")
		}
		switch voice.Phase {
		case pvPhaseActive:
			if voice.Remaining < 1 || voice.Remaining > voice.Duration || voice.TailLeft != 0 {
				return errors.New("snapshot active remaining inconsistent")
			}
		case pvPhaseTail:
			if voice.Tail < 1 || voice.TailLeft < 1 || voice.TailLeft > voice.Tail {
				return errors.New("snapshot tail remaining inconsistent")
			}
			tailCount++
		default:
			return errors.New("snapshot phase unknown")
		}
	}
	if tailCount > cfg.TailBudget {
		return errors.New("snapshot tail budget exceeded")
	}
	return nil
}
