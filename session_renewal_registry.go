package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the session renewal registry.
var (
	ErrInvalidPolicy  = errors.New("invalid renewal policy")
	ErrInvalidRequest = errors.New("invalid renewal request")
	ErrSessionExists  = errors.New("session already exists")
	ErrUnknownSession = errors.New("unknown session")
	ErrSessionClosed  = errors.New("session closed")
	ErrSessionExpired = errors.New("session expired")
	ErrRenewalBudget  = errors.New("renewal budget exhausted")
	ErrBadSnapshot    = errors.New("malformed renewal snapshot")
)

const (
	snapshotMagic   = "gsb/batch59-go-safety-auth-16:session_renewal_registry:v1"
	snapshotVersion = 1
)

// RenewalPolicy carries the idle window, the absolute lifetime and the
// number of renewals a session may consume.
type RenewalPolicy struct {
	IdleSeconds     int64
	AbsoluteSeconds int64
	MaxRenewals     int
}

// SessionView is the queryable summary of one session.
type SessionView struct {
	SessionID        string
	Subject          string
	OpenedAt         int64
	IdleDeadline     int64
	AbsoluteDeadline int64
	RenewalsLeft     int
	Closed           bool
	CloseReason      string
}

// RenewalStats aggregates session counts and renewal outcomes.
type RenewalStats struct {
	Active          int
	ExpiredIdle     int
	ExpiredAbsolute int
	Closed          int
	Renewals        int
}

type sessionRecord struct {
	sessionID        string
	subject          string
	openedAt         int64
	idleDeadline     int64
	absoluteDeadline int64
	usedRenewals     int
	closed           bool
	closeReason      string
	requests         map[string]SessionView
}

type snapshotFile struct {
	Magic    string            `json:"magic"`
	Version  int               `json:"version"`
	Stats    RenewalStats      `json:"stats"`
	Sessions []snapshotSession `json:"sessions"`
}

type snapshotSession struct {
	SessionID        string                 `json:"session_id"`
	Subject          string                 `json:"subject"`
	OpenedAt         int64                  `json:"opened_at"`
	IdleDeadline     int64                  `json:"idle_deadline"`
	AbsoluteDeadline int64                  `json:"absolute_deadline"`
	UsedRenewals     int                    `json:"used_renewals"`
	Closed           bool                   `json:"closed"`
	CloseReason      string                 `json:"close_reason"`
	Requests         map[string]SessionView `json:"requests"`
}

// SessionRenewalRegistry owns sessions bounded by idle, absolute and
// renewal-count limits.
type SessionRenewalRegistry struct {
	policy   RenewalPolicy
	mu       sync.Mutex
	sessions map[string]*sessionRecord
	stats    RenewalStats
}

// NewSessionRenewalRegistry builds an empty registry with the given policy.
func NewSessionRenewalRegistry(policy RenewalPolicy) (*SessionRenewalRegistry, error) {
	if !validRenewalPolicy(policy) {
		return nil, ErrInvalidPolicy
	}
	return &SessionRenewalRegistry{
		policy:   policy,
		sessions: make(map[string]*sessionRecord),
	}, nil
}

// Policy returns the policy the registry was built with.
func (r *SessionRenewalRegistry) Policy() RenewalPolicy {
	return r.policy
}

func validRenewalPolicy(policy RenewalPolicy) bool {
	return policy.IdleSeconds > 0 &&
		policy.AbsoluteSeconds > 0 &&
		policy.MaxRenewals >= 0
}

func isExpiredAt(record *sessionRecord, now int64) bool {
	return now >= record.idleDeadline || now >= record.absoluteDeadline
}

// The caller must hold r.mu.
func (r *SessionRenewalRegistry) viewLocked(record *sessionRecord) SessionView {
	return SessionView{
		SessionID:        record.sessionID,
		Subject:          record.subject,
		OpenedAt:         record.openedAt,
		IdleDeadline:     record.idleDeadline,
		AbsoluteDeadline: record.absoluteDeadline,
		RenewalsLeft:     r.policy.MaxRenewals - record.usedRenewals,
		Closed:           record.closed,
		CloseReason:      record.closeReason,
	}
}

