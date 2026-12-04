package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while registering textures and committing frame plans.
var (
	ErrInvalidConfig    = errors.New("invalid residency config")
	ErrInvalidTexture   = errors.New("invalid texture descriptor")
	ErrDuplicateTexture = errors.New("texture already registered")
	ErrResidentBudget   = errors.New("resident byte budget exhausted")
	ErrFrameOrder       = errors.New("frame order violation")
	ErrUnknownTexture   = errors.New("unknown texture")
	ErrInvalidMip       = errors.New("invalid mip level")
	ErrBadSnapshot      = errors.New("malformed residency snapshot")
)

// ResidencyConfig carries the per-frame and total budgets.
type ResidencyConfig struct {
	MaxResidentBytes       int
	MaxUploadsPerFrame     int
	MaxUploadBytesPerFrame int
	HysteresisFrames       int
}

// TextureDesc describes one texture and its mip level sizes.
type TextureDesc struct {
	ID       string
	MipSizes []int
	Priority int
	StartMip int
}

// StreamRequest asks for one mip level of a registered texture.
type StreamRequest struct {
	TextureID string
	Mip       int
}

// Upload records one committed promotion of a texture.
type Upload struct {
	TextureID string
	FromMip   int
	ToMip     int
	Levels    int
	Bytes     int
}

// Eviction records one committed downgrade or reclaim of a texture.
type Eviction struct {
	TextureID string
	FromMip   int
	ToMip     int
	Bytes     int
}

// FramePlan is the committed result of one Resolve call.
type FramePlan struct {
	Frame         int
	Uploads       []Upload
	Evictions     []Eviction
	Deferred      []StreamRequest
	ResidentBytes int
}

type textureState struct {
	id         string
	mipSizes   []int
	priority   int
	startMip   int
	curMip     int
	hysteresis int
}

// TextureResidencyPlanner owns texture residency and per-frame requests.
type TextureResidencyPlanner struct {
	cfg           ResidencyConfig
	mu            sync.Mutex
	textures      map[string]*textureState
	frame         int
	pending       map[string]int
	deferred      []StreamRequest
	residentBytes int
	resolved      bool
	lastPlan      FramePlan
}

// NewTextureResidencyPlanner validates the budgets and builds a planner.
func NewTextureResidencyPlanner(cfg ResidencyConfig) (*TextureResidencyPlanner, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &TextureResidencyPlanner{
		cfg:      cfg,
		textures: make(map[string]*textureState),
		pending:  make(map[string]int),
	}, nil
}

