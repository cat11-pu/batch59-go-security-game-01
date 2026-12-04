package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sentinel errors reported by the session cookie chunker.
var (
	ErrInvalidConfig   = errors.New("invalid chunker configuration")
	ErrInvalidSession  = errors.New("invalid session request")
	ErrSessionLimit    = errors.New("session budget reached")
	ErrUnknownSession  = errors.New("session not found")
	ErrSessionExpired  = errors.New("session expired")
	ErrPayloadTooLarge = errors.New("session payload exceeds the chunk budget")
	ErrInvalidCookies  = errors.New("malformed or mismatched session cookies")
	ErrStaleGeneration = errors.New("session generation no longer accepted")
	ErrBadSnapshot     = errors.New("malformed chunker snapshot")
)

// SessionCookie is one name/value pair sent to or read from the client.
type SessionCookie struct {
	Name  string
	Value string
}

// SessionRecord describes one server-side session without its payload.
type SessionRecord struct {
	ID                 string
	Generation         uint64
	ExpiresAt          uint64
	PreviousGeneration uint64
	PreviousValidUntil uint64
	PayloadLength      int
}

// ChunkConfig carries the hard limits of one chunker.
type ChunkConfig struct {
	MaxChunks     int
	MaxChunkBytes int
	MaxSessions   int
	GraceTicks    uint64
}

// ChunkStats reports chunker counters.
type ChunkStats struct {
	Sessions  int
	Writes    int
	Reads     int
	Rotations int
	Rejected  int
	Expired   int
}

type sessionState struct {
	id                 string
	generation         uint64
	expiresAt          uint64
	payload            []byte
	previousGeneration uint64
	previousValidUntil uint64
	previousPayload    []byte
}

// SessionCookieChunker splits session payloads across numbered cookies while
// keeping one previous generation readable for a bounded grace period.
type SessionCookieChunker struct {
	cfg                    ChunkConfig
	sessions               map[string]*sessionState
	stats                  ChunkStats
	restoreFailureRecorded bool
	mu                     sync.Mutex
}

type cookieManifest struct {
	Generation uint64 `json:"generation"`
	Chunks     uint64 `json:"chunks"`
	Length     uint64 `json:"length"`
	Digest     string `json:"digest"`
}

const snapshotVersion = 1

type snapshotEnvelope struct {
	Version int             `json:"version"`
	State   json.RawMessage `json:"state"`
	Digest  string          `json:"digest"`
}

type snapshotData struct {
	Config   ChunkConfig       `json:"config"`
	Sessions []snapshotSession `json:"sessions"`
	Stats    ChunkStats        `json:"stats"`
}

type snapshotSession struct {
	ID                 string `json:"id"`
	Generation         uint64 `json:"generation"`
	ExpiresAt          uint64 `json:"expires_at"`
	Payload            []byte `json:"payload"`
	PreviousGeneration uint64 `json:"previous_generation"`
	PreviousValidUntil uint64 `json:"previous_valid_until"`
	PreviousPayload    []byte `json:"previous_payload"`
}

// NewSessionCookieChunker validates cfg and returns an empty chunker.
func NewSessionCookieChunker(cfg ChunkConfig) (*SessionCookieChunker, error) {
	if cfg.MaxChunks < 1 || cfg.MaxChunkBytes < 1 || cfg.MaxSessions < 1 || cfg.GraceTicks < 1 {
		return nil, ErrInvalidConfig
	}
	return &SessionCookieChunker{
		cfg:      cfg,
		sessions: make(map[string]*sessionState),
	}, nil
}

