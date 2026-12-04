package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the decal compositor.
var (
	ErrBadConfig     = errors.New("invalid decal config")
	ErrBadDecal      = errors.New("invalid decal")
	ErrDecalExists   = errors.New("decal already registered")
	ErrDecalNotFound = errors.New("decal not found")
	ErrReceiverFull  = errors.New("receiver decal budget exceeded")
	ErrTotalBudget   = errors.New("total decal budget exceeded")
	ErrFrameOrder    = errors.New("frame id is not increasing")
	ErrBadSnapshot   = errors.New("malformed decal snapshot")
)

// DecalConfig carries the receiver and total decal budgets.
type DecalConfig struct {
	MaxDecalsPerReceiver int
	MaxDecalsTotal       int
	DefaultLifeFrames    int
}

// DecalSpec is one decal projection submitted for registration.
type DecalSpec struct {
	DecalID    string
	ReceiverID string
	Priority   int
	Projection [4]float64
	LifeFrames int
}

// DecalInfo is the retained state of one decal.
type DecalInfo struct {
	DecalID         string
	ReceiverID      string
	Priority        int
	Projection      [4]float64
	Sequence        uint64
	ExpiresAtFrame  uint64
	RemainingFrames int
}

// ReceiverLayers is the ordered decal stack of one receiving surface.
type ReceiverLayers struct {
	ReceiverID string
	Decals     []DecalInfo
}

// AdvanceResult reports one frame advance.
type AdvanceResult struct {
	Frame   uint64
	Frames  int
	Expired int
	Active  int
}

// DecalStats reports cumulative counters.
type DecalStats struct {
	FramesAdvanced uint64
	Registrations  int
	Rejections     int
	Evictions      int
	Expirations    int
	Removals       int
}

// decal is the internal mutable record for one registered decal.
type decal struct {
	id         string
	receiver   string
	priority   int
	projection [4]float64
	sequence   uint64
	expiresAt  uint64
}

// DecalCompositor owns decal stacks per receiving surface.
type DecalCompositor struct {
	cfg       DecalConfig
	mu        sync.Mutex
	frame     uint64
	nextSeq   uint64
	decals    map[string]*decal
	receivers map[string][]*decal
	stats     DecalStats
}

// NewDecalCompositor builds an empty compositor with the given budgets.
func NewDecalCompositor(cfg DecalConfig) *DecalCompositor {
	return &DecalCompositor{
		cfg:       cfg,
		decals:    make(map[string]*decal),
		receivers: make(map[string][]*decal),
	}
}

// Config returns the budgets the compositor was built with.
func (c *DecalCompositor) Config() DecalConfig {
	return c.cfg
}

func (c *DecalCompositor) validConfig() bool {
	return c.cfg.MaxDecalsPerReceiver > 0 &&
		c.cfg.MaxDecalsTotal > 0 &&
		c.cfg.DefaultLifeFrames > 0
}

