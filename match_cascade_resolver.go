package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while resolving a swap and its cascades.
var (
	ErrInvalidConfig   = errors.New("invalid resolver config")
	ErrInvalidBoard    = errors.New("invalid board")
	ErrInvalidSwap     = errors.New("invalid swap")
	ErrRefillExhausted = errors.New("refill sequence exhausted")
	ErrCascadeBudget   = errors.New("cascade budget exhausted")
	ErrMoveBudget      = errors.New("move budget exhausted")
	ErrBadSnapshot     = errors.New("malformed resolver snapshot")
)

// Result codes returned by ResolveSwap.
const (
	MoveOK      = "ok"
	MoveNoMatch = "no_match"
)

// agreedColorBlocks is the fixed palette of convention color blocks used by
// every board and refill sequence in this game.
var agreedColorBlocks = map[string]struct{}{
	"A": {},
	"B": {},
	"C": {},
	"D": {},
}

const (
	snapshotMagic   = "gsb/batch59-go-game-dev-10/match-cascade-resolver"
	snapshotVersion = 1

	memoOutcomeResult = "result"
	memoOutcomeError  = "error"

	memoErrRefill  = "ErrRefillExhausted"
	memoErrCascade = "ErrCascadeBudget"
)

// ResolverConfig carries the deterministic limits and scoring values.
type ResolverConfig struct {
	MaxCascades  int
	MaxMoves     int
	BaseScore    int
	CascadeBonus int
}

// SwapRequest identifies one adjacent swap submitted by a player.
type SwapRequest struct {
	RequestID string
	R1        int
	C1        int
	R2        int
	C2        int
}

// Cell is one cleared board position and the piece that occupied it.
type Cell struct {
	Row   int
	Col   int
	Piece string
}

// CascadeStep records one match round of a move.
type CascadeStep struct {
	Index   int
	Cleared []Cell
	Score   int
}

// MoveResult records the outcome of one swap request.
type MoveResult struct {
	RequestID string
	Code      string
	Steps     []CascadeStep
	Score     int
	Cascades  int
	Settled   bool
}

// memoEntry is the frozen first conclusion stored for a request identifier.
type memoEntry struct {
	result MoveResult
	err    error
}

// snapshotMemoEntry is the JSON-safe representation of a memoEntry.
type snapshotMemoEntry struct {
	Outcome string     `json:"outcome"`
	Result  MoveResult `json:"result,omitempty"`
	ErrCode string     `json:"err_code,omitempty"`
}

// snapshotPayload is the complete serializable resolver state.
type snapshotPayload struct {
	Magic     string                       `json:"magic"`
	Version   int                          `json:"version"`
	Board     [][]string                   `json:"board"`
	Refill    []string                     `json:"refill"`
	RefillPos int                          `json:"refill_pos"`
	Score     int                          `json:"score"`
	Moves     int                          `json:"moves"`
	Round     int                          `json:"round"`
	Memo      map[string]snapshotMemoEntry `json:"memo"`
}

// snapshotEnvelope wraps the payload with a checksum so byte corruption is
// detected before any state is replaced.
type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Data     json.RawMessage `json:"data"`
}

// MatchCascadeResolver owns the board, the refill sequence and the move memo.
type MatchCascadeResolver struct {
	cfg       ResolverConfig
	mu        sync.Mutex
	board     [][]string
	refill    []string
	refillPos int
	score     int
	moves     int
	round     int
	memo      map[string]memoEntry
}

// NewMatchCascadeResolver validates the config, board and refill sequence and
// builds a resolver. A board that already contains a run of three is rejected.
func NewMatchCascadeResolver(cfg ResolverConfig, board [][]string, refill []string) (*MatchCascadeResolver, error) {
	if cfg.MaxCascades <= 0 || cfg.MaxMoves <= 0 || cfg.BaseScore <= 0 || cfg.CascadeBonus <= 0 {
		return nil, ErrInvalidConfig
	}
	if len(board) == 0 || len(board[0]) == 0 {
		return nil, ErrInvalidBoard
	}
	width := len(board[0])
	clonedBoard := make([][]string, len(board))
	for rowIndex, row := range board {
		if len(row) != width {
			return nil, ErrInvalidBoard
		}
		clonedRow := append([]string(nil), row...)
		for _, piece := range clonedRow {
			if !isAgreedPiece(piece) {
				return nil, ErrInvalidBoard
			}
		}
		clonedBoard[rowIndex] = clonedRow
	}
	clonedRefill := append([]string(nil), refill...)
	for _, piece := range clonedRefill {
		if !isAgreedPiece(piece) {
			return nil, ErrInvalidBoard
		}
	}
	if len(findClearedCells(clonedBoard)) != 0 {
		return nil, ErrInvalidBoard
	}
	return &MatchCascadeResolver{
		cfg:    cfg,
		board:  clonedBoard,
		refill: clonedRefill,
		memo:   make(map[string]memoEntry),
	}, nil
}