// Config returns the limits the chunker was built with.
func (c *SessionCookieChunker) Config() ChunkConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Write creates or rotates one session and returns its current cookie set.
func (c *SessionCookieChunker) Write(sessionID string, payload []byte, now, ttl uint64) ([]SessionCookie, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" || now == 0 || ttl == 0 {
		c.stats.Rejected++
		return nil, ErrInvalidSession
	}

	_, tooLarge := c.chunkCountForLength(len(payload))
	if tooLarge {
		c.stats.Rejected++
		return nil, ErrPayloadTooLarge
	}

	c.pruneExpiredLocked(now, "")
	current, exists := c.sessions[sessionID]
	if !exists && len(c.sessions) >= c.cfg.MaxSessions {
		c.stats.Rejected++
		return nil, ErrSessionLimit
	}

	expiresAt := addSaturating(now, ttl)
	var next sessionState
	if exists {
		next = sessionState{
			id:                 sessionID,
			generation:         current.generation + 1,
			expiresAt:          expiresAt,
			payload:            append([]byte(nil), payload...),
			previousGeneration: current.generation,
			previousValidUntil: addSaturating(now, c.cfg.GraceTicks),
			previousPayload:    append([]byte(nil), current.payload...),
		}
	} else {
		next = sessionState{
			id:         sessionID,
			generation: 1,
			expiresAt:  expiresAt,
			payload:    append([]byte(nil), payload...),
		}
	}

	cookies, err := c.cookiesForLocked(&next)
	if err != nil {
		c.stats.Rejected++
		return nil, err
	}

	c.sessions[sessionID] = &next
	c.stats.Writes++
	if exists {
		c.stats.Rotations++
	}
	return cookies, nil
}

// Read reassembles and verifies a session from one cookie set.
func (c *SessionCookieChunker) Read(sessionID string, cookies []SessionCookie, now uint64) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" {
		c.stats.Rejected++
		return nil, ErrInvalidSession
	}

	current, exists := c.sessions[sessionID]
	if exists && now >= current.expiresAt {
		c.stats.Rejected++
		return nil, ErrSessionExpired
	}

	// A read advances logical expiry cleanup, but never deletes the session
	// currently being read before reporting that it has expired.
	c.pruneExpiredLocked(now, sessionID)
	current, exists = c.sessions[sessionID]
	if !exists {
		c.stats.Rejected++
		return nil, ErrUnknownSession
	}

	manifestName := c.manifestName(sessionID)
	manifestValue := ""
	manifestCount := 0
	for _, cookie := range cookies {
		if cookie.Name == manifestName {
			manifestCount++
			manifestValue = cookie.Value
		}
	}
	if manifestCount != 1 {
		c.stats.Rejected++
		return nil, ErrInvalidCookies
	}

	manifest, err := c.parseManifest(manifestValue)
	if err != nil {
		c.stats.Rejected++
		return nil, ErrInvalidCookies
	}

	var source []byte
	switch {
	case manifest.Generation == current.generation:
		source = current.payload
	case current.previousGeneration != 0 &&
		manifest.Generation == current.previousGeneration &&
		now <= current.previousValidUntil:
		source = current.previousPayload
	default:
		c.stats.Rejected++
		return nil, ErrStaleGeneration
	}

	payload, err := c.reassembleLocked(sessionID, cookies, manifest, source)
	if err != nil {
		c.stats.Rejected++
		return nil, ErrInvalidCookies
	}
	c.stats.Reads++
	return payload, nil
}

// Cookies returns the current cookie set of one live session.
func (c *SessionCookieChunker) Cookies(sessionID string) ([]SessionCookie, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" {
		c.stats.Rejected++
		return nil, ErrInvalidSession
	}
	state, ok := c.sessions[sessionID]
	if !ok {
		c.stats.Rejected++
		return nil, ErrUnknownSession
	}
	cookies, err := c.cookiesForLocked(state)
	if err != nil {
		c.stats.Rejected++
		return nil, err
	}
	return cookies, nil
}

// Close removes one session and makes all of its cookies unusable.
func (c *SessionCookieChunker) Close(sessionID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" {
		c.stats.Rejected++
		return ErrInvalidSession
	}
	if _, ok := c.sessions[sessionID]; !ok {
		c.stats.Rejected++
		return ErrUnknownSession
	}
	delete(c.sessions, sessionID)
	return nil
}

