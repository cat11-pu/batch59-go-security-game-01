package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the combo chain arbiter.
var (
	ErrInvalidConfig  = errors.New("invalid combo config")
	ErrInvalidRequest = errors.New("invalid combo request")
	ErrInvalidChain   = errors.New("invalid chain definition")
	ErrChainExists    = errors.New("chain already registered")
	ErrChainBudget    = errors.New("chain budget exhausted")
	ErrUnknownChain   = errors.New("unknown chain")
	ErrChainActive    = errors.New("player already has an active chain")
	ErrNoActiveChain  = errors.New("no active chain")
	ErrUnknownMove    = errors.New("unknown move")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrSequenceOrder  = errors.New("sequence order violated")
	ErrBufferFull     = errors.New("input buffer full")
	ErrBadSnapshot    = errors.New("malformed combo snapshot")
)

const (
	snapshotVersion = 1
	maxInt64        = int64(9223372036854775807)
)

// ComboConfig carries the buffer, chain and step limits.
type ComboConfig struct {
	BufferEntries int
	MaxChains     int
	MaxSteps      int
}

// StepSpec describes one step of a registered chain.
type StepSpec struct {
	MoveID   string
	Startup  int64
	Active   int64
	Recovery int64
	CancelAt int64
	Next     []string
}

// ChainSpec is one registered chain definition.
type ChainSpec struct {
	ChainID string
	Steps   []StepSpec
}

// ChainView is the queryable summary of one player's chain.
type ChainView struct {
	Player      string
	ChainID     string
	StepIndex   int
	StepStart   int64
	CancelFrom  int64
	StepEnd     int64
	Buffered    int
	Misses      int
	Transitions int
}

// PressResult reports how one input was settled.
type PressResult struct {
	Accepted bool
	Frame    int64
	Sequence int64
	Buffered int
}

// Transition is one step change caused by buffered input.
type Transition struct {
	Player   string
	FromStep int
	ToStep   int
	MoveID   string
	Frame    int64
}

// AdvanceResult reports transitions and expiry for one advance call.
type AdvanceResult struct {
	Frame       int64
	Transitions []Transition
	Ended       bool
	EndReason   string
}

// ComboStats aggregates chain and buffer counters.
type ComboStats struct {
	Chains      int
	Active      int
	Buffered    int
	Transitions int
	Misses      int
	Rejected    int
}

type bufferedInput struct {
	frame    int64
	sequence int64
	moveID   string
}

type registeredChain struct {
	spec ChainSpec
}

type playerState struct {
	active         bool
	chainID        string
	stepIndex      int
	stepStart      int64
	cancelFrom     int64
	stepEnd        int64
	buffer         []bufferedInput
	misses         int
	transitions    int
	lastAdvance    int64
	lastPressFrame int64
	hasPressFrame  bool
	frameSequences map[int64]struct{}
	endReason      string
}

// ComboChainArbiter owns chain definitions and per-player frame progress.
type ComboChainArbiter struct {
	mu          sync.RWMutex
	cfg         ComboConfig
	chains      map[string]*registeredChain
	chainOrder  []string
	players     map[string]*playerState
	transitions int
	rejected    int
}

// NewComboChainArbiter builds an empty arbiter with the given limits.
func NewComboChainArbiter(cfg ComboConfig) (*ComboChainArbiter, error) {
	if cfg.BufferEntries <= 0 || cfg.MaxChains <= 0 || cfg.MaxSteps <= 0 {
		return nil, ErrInvalidConfig
	}
	return &ComboChainArbiter{
		cfg:     cfg,
		chains:  make(map[string]*registeredChain),
		players: make(map[string]*playerState),
	}, nil
}

