package task

import "errors"

var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrDecalExists     = errors.New("decal exists")
	ErrDecalNotFound   = errors.New("decal not found")
	ErrDecalRetired    = errors.New("decal retired")
	ErrInvalidDecal    = errors.New("invalid decal")
	ErrTickOrder       = errors.New("tick order")
	ErrBudgetInvalid   = errors.New("budget invalid")
	ErrRequestConflict = errors.New("request conflict")
)

type DecalState string

const (
	DecalPending DecalState = "pending"
	DecalActive  DecalState = "active"
	DecalFading  DecalState = "fading"
	DecalRetired DecalState = "retired"
)

type DecalRequest struct {
	ID         string
	ReceiverID string
	Layer      int
	Priority   int
	BornTick   int64
	LifeTicks  int64
	FadeTicks  int64
}

type DecalView struct {
	ID           string
	ReceiverID   string
	Layer        int
	Priority     int
	State        DecalState
	BornTick     int64
	LifeTicks    int64
	FadeTicks    int64
	FadeStart    int64
	RetireTick   int64
	RemoveTicket string
}

type DecalRef struct {
	ID       string
	Layer    int
	Priority int
	Fading   bool
}

type FramePlan struct {
	Tick    int64
	Decals  []DecalRef
	Skipped int
	Budget  int
}

type Snapshot struct {
	Version        int
	LastTick       int64
	PerReceiverCap int
	FrameBudget    int
	Decals         []DecalView
}

type Stats struct {
	Tracked  int
	Active   int
	Fading   int
	Retired  int
	Frames   int
	Rejected int
}

type decalState struct {
	view    DecalView
	removed map[string]bool
}

type DecalProjectionBudget struct {
	perReceiverCap int
	frameBudget    int
	lastTick       int64
	decals         map[string]*decalState
	plan           map[string][]DecalRef
	stats          Stats
}

func NewDecalProjectionBudget(perReceiverCap, frameBudget int) *DecalProjectionBudget {
	return &DecalProjectionBudget{
		perReceiverCap: perReceiverCap,
		frameBudget:    frameBudget,
		decals:         make(map[string]*decalState),
		plan:           make(map[string][]DecalRef),
	}
}

func (d *DecalProjectionBudget) Submit(req DecalRequest) (string, error) {
	return "", ErrNotImplemented
}

func (d *DecalProjectionBudget) Remove(id, requestID string) error {
	return ErrNotImplemented
}

func (d *DecalProjectionBudget) BeginFrame(tick int64) (FramePlan, error) {
	return FramePlan{}, ErrNotImplemented
}

func (d *DecalProjectionBudget) PlanFor(receiverID string) []DecalRef {
	return nil
}

func (d *DecalProjectionBudget) State(id string) (DecalState, error) {
	return "", ErrNotImplemented
}

func (d *DecalProjectionBudget) SetBudget(perReceiverCap, frameBudget int) error {
	return ErrNotImplemented
}

func (d *DecalProjectionBudget) Tracked() int {
	return 0
}

func (d *DecalProjectionBudget) Snapshot() Snapshot {
	return Snapshot{}
}

func (d *DecalProjectionBudget) Restore(s Snapshot) error {
	return ErrNotImplemented
}

func (d *DecalProjectionBudget) Stats() Stats {
	return Stats{}
}