// Config returns the budgets the planner was built with.
func (p *TextureResidencyPlanner) Config() ResidencyConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Register validates and adds one texture at its starting mip level.
func (p *TextureResidencyPlanner) Register(d TextureDesc) error {
	if d.ID == "" || len(d.MipSizes) == 0 || d.Priority < 0 || d.StartMip < 0 || d.StartMip >= len(d.MipSizes) {
		return ErrInvalidTexture
	}
	for _, size := range d.MipSizes {
		if size <= 0 {
			return ErrInvalidTexture
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.textures[d.ID]; exists {
		return ErrDuplicateTexture
	}
	initialBytes := d.MipSizes[d.StartMip]
	if initialBytes > p.cfg.MaxResidentBytes-p.residentBytes {
		return ErrResidentBudget
	}

	sizes := append([]int(nil), d.MipSizes...)
	p.textures[d.ID] = &textureState{
		id:       d.ID,
		mipSizes: sizes,
		priority: d.Priority,
		startMip: d.StartMip,
		curMip:   d.StartMip,
	}
	p.residentBytes += initialBytes
	return nil
}

// Registered returns every registered texture identifier in sorted order.
func (p *TextureResidencyPlanner) Registered() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return sortedIDs(p.textures)
}

// BeginFrame opens the given logical frame.
func (p *TextureResidencyPlanner) BeginFrame(frame int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if frame < p.frame {
		return ErrFrameOrder
	}
	if frame == p.frame {
		return nil
	}
	p.frame = frame
	p.resolved = false
	p.lastPlan = FramePlan{}
	return nil
}

// Request records one mip request for the current frame.
func (p *TextureResidencyPlanner) Request(req StreamRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.textures[req.TextureID]
	if !ok {
		return ErrUnknownTexture
	}
	if req.Mip < 0 || req.Mip >= len(st.mipSizes) {
		return ErrInvalidMip
	}
	mergeFinest(p.pending, req.TextureID, req.Mip)
	return nil
}

// Resolve commits the uploads and evictions selected for the current frame.
func (p *TextureResidencyPlanner) Resolve() (FramePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.resolved {
		return copyPlan(p.lastPlan), nil
	}

	work := p.cloneTextures()
	requests := make(map[string]int)
	for _, req := range p.deferred {
		mergeFinest(requests, req.TextureID, req.Mip)
	}
	for id, mip := range p.pending {
		mergeFinest(requests, id, mip)
	}

	plan := FramePlan{Frame: p.frame}
	total := p.residentBytes
	uploadLevels := 0
	uploadBytes := 0

	counterMip := make(map[string]int, len(work))
	oldHysteresis := make(map[string]int, len(work))
	for id, st := range work {
		counterMip[id] = st.curMip
		oldHysteresis[id] = st.hysteresis
		st.hysteresis = 0
	}

	for _, id := range sortedIDs(work) {
		target, requested := requests[id]
		if !requested || target <= counterMip[id] {
			continue
		}
		st := work[id]
		counter := 1
		if oldHysteresis[id] > 0 {
			counter = oldHysteresis[id] + 1
		}
		if p.cfg.HysteresisFrames == 0 || counter >= p.cfg.HysteresisFrames {
			from := st.curMip
			total -= st.mipSizes[from]
			st.curMip = target
			total += st.mipSizes[target]
			st.hysteresis = 0
			plan.Evictions = append(plan.Evictions, Eviction{
				TextureID: id,
				FromMip:   from,
				ToMip:     target,
				Bytes:     downgradeBytes(st, target),
			})
		} else {
			st.hysteresis = counter
		}
	}

	type promotion struct {
		id       string
		priority int
	}
	promotions := make([]promotion, 0, len(requests))
	for id := range requests {
		st := work[id]
		if requests[id] < st.curMip {
			promotions = append(promotions, promotion{id: id, priority: st.priority})
		}
	}
	sort.Slice(promotions, func(i, j int) bool {
		if promotions[i].priority != promotions[j].priority {
			return promotions[i].priority > promotions[j].priority
		}
		return promotions[i].id < promotions[j].id
	})

	for _, candidate := range promotions {
		id := candidate.id
		st := work[id]
		target := requests[id]
		if target >= st.curMip {
			continue
		}

		from := st.curMip
		levels := from - target
		bytes := mipBytes(st.mipSizes, target, from)
		if levels > p.cfg.MaxUploadsPerFrame-uploadLevels ||
			bytes > p.cfg.MaxUploadBytesPerFrame-uploadBytes {
			plan.Deferred = append(plan.Deferred, StreamRequest{TextureID: id, Mip: target})
			continue
		}

		targetBytes := st.mipSizes[target]
		newTotal := total - st.mipSizes[from] + targetBytes
		if newTotal > p.cfg.MaxResidentBytes {
			for _, otherID := range reclaimOrder(work) {
				if otherID == id {
					continue
				}
				other := work[otherID]
				coarsest := len(other.mipSizes) - 1
				if other.curMip == coarsest {
					continue
				}
				release := other.mipSizes[other.curMip] - other.mipSizes[coarsest]
				if release <= 0 {
					continue
				}
				fromMip := other.curMip
				other.curMip = coarsest
				total -= release
				plan.Evictions = append(plan.Evictions, Eviction{
					TextureID: otherID,
					FromMip:   fromMip,
					ToMip:     coarsest,
					Bytes:     release,
				})
				newTotal = total - st.mipSizes[from] + targetBytes
				if newTotal <= p.cfg.MaxResidentBytes {
					break
				}
			}
			if newTotal > p.cfg.MaxResidentBytes {
				plan.Deferred = append(plan.Deferred, StreamRequest{TextureID: id, Mip: target})
				continue
			}
		}

		st.curMip = target
		total = newTotal
		uploadLevels += levels
		uploadBytes += bytes
		plan.Uploads = append(plan.Uploads, Upload{
			TextureID: id,
			FromMip:   from,
			ToMip:     target,
			Levels:    levels,
			Bytes:     bytes,
		})
	}

	p.textures = work
	p.residentBytes = total
	p.pending = make(map[string]int)
	p.deferred = append([]StreamRequest(nil), plan.Deferred...)
	p.resolved = true
	plan.ResidentBytes = total
	p.lastPlan = copyPlan(plan)
	return copyPlan(plan), nil
}

// ResidentMip returns the committed resident mip level of one texture.
func (p *TextureResidencyPlanner) ResidentMip(id string) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.textures[id]
	if !ok {
		return 0, false
	}
	return st.curMip, true
}