// Config returns the limits the arbiter was built with.
func (a *ComboChainArbiter) Config() ComboConfig {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

// RegisterChain registers one chain definition.
func (a *ComboChainArbiter) RegisterChain(spec ChainSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if spec.ChainID == "" {
		return ErrInvalidChain
	}
	if _, exists := a.chains[spec.ChainID]; exists {
		return ErrChainExists
	}

	validated, err := validateChainSpec(spec, a.cfg.MaxSteps)
	if err != nil {
		return ErrInvalidChain
	}
	if len(a.chains) >= a.cfg.MaxChains {
		return ErrChainBudget
	}

	a.chains[validated.ChainID] = &registeredChain{spec: validated}
	a.chainOrder = append(a.chainOrder, validated.ChainID)
	return nil
}

// Begin starts a chain for one player at the given frame.
func (a *ComboChainArbiter) Begin(player, chainID string, frame int64) (ChainView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if player == "" {
		return ChainView{}, ErrInvalidRequest
	}
	chain, exists := a.chains[chainID]
	if !exists {
		return ChainView{}, ErrUnknownChain
	}
	if state, exists := a.players[player]; exists && state.active {
		return ChainView{}, ErrChainActive
	}

	first := chain.spec.Steps[0]
	cancelFrom, ok := addFrame(frame, first.CancelAt)
	if !ok {
		return ChainView{}, ErrInvalidRequest
	}
	firstTotal, ok := stepTotal(first)
	if !ok {
		return ChainView{}, ErrInvalidRequest
	}
	stepEnd, ok := addFrame(frame, firstTotal)
	if !ok {
		return ChainView{}, ErrInvalidRequest
	}

	state := &playerState{
		active:         true,
		chainID:        chainID,
		stepIndex:      0,
		stepStart:      frame,
		cancelFrom:     cancelFrom,
		stepEnd:        stepEnd,
		lastAdvance:    frame,
		frameSequences: make(map[int64]struct{}),
	}
	a.players[player] = state

	return a.viewLocked(player, state), nil
}

// Press submits one input at a frame with a per-player sequence number.
func (a *ComboChainArbiter) Press(player, moveID string, frame int64, seq int64) (PressResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, exists := a.players[player]
	if !exists || !state.active {
		a.rejected++
		return PressResult{}, ErrNoActiveChain
	}
	chain := a.chains[state.chainID]
	if chain == nil || !chainHasMove(chain.spec, moveID) {
		a.rejected++
		return PressResult{}, ErrUnknownMove
	}
	if state.hasPressFrame && frame < state.lastPressFrame {
		a.rejected++
		return PressResult{}, ErrFrameOrder
	}
	if state.hasPressFrame && frame == state.lastPressFrame {
		if _, exists := state.frameSequences[seq]; exists {
			a.rejected++
			return PressResult{}, ErrSequenceOrder
		}
	}
	if len(state.buffer) >= a.cfg.BufferEntries {
		a.rejected++
		return PressResult{}, ErrBufferFull
	}

	if !state.hasPressFrame {
		state.hasPressFrame = true
		state.lastPressFrame = frame
		state.frameSequences = make(map[int64]struct{})
	} else if frame > state.lastPressFrame {
		state.lastPressFrame = frame
		state.frameSequences = make(map[int64]struct{})
	}
	state.frameSequences[seq] = struct{}{}
	state.buffer = append(state.buffer, bufferedInput{
		frame:    frame,
		sequence: seq,
		moveID:   moveID,
	})

	return PressResult{
		Accepted: true,
		Frame:    frame,
		Sequence: seq,
		Buffered: len(state.buffer),
	}, nil
}

// Advance processes buffered input up to the target frame.
func (a *ComboChainArbiter) Advance(player string, frame int64) (AdvanceResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, exists := a.players[player]
	if !exists || !state.active {
		return AdvanceResult{}, ErrNoActiveChain
	}
	if frame < state.lastAdvance {
		return AdvanceResult{}, ErrFrameOrder
	}
	state.lastAdvance = frame
	result := AdvanceResult{Frame: frame}

	sort.Slice(state.buffer, func(i, j int) bool {
		if state.buffer[i].frame != state.buffer[j].frame {
			return state.buffer[i].frame < state.buffer[j].frame
		}
		return state.buffer[i].sequence < state.buffer[j].sequence
	})

	pos := 0
	for state.active && pos < len(state.buffer) {
		input := state.buffer[pos]
		if input.frame > frame {
			break
		}

		if input.frame < state.stepStart {
			state.buffer = removeBufferAt(state.buffer, pos)
			continue
		}
		if input.frame >= state.stepEnd {
			break
		}
		if input.frame < state.cancelFrom {
			pos++
			continue
		}

		state.buffer = removeBufferAt(state.buffer, pos)
		nextIndex, allowed := chainNextIndex(a.chains[state.chainID].spec, state.stepIndex, input.moveID)
		if !allowed {
			state.misses++
			continue
		}

		fromStep := state.stepIndex
		nextStep := a.chains[state.chainID].spec.Steps[nextIndex]
		cancelFrom, ok := addFrame(input.frame, nextStep.CancelAt)
		if !ok {
			state.misses++
			continue
		}
		nextTotal, ok := stepTotal(nextStep)
		if !ok {
			state.misses++
			continue
		}
		stepEnd, ok := addFrame(input.frame, nextTotal)
		if !ok {
			state.misses++
			continue
		}

		state.stepIndex = nextIndex
		state.stepStart = input.frame
		state.cancelFrom = cancelFrom
		state.stepEnd = stepEnd
		state.transitions++
		a.transitions++
		result.Transitions = append(result.Transitions, Transition{
			Player:   player,
			FromStep: fromStep,
			ToStep:   nextIndex,
			MoveID:   input.moveID,
			Frame:    input.frame,
		})

		state.buffer = removeExpiredBefore(state.buffer, state.stepStart)
		pos = 0
	}

	if state.active && frame >= state.stepEnd {
		state.active = false
		state.endReason = "step expired"
		state.buffer = nil
		result.Ended = true
		result.EndReason = state.endReason
	}

	return result, nil
}

// Current reads the active chain of one player.
func (a *ComboChainArbiter) Current(player string) (ChainView, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	state, exists := a.players[player]
	if !exists || !state.active {
		return ChainView{}, ErrNoActiveChain
	}
	if a.chains[state.chainID] == nil {
		return ChainView{}, ErrNoActiveChain
	}
	return a.viewLocked(player, state), nil
}

// Abort ends the active chain of one player with a reason.
func (a *ComboChainArbiter) Abort(player, reason string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, exists := a.players[player]
	if !exists || !state.active {
		return ErrNoActiveChain
	}
	state.active = false
	state.endReason = reason
	state.buffer = nil
	return nil
}

// Reset clears one player's chain, buffer and miss counters.
func (a *ComboChainArbiter) Reset(player string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.players, player)
}

