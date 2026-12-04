package task

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrNotImplemented  = errors.New("reauth_freshness_arbiter: not implemented")
	ErrInvalidConfig   = errors.New("reauth_freshness_arbiter: invalid config")
	ErrInvalidRequest  = errors.New("reauth_freshness_arbiter: invalid request")
	ErrSessionExists   = errors.New("reauth_freshness_arbiter: session already exists")
	ErrNoSession       = errors.New("reauth_freshness_arbiter: no such session")
	ErrUnknownACR      = errors.New("reauth_freshness_arbiter: unknown assurance level")
	ErrClockSkew       = errors.New("reauth_freshness_arbiter: authentication time beyond skew")
	ErrPendingFull     = errors.New("reauth_freshness_arbiter: pending challenge limit reached")
	ErrNoPending       = errors.New("reauth_freshness_arbiter: no matching pending challenge")
	ErrStaleAuth       = errors.New("reauth_freshness_arbiter: authentication time is stale")
	ErrACRTooWeak      = errors.New("reauth_freshness_arbiter: assurance level is too weak")
	ErrInvalidSnapshot = errors.New("reauth_freshness_arbiter: invalid snapshot")
)

// PromptMask 表示请求携带的提示位。
type PromptMask uint8

const (
	PromptNone PromptMask = 1 << iota
	PromptLogin
)

// DecisionKind 是一次时效裁决的结果。
type DecisionKind int

const (
	DecisionAllow DecisionKind = iota
	DecisionReauth
	DecisionLogin
)

// Decision 描述放行、发挑战或要求完整登录。
type Decision struct {
	Kind        DecisionKind
	ChallengeID string
	Reason      string
}

// SessionInfo 是一个会话的认证状态。
type SessionInfo struct {
	ID         string
	AuthTime   int64
	ACR        string
	Generation int64
}

// PendingInfo 是一个待完成的重新认证挑战。
type PendingInfo struct {
	ChallengeID string
	SessionID   string
	RequestID   string
	RequiredACR string
	MaxAge      int64
	HasMaxAge   bool
	CreatedAt   int64
}

// Config 是时效裁决的固定参数。
type Config struct {
	MaxSkew    int64
	MaxPending int
	PendingTTL int64
	ACRRanks   map[string]int
}

// Stats 汇总裁决与完成计数。
type Stats struct {
	Allowed   int
	Reauth    int
	Login     int
	Completed int
	Rejected  int
}

// Snapshot 是时效裁决服务的完整可恢复状态。
type Snapshot struct {
	Config        Config
	Sessions      []SessionInfo
	Pending       []PendingInfo
	NextChallenge int
	Stats         Stats
}

const challengeIDPrefix = "reauth-challenge-"

// ReauthFreshnessArbiter 裁决会话认证时效与重新认证挑战。
type ReauthFreshnessArbiter struct {
	mu            sync.Mutex
	cfg           Config
	sessions      map[string]*SessionInfo
	pending       map[string]*PendingInfo
	nextChallenge int
	stats         Stats
}

// NewReauthFreshnessArbiter 创建一个时效裁决服务。
func NewReauthFreshnessArbiter(cfg Config) *ReauthFreshnessArbiter {
	return &ReauthFreshnessArbiter{
		cfg:           cfg,
		sessions:      make(map[string]*SessionInfo),
		pending:       make(map[string]*PendingInfo),
		nextChallenge: 1,
	}
}

func makeChallengeID(seq int) string {
	return challengeIDPrefix + strconv.Itoa(seq)
}

func parseChallengeSeq(challengeID string) (int, bool) {
	seqText, ok := strings.CutPrefix(challengeID, challengeIDPrefix)
	if !ok {
		return 0, false
	}
	seq, err := strconv.Atoi(seqText)
	if err != nil || seq <= 0 {
		return 0, false
	}
	return seq, true
}

