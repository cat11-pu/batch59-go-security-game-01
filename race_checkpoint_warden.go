package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	raceSnapshotFormat  = "race-checkpoint-warden/v1"
	raceSnapshotVersion = 1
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

type lapKey struct {
	playerID string
	trackID  string
}

type raceSnapshot struct {
	Format    string                 `json:"format"`
	Version   int                    `json:"version"`
	Tracks    map[string]TrackSpec   `json:"tracks"`
	Laps      map[string]LapState    `json:"laps"`
	BestLaps  []LapRecord            `json:"best_laps"`
	Histories map[string][]LapRecord `json:"histories"`
}

// RaceCheckpointWarden owns track definitions, active laps and best laps.
type RaceCheckpointWarden struct {
	cfg RaceConfig
	mu  sync.Mutex

	tracks  map[string]TrackSpec
	laps    map[string]LapState
	bests   map[lapKey]LapRecord
	history map[string][]LapRecord
}

// NewRaceCheckpointWarden builds an empty warden with the given limits.
func NewRaceCheckpointWarden(cfg RaceConfig) *RaceCheckpointWarden {
	return &RaceCheckpointWarden{
		cfg:     cfg,
		tracks:  make(map[string]TrackSpec),
		laps:    make(map[string]LapState),
		bests:   make(map[lapKey]LapRecord),
		history: make(map[string][]LapRecord),
	}
}

// Config returns the limits the warden was built with.
func (w *RaceCheckpointWarden) Config() RaceConfig {
	return w.cfg
}

func (w *RaceCheckpointWarden) configIsValid() bool {
	return w.cfg.MaxCheckpoints > 1 &&
		w.cfg.MaxTrackCount > 0 &&
		w.cfg.MinLapTicks > 0 &&
		w.cfg.MaxLapHistory > 0
}

// DefineTrack registers one track with an ordered checkpoint count.
func (w *RaceCheckpointWarden) DefineTrack(trackID string, checkpoints int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.configIsValid() {
		return ErrInvalidConfig
	}
	if trackID == "" {
		return ErrInvalidRequest
	}
	if checkpoints < 2 || checkpoints > w.cfg.MaxCheckpoints {
		return ErrInvalidRequest
	}
	if _, exists := w.tracks[trackID]; exists {
		return ErrTrackExists
	}
	if len(w.tracks) >= w.cfg.MaxTrackCount {
		return ErrTrackQuota
	}

	w.tracks[trackID] = TrackSpec{TrackID: trackID, Checkpoints: checkpoints}
	return nil
}

// Track returns one track definition.
func (w *RaceCheckpointWarden) Track(trackID string) (TrackSpec, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	spec, ok := w.tracks[trackID]
	return spec, ok
}

// TrackCount returns the number of defined tracks.
func (w *RaceCheckpointWarden) TrackCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	return len(w.tracks)
}

// StartLap opens a new lap for one player on one track at the given tick.
func (w *RaceCheckpointWarden) StartLap(playerID, trackID string, tick int64) (LapState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.configIsValid() {
		return LapState{}, ErrInvalidConfig
	}
	if playerID == "" {
		return LapState{}, ErrInvalidRequest
	}
	spec, ok := w.tracks[trackID]
	if !ok {
		return LapState{}, ErrTrackNotFound
	}
	if tick < 0 {
		return LapState{}, ErrInvalidRequest
	}
	if lap, exists := w.laps[playerID]; exists && lap.State == LapRunning {
		return LapState{}, ErrLapActive
	}

	lap := LapState{
		PlayerID:       playerID,
		TrackID:        trackID,
		State:          LapRunning,
		NextCheckpoint: 1,
		Checkpoints:    spec.Checkpoints,
		StartTick:      tick,
		LastTick:       tick,
	}
	w.laps[playerID] = lap
	return lap, nil
}

// CrossCheckpoint advances the active lap through the next checkpoint.
func (w *RaceCheckpointWarden) CrossCheckpoint(playerID string, checkpoint int, tick int64) (CrossResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.configIsValid() {
		return CrossResult{}, ErrInvalidConfig
	}
	lap, ok := w.laps[playerID]
	if !ok || lap.State != LapRunning {
		return CrossResult{}, ErrNoLap
	}
	if checkpoint < 1 || checkpoint > lap.Checkpoints {
		return CrossResult{}, ErrCheckpointRange
	}
	if checkpoint != lap.NextCheckpoint {
		lap.State = LapInvalid
		lap.InvalidReason = ReasonOutOfOrder
		w.laps[playerID] = lap
		return CrossResult{}, ErrCheckpointOutOfOrder
	}
	if tick <= lap.LastTick {
		lap.State = LapInvalid
		lap.InvalidReason = ReasonTickRegression
		w.laps[playerID] = lap
		return CrossResult{}, ErrTickRegression
	}

	lap.LastTick = tick
	lap.NextCheckpoint = checkpoint + 1
	w.laps[playerID] = lap
	return CrossResult{
		PlayerID:       playerID,
		Checkpoint:     checkpoint,
		NextCheckpoint: lap.NextCheckpoint,
		Crossed:        checkpoint,
		State:          lap.State,
	}, nil
}