// ChainCount returns the number of registered chains.
func (a *ComboChainArbiter) ChainCount() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.chains)
}

// Stats reports chain, buffer and transition counters.
func (a *ComboChainArbiter) Stats() ComboStats {
	a.mu.RLock()
	defer a.mu.RUnlock()

	stats := ComboStats{
		Chains:      len(a.chains),
		Transitions: a.transitions,
		Rejected:    a.rejected,
	}
	for _, state := range a.players {
		if state.active {
			stats.Active++
		}
		stats.Buffered += len(state.buffer)
		stats.Misses += state.misses
	}
	return stats
}

// Snapshot exports chain definitions and per-player progress.
func (a *ComboChainArbiter) Snapshot() ([]byte, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	doc := snapshotDocument{
		Version:     snapshotVersion,
		Config:      a.cfg,
		Chains:      make([]ChainSpec, 0, len(a.chainOrder)),
		Transitions: a.transitions,
		Rejected:    a.rejected,
	}
	for _, chainID := range a.chainOrder {
		chain := a.chains[chainID]
		if chain != nil {
			doc.Chains = append(doc.Chains, cloneChainSpec(chain.spec))
		}
	}

	playerNames := make([]string, 0, len(a.players))
	for player := range a.players {
		playerNames = append(playerNames, player)
	}
	sort.Strings(playerNames)
	doc.Players = make([]snapshotPlayer, 0, len(playerNames))
	for _, player := range playerNames {
		state := a.players[player]
		sp := snapshotPlayer{
			Player:         player,
			Active:         state.active,
			ChainID:        state.chainID,
			StepIndex:      state.stepIndex,
			StepStart:      state.stepStart,
			CancelFrom:     state.cancelFrom,
			StepEnd:        state.stepEnd,
			Misses:         state.misses,
			Transitions:    state.transitions,
			LastAdvance:    state.lastAdvance,
			LastPressFrame: state.lastPressFrame,
			HasPressFrame:  state.hasPressFrame,
			EndReason:      state.endReason,
		}
		for _, input := range state.buffer {
			sp.Buffer = append(sp.Buffer, snapshotInput{
				Frame:    input.frame,
				Sequence: input.sequence,
				MoveID:   input.moveID,
			})
		}
		for seq := range state.frameSequences {
			sp.FrameSequences = append(sp.FrameSequences, seq)
		}
		sort.Slice(sp.FrameSequences, func(i, j int) bool {
			return sp.FrameSequences[i] < sp.FrameSequences[j]
		})
		doc.Players = append(doc.Players, sp)
	}

	doc.Checksum = snapshotChecksum(doc)
	return json.Marshal(doc)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ComboChainArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil || doc.Version != snapshotVersion || doc.Checksum != snapshotChecksum(doc) {
		return ErrBadSnapshot
	}

	if doc.Config.BufferEntries <= 0 || doc.Config.MaxChains <= 0 || doc.Config.MaxSteps <= 0 {
		return ErrBadSnapshot
	}
	if doc.Transitions < 0 || doc.Rejected < 0 || len(doc.Chains) > doc.Config.MaxChains {
		return ErrBadSnapshot
	}

	next := &ComboChainArbiter{
		cfg:         doc.Config,
		chains:      make(map[string]*registeredChain, len(doc.Chains)),
		chainOrder:  make([]string, 0, len(doc.Chains)),
		players:     make(map[string]*playerState, len(doc.Players)),
		transitions: doc.Transitions,
		rejected:    doc.Rejected,
	}

	for _, spec := range doc.Chains {
		validated, err := validateChainSpec(spec, doc.Config.MaxSteps)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := next.chains[validated.ChainID]; exists {
			return ErrBadSnapshot
		}
		next.chains[validated.ChainID] = &registeredChain{spec: validated}
		next.chainOrder = append(next.chainOrder, validated.ChainID)
	}

	for _, sp := range doc.Players {
		if sp.Player == "" || sp.Misses < 0 || sp.Transitions < 0 {
			return ErrBadSnapshot
		}
		if _, exists := next.players[sp.Player]; exists {
			return ErrBadSnapshot
		}

		state := &playerState{
			active:         sp.Active,
			chainID:        sp.ChainID,
			stepIndex:      sp.StepIndex,
			stepStart:      sp.StepStart,
			cancelFrom:     sp.CancelFrom,
			stepEnd:        sp.StepEnd,
			misses:         sp.Misses,
			transitions:    sp.Transitions,
			lastAdvance:    sp.LastAdvance,
			lastPressFrame: sp.LastPressFrame,
			hasPressFrame:  sp.HasPressFrame,
			frameSequences: make(map[int64]struct{}),
			endReason:      sp.EndReason,
		}

		if sp.Active || sp.ChainID != "" {
			chain := next.chains[sp.ChainID]
			if chain == nil || sp.StepIndex < 0 || sp.StepIndex >= len(chain.spec.Steps) {
				return ErrBadSnapshot
			}
			step := chain.spec.Steps[sp.StepIndex]
			expectedCancel, ok := addFrame(sp.StepStart, step.CancelAt)
			if !ok || expectedCancel != sp.CancelFrom {
				return ErrBadSnapshot
			}
			stepDuration, ok := stepTotal(step)
			if !ok {
				return ErrBadSnapshot
			}
			expectedEnd, ok := addFrame(sp.StepStart, stepDuration)
			if !ok || expectedEnd != sp.StepEnd {
				return ErrBadSnapshot
			}
		} else if sp.ChainID == "" && sp.StepIndex != 0 {
			return ErrBadSnapshot
		}

		if len(sp.Buffer) > doc.Config.BufferEntries {
			return ErrBadSnapshot
		}
		if !sp.Active && len(sp.Buffer) != 0 {
			return ErrBadSnapshot
		}

		for _, input := range sp.Buffer {
			if sp.ChainID == "" {
				return ErrBadSnapshot
			}
			chain := next.chains[sp.ChainID]
			if chain == nil || !chainHasMove(chain.spec, input.MoveID) {
				return ErrBadSnapshot
			}
			state.buffer = append(state.buffer, bufferedInput{
				frame:    input.Frame,
				sequence: input.Sequence,
				moveID:   input.MoveID,
			})
		}
		// Sequence numbers are unique only within one frame, not across frames.
		seenSameFrame := make(map[int64]map[int64]struct{})
		for _, input := range state.buffer {
			seqs := seenSameFrame[input.frame]
			if seqs == nil {
				seqs = make(map[int64]struct{})
				seenSameFrame[input.frame] = seqs
			}
			if _, exists := seqs[input.sequence]; exists {
				return ErrBadSnapshot
			}
			seqs[input.sequence] = struct{}{}
		}

		if sp.HasPressFrame {
			if len(sp.FrameSequences) == 0 {
				return ErrBadSnapshot
			}
			for _, seq := range sp.FrameSequences {
				if _, exists := state.frameSequences[seq]; exists {
					return ErrBadSnapshot
				}
				state.frameSequences[seq] = struct{}{}
			}
		} else if len(sp.FrameSequences) != 0 {
			return ErrBadSnapshot
		}

		next.players[sp.Player] = state
	}

	a.cfg = next.cfg
	a.chains = next.chains
	a.chainOrder = next.chainOrder
	a.players = next.players
	a.transitions = next.transitions
	a.rejected = next.rejected
	return nil
}