// evaluateFreshness 按最长时效与时钟偏差规则判断认证时刻是否仍然新鲜。
// 调用方必须持有 a.mu。
func evaluateFreshness(authTime int64, hasMaxAge bool, maxAge, maxSkew, now int64) (bool, error) {
	if !hasMaxAge {
		return true, nil
	}
	effectiveAuthTime := authTime
	if authTime > now {
		if authTime-now > maxSkew {
			return false, ErrClockSkew
		}
		// 偏差内的未来认证时刻按当前时刻计算，年龄不得为负。
		effectiveAuthTime = now
	}
	age := now - effectiveAuthTime
	if age < 0 {
		age = 0
	}
	return age <= maxAge, nil
}

// Authenticate 登记一个已经完成认证的会话。
func (a *ReauthFreshnessArbiter) Authenticate(sessionID string, authTime int64, acr string) error {
	if sessionID == "" || authTime < 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.cfg.ACRRanks[acr]; !ok {
		return ErrUnknownACR
	}
	if _, exists := a.sessions[sessionID]; exists {
		return ErrSessionExists
	}

	a.sessions[sessionID] = &SessionInfo{
		ID:         sessionID,
		AuthTime:   authTime,
		ACR:        acr,
		Generation: 1,
	}
	return nil
}

// Begin 裁决一个请求并可能创建重新认证挑战。
func (a *ReauthFreshnessArbiter) Begin(sessionID, requestID string, maxAge int64, hasMaxAge bool, prompts PromptMask, requiredACR string, now int64) (Decision, error) {
	// 静默（prompt=none）与强制登录（prompt=login）互斥，冲突请求不产生任何状态变化。
	if prompts&PromptNone != 0 && prompts&PromptLogin != 0 {
		return Decision{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if requiredACR != "" {
		if _, ok := a.cfg.ACRRanks[requiredACR]; !ok {
			a.stats.Rejected++
			return Decision{}, ErrUnknownACR
		}
	}

	session, known := a.sessions[sessionID]
	if !known {
		// 未知会话一律完整登录，且不生成重新认证挑战。
		a.stats.Login++
		return Decision{Kind: DecisionLogin, Reason: "unknown session requires full login"}, nil
	}

	fresh, err := evaluateFreshness(session.AuthTime, hasMaxAge, maxAge, a.cfg.MaxSkew, now)
	if err != nil {
		a.stats.Rejected++
		return Decision{}, err
	}
	acrSufficient := requiredACR == "" || a.cfg.ACRRanks[session.ACR] >= a.cfg.ACRRanks[requiredACR]

	if prompts&PromptNone != 0 {
		// 静默提示下无法完成交互式重新认证：仍新鲜且保证级别足够才放行，
		// 否则只能要求完整登录，并且不创建待完成挑战。
		if fresh && acrSufficient {
			a.stats.Allowed++
			return Decision{Kind: DecisionAllow, Reason: "silent prompt accepted: session is fresh"}, nil
		}
		a.stats.Login++
		return Decision{Kind: DecisionLogin, Reason: "silent prompt requires full login"}, nil
	}

	if prompts&PromptLogin != 0 || !fresh || !acrSufficient {
		// 强制登录即使会话新鲜也进入重新认证；普通请求在超时或保证级别不足时同理。
		return a.issueOrCoalesceLocked(sessionID, requestID, maxAge, hasMaxAge, requiredACR, now)
	}

	a.stats.Allowed++
	return Decision{Kind: DecisionAllow, Reason: "session authentication is within the allowed window"}, nil
}

// issueOrCoalesceLocked 返回会话唯一的待完成挑战：已有挑战时原样复用
// （挑战标识与原始请求标识不变），否则在全局硬上限内原子创建。
// 调用方必须持有 a.mu。
func (a *ReauthFreshnessArbiter) issueOrCoalesceLocked(sessionID, requestID string, maxAge int64, hasMaxAge bool, requiredACR string, now int64) (Decision, error) {
	if existing, ok := a.pending[sessionID]; ok {
		a.stats.Reauth++
		return Decision{
			Kind:        DecisionReauth,
			ChallengeID: existing.ChallengeID,
			Reason:      "coalesced into the session's existing reauth challenge",
		}, nil
	}

	if len(a.pending) >= a.cfg.MaxPending {
		a.stats.Rejected++
		return Decision{}, ErrPendingFull
	}

	seq := a.nextChallenge
	a.nextChallenge++
	challenge := PendingInfo{
		ChallengeID: makeChallengeID(seq),
		SessionID:   sessionID,
		RequestID:   requestID,
		RequiredACR: requiredACR,
		MaxAge:      maxAge,
		HasMaxAge:   hasMaxAge,
		CreatedAt:   now,
	}
	a.pending[sessionID] = &challenge
	a.stats.Reauth++

	return Decision{
		Kind:        DecisionReauth,
		ChallengeID: challenge.ChallengeID,
		Reason:      "re-authentication challenge issued",
	}, nil
}

// Complete 完成一个待处理的重新认证挑战。
func (a *ReauthFreshnessArbiter) Complete(sessionID, challengeID string, authTime int64, acr string, now int64) error {
	_ = now

	a.mu.Lock()
	defer a.mu.Unlock()

	challenge, ok := a.pending[sessionID]
	if !ok || challenge.ChallengeID != challengeID {
		a.stats.Rejected++
		return ErrNoPending
	}
	session, ok := a.sessions[sessionID]
	if !ok {
		a.stats.Rejected++
		return ErrNoPending
	}

	// 认证时刻只增不减；拒绝时原挑战保持可继续完成。
	if authTime < session.AuthTime {
		a.stats.Rejected++
		return ErrStaleAuth
	}
	if challenge.RequiredACR != "" && a.cfg.ACRRanks[acr] < a.cfg.ACRRanks[challenge.RequiredACR] {
		a.stats.Rejected++
		return ErrACRTooWeak
	}

	session.AuthTime = authTime
	session.ACR = acr
	session.Generation++
	delete(a.pending, sessionID)
	a.stats.Completed++
	return nil
}

// Session 查询一个会话的认证状态。
func (a *ReauthFreshnessArbiter) Session(sessionID string) (SessionInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, ok := a.sessions[sessionID]
	if !ok {
		return SessionInfo{}, false
	}
	return *session, true
}

// Pending 查询一个会话的待完成挑战。
func (a *ReauthFreshnessArbiter) Pending(sessionID string) (PendingInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	challenge, ok := a.pending[sessionID]
	if !ok {
		return PendingInfo{}, false
	}
	return *challenge, true
}

// Invalidate 让一个会话立即失效，并清除其认证状态与待完成挑战。
func (a *ReauthFreshnessArbiter) Invalidate(sessionID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.sessions[sessionID]; !ok {
		return ErrNoSession
	}
	delete(a.pending, sessionID)
	delete(a.sessions, sessionID)
	return nil
}

// Expire 关闭创建时间超过存活上限的挑战，并返回关闭数量。
func (a *ReauthFreshnessArbiter) Expire(now int64) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	closed := 0
	for sessionID, challenge := range a.pending {
		if now-challenge.CreatedAt > a.cfg.PendingTTL {
			delete(a.pending, sessionID)
			closed++
		}
	}
	return closed
}

// Snapshot 导出当前状态。
func (a *ReauthFreshnessArbiter) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()

	cfg := Config{
		MaxSkew:    a.cfg.MaxSkew,
		MaxPending: a.cfg.MaxPending,
		PendingTTL: a.cfg.PendingTTL,
		ACRRanks:   make(map[string]int, len(a.cfg.ACRRanks)),
	}
	for acr, rank := range a.cfg.ACRRanks {
		cfg.ACRRanks[acr] = rank
	}

	snapshot := Snapshot{
		Config:        cfg,
		Sessions:      make([]SessionInfo, 0, len(a.sessions)),
		Pending:       make([]PendingInfo, 0, len(a.pending)),
		NextChallenge: a.nextChallenge,
		Stats:         a.stats,
	}

	sessionIDs := make([]string, 0, len(a.sessions))
	for sessionID := range a.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)
	for _, sessionID := range sessionIDs {
		snapshot.Sessions = append(snapshot.Sessions, *a.sessions[sessionID])
	}

	challenges := make([]*PendingInfo, 0, len(a.pending))
	for _, challenge := range a.pending {
		challenges = append(challenges, challenge)
	}
	sort.Slice(challenges, func(i, j int) bool {
		return challenges[i].ChallengeID < challenges[j].ChallengeID
	})
	for _, challenge := range challenges {
		snapshot.Pending = append(snapshot.Pending, *challenge)
	}

	return snapshot
}

