package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// TextureResidencyPlanner owns texture residency and per-frame requests.
type TextureResidencyPlanner struct {
	cfg ResidencyConfig
	mu  sync.Mutex
}

// NewTextureResidencyPlanner validates the budgets and builds a planner.
func NewTextureResidencyPlanner(cfg ResidencyConfig) (*TextureResidencyPlanner, error) {
	return nil, errNotImplemented
}

// Config returns the budgets the planner was built with.
func (p *TextureResidencyPlanner) Config() ResidencyConfig {
	return p.cfg
}

// Register validates and adds one texture at its starting mip level.
func (p *TextureResidencyPlanner) Register(d TextureDesc) error {
	return errNotImplemented
}

// Registered returns every registered texture identifier in sorted order.
func (p *TextureResidencyPlanner) Registered() []string {
	return nil
}

// BeginFrame opens the given logical frame.
func (p *TextureResidencyPlanner) BeginFrame(frame int) error {
	return errNotImplemented
}

// Request records one mip request for the current frame.
func (p *TextureResidencyPlanner) Request(req StreamRequest) error {
	return errNotImplemented
}

// Resolve commits the uploads and evictions selected for the current frame.
func (p *TextureResidencyPlanner) Resolve() (FramePlan, error) {
	return FramePlan{}, errNotImplemented
}

// ResidentMip returns the committed resident mip level of one texture.
func (p *TextureResidencyPlanner) ResidentMip(id string) (int, bool) {
	return 0, false
}

// ResidentBytes returns the total committed resident bytes.
func (p *TextureResidencyPlanner) ResidentBytes() int {
	return 0
}

// Frame returns the current logical frame number.
func (p *TextureResidencyPlanner) Frame() int {
	return 0
}

// Snapshot exports textures, residency, hysteresis counters and deferred work.
func (p *TextureResidencyPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner state from a snapshot.
func (p *TextureResidencyPlanner) Restore(data []byte) error {
	return errNotImplemented
}