// Expire removes expired sessions and clears stale previous generations.
func (c *SessionCookieChunker) Expire(now uint64) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	removed := 0
	for id, state := range c.sessions {
		if now >= state.expiresAt {
			delete(c.sessions, id)
			removed++
			continue
		}
		if state.previousGeneration != 0 && now > state.previousValidUntil {
			state.previousGeneration = 0
			state.previousValidUntil = 0
			state.previousPayload = nil
		}
	}
	c.stats.Expired += removed
	return removed
}

// Session returns one server-side session record.
func (c *SessionCookieChunker) Session(sessionID string) (SessionRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.sessions[sessionID]
	if !ok {
		return SessionRecord{}, false
	}
	return SessionRecord{
		ID:                 state.id,
		Generation:         state.generation,
		ExpiresAt:          state.expiresAt,
		PreviousGeneration: state.previousGeneration,
		PreviousValidUntil: state.previousValidUntil,
		PayloadLength:      len(state.payload),
	}, true
}

// Snapshot exports the complete chunker state.
func (c *SessionCookieChunker) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data := snapshotData{
		Config: c.cfg,
		Stats:  c.stats,
	}
	data.Stats.Sessions = len(c.sessions)

	ids := make([]string, 0, len(c.sessions))
	for id := range c.sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	data.Sessions = make([]snapshotSession, 0, len(ids))
	for _, id := range ids {
		state := c.sessions[id]
		data.Sessions = append(data.Sessions, snapshotSession{
			ID:                 state.id,
			Generation:         state.generation,
			ExpiresAt:          state.expiresAt,
			Payload:            append([]byte(nil), state.payload...),
			PreviousGeneration: state.previousGeneration,
			PreviousValidUntil: state.previousValidUntil,
			PreviousPayload:    append([]byte(nil), state.previousPayload...),
		})
	}

	stateBytes, err := json.Marshal(data)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(stateBytes)
	envelope := snapshotEnvelope{
		Version: snapshotVersion,
		State:   stateBytes,
		Digest:  hex.EncodeToString(sum[:]),
	}
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return encoded, nil
}

// Restore replaces the complete chunker state from a snapshot.
func (c *SessionCookieChunker) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(data) == 0 {
		return c.rejectRestoreLocked()
	}

	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil || envelope.Version != snapshotVersion {
		return c.rejectRestoreLocked()
	}
	sum := sha256.Sum256(envelope.State)
	if !digestEqual(hex.EncodeToString(sum[:]), envelope.Digest) {
		return c.rejectRestoreLocked()
	}

	var snapshot snapshotData
	if err := decodeStrict(envelope.State, &snapshot); err != nil {
		return c.rejectRestoreLocked()
	}
	if snapshot.Config.MaxChunks < 1 || snapshot.Config.MaxChunkBytes < 1 ||
		snapshot.Config.MaxSessions < 1 || snapshot.Config.GraceTicks < 1 {
		return c.rejectRestoreLocked()
	}
	if len(snapshot.Sessions) > snapshot.Config.MaxSessions {
		return c.rejectRestoreLocked()
	}
	if snapshot.Stats.Sessions != len(snapshot.Sessions) ||
		snapshot.Stats.Writes < 0 || snapshot.Stats.Reads < 0 ||
		snapshot.Stats.Rotations < 0 || snapshot.Stats.Rejected < 0 ||
		snapshot.Stats.Expired < 0 {
		return c.rejectRestoreLocked()
	}

	restored := make(map[string]*sessionState, len(snapshot.Sessions))
	for _, item := range snapshot.Sessions {
		if strings.TrimSpace(item.ID) == "" || item.Generation == 0 || item.ExpiresAt == 0 {
			return c.rejectRestoreLocked()
		}
		if _, exists := restored[item.ID]; exists {
			return c.rejectRestoreLocked()
		}
		if _, tooLarge := chunkCountForLength(len(item.Payload), snapshot.Config.MaxChunkBytes, snapshot.Config.MaxChunks); tooLarge {
			return c.rejectRestoreLocked()
		}
		if item.PreviousGeneration == 0 {
			if len(item.PreviousPayload) != 0 || item.PreviousValidUntil != 0 {
				return c.rejectRestoreLocked()
			}
		} else {
			if item.PreviousGeneration != item.Generation-1 || item.PreviousValidUntil == 0 {
				return c.rejectRestoreLocked()
			}
			if _, tooLarge := chunkCountForLength(len(item.PreviousPayload), snapshot.Config.MaxChunkBytes, snapshot.Config.MaxChunks); tooLarge {
				return c.rejectRestoreLocked()
			}
		}
		restored[item.ID] = &sessionState{
			id:                 item.ID,
			generation:         item.Generation,
			expiresAt:          item.ExpiresAt,
			payload:            append([]byte(nil), item.Payload...),
			previousGeneration: item.PreviousGeneration,
			previousValidUntil: item.PreviousValidUntil,
			previousPayload:    append([]byte(nil), item.PreviousPayload...),
		}
	}

	c.cfg = snapshot.Config
	c.sessions = restored
	c.stats = snapshot.Stats
	c.stats.Sessions = len(c.sessions)
	c.restoreFailureRecorded = false
	return nil
}