// FinishLap settles the active lap and updates the player's best lap.
func (w *RaceCheckpointWarden) FinishLap(playerID string, tick int64) (LapResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.configIsValid() {
		return LapResult{}, ErrInvalidConfig
	}
	lap, ok := w.laps[playerID]
	if !ok || lap.State != LapRunning {
		return LapResult{}, ErrNoLap
	}

	result := LapResult{
		PlayerID:      playerID,
		TrackID:       lap.TrackID,
		DurationTicks: tick - lap.StartTick,
	}
	if lap.NextCheckpoint <= lap.Checkpoints {
		lap.State = LapInvalid
		lap.InvalidReason = ReasonIncomplete
		w.laps[playerID] = lap
		result.State = lap.State
		result.Reason = lap.InvalidReason
		return result, ErrLapIncomplete
	}
	if tick <= lap.LastTick {
		lap.State = LapInvalid
		lap.InvalidReason = ReasonTickRegression
		w.laps[playerID] = lap
		result.State = lap.State
		result.Reason = lap.InvalidReason
		return result, ErrTickRegression
	}
	if result.DurationTicks < w.cfg.MinLapTicks {
		lap.State = LapInvalid
		lap.InvalidReason = ReasonTooShort
		w.laps[playerID] = lap
		result.State = lap.State
		result.Reason = lap.InvalidReason
		return result, ErrLapTooShort
	}

	record := LapRecord{
		PlayerID:      playerID,
		TrackID:       lap.TrackID,
		DurationTicks: result.DurationTicks,
		FinishTick:    tick,
	}
	key := lapKey{playerID: playerID, trackID: lap.TrackID}
	if best, exists := w.bests[key]; !exists || record.DurationTicks < best.DurationTicks {
		w.bests[key] = record
		result.Best = true
	}

	history := append(w.history[playerID], record)
	if len(history) > w.cfg.MaxLapHistory {
		history = history[len(history)-w.cfg.MaxLapHistory:]
	}
	w.history[playerID] = history

	lap.State = LapCompleted
	lap.LastTick = tick
	lap.InvalidReason = ReasonNone
	w.laps[playerID] = lap
	result.State = lap.State
	return result, nil
}

// AbandonLap invalidates the active lap without updating any best lap.
func (w *RaceCheckpointWarden) AbandonLap(playerID string) (LapState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.configIsValid() {
		return LapState{}, ErrInvalidConfig
	}
	lap, ok := w.laps[playerID]
	if !ok || lap.State != LapRunning {
		return LapState{}, ErrNoLap
	}
	lap.State = LapInvalid
	lap.InvalidReason = ReasonAbandoned
	w.laps[playerID] = lap
	return lap, nil
}

// LapStatus returns the current or last lap of one player.
func (w *RaceCheckpointWarden) LapStatus(playerID string) (LapState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	lap, ok := w.laps[playerID]
	return lap, ok
}

// BestLap returns one player's best completed lap on one track.
func (w *RaceCheckpointWarden) BestLap(playerID, trackID string) (LapRecord, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.bests[lapKey{playerID: playerID, trackID: trackID}]
	return record, ok
}

// Leaderboard returns the best lap per player on one track in race order.
func (w *RaceCheckpointWarden) Leaderboard(trackID string) []LapRecord {
	w.mu.Lock()
	defer w.mu.Unlock()

	records := make([]LapRecord, 0)
	for key, record := range w.bests {
		if key.trackID == trackID {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].DurationTicks != records[j].DurationTicks {
			return records[i].DurationTicks < records[j].DurationTicks
		}
		if records[i].FinishTick != records[j].FinishTick {
			return records[i].FinishTick < records[j].FinishTick
		}
		return records[i].PlayerID < records[j].PlayerID
	})
	return records
}

// PlayerCount returns the number of players with any lap state.
func (w *RaceCheckpointWarden) PlayerCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	return len(w.laps)
}