func validProjection(p [4]float64) bool {
	for _, v := range p {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	if p[2] <= 0 || p[3] <= 0 {
		return false
	}
	return p[0] >= 0 && p[1] >= 0 && p[0]+p[2] <= 1 && p[1]+p[3] <= 1
}

// Register adds one decal to a receiving surface.
func (c *DecalCompositor) Register(spec DecalSpec) (DecalInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.validConfig() {
		c.stats.Rejections++
		return DecalInfo{}, ErrBadConfig
	}
	id := strings.TrimSpace(spec.DecalID)
	receiver := strings.TrimSpace(spec.ReceiverID)
	if id == "" || receiver == "" || spec.LifeFrames < 0 || !validProjection(spec.Projection) {
		c.stats.Rejections++
		return DecalInfo{}, ErrBadDecal
	}
	if _, exists := c.decals[id]; exists {
		c.stats.Rejections++
		return DecalInfo{}, ErrDecalExists
	}

	stack := c.receivers[receiver]
	if len(stack) >= c.cfg.MaxDecalsPerReceiver {
		weakest := 0
		for i := 1; i < len(stack); i++ {
			if stack[i].priority < stack[weakest].priority ||
				(stack[i].priority == stack[weakest].priority && stack[i].sequence < stack[weakest].sequence) {
				weakest = i
			}
		}
		if spec.Priority <= stack[weakest].priority {
			c.stats.Rejections++
			return DecalInfo{}, ErrReceiverFull
		}
		evicted := stack[weakest]
		stack = append(stack[:weakest], stack[weakest+1:]...)
		delete(c.decals, evicted.id)
		c.stats.Evictions++
	} else if len(c.decals) >= c.cfg.MaxDecalsTotal {
		c.stats.Rejections++
		return DecalInfo{}, ErrTotalBudget
	}

	life := spec.LifeFrames
	if life == 0 {
		life = c.cfg.DefaultLifeFrames
	}
	c.nextSeq++
	d := &decal{
		id:         id,
		receiver:   receiver,
		priority:   spec.Priority,
		projection: spec.Projection,
		sequence:   c.nextSeq,
		expiresAt:  c.frame + uint64(life),
	}
	c.decals[id] = d
	c.receivers[receiver] = append(stack, d)
	c.stats.Registrations++
	return c.infoLocked(d), nil
}

func (c *DecalCompositor) infoLocked(d *decal) DecalInfo {
	remaining := 0
	if d.expiresAt > c.frame {
		remaining = int(d.expiresAt - c.frame)
	}
	return DecalInfo{
		DecalID:         d.id,
		ReceiverID:      d.receiver,
		Priority:        d.priority,
		Projection:      d.projection,
		Sequence:        d.sequence,
		ExpiresAtFrame:  d.expiresAt,
		RemainingFrames: remaining,
	}
}

// Remove drops one decal by id.
func (c *DecalCompositor) Remove(decalID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	d, exists := c.decals[decalID]
	if !exists {
		return ErrDecalNotFound
	}
	delete(c.decals, decalID)
	stack := c.receivers[d.receiver]
	for i, entry := range stack {
		if entry == d {
			stack = append(stack[:i], stack[i+1:]...)
			break
		}
	}
	if len(stack) == 0 {
		delete(c.receivers, d.receiver)
	} else {
		c.receivers[d.receiver] = stack
	}
	c.stats.Removals++
	return nil
}

// Advance moves the compositor to a later logical frame.
func (c *DecalCompositor) Advance(frameID uint64) (AdvanceResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frameID == 0 || frameID <= c.frame {
		return AdvanceResult{}, ErrFrameOrder
	}
	delta := frameID - c.frame
	expired := 0
	for id, d := range c.decals {
		if d.expiresAt <= frameID {
			delete(c.decals, id)
			stack := c.receivers[d.receiver]
			for i, entry := range stack {
				if entry == d {
					stack = append(stack[:i], stack[i+1:]...)
					break
				}
			}
			if len(stack) == 0 {
				delete(c.receivers, d.receiver)
			} else {
				c.receivers[d.receiver] = stack
			}
			expired++
		}
	}
	c.frame = frameID
	c.stats.FramesAdvanced += delta
	c.stats.Expirations += expired
	return AdvanceResult{
		Frame:   frameID,
		Frames:  int(delta),
		Expired: expired,
		Active:  len(c.decals),
	}, nil
}

// ReceiverLayers returns the ordered decal stack of one receiver.
func (c *DecalCompositor) ReceiverLayers(receiverID string) (ReceiverLayers, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	stack, exists := c.receivers[receiverID]
	if !exists || len(stack) == 0 {
		return ReceiverLayers{}, false
	}
	ordered := make([]*decal, len(stack))
	copy(ordered, stack)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].priority != ordered[j].priority {
			return ordered[i].priority > ordered[j].priority
		}
		return ordered[i].sequence < ordered[j].sequence
	})
	layers := ReceiverLayers{ReceiverID: receiverID, Decals: make([]DecalInfo, len(ordered))}
	for i, d := range ordered {
		layers.Decals[i] = c.infoLocked(d)
	}
	return layers, true
}