func (a *ComboChainArbiter) viewLocked(player string, state *playerState) ChainView {
	return ChainView{
		Player:      player,
		ChainID:     state.chainID,
		StepIndex:   state.stepIndex,
		StepStart:   state.stepStart,
		CancelFrom:  state.cancelFrom,
		StepEnd:     state.stepEnd,
		Buffered:    len(state.buffer),
		Misses:      state.misses,
		Transitions: state.transitions,
	}
}

func validateChainSpec(spec ChainSpec, maxSteps int) (ChainSpec, error) {
	if spec.ChainID == "" || len(spec.Steps) == 0 || len(spec.Steps) > maxSteps {
		return ChainSpec{}, ErrInvalidChain
	}

	copied := cloneChainSpec(spec)
	for i := range copied.Steps {
		step := &copied.Steps[i]
		if step.Startup < 0 || step.Active < 0 || step.Recovery < 0 {
			return ChainSpec{}, ErrInvalidChain
		}
		total, ok := stepTotal(*step)
		if !ok || total <= 0 || step.CancelAt < 0 || step.CancelAt >= total {
			return ChainSpec{}, ErrInvalidChain
		}
		for _, nextID := range step.Next {
			found := false
			for j := i + 1; j < len(copied.Steps); j++ {
				if copied.Steps[j].MoveID == nextID {
					found = true
					break
				}
			}
			if !found {
				return ChainSpec{}, ErrInvalidChain
			}
		}
	}
	return copied, nil
}

