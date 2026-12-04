package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the race checkpoint warden.
var (
	ErrInvalidRequest       = errors.New("invalid race request")
	ErrInvalidConfig        = errors.New("invalid race config")
	ErrTrackExists          = errors.New("track already defined")
	ErrTrackNotFound        = errors.New("track not found")
	ErrTrackQuota           = errors.New("track quota exceeded")
	ErrNoLap                = errors.New("no active lap")
	ErrLapActive            = errors.New("lap already active")
	ErrCheckpointRange      = errors.New("checkpoint out of range")
	ErrCheckpointOutOfOrder = errors.New("checkpoint out of order")
	ErrTickRegression       = errors.New("tick did not advance")
	ErrLapIncomplete        = errors.New("lap incomplete")
	ErrLapTooShort          = errors.New("lap shorter than the minimum")
	ErrBadSnapshot          = errors.New("malformed race snapshot")
)

// Lap states.
const (
	LapRunning   = "running"
	LapCompleted = "completed"
	LapInvalid   = "invalid"
)

// Invalid reasons.
const (
	ReasonNone           = ""
	ReasonOutOfOrder     = "out-of-order"
	ReasonTickRegression = "tick-regression"
	ReasonIncomplete     = "incomplete"
	ReasonTooShort       = "too-short"
	ReasonAbandoned      = "abandoned"
)

// RaceConfig carries the checkpoint cap, track cap, lap floor and history cap.
type RaceConfig struct {
	MaxCheckpoints int
	MaxTrackCount  int
	MinLapTicks    int64
	MaxLapHistory  int
}

// TrackSpec is one defined track.
type TrackSpec struct {
	TrackID     string
	Checkpoints int
}

// LapState is the state of the current or last lap of one player.
type LapState struct {
	PlayerID       string
	TrackID        string
	State          string
	NextCheckpoint int
	Checkpoints    int
	StartTick      int64
	LastTick       int64
	InvalidReason  string
}

// CrossResult is the receipt of one checkpoint crossing.
type CrossResult struct {
	PlayerID       string
	Checkpoint     int
	NextCheckpoint int
	Crossed        int
	State          string
}

// LapResult is the settlement of one finish attempt.
type LapResult struct {
	PlayerID      string
	TrackID       string
	State         string
	DurationTicks int64
	Best          bool
	Reason        string
}

// LapRecord is one completed lap kept for best and leaderboard queries.
type LapRecord struct {
	PlayerID      string
	TrackID       string
	DurationTicks int64
	FinishTick    int64
}

// RaceCheckpointWarden owns track definitions, active laps and best laps.
type RaceCheckpointWarden struct {
	cfg RaceConfig
	mu  sync.Mutex
}

// NewRaceCheckpointWarden builds an empty warden with the given limits.
func NewRaceCheckpointWarden(cfg RaceConfig) *RaceCheckpointWarden {
	return &RaceCheckpointWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *RaceCheckpointWarden) Config() RaceConfig {
	return w.cfg
}

// DefineTrack registers one track with an ordered checkpoint count.
func (w *RaceCheckpointWarden) DefineTrack(trackID string, checkpoints int) error {
	return errNotImplemented
}

// Track returns one track definition.
func (w *RaceCheckpointWarden) Track(trackID string) (TrackSpec, bool) {
	return TrackSpec{}, false
}

// TrackCount returns the number of defined tracks.
func (w *RaceCheckpointWarden) TrackCount() int {
	return 0
}

// StartLap opens a new lap for one player on one track at the given tick.
func (w *RaceCheckpointWarden) StartLap(playerID, trackID string, tick int64) (LapState, error) {
	return LapState{}, errNotImplemented
}

// CrossCheckpoint advances the active lap through the next checkpoint.
func (w *RaceCheckpointWarden) CrossCheckpoint(playerID string, checkpoint int, tick int64) (CrossResult, error) {
	return CrossResult{}, errNotImplemented
}

// FinishLap settles the active lap and updates the player's best lap.
func (w *RaceCheckpointWarden) FinishLap(playerID string, tick int64) (LapResult, error) {
	return LapResult{}, errNotImplemented
}

// AbandonLap invalidates the active lap without updating any best lap.
func (w *RaceCheckpointWarden) AbandonLap(playerID string) (LapState, error) {
	return LapState{}, errNotImplemented
}

// LapStatus returns the current or last lap of one player.
func (w *RaceCheckpointWarden) LapStatus(playerID string) (LapState, bool) {
	return LapState{}, false
}

// BestLap returns one player's best completed lap on one track.
func (w *RaceCheckpointWarden) BestLap(playerID, trackID string) (LapRecord, bool) {
	return LapRecord{}, false
}

// Leaderboard returns the best lap per player on one track in race order.
func (w *RaceCheckpointWarden) Leaderboard(trackID string) []LapRecord {
	return nil
}

// PlayerCount returns the number of players with any lap state.
func (w *RaceCheckpointWarden) PlayerCount() int {
	return 0
}

// Snapshot exports tracks, active laps, best laps and lap history.
func (w *RaceCheckpointWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *RaceCheckpointWarden) Restore(data []byte) error {
	return errNotImplemented
}