// Config returns the limits and scoring values of the resolver.
func (r *MatchCascadeResolver) Config() ResolverConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Board returns a copy of the current board.
func (r *MatchCascadeResolver) Board() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneStringBoard(r.board)
}

// RefillsRemaining returns how many pieces are still available for refills.
func (r *MatchCascadeResolver) RefillsRemaining() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.refill) - r.refillPos
}

// Score returns the accumulated score of committed moves.
func (r *MatchCascadeResolver) Score() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.score
}

// Moves returns the number of committed moves in the current round.
func (r *MatchCascadeResolver) Moves() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.moves
}

// Round returns the current round number.
func (r *MatchCascadeResolver) Round() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.round
}

// AdvanceRound resets the move budget, increments the round and returns the
// new round number. Board, score and refill cursor are untouched.
func (r *MatchCascadeResolver) AdvanceRound() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.moves = 0
	r.round++
	return r.round
}

// ResolveSwap validates and resolves one adjacent swap and all its cascades.
// The whole chain is atomic: any failure rolls the state back to before the
// swap. A request identifier always returns its frozen first conclusion.
func (r *MatchCascadeResolver) ResolveSwap(req SwapRequest) (MoveResult, error) {
	if req.RequestID == "" {
		return MoveResult{}, ErrInvalidSwap
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if entry, ok := r.memo[req.RequestID]; ok {
		if entry.err != nil {
			return MoveResult{}, entry.err
		}
		return cloneMoveResult(entry.result), nil
	}

	if err := validateSwapRequest(r.board, req); err != nil {
		return MoveResult{}, err
	}

	if r.moves >= r.cfg.MaxMoves {
		return MoveResult{}, ErrMoveBudget
	}

	result, settledBoard, nextRefillPos, err := r.executeSwapLocked(req)
	if err != nil {
		// Freeze the rollback conclusion so replays and concurrent waiters
		// reuse exactly this failure. The committed state is unchanged.
		r.memo[req.RequestID] = memoEntry{err: err}
		return MoveResult{}, err
	}

	if result.Code == MoveNoMatch {
		// The trial swap was reverted on the working copy; the committed
		// board, score, move count and refill cursor stay untouched.
		r.memo[req.RequestID] = memoEntry{result: cloneMoveResult(result)}
		return cloneMoveResult(result), nil
	}

	r.board = settledBoard
	r.refillPos = nextRefillPos
	r.score += result.Score
	r.moves++

	r.memo[req.RequestID] = memoEntry{result: cloneMoveResult(result)}
	return cloneMoveResult(result), nil
}

// executeSwapLocked runs the swap trial and the complete cascade chain on a
// private working board. It only reads receiver state; the caller commits the
// returned board/cursor once the chain settles without error.
func (r *MatchCascadeResolver) executeSwapLocked(req SwapRequest) (MoveResult, [][]string, int, error) {
	working := cloneStringBoard(r.board)

	working[req.R1][req.C1], working[req.R2][req.C2] =
		working[req.R2][req.C2], working[req.R1][req.C1]

	steps := make([]CascadeStep, 0, 4)
	totalScore := 0
	refillPos := r.refillPos

	for layer := 0; layer < r.cfg.MaxCascades; layer++ {
		cleared := findClearedCells(working)
		if len(cleared) == 0 {
			break
		}

		perCellScore := r.cfg.BaseScore + layer*r.cfg.CascadeBonus
		stepScore := perCellScore * len(cleared)
		steps = append(steps, CascadeStep{
			Index:   layer,
			Cleared: cleared,
			Score:   stepScore,
		})
		totalScore += stepScore

		for _, cell := range cleared {
			working[cell.Row][cell.Col] = ""
		}

		nextPos, err := applyGravityAndRefill(working, r.refill, refillPos)
		if err != nil {
			return MoveResult{}, nil, refillPos, err
		}
		refillPos = nextPos
	}

	if len(steps) == 0 {
		// No run was created: discard the working board so the committed
		// board is the pre-swap board. No move budget is consumed.
		return MoveResult{
			RequestID: req.RequestID,
			Code:      MoveNoMatch,
			Settled:   true,
		}, nil, r.refillPos, nil
	}

	// The cap was exhausted while another wave still exists. The whole swap
	// must roll back instead of keeping an intermediate board.
	if remaining := findClearedCells(working); len(remaining) > 0 {
		return MoveResult{}, nil, refillPos, ErrCascadeBudget
	}

	return MoveResult{
		RequestID: req.RequestID,
		Code:      MoveOK,
		Steps:     steps,
		Score:     totalScore,
		Cascades:  len(steps),
		Settled:   true,
	}, working, refillPos, nil
}

// PossibleMoves returns every adjacent swap that creates at least one
// horizontal or vertical run of three. Each unordered pair is emitted once in
// canonical orientation (top/left cell first), sorted by the full request
// tuple. It never mutates resolver state.
func (r *MatchCascadeResolver) PossibleMoves() []SwapRequest {
	r.mu.Lock()
	defer r.mu.Unlock()

	board := cloneStringBoard(r.board)
	height := len(board)
	width := len(board[0])

	moves := make([]SwapRequest, 0)
	for row := 0; row < height; row++ {
		for col := 0; col < width; col++ {
			neighbors := [][2]int{{row, col + 1}, {row + 1, col}}
			for _, neighbor := range neighbors {
				nextRow, nextCol := neighbor[0], neighbor[1]
				if nextRow >= height || nextCol >= width {
					continue
				}
				if board[row][col] == "" || board[nextRow][nextCol] == "" {
					continue
				}
				trial := cloneStringBoard(board)
				trial[row][col], trial[nextRow][nextCol] =
					trial[nextRow][nextCol], trial[row][col]
				if len(findClearedCells(trial)) > 0 {
					moves = append(moves, SwapRequest{
						R1: row, C1: col, R2: nextRow, C2: nextCol,
					})
				}
			}
		}
	}

	sort.Slice(moves, func(i, j int) bool {
		first, second := moves[i], moves[j]
		if first.R1 != second.R1 {
			return first.R1 < second.R1
		}
		if first.C1 != second.C1 {
			return first.C1 < second.C1
		}
		if first.R2 != second.R2 {
			return first.R2 < second.R2
		}
		return first.C2 < second.C2
	})
	return moves
}

// Snapshot exports the board, refill sequence and consumed position, score,
// moves, round and every frozen request conclusion.
func (r *MatchCascadeResolver) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := snapshotPayload{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Board:     cloneStringBoard(r.board),
		Refill:    append([]string(nil), r.refill...),
		RefillPos: r.refillPos,
		Score:     r.score,
		Moves:     r.moves,
		Round:     r.round,
		Memo:      make(map[string]snapshotMemoEntry, len(r.memo)),
	}

	for id, entry := range r.memo {
		record := snapshotMemoEntry{}
		if entry.err != nil {
			record.Outcome = memoOutcomeError
			switch {
			case errors.Is(entry.err, ErrRefillExhausted):
				record.ErrCode = memoErrRefill
			case errors.Is(entry.err, ErrCascadeBudget):
				record.ErrCode = memoErrCascade
			default:
				record.ErrCode = "unknown"
			}
		} else {
			record.Outcome = memoOutcomeResult
			record.Result = cloneMoveResult(entry.result)
		}
		payload.Memo[id] = record
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	checksum := sha256.Sum256(payloadBytes)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(checksum[:]),
		Data:     payloadBytes,
	}
	return json.Marshal(envelope)
}