// ResidentBytes returns the total committed resident bytes.
func (p *TextureResidencyPlanner) ResidentBytes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.residentBytes
}

// Frame returns the current logical frame number.
func (p *TextureResidencyPlanner) Frame() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.frame
}

// Snapshot exports textures, residency, hysteresis counters and deferred work.
func (p *TextureResidencyPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	textures := make([]snapshotTexture, 0, len(p.textures))
	for _, id := range sortedIDs(p.textures) {
		st := p.textures[id]
		textures = append(textures, snapshotTexture{
			ID:          st.id,
			MipSizes:    append([]int(nil), st.mipSizes...),
			Priority:    st.priority,
			StartMip:    st.startMip,
			ResidentMip: st.curMip,
			Hysteresis:  st.hysteresis,
		})
	}

	requests := make([]StreamRequest, 0, len(p.pending))
	for _, id := range sortedRequestIDs(p.pending) {
		requests = append(requests, StreamRequest{TextureID: id, Mip: p.pending[id]})
	}

	snap := plannerSnapshot{
		Version:  snapshotVersion,
		Frame:    p.frame,
		Textures: textures,
		Pending:  requests,
		Deferred: append([]StreamRequest(nil), p.deferred...),
		Resolved: p.resolved,
	}
	if p.resolved {
		last := copyPlan(p.lastPlan)
		snap.LastPlan = &last
	}
	return json.Marshal(snap)
}