// Open registers a new session starting at the logical second now.
func (r *SessionRenewalRegistry) Open(sessionID, subject string, now int64) (SessionView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if sessionID == "" || subject == "" {
		return SessionView{}, ErrInvalidRequest
	}
	if _, exists := r.sessions[sessionID]; exists {
		return SessionView{}, ErrSessionExists
	}

	record := &sessionRecord{
		sessionID:        sessionID,
		subject:          subject,
		openedAt:         now,
		idleDeadline:     now + r.policy.IdleSeconds,
		absoluteDeadline: now + r.policy.AbsoluteSeconds,
		requests:         make(map[string]SessionView),
	}
	r.sessions[sessionID] = record
	return r.viewLocked(record), nil
}

// Renew settles one renewal request identified by requestID.
func (r *SessionRenewalRegistry) Renew(sessionID, requestID string, now int64) (SessionView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if requestID == "" {
		return SessionView{}, ErrInvalidRequest
	}
	record, exists := r.sessions[sessionID]
	if !exists {
		return SessionView{}, ErrUnknownSession
	}

	// A settled request is its first historical result. Returning it before
	// current terminal-state checks makes duplicate delivery settle once and
	// leaves the recorded deadline and budget effect unchanged.
	if settled, ok := record.requests[requestID]; ok {
		return settled, nil
	}

	if record.closed {
		return SessionView{}, ErrSessionClosed
	}
	if isExpiredAt(record, now) {
		return SessionView{}, ErrSessionExpired
	}
	if record.usedRenewals >= r.policy.MaxRenewals {
		return SessionView{}, ErrRenewalBudget
	}

	idleDeadline := now + r.policy.IdleSeconds
	if idleDeadline > record.absoluteDeadline {
		idleDeadline = record.absoluteDeadline
	}

	record.usedRenewals++
	record.idleDeadline = idleDeadline
	view := r.viewLocked(record)
	record.requests[requestID] = view
	r.stats.Renewals++

	return view, nil
}

// Inspect reads the current state of one session without extending it.
func (r *SessionRenewalRegistry) Inspect(sessionID string, now int64) (SessionView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, exists := r.sessions[sessionID]
	if !exists {
		return SessionView{}, ErrUnknownSession
	}
	if record.closed {
		return SessionView{}, ErrSessionClosed
	}
	if isExpiredAt(record, now) {
		return SessionView{}, ErrSessionExpired
	}
	return r.viewLocked(record), nil
}

// Close closes one session with a reason.
func (r *SessionRenewalRegistry) Close(sessionID, reason string, now int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if reason == "" {
		return ErrInvalidRequest
	}
	record, exists := r.sessions[sessionID]
	if !exists {
		return ErrUnknownSession
	}

	if record.closed {
		if record.closeReason == reason {
			return nil
		}
		return ErrSessionClosed
	}

	record.closed = true
	record.closeReason = reason
	r.stats.Closed++
	return nil
}

// ListBySubject returns the usable sessions of one subject in a stable order.
func (r *SessionRenewalRegistry) ListBySubject(subject string, now int64) []SessionView {
	r.mu.Lock()
	defer r.mu.Unlock()

	views := make([]SessionView, 0)
	for _, record := range r.sessions {
		if record.subject != subject || record.closed || isExpiredAt(record, now) {
			continue
		}
		views = append(views, r.viewLocked(record))
	}

	sort.Slice(views, func(i, j int) bool {
		if views[i].AbsoluteDeadline != views[j].AbsoluteDeadline {
			return views[i].AbsoluteDeadline < views[j].AbsoluteDeadline
		}
		return views[i].SessionID < views[j].SessionID
	})
	return views
}