// Stats reports chunker counters.
func (c *SessionCookieChunker) Stats() ChunkStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := c.stats
	stats.Sessions = len(c.sessions)
	return stats
}

func (c *SessionCookieChunker) manifestName(sessionID string) string {
	return sessionID + ".m"
}

func (c *SessionCookieChunker) chunkName(sessionID string, index int) string {
	return sessionID + "." + strconv.Itoa(index)
}

func (c *SessionCookieChunker) chunkCountForLength(length int) (int, bool) {
	return chunkCountForLength(length, c.cfg.MaxChunkBytes, c.cfg.MaxChunks)
}

func chunkCountForLength(length, maxChunkBytes, maxChunks int) (int, bool) {
	chunks := 1
	if length > 0 {
		chunks = 1 + (length-1)/maxChunkBytes
	}
	return chunks, chunks > maxChunks
}

func (c *SessionCookieChunker) cookiesForLocked(state *sessionState) ([]SessionCookie, error) {
	chunks, tooLarge := chunkCountForLength(len(state.payload), c.cfg.MaxChunkBytes, c.cfg.MaxChunks)
	if tooLarge {
		return nil, ErrPayloadTooLarge
	}

	sum := sha256.Sum256(state.payload)
	manifest := cookieManifest{
		Generation: state.generation,
		Chunks:     uint64(chunks),
		Length:     uint64(len(state.payload)),
		Digest:     hex.EncodeToString(sum[:]),
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		return nil, ErrBadSnapshot
	}

	cookies := make([]SessionCookie, 0, chunks+1)
	cookies = append(cookies, SessionCookie{
		Name:  c.manifestName(state.id),
		Value: string(manifestBytes),
	})
	for start, index := 0, 0; start < len(state.payload); index++ {
		width := c.cfg.MaxChunkBytes
		if remaining := len(state.payload) - start; remaining < width {
			width = remaining
		}
		end := start + width
		cookies = append(cookies, SessionCookie{
			Name:  c.chunkName(state.id, index),
			Value: base64.RawStdEncoding.EncodeToString(state.payload[start:end]),
		})
		start = end
	}
	if len(state.payload) == 0 {
		cookies = append(cookies, SessionCookie{
			Name:  c.chunkName(state.id, 0),
			Value: "",
		})
	}
	return cookies, nil
}

func (c *SessionCookieChunker) parseManifest(value string) (cookieManifest, error) {
	var manifest cookieManifest
	if err := decodeStrict([]byte(value), &manifest); err != nil {
		return cookieManifest{}, err
	}
	if manifest.Chunks == 0 || manifest.Chunks > uint64(c.cfg.MaxChunks) {
		return cookieManifest{}, ErrInvalidCookies
	}

	expectedChunks := uint64(1)
	if manifest.Length > 0 {
		expectedChunks = 1 + (manifest.Length-1)/uint64(c.cfg.MaxChunkBytes)
	}
	if expectedChunks != manifest.Chunks {
		return cookieManifest{}, ErrInvalidCookies
	}
	if digest, err := hex.DecodeString(manifest.Digest); err != nil || len(digest) != sha256.Size {
		return cookieManifest{}, ErrInvalidCookies
	}
	return manifest, nil
}