// Restore replaces the planner state from a snapshot.
func (p *TextureResidencyPlanner) Restore(data []byte) error {
	cfg := p.Config()
	var snap plannerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion || !validConfig(cfg) || snap.Frame < 0 {
		return ErrBadSnapshot
	}

	work := make(map[string]*textureState, len(snap.Textures))
	total := 0
	for _, serialized := range snap.Textures {
		if serialized.ID == "" || len(serialized.MipSizes) == 0 || serialized.Priority < 0 ||
			serialized.StartMip < 0 || serialized.StartMip >= len(serialized.MipSizes) ||
			serialized.ResidentMip < 0 || serialized.ResidentMip >= len(serialized.MipSizes) ||
			serialized.Hysteresis < 0 {
			return ErrBadSnapshot
		}
		if _, duplicates := work[serialized.ID]; duplicates {
			return ErrBadSnapshot
		}
		for _, size := range serialized.MipSizes {
			if size <= 0 {
				return ErrBadSnapshot
			}
		}
		if serialized.MipSizes[serialized.ResidentMip] > cfg.MaxResidentBytes-total {
			return ErrBadSnapshot
		}
		total += serialized.MipSizes[serialized.ResidentMip]
		work[serialized.ID] = &textureState{
			id:         serialized.ID,
			mipSizes:   append([]int(nil), serialized.MipSizes...),
			priority:   serialized.Priority,
			startMip:   serialized.StartMip,
			curMip:     serialized.ResidentMip,
			hysteresis: serialized.Hysteresis,
		}
	}

	pending := make(map[string]int)
	for _, req := range snap.Pending {
		st, ok := work[req.TextureID]
		if !ok || req.Mip < 0 || req.Mip >= len(st.mipSizes) {
			return ErrBadSnapshot
		}
		mergeFinest(pending, req.TextureID, req.Mip)
	}
	deferred := make([]StreamRequest, 0, len(snap.Deferred))
	for _, req := range snap.Deferred {
		st, ok := work[req.TextureID]
		if !ok || req.Mip < 0 || req.Mip >= len(st.mipSizes) {
			return ErrBadSnapshot
		}
		deferred = append(deferred, req)
	}

	var lastPlan FramePlan
	if snap.Resolved {
		if snap.LastPlan == nil || snap.LastPlan.Frame != snap.Frame ||
			snap.LastPlan.ResidentBytes != total {
			return ErrBadSnapshot
		}
		lastPlan = copyPlan(*snap.LastPlan)
		if !validPlan(lastPlan, work) {
			return ErrBadSnapshot
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.textures = work
	p.frame = snap.Frame
	p.pending = pending
	p.deferred = deferred
	p.residentBytes = total
	p.resolved = snap.Resolved
	p.lastPlan = lastPlan
	return nil
}

const snapshotVersion = 1

type snapshotTexture struct {
	ID          string `json:"id"`
	MipSizes    []int  `json:"mipSizes"`
	Priority    int    `json:"priority"`
	StartMip    int    `json:"startMip"`
	ResidentMip int    `json:"residentMip"`
	Hysteresis  int    `json:"hysteresis"`
}

type plannerSnapshot struct {
	Version  int               `json:"version"`
	Frame    int               `json:"frame"`
	Textures []snapshotTexture `json:"textures"`
	Pending  []StreamRequest   `json:"pending,omitempty"`
	Deferred []StreamRequest   `json:"deferred"`
	Resolved bool              `json:"resolved"`
	LastPlan *FramePlan        `json:"lastPlan,omitempty"`
}

func validateConfig(cfg ResidencyConfig) error {
	if !validConfig(cfg) {
		return ErrInvalidConfig
	}
	return nil
}

func validConfig(cfg ResidencyConfig) bool {
	return cfg.MaxResidentBytes > 0 &&
		cfg.MaxUploadsPerFrame > 0 &&
		cfg.MaxUploadBytesPerFrame > 0 &&
		cfg.HysteresisFrames >= 0
}

func (p *TextureResidencyPlanner) cloneTextures() map[string]*textureState {
	work := make(map[string]*textureState, len(p.textures))
	for id, st := range p.textures {
		work[id] = &textureState{
			id:         st.id,
			mipSizes:   append([]int(nil), st.mipSizes...),
			priority:   st.priority,
			startMip:   st.startMip,
			curMip:     st.curMip,
			hysteresis: st.hysteresis,
		}
	}
	return work
}

func sortedIDs(textures map[string]*textureState) []string {
	ids := make([]string, 0, len(textures))
	for id := range textures {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedRequestIDs(requests map[string]int) []string {
	ids := make([]string, 0, len(requests))
	for id := range requests {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func mergeFinest(requests map[string]int, id string, mip int) {
	current, exists := requests[id]
	if !exists || mip < current {
		requests[id] = mip
	}
}

func reclaimOrder(textures map[string]*textureState) []string {
	ids := sortedIDs(textures)
	sort.Slice(ids, func(i, j int) bool {
		left := textures[ids[i]]
		right := textures[ids[j]]
		if left.priority != right.priority {
			return left.priority < right.priority
		}
		return left.id < right.id
	})
	return ids
}

func mipBytes(sizes []int, from, to int) int {
	total := 0
	for mip := from; mip < to; mip++ {
		total += sizes[mip]
	}
	return total
}

func downgradeBytes(st *textureState, target int) int {
	return mipBytes(st.mipSizes, target, len(st.mipSizes))
}

func copyPlan(plan FramePlan) FramePlan {
	plan.Uploads = append([]Upload(nil), plan.Uploads...)
	plan.Evictions = append([]Eviction(nil), plan.Evictions...)
	plan.Deferred = append([]StreamRequest(nil), plan.Deferred...)
	return plan
}

func validPlan(plan FramePlan, textures map[string]*textureState) bool {
	for _, upload := range plan.Uploads {
		st, ok := textures[upload.TextureID]
		if !ok || upload.FromMip < 0 || upload.FromMip >= len(st.mipSizes) ||
			upload.ToMip < 0 || upload.ToMip >= len(st.mipSizes) ||
			upload.Levels < 0 || upload.Bytes < 0 {
			return false
		}
	}
	for _, eviction := range plan.Evictions {
		st, ok := textures[eviction.TextureID]
		if !ok || eviction.FromMip < 0 || eviction.FromMip >= len(st.mipSizes) ||
			eviction.ToMip < 0 || eviction.ToMip >= len(st.mipSizes) ||
			eviction.Bytes < 0 {
			return false
		}
	}
	for _, req := range plan.Deferred {
		st, ok := textures[req.TextureID]
		if !ok || req.Mip < 0 || req.Mip >= len(st.mipSizes) {
			return false
		}
	}
	return true
}