// Sweep removes expired and closed sessions and reports how many were removed.
func (r *SessionRenewalRegistry) Sweep(now int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for sessionID, record := range r.sessions {
		switch {
		case record.closed:
			delete(r.sessions, sessionID)
			removed++
		case now >= record.absoluteDeadline:
			delete(r.sessions, sessionID)
			r.stats.ExpiredAbsolute++
			removed++
		case now >= record.idleDeadline:
			delete(r.sessions, sessionID)
			r.stats.ExpiredIdle++
			removed++
		}
	}
	return removed
}

// Stats reports current session counts and renewal totals.
func (r *SessionRenewalRegistry) Stats() RenewalStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := r.stats
	stats.Active = len(r.sessions)
	return stats
}

// Snapshot exports every session together with request settlements.
func (r *SessionRenewalRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	sessions := make([]snapshotSession, 0, len(r.sessions))
	for _, record := range r.sessions {
		requests := make(map[string]SessionView, len(record.requests))
		for requestID, view := range record.requests {
			requests[requestID] = view
		}
		sessions = append(sessions, snapshotSession{
			SessionID:        record.sessionID,
			Subject:          record.subject,
			OpenedAt:         record.openedAt,
			IdleDeadline:     record.idleDeadline,
			AbsoluteDeadline: record.absoluteDeadline,
			UsedRenewals:     record.usedRenewals,
			Closed:           record.closed,
			CloseReason:      record.closeReason,
			Requests:         requests,
		})
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].SessionID < sessions[j].SessionID
	})

	stats := r.stats
	stats.Active = len(r.sessions)
	snapshot := snapshotFile{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Stats:    stats,
		Sessions: sessions,
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole registry state from a snapshot. A malformed or
// semantically invalid payload returns ErrBadSnapshot and leaves the current
// state unchanged.
func (r *SessionRenewalRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !snapshotStatsValid(snapshot.Stats, len(snapshot.Sessions)) {
		return ErrBadSnapshot
	}

	candidate := make(map[string]*sessionRecord, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		if session.SessionID == "" || session.Subject == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := candidate[session.SessionID]; duplicate {
			return ErrBadSnapshot
		}
		if session.UsedRenewals < 0 || session.UsedRenewals > r.policy.MaxRenewals {
			return ErrBadSnapshot
		}
		if session.Closed && session.CloseReason == "" {
			return ErrBadSnapshot
		}
		if !session.Closed && session.CloseReason != "" {
			return ErrBadSnapshot
		}
		if len(session.Requests) != session.UsedRenewals {
			return ErrBadSnapshot
		}
		for requestID, view := range session.Requests {
			if requestID == "" {
				return ErrBadSnapshot
			}
			if view.SessionID != session.SessionID || view.Subject != session.Subject {
				return ErrBadSnapshot
			}
			if view.OpenedAt != session.OpenedAt || view.AbsoluteDeadline != session.AbsoluteDeadline {
				return ErrBadSnapshot
			}
			if view.RenewalsLeft < 0 || view.Closed || view.CloseReason != "" {
				return ErrBadSnapshot
			}
			if view.IdleDeadline > session.AbsoluteDeadline {
				return ErrBadSnapshot
			}
		}

		requests := make(map[string]SessionView, len(session.Requests))
		for requestID, view := range session.Requests {
			requests[requestID] = view
		}
		candidate[session.SessionID] = &sessionRecord{
			sessionID:        session.SessionID,
			subject:          session.Subject,
			openedAt:         session.OpenedAt,
			idleDeadline:     session.IdleDeadline,
			absoluteDeadline: session.AbsoluteDeadline,
			usedRenewals:     session.UsedRenewals,
			closed:           session.Closed,
			closeReason:      session.CloseReason,
			requests:         requests,
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions = candidate
	r.stats = snapshot.Stats
	return nil
}

func snapshotStatsValid(stats RenewalStats, sessionCount int) bool {
	return stats.Active == sessionCount &&
		stats.ExpiredIdle >= 0 &&
		stats.ExpiredAbsolute >= 0 &&
		stats.Closed >= 0 &&
		stats.Renewals >= 0
}
