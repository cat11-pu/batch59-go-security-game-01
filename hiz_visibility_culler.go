package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidGrid  = errors.New("invalid depth grid")
	ErrDepthCount   = errors.New("depth count mismatch")
	ErrInvalidDepth = errors.New("invalid depth value")
	ErrFrameOrder   = errors.New("frame order violated")
	ErrNoPyramid    = errors.New("no depth pyramid")
	ErrStalePyramid = errors.New("stale depth pyramid")
	ErrLayerRange   = errors.New("layer or tile out of range")
	ErrBudgetRange  = errors.New("invalid query budget")
	ErrSpanRange    = errors.New("invalid span bound")
	ErrSnapshot     = errors.New("invalid snapshot")
)

// Rect is an inclusive tile or screen rectangle.
type Rect struct {
	X0 int
	Y0 int
	X1 int
	Y1 int
}

// Bounds is a screen rectangle with the nearest depth of the object.
type Bounds struct {
	Rect      Rect
	NearDepth float64
}

// Verdict is the outcome of one occlusion query.
type Verdict int

const (
	VerdictVisible Verdict = iota
	VerdictOccluded
	VerdictUndecided
)

// CullerStats is a point in time view of the culler counters.
type CullerStats struct {
	Frames       int
	Queries      int
	Visible      int
	Occluded     int
	Undecided    int
	StaleRejects int
	BudgetReject int
}

// HiZVisibilityCuller keeps a max depth pyramid and answers occlusion queries.
type HiZVisibilityCuller struct {
	mu           sync.Mutex
	width        int
	height       int
	maxSpan      int
	budget       int
	pyramid      [][]float64
	layerWidths  []int
	layerHeights []int
	builtFrame   int
	currentFrame int
	queryCount   int
	stats        CullerStats
}

// NewHiZVisibilityCuller returns a culler for a power of two depth grid.
func NewHiZVisibilityCuller(width, height, maxSpan, budget int) (*HiZVisibilityCuller, error) {
	if width <= 0 || height <= 0 || width&(width-1) != 0 || height&(height-1) != 0 {
		return nil, ErrInvalidGrid
	}
	if maxSpan < 1 {
		return nil, ErrSpanRange
	}
	if budget < 0 {
		return nil, ErrBudgetRange
	}
	return &HiZVisibilityCuller{
		width:        width,
		height:       height,
		maxSpan:      maxSpan,
		budget:       budget,
		builtFrame:   -1,
		currentFrame: -1,
	}, nil
}

// BeginFrame builds a new depth pyramid for the supplied frame.
func (c *HiZVisibilityCuller) BeginFrame(frame int, depths []float64) error {
	return errNotImplemented
}

// NextFrame advances the current frame without rebuilding the pyramid.
func (c *HiZVisibilityCuller) NextFrame(frame int) error {
	return errNotImplemented
}

// Test answers one occlusion query for an object bound.
func (c *HiZVisibilityCuller) Test(b Bounds) (Verdict, error) {
	return VerdictVisible, errNotImplemented
}

// LayerFor returns the selected pyramid layer and covered tile rectangle.
func (c *HiZVisibilityCuller) LayerFor(r Rect) (int, Rect, error) {
	return 0, Rect{}, errNotImplemented
}

// DepthAt returns one stored maximum depth of a pyramid layer.
func (c *HiZVisibilityCuller) DepthAt(layer, x, y int) (float64, error) {
	return 0, errNotImplemented
}

// LayerCount returns the number of pyramid layers.
func (c *HiZVisibilityCuller) LayerCount() int {
	return 0
}

// Invalidate drops the current pyramid.
func (c *HiZVisibilityCuller) Invalidate() {
}

// SetBudget replaces the per frame query budget.
func (c *HiZVisibilityCuller) SetBudget(n int) error {
	return errNotImplemented
}

// SetMaxSpan replaces the tile span bound used for layer selection.
func (c *HiZVisibilityCuller) SetMaxSpan(n int) error {
	return errNotImplemented
}

// Snapshot serializes the culler state.
func (c *HiZVisibilityCuller) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the culler state from a snapshot.
func (c *HiZVisibilityCuller) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a point in time view of the culler counters.
func (c *HiZVisibilityCuller) Stats() CullerStats {
	return CullerStats{}
}
