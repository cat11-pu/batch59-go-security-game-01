package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the bracket progression ledger.
var (
	ErrInvalidRequest  = errors.New("invalid bracket request")
	ErrInvalidConfig   = errors.New("invalid bracket config")
	ErrBracketExists   = errors.New("bracket already exists")
	ErrBracketNotFound = errors.New("bracket not found")
	ErrBracketQuota    = errors.New("bracket quota exceeded")
	ErrMatchNotFound   = errors.New("match not found")
	ErrMatchNotReady   = errors.New("match not ready")
	ErrMatchClosed     = errors.New("match already completed")
	ErrInvalidWinner   = errors.New("winner is not a participant")
	ErrInvalidScore    = errors.New("invalid series score")
	ErrEntrantNotFound = errors.New("entrant not found")
	ErrBadSnapshot     = errors.New("malformed bracket snapshot")
)

// Match states.
const (
	MatchPending   = "pending"
	MatchReady     = "ready"
	MatchCompleted = "completed"
)

// BracketConfig carries the entrant cap, bracket cap and series length.
type BracketConfig struct {
	MaxEntrants  int
	MaxBrackets  int
	SeriesLength int
}

// BracketState is the summary of one bracket.
type BracketState struct {
	BracketID string
	Entrants  []string
	Rounds    int
	Champion  string
	Completed int
	Total     int
}

// MatchState is the state of one bracket match.
type MatchState struct {
	BracketID  string
	MatchID    string
	Round      int
	Slot       int
	EntrantA   string
	EntrantB   string
	State      string
	Winner     string
	WinsA      int
	WinsB      int
	NeededWins int
	Walkover   bool
}

// MatchResult is the receipt of one reported or forfeited match.
type MatchResult struct {
	BracketID string
	MatchID   string
	Winner    string
	WinsA     int
	WinsB     int
	Walkover  bool
}

// EntrantRecord is one entrant's standing in a bracket.
type EntrantRecord struct {
	EntrantID  string
	Seed       int
	Wins       int
	Losses     int
	Eliminated bool
}

// BracketProgressionLedger owns brackets, matches and advancement state.
type BracketProgressionLedger struct {
	cfg BracketConfig
	mu  sync.Mutex
}

// NewBracketProgressionLedger builds an empty ledger with the given limits.
func NewBracketProgressionLedger(cfg BracketConfig) *BracketProgressionLedger {
	return &BracketProgressionLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *BracketProgressionLedger) Config() BracketConfig {
	return l.cfg
}

// CreateBracket builds one fixed single-elimination bracket from entrants.
func (l *BracketProgressionLedger) CreateBracket(bracketID string, entrants []string) (BracketState, error) {
	return BracketState{}, errNotImplemented
}

// Bracket returns the summary of one bracket.
func (l *BracketProgressionLedger) Bracket(bracketID string) (BracketState, bool) {
	return BracketState{}, false
}

// Match returns one match by identifier.
func (l *BracketProgressionLedger) Match(bracketID, matchID string) (MatchState, bool) {
	return MatchState{}, false
}

// Matches returns every match in round then slot order.
func (l *BracketProgressionLedger) Matches(bracketID string) []MatchState {
	return nil
}

// ReportResult records one completed series and advances its winner.
func (l *BracketProgressionLedger) ReportResult(bracketID, matchID, winner string, winsA, winsB int) (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// Forfeit records a walkover and advances the opponent.
func (l *BracketProgressionLedger) Forfeit(bracketID, matchID, entrantID string) (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// NextMatch returns the next unfinished match of one entrant.
func (l *BracketProgressionLedger) NextMatch(bracketID, entrantID string) (MatchState, bool) {
	return MatchState{}, false
}

// Standings returns every entrant ordered by record and seed.
func (l *BracketProgressionLedger) Standings(bracketID string) []EntrantRecord {
	return nil
}

// Champion returns the bracket champion once the final is complete.
func (l *BracketProgressionLedger) Champion(bracketID string) (string, bool) {
	return "", false
}

// BracketCount returns the number of brackets in the ledger.
func (l *BracketProgressionLedger) BracketCount() int {
	return 0
}

// Snapshot exports every bracket, match and advancement state.
func (l *BracketProgressionLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *BracketProgressionLedger) Restore(data []byte) error {
	return errNotImplemented
}