func (c *SessionCookieChunker) reassembleLocked(sessionID string, cookies []SessionCookie, manifest cookieManifest, source []byte) ([]byte, error) {
	manifestName := c.manifestName(sessionID)
	chunkPrefix := sessionID + "."
	chunks := make(map[uint64][]byte, len(cookies))
	lastChunk := manifest.Chunks - 1
	var expectedLastLength uint64
	if manifest.Length > 0 {
		expectedLastLength = ((manifest.Length - 1) % uint64(c.cfg.MaxChunkBytes)) + 1
	}

	for _, cookie := range cookies {
		if cookie.Name == manifestName {
			continue
		}
		if !strings.HasPrefix(cookie.Name, chunkPrefix) {
			return nil, ErrInvalidCookies
		}
		indexText := strings.TrimPrefix(cookie.Name, chunkPrefix)
		index, ok := parseCanonicalIndex(indexText)
		if !ok || index >= manifest.Chunks {
			return nil, ErrInvalidCookies
		}
		if _, exists := chunks[index]; exists {
			return nil, ErrInvalidCookies
		}
		expectedLength := uint64(c.cfg.MaxChunkBytes)
		if index == lastChunk {
			expectedLength = expectedLastLength
		}
		if uint64(base64.RawStdEncoding.DecodedLen(len(cookie.Value))) != expectedLength {
			return nil, ErrInvalidCookies
		}
		chunk, err := base64.RawStdEncoding.DecodeString(cookie.Value)
		if err != nil {
			return nil, ErrInvalidCookies
		}
		if uint64(len(chunk)) != expectedLength {
			return nil, ErrInvalidCookies
		}
		chunks[index] = chunk
	}

	if uint64(len(chunks)) != manifest.Chunks || uint64(len(source)) != manifest.Length {
		return nil, ErrInvalidCookies
	}

	payload := make([]byte, 0, int(manifest.Length))
	for index := uint64(0); index < manifest.Chunks; index++ {
		chunk, ok := chunks[index]
		if !ok {
			return nil, ErrInvalidCookies
		}
		payload = append(payload, chunk...)
	}
	if uint64(len(payload)) != manifest.Length {
		return nil, ErrInvalidCookies
	}

	sum := sha256.Sum256(payload)
	if !digestEqual(hex.EncodeToString(sum[:]), manifest.Digest) {
		return nil, ErrInvalidCookies
	}
	if !bytes.Equal(payload, source) {
		return nil, ErrInvalidCookies
	}
	return payload, nil
}

func (c *SessionCookieChunker) pruneExpiredLocked(now uint64, exceptID string) {
	removed := 0
	for id, state := range c.sessions {
		if id == exceptID {
			continue
		}
		if now >= state.expiresAt {
			delete(c.sessions, id)
			removed++
		}
	}
	c.stats.Expired += removed
}

func (c *SessionCookieChunker) rejectRestoreLocked() error {
	if !c.restoreFailureRecorded {
		c.stats.Rejected++
		c.restoreFailureRecorded = true
	}
	return ErrBadSnapshot
}

func parseCanonicalIndex(text string) (uint64, bool) {
	if text == "" {
		return 0, false
	}
	if text == "0" {
		return 0, true
	}
	if text[0] < '1' || text[0] > '9' {
		return 0, false
	}
	for i := 1; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
	}
	index, err := strconv.ParseUint(text, 10, 64)
	return index, err == nil
}

func addSaturating(a, b uint64) uint64 {
	if b > ^uint64(0)-a {
		return ^uint64(0)
	}
	return a + b
}

func digestEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	return nil
}