func cloneChainSpec(spec ChainSpec) ChainSpec {
	copied := spec
	copied.Steps = make([]StepSpec, len(spec.Steps))
	for i, step := range spec.Steps {
		copied.Steps[i] = step
		if step.Next != nil {
			copied.Steps[i].Next = append([]string(nil), step.Next...)
		}
	}
	return copied
}

func stepTotal(step StepSpec) (int64, bool) {
	if step.Startup > maxInt64-step.Active {
		return 0, false
	}
	partial := step.Startup + step.Active
	if partial > maxInt64-step.Recovery {
		return 0, false
	}
	return partial + step.Recovery, true
}

func addFrame(frame, delta int64) (int64, bool) {
	if frame > maxInt64-delta {
		return 0, false
	}
	return frame + delta, true
}

func chainHasMove(spec ChainSpec, moveID string) bool {
	for _, step := range spec.Steps {
		if step.MoveID == moveID {
			return true
		}
	}
	return false
}

func chainNextIndex(spec ChainSpec, current int, moveID string) (int, bool) {
	if current < 0 || current >= len(spec.Steps) {
		return 0, false
	}
	allowed := false
	for _, nextID := range spec.Steps[current].Next {
		if nextID == moveID {
			allowed = true
			break
		}
	}
	if !allowed {
		return 0, false
	}
	for j := current + 1; j < len(spec.Steps); j++ {
		if spec.Steps[j].MoveID == moveID {
			return j, true
		}
	}
	return 0, false
}

func removeBufferAt(buffer []bufferedInput, index int) []bufferedInput {
	copy(buffer[index:], buffer[index+1:])
	return buffer[:len(buffer)-1]
}

func removeExpiredBefore(buffer []bufferedInput, frame int64) []bufferedInput {
	kept := 0
	for _, input := range buffer {
		if input.frame >= frame {
			buffer[kept] = input
			kept++
		}
	}
	return buffer[:kept]
}

type snapshotInput struct {
	Frame    int64  `json:"frame"`
	Sequence int64  `json:"sequence"`
	MoveID   string `json:"move_id"`
}

type snapshotPlayer struct {
	Player         string          `json:"player"`
	Active         bool            `json:"active"`
	ChainID        string          `json:"chain_id,omitempty"`
	StepIndex      int             `json:"step_index"`
	StepStart      int64           `json:"step_start"`
	CancelFrom     int64           `json:"cancel_from"`
	StepEnd        int64           `json:"step_end"`
	Buffer         []snapshotInput `json:"buffer,omitempty"`
	Misses         int             `json:"misses"`
	Transitions    int             `json:"transitions"`
	LastAdvance    int64           `json:"last_advance"`
	LastPressFrame int64           `json:"last_press_frame"`
	HasPressFrame  bool            `json:"has_press_frame"`
	FrameSequences []int64         `json:"frame_sequences,omitempty"`
	EndReason      string          `json:"end_reason,omitempty"`
}

type snapshotDocument struct {
	Version     int              `json:"version"`
	Config      ComboConfig      `json:"config"`
	Chains      []ChainSpec      `json:"chains"`
	Players     []snapshotPlayer `json:"players"`
	Transitions int              `json:"transitions"`
	Rejected    int              `json:"rejected"`
	Checksum    string           `json:"checksum"`
}

func snapshotChecksum(doc snapshotDocument) string {
	doc.Checksum = ""
	payload, err := json.Marshal(doc)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