// Restore 从快照恢复状态；任何一致性校验失败都拒绝且不改动当前状态。
func (a *ReauthFreshnessArbiter) Restore(s Snapshot) error {
	sessionExists := make(map[string]struct{}, len(s.Sessions))
	for i := range s.Sessions {
		info := s.Sessions[i]
		if info.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicated := sessionExists[info.ID]; duplicated {
			return ErrInvalidSnapshot
		}
		sessionExists[info.ID] = struct{}{}
	}

	seenChallenges := make(map[string]struct{}, len(s.Pending))
	seenPendingSessions := make(map[string]struct{}, len(s.Pending))
	maxIssuedSeq := 0
	for i := range s.Pending {
		challenge := s.Pending[i]
		if challenge.ChallengeID == "" || challenge.SessionID == "" {
			return ErrInvalidSnapshot
		}
		if _, ok := sessionExists[challenge.SessionID]; !ok {
			return ErrInvalidSnapshot
		}
		if _, duplicated := seenChallenges[challenge.ChallengeID]; duplicated {
			return ErrInvalidSnapshot
		}
		if _, duplicated := seenPendingSessions[challenge.SessionID]; duplicated {
			return ErrInvalidSnapshot
		}
		seenChallenges[challenge.ChallengeID] = struct{}{}
		seenPendingSessions[challenge.SessionID] = struct{}{}
		if seq, ok := parseChallengeSeq(challenge.ChallengeID); ok && seq > maxIssuedSeq {
			maxIssuedSeq = seq
		}
	}

	// NextChallenge 是下一个待发序号，必须大于快照内已发出的最大挑战序号。
	if s.NextChallenge < 1 || s.NextChallenge <= maxIssuedSeq {
		return ErrInvalidSnapshot
	}

	cfg := Config{
		MaxSkew:    s.Config.MaxSkew,
		MaxPending: s.Config.MaxPending,
		PendingTTL: s.Config.PendingTTL,
		ACRRanks:   make(map[string]int, len(s.Config.ACRRanks)),
	}
	for acr, rank := range s.Config.ACRRanks {
		cfg.ACRRanks[acr] = rank
	}

	sessions := make(map[string]*SessionInfo, len(s.Sessions))
	for i := range s.Sessions {
		info := s.Sessions[i]
		copied := info
		sessions[info.ID] = &copied
	}

	pending := make(map[string]*PendingInfo, len(s.Pending))
	for i := range s.Pending {
		challenge := s.Pending[i]
		copied := challenge
		pending[challenge.SessionID] = &copied
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cfg
	a.sessions = sessions
	a.pending = pending
	a.nextChallenge = s.NextChallenge
	a.stats = s.Stats
	return nil
}

// Stats 返回累计计数。
func (a *ReauthFreshnessArbiter) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Generation 返回会话的认证代次。
func (a *ReauthFreshnessArbiter) Generation(sessionID string) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, ok := a.sessions[sessionID]
	if !ok {
		return 0
	}
	return session.Generation
}