// Restore replaces the resolver state from a snapshot. Decoding and full
// validation happen before the receiver is touched, so a corrupt snapshot
// returns ErrBadSnapshot and leaves the current state usable.
func (r *MatchCascadeResolver) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || len(envelope.Data) == 0 {
		return ErrBadSnapshot
	}
	checksum := sha256.Sum256(envelope.Data)
	if hex.EncodeToString(checksum[:]) != envelope.Checksum {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return ErrBadSnapshot
	}

	memo := make(map[string]memoEntry, len(payload.Memo))
	for id, record := range payload.Memo {
		switch record.Outcome {
		case memoOutcomeResult:
			memo[id] = memoEntry{result: cloneMoveResult(record.Result)}
		case memoOutcomeError:
			var conclusionErr error
			switch record.ErrCode {
			case memoErrRefill:
				conclusionErr = ErrRefillExhausted
			case memoErrCascade:
				conclusionErr = ErrCascadeBudget
			default:
				return ErrBadSnapshot
			}
			memo[id] = memoEntry{err: conclusionErr}
		default:
			return ErrBadSnapshot
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.board = payload.Board
	r.refill = payload.Refill
	r.refillPos = payload.RefillPos
	r.score = payload.Score
	r.moves = payload.Moves
	r.round = payload.Round
	r.memo = memo
	return nil
}

func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if len(payload.Board) == 0 || len(payload.Board[0]) == 0 {
		return ErrBadSnapshot
	}
	width := len(payload.Board[0])
	for _, row := range payload.Board {
		if len(row) != width {
			return ErrBadSnapshot
		}
		for _, piece := range row {
			if !isAgreedPiece(piece) {
				return ErrBadSnapshot
			}
		}
	}
	for _, piece := range payload.Refill {
		if !isAgreedPiece(piece) {
			return ErrBadSnapshot
		}
	}
	if payload.RefillPos < 0 || payload.RefillPos > len(payload.Refill) {
		return ErrBadSnapshot
	}
	if payload.Score < 0 || payload.Moves < 0 || payload.Round < 0 {
		return ErrBadSnapshot
	}
	if payload.Memo == nil {
		return ErrBadSnapshot
	}
	return nil
}

