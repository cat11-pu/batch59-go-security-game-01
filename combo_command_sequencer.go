package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the combo command sequencer.
var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrInvalidCombo    = errors.New("invalid combo definition")
	ErrComboExists     = errors.New("combo already registered")
	ErrComboLimit      = errors.New("combo limit reached")
	ErrFrameRegression = errors.New("frame regression")
	ErrStaleInput      = errors.New("stale input frame")
	ErrNotReady        = errors.New("combo not ready")
	ErrBadRequest      = errors.New("invalid consume request")
	ErrConsumeBudget   = errors.New("consume record budget exhausted")
	ErrBadSnapshot     = errors.New("malformed sequencer snapshot")
)

// SequencerConfig carries the hard limits of the sequencer.
type SequencerConfig struct {
	MaxCombos          int
	MaxTokensPerPlayer int
	MaxGapFrames       uint64
	ConsumeLogLimit    int
}

// ComboDef defines one command sequence and its per-step frame gap.
type ComboDef struct {
	ComboID string
	Tokens  []string
	MaxGap  uint64
}

// ComboMatch is the ready result for one player at a frame boundary.
type ComboMatch struct {
	PlayerID       string
	ComboID        string
	TokenFrames    []uint64
	TokenSeqs      []uint64
	EvaluatedFrame uint64
}

// ConsumeResult is the outcome of one consume request.
type ConsumeResult struct {
	RequestID   string
	PlayerID    string
	ComboID     string
	TokenFrames []uint64
	ConsumedAt  uint64
	Duplicate   bool
}

// SequencerStats is a read-only summary of the sequencer state.
type SequencerStats struct {
	Combos         int
	Players        int
	BufferedTokens int
	Consumed       int
}

// bufferedToken is one recorded input token for a player.
type bufferedToken struct {
	Frame uint64 `json:"frame"`
	Seq   uint64 `json:"seq"`
	Value string `json:"value"`
}

// playerState holds one player's bounded token buffer and ready combo.
type playerState struct {
	Tokens []bufferedToken `json:"tokens"`
	Ready  *ComboMatch     `json:"ready,omitempty"`
}

// sequencerSnapshot is the serialized form of the whole sequencer state.
type sequencerSnapshot struct {
	Frame      uint64                   `json:"frame"`
	WriteSeq   uint64                   `json:"writeSeq"`
	Combos     map[string]ComboDef      `json:"combos"`
	Players    map[string]*playerState  `json:"players"`
	ConsumeLog map[string]ConsumeResult `json:"consumeLog"`
}

// ComboCommandSequencer owns combo definitions and per-player input tokens.
type ComboCommandSequencer struct {
	cfg        SequencerConfig
	mu         sync.Mutex
	frame      uint64
	writeSeq   uint64
	combos     map[string]ComboDef
	players    map[string]*playerState
	consumeLog map[string]ConsumeResult
}

// NewComboCommandSequencer builds an empty sequencer with the given limits.
func NewComboCommandSequencer(cfg SequencerConfig) *ComboCommandSequencer {
	return &ComboCommandSequencer{
		cfg:        cfg,
		combos:     make(map[string]ComboDef),
		players:    make(map[string]*playerState),
		consumeLog: make(map[string]ConsumeResult),
	}
}

// Config returns the limits the sequencer was built with.
func (s *ComboCommandSequencer) Config() SequencerConfig {
	return s.cfg
}

// RegisterCombo adds one combo definition.
func (s *ComboCommandSequencer) RegisterCombo(def ComboDef) error {
	if def.ComboID == "" || len(def.Tokens) < 2 || def.MaxGap == 0 || def.MaxGap > s.cfg.MaxGapFrames {
		return ErrInvalidCombo
	}
	for _, tok := range def.Tokens {
		if tok == "" {
			return ErrInvalidCombo
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.combos[def.ComboID]; ok {
		return ErrComboExists
	}
	if len(s.combos) >= s.cfg.MaxCombos {
		return ErrComboLimit
	}
	s.combos[def.ComboID] = ComboDef{
		ComboID: def.ComboID,
		Tokens:  append([]string(nil), def.Tokens...),
		MaxGap:  def.MaxGap,
	}
	return nil
}

// ComboCount returns the number of registered combos.
func (s *ComboCommandSequencer) ComboCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.combos)
}

// Submit records one input token for a player at an explicit frame.
func (s *ComboCommandSequencer) Submit(playerID string, frame uint64, token string) error {
	if playerID == "" || token == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if frame < s.frame {
		return ErrStaleInput
	}
	ps := s.players[playerID]
	if ps == nil {
		ps = &playerState{}
		s.players[playerID] = ps
	}
	entry := bufferedToken{Frame: frame, Seq: s.writeSeq, Value: token}
	s.writeSeq++
	idx := sort.Search(len(ps.Tokens), func(i int) bool {
		return ps.Tokens[i].Frame > entry.Frame ||
			(ps.Tokens[i].Frame == entry.Frame && ps.Tokens[i].Seq > entry.Seq)
	})
	ps.Tokens = append(ps.Tokens, bufferedToken{})
	copy(ps.Tokens[idx+1:], ps.Tokens[idx:])
	ps.Tokens[idx] = entry
	for len(ps.Tokens) > s.cfg.MaxTokensPerPlayer {
		ps.Tokens = ps.Tokens[1:]
	}
	if len(ps.Tokens) == 0 && ps.Ready == nil {
		delete(s.players, playerID)
	}
	return nil
}