// Snapshot exports tracks, active laps, best laps and lap history.
func (w *RaceCheckpointWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.configIsValid() {
		return nil, ErrInvalidConfig
	}
	bestLaps := make([]LapRecord, 0, len(w.bests))
	for _, record := range w.bests {
		bestLaps = append(bestLaps, record)
	}
	sort.Slice(bestLaps, func(i, j int) bool {
		if bestLaps[i].PlayerID != bestLaps[j].PlayerID {
			return bestLaps[i].PlayerID < bestLaps[j].PlayerID
		}
		return bestLaps[i].TrackID < bestLaps[j].TrackID
	})

	snapshot := raceSnapshot{
		Format:    raceSnapshotFormat,
		Version:   raceSnapshotVersion,
		Tracks:    w.tracks,
		Laps:      w.laps,
		BestLaps:  bestLaps,
		Histories: w.history,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole warden state from a snapshot.
func (w *RaceCheckpointWarden) Restore(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if !w.configIsValid() {
		return ErrInvalidConfig
	}

	var snapshot raceSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != raceSnapshotFormat || snapshot.Version != raceSnapshotVersion {
		return ErrBadSnapshot
	}

	tracks, err := w.restoreTracks(snapshot.Tracks)
	if err != nil {
		return err
	}
	laps, err := w.restoreLaps(snapshot.Laps, tracks)
	if err != nil {
		return err
	}
	bests, histories, err := w.restoreRecords(snapshot, tracks)
	if err != nil {
		return err
	}

	w.tracks = tracks
	w.laps = laps
	w.bests = bests
	w.history = histories
	return nil
}

func (w *RaceCheckpointWarden) restoreTracks(saved map[string]TrackSpec) (map[string]TrackSpec, error) {
	if len(saved) > w.cfg.MaxTrackCount {
		return nil, ErrBadSnapshot
	}
	tracks := make(map[string]TrackSpec, len(saved))
	for trackID, spec := range saved {
		if trackID == "" || spec.TrackID != trackID {
			return nil, ErrBadSnapshot
		}
		if spec.Checkpoints < 2 || spec.Checkpoints > w.cfg.MaxCheckpoints {
			return nil, ErrBadSnapshot
		}
		tracks[trackID] = spec
	}
	return tracks, nil
}

func (w *RaceCheckpointWarden) restoreLaps(saved map[string]LapState, tracks map[string]TrackSpec) (map[string]LapState, error) {
	laps := make(map[string]LapState, len(saved))
	for playerID, lap := range saved {
		if playerID == "" || lap.PlayerID != playerID {
			return nil, ErrBadSnapshot
		}
		spec, ok := tracks[lap.TrackID]
		if !ok || lap.Checkpoints != spec.Checkpoints {
			return nil, ErrBadSnapshot
		}
		if !validLapState(lap, spec, w.cfg.MinLapTicks) {
			return nil, ErrBadSnapshot
		}
		laps[playerID] = lap
	}
	return laps, nil
}

func (w *RaceCheckpointWarden) restoreRecords(snapshot raceSnapshot, tracks map[string]TrackSpec) (map[lapKey]LapRecord, map[string][]LapRecord, error) {
	bests := make(map[lapKey]LapRecord, len(snapshot.BestLaps))
	for _, record := range snapshot.BestLaps {
		if !validLapRecord(record, record.PlayerID, tracks, w.cfg.MinLapTicks) {
			return nil, nil, ErrBadSnapshot
		}
		key := lapKey{playerID: record.PlayerID, trackID: record.TrackID}
		if _, exists := bests[key]; exists {
			return nil, nil, ErrBadSnapshot
		}
		bests[key] = record
	}

	histories := make(map[string][]LapRecord, len(snapshot.Histories))
	for playerID, records := range snapshot.Histories {
		if playerID == "" || len(records) > w.cfg.MaxLapHistory {
			return nil, nil, ErrBadSnapshot
		}
		copied := make([]LapRecord, len(records))
		for i, record := range records {
			if !validLapRecord(record, playerID, tracks, w.cfg.MinLapTicks) {
				return nil, nil, ErrBadSnapshot
			}
			key := lapKey{playerID: record.PlayerID, trackID: record.TrackID}
			if best, ok := bests[key]; ok && record.DurationTicks < best.DurationTicks {
				return nil, nil, ErrBadSnapshot
			}
			copied[i] = record
		}
		histories[playerID] = copied
	}

	return bests, histories, nil
}

func validLapState(lap LapState, spec TrackSpec, minLapTicks int64) bool {
	if lap.StartTick < 0 || lap.LastTick < lap.StartTick {
		return false
	}
	if lap.NextCheckpoint < 1 || lap.NextCheckpoint > spec.Checkpoints+1 {
		return false
	}

	switch lap.State {
	case LapRunning:
		return lap.InvalidReason == ReasonNone
	case LapCompleted:
		if lap.NextCheckpoint != spec.Checkpoints+1 || lap.InvalidReason != ReasonNone {
			return false
		}
		return lap.LastTick-lap.StartTick >= minLapTicks
	case LapInvalid:
		switch lap.InvalidReason {
		case ReasonOutOfOrder, ReasonTickRegression, ReasonAbandoned:
			return true
		case ReasonIncomplete:
			return lap.NextCheckpoint <= spec.Checkpoints
		case ReasonTooShort:
			return lap.NextCheckpoint == spec.Checkpoints+1
		default:
			return false
		}
	default:
		return false
	}
}

func validLapRecord(record LapRecord, playerID string, tracks map[string]TrackSpec, minLapTicks int64) bool {
	if playerID == "" || record.PlayerID != playerID || record.TrackID == "" {
		return false
	}
	if _, ok := tracks[record.TrackID]; !ok {
		return false
	}
	if record.DurationTicks < minLapTicks || record.FinishTick < 0 {
		return false
	}
	return record.FinishTick >= record.DurationTicks
}