func isAgreedPiece(piece string) bool {
	_, ok := agreedColorBlocks[piece]
	return ok
}

func cloneStringBoard(board [][]string) [][]string {
	if board == nil {
		return nil
	}
	cloned := make([][]string, len(board))
	for row := range board {
		cloned[row] = append([]string(nil), board[row]...)
	}
	return cloned
}

func cloneMoveResult(result MoveResult) MoveResult {
	cloned := result
	if result.Steps != nil {
		cloned.Steps = make([]CascadeStep, len(result.Steps))
		for i, step := range result.Steps {
			cloned.Steps[i] = step
			if step.Cleared != nil {
				cloned.Steps[i].Cleared = append([]Cell(nil), step.Cleared...)
			}
		}
	}
	return cloned
}

func validateSwapRequest(board [][]string, req SwapRequest) error {
	height := len(board)
	width := len(board[0])
	if req.R1 < 0 || req.R1 >= height || req.C1 < 0 || req.C1 >= width ||
		req.R2 < 0 || req.R2 >= height || req.C2 < 0 || req.C2 >= width {
		return ErrInvalidSwap
	}
	rowDistance := req.R1 - req.R2
	if rowDistance < 0 {
		rowDistance = -rowDistance
	}
	colDistance := req.C1 - req.C2
	if colDistance < 0 {
		colDistance = -colDistance
	}
	if rowDistance+colDistance != 1 {
		return ErrInvalidSwap
	}
	if board[req.R1][req.C1] == "" || board[req.R2][req.C2] == "" {
		return ErrInvalidSwap
	}
	return nil
}

// findClearedCells returns the union of every horizontal and vertical run of
// at least three equal pieces. Crossing cells are deduplicated and the result
// is ordered by row then column for deterministic step output.
func findClearedCells(board [][]string) []Cell {
	height := len(board)
	width := len(board[0])
	cleared := make(map[[2]int]string)

	for row := 0; row < height; row++ {
		col := 0
		for col < width {
			piece := board[row][col]
			if piece == "" {
				col++
				continue
			}
			start := col
			col++
			for col < width && board[row][col] == piece {
				col++
			}
			if col-start >= 3 {
				for current := start; current < col; current++ {
					cleared[[2]int{row, current}] = piece
				}
			}
		}
	}

	for col := 0; col < width; col++ {
		row := 0
		for row < height {
			piece := board[row][col]
			if piece == "" {
				row++
				continue
			}
			start := row
			row++
			for row < height && board[row][col] == piece {
				row++
			}
			if row-start >= 3 {
				for current := start; current < row; current++ {
					cleared[[2]int{current, col}] = piece
				}
			}
		}
	}

	if len(cleared) == 0 {
		return nil
	}

	coordinates := make([][2]int, 0, len(cleared))
	for coordinate := range cleared {
		coordinates = append(coordinates, coordinate)
	}
	sort.Slice(coordinates, func(i, j int) bool {
		if coordinates[i][0] != coordinates[j][0] {
			return coordinates[i][0] < coordinates[j][0]
		}
		return coordinates[i][1] < coordinates[j][1]
	})

	cells := make([]Cell, 0, len(coordinates))
	for _, coordinate := range coordinates {
		row, col := coordinate[0], coordinate[1]
		cells = append(cells, Cell{Row: row, Col: col, Piece: cleared[coordinate]})
	}
	return cells
}

// applyGravityAndRefill compacts surviving pieces down each column while
// preserving their relative order, then fills top vacancies in row-major
// order (top to bottom rows, left to right columns) from the refill head.
func applyGravityAndRefill(board [][]string, refill []string, refillPos int) (int, error) {
	height := len(board)
	width := len(board[0])

	for col := 0; col < width; col++ {
		kept := make([]string, 0, height)
		for row := 0; row < height; row++ {
			if board[row][col] != "" {
				kept = append(kept, board[row][col])
			}
		}
		for row := 0; row < height; row++ {
			board[row][col] = ""
		}
		firstOccupied := height - len(kept)
		for index, piece := range kept {
			board[firstOccupied+index][col] = piece
		}
	}

	for row := 0; row < height; row++ {
		for col := 0; col < width; col++ {
			if board[row][col] != "" {
				continue
			}
			if refillPos >= len(refill) {
				return refillPos, ErrRefillExhausted
			}
			board[row][col] = refill[refillPos]
			refillPos++
		}
	}
	return refillPos, nil
}