// AdvanceTo moves the logical frame forward and evaluates frame boundaries.
func (s *ComboCommandSequencer) AdvanceTo(frame uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if frame < s.frame {
		return ErrFrameRegression
	}
	if frame == s.frame {
		return nil
	}
	s.frame = frame
	for playerID, ps := range s.players {
		s.evaluateLocked(playerID, ps)
	}
	return nil
}

// Frame returns the current logical frame.
func (s *ComboCommandSequencer) Frame() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frame
}

// Match returns the ready combo of one player, if any.
func (s *ComboCommandSequencer) Match(playerID string) (ComboMatch, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ps := s.players[playerID]
	if ps == nil || ps.Ready == nil {
		return ComboMatch{}, false
	}
	return cloneComboMatch(ps.Ready), true
}

// Consume settles the ready combo of one player under a request identifier.
func (s *ComboCommandSequencer) Consume(playerID, requestID string) (ConsumeResult, error) {
	if playerID == "" || requestID == "" {
		return ConsumeResult{}, ErrBadRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec, ok := s.consumeLog[requestID]; ok {
		dup := rec
		dup.TokenFrames = append([]uint64(nil), rec.TokenFrames...)
		dup.Duplicate = true
		return dup, nil
	}
	ps := s.players[playerID]
	if ps == nil || ps.Ready == nil {
		return ConsumeResult{}, ErrNotReady
	}
	if len(s.consumeLog) >= s.cfg.ConsumeLogLimit {
		return ConsumeResult{}, ErrConsumeBudget
	}
	ready := ps.Ready
	consumed := make(map[uint64]struct{}, len(ready.TokenSeqs))
	for _, seq := range ready.TokenSeqs {
		consumed[seq] = struct{}{}
	}
	kept := ps.Tokens[:0]
	for _, tok := range ps.Tokens {
		if _, drop := consumed[tok.Seq]; !drop {
			kept = append(kept, tok)
		}
	}
	ps.Tokens = kept
	ps.Ready = nil
	result := ConsumeResult{
		RequestID:   requestID,
		PlayerID:    playerID,
		ComboID:     ready.ComboID,
		TokenFrames: append([]uint64(nil), ready.TokenFrames...),
		ConsumedAt:  s.frame,
	}
	s.consumeLog[requestID] = result
	if len(ps.Tokens) == 0 {
		delete(s.players, playerID)
	}
	out := result
	out.TokenFrames = append([]uint64(nil), result.TokenFrames...)
	return out, nil
}

// ResetPlayer clears one player's buffered tokens and ready combo.
func (s *ComboCommandSequencer) ResetPlayer(playerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.players, playerID)
}

// Snapshot exports the whole sequencer state.
func (s *ComboCommandSequencer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := sequencerSnapshot{
		Frame:      s.frame,
		WriteSeq:   s.writeSeq,
		Combos:     s.combos,
		Players:    s.players,
		ConsumeLog: s.consumeLog,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole sequencer state from a snapshot.
func (s *ComboCommandSequencer) Restore(data []byte) error {
	var state sequencerSnapshot
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Combos == nil {
		state.Combos = make(map[string]ComboDef)
	}
	if state.Players == nil {
		state.Players = make(map[string]*playerState)
	}
	if state.ConsumeLog == nil {
		state.ConsumeLog = make(map[string]ConsumeResult)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frame = state.Frame
	s.writeSeq = state.WriteSeq
	s.combos = state.Combos
	s.players = state.Players
	s.consumeLog = state.ConsumeLog
	return nil
}

// Stats returns the current counters of the sequencer.
func (s *ComboCommandSequencer) Stats() SequencerStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := SequencerStats{
		Combos:   len(s.combos),
		Players:  len(s.players),
		Consumed: len(s.consumeLog),
	}
	for _, ps := range s.players {
		stats.BufferedTokens += len(ps.Tokens)
	}
	return stats
}

// evaluateLocked recomputes the ready combo of one player at the current frame.
func (s *ComboCommandSequencer) evaluateLocked(playerID string, ps *playerState) {
	arrived := make([]bufferedToken, 0, len(ps.Tokens))
	for _, tok := range ps.Tokens {
		if tok.Frame <= s.frame {
			arrived = append(arrived, tok)
		}
	}
	ids := make([]string, 0, len(s.combos))
	for id := range s.combos {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var best *ComboMatch
	bestLen := 0
	for _, id := range ids {
		def := s.combos[id]
		n := len(def.Tokens)
		if n > len(arrived) || n <= bestLen {
			continue
		}
		tail := arrived[len(arrived)-n:]
		ok := true
		for i := 0; i < n; i++ {
			if tail[i].Value != def.Tokens[i] {
				ok = false
				break
			}
			if i > 0 && tail[i].Frame-tail[i-1].Frame > def.MaxGap {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		frames := make([]uint64, n)
		seqs := make([]uint64, n)
		for i, tok := range tail {
			frames[i] = tok.Frame
			seqs[i] = tok.Seq
		}
		best = &ComboMatch{
			PlayerID:       playerID,
			ComboID:        id,
			TokenFrames:    frames,
			TokenSeqs:      seqs,
			EvaluatedFrame: s.frame,
		}
		bestLen = n
	}
	ps.Ready = best
}

// cloneComboMatch deep-copies a ready result so callers cannot mutate state.
func cloneComboMatch(m *ComboMatch) ComboMatch {
	out := *m
	out.TokenFrames = append([]uint64(nil), m.TokenFrames...)
	out.TokenSeqs = append([]uint64(nil), m.TokenSeqs...)
	return out
}