// DecalInfo returns one decal by id.
func (c *DecalCompositor) DecalInfo(decalID string) (DecalInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	d, exists := c.decals[decalID]
	if !exists {
		return DecalInfo{}, false
	}
	return c.infoLocked(d), true
}

// DecalCount returns the number of retained decals.
func (c *DecalCompositor) DecalCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.decals)
}

// ReceiverCount returns the number of receivers that hold decals.
func (c *DecalCompositor) ReceiverCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.receivers)
}

// Stats returns cumulative counters.
func (c *DecalCompositor) Stats() DecalStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

type snapshotDecal struct {
	DecalID    string     `json:"decal_id"`
	ReceiverID string     `json:"receiver_id"`
	Priority   int        `json:"priority"`
	Projection [4]float64 `json:"projection"`
	Sequence   uint64     `json:"sequence"`
	ExpiresAt  uint64     `json:"expires_at"`
}

type snapshot struct {
	Version  int             `json:"version"`
	Config   DecalConfig     `json:"config"`
	Frame    uint64          `json:"frame"`
	NextSeq  uint64          `json:"next_seq"`
	Stats    DecalStats      `json:"stats"`
	Decals   []snapshotDecal `json:"decals"`
}

// Snapshot exports every decal together with the logical frame.
func (c *DecalCompositor) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := snapshot{
		Version: 1,
		Config:  c.cfg,
		Frame:   c.frame,
		NextSeq: c.nextSeq,
		Stats:   c.stats,
		Decals:  make([]snapshotDecal, 0, len(c.decals)),
	}
	for _, d := range c.decals {
		snap.Decals = append(snap.Decals, snapshotDecal{
			DecalID:    d.id,
			ReceiverID: d.receiver,
			Priority:   d.priority,
			Projection: d.projection,
			Sequence:   d.sequence,
			ExpiresAt:  d.expiresAt,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole compositor from a snapshot.
func (c *DecalCompositor) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != 1 || snap.Config.MaxDecalsPerReceiver <= 0 ||
		snap.Config.MaxDecalsTotal <= 0 || snap.Config.DefaultLifeFrames <= 0 {
		return ErrBadSnapshot
	}

	decals := make(map[string]*decal, len(snap.Decals))
	receivers := make(map[string][]*decal)
	maxSeq := snap.NextSeq
	for _, sd := range snap.Decals {
		id := strings.TrimSpace(sd.DecalID)
		receiver := strings.TrimSpace(sd.ReceiverID)
		if id == "" || receiver == "" || !validProjection(sd.Projection) {
			return ErrBadSnapshot
		}
		if _, dup := decals[id]; dup {
			return ErrBadSnapshot
		}
		if sd.ExpiresAt <= snap.Frame {
			continue
		}
		d := &decal{
			id:         id,
			receiver:   receiver,
			priority:   sd.Priority,
			projection: sd.Projection,
			sequence:   sd.Sequence,
			expiresAt:  sd.ExpiresAt,
		}
		decals[id] = d
		receivers[receiver] = append(receivers[receiver], d)
		if d.sequence > maxSeq {
			maxSeq = d.sequence
		}
	}
	if len(decals) > snap.Config.MaxDecalsTotal {
		return ErrBadSnapshot
	}
	for receiver, stack := range receivers {
		if len(stack) > snap.Config.MaxDecalsPerReceiver {
			return ErrBadSnapshot
		}
		sort.SliceStable(stack, func(i, j int) bool { return stack[i].sequence < stack[j].sequence })
		receivers[receiver] = stack
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = snap.Config
	c.frame = snap.Frame
	c.nextSeq = maxSeq
	c.stats = snap.Stats
	c.decals = decals
	c.receivers = receivers
	return nil
}

// Reset clears every decal, the frame and the counters while keeping the config.
func (c *DecalCompositor) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.frame = 0
	c.nextSeq = 0
	c.stats = DecalStats{}
	c.decals = make(map[string]*decal)
	c.receivers = make(map[string][]*decal)
}
