package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"sync"
)

var (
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

type snapshotData struct {
	Version      int         `json:"version"`
	Width        int         `json:"width"`
	Height       int         `json:"height"`
	MaxSpan      int         `json:"max_span"`
	Budget       int         `json:"budget"`
	CurrentFrame int         `json:"current_frame"`
	BuiltFrame   int         `json:"built_frame"`
	QueryCount   int         `json:"query_count"`
	Stats        CullerStats `json:"stats"`
	LayerWidths  []int       `json:"layer_widths"`
	LayerHeights []int       `json:"layer_heights"`
	Pyramid      [][]float64 `json:"pyramid"`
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

func isPowerOfTwo(value int) bool {
	return value > 0 && value&(value-1) == 0
}

func pyramidLevelCount(width, height int) int {
	maxEdge := width
	if height > maxEdge {
		maxEdge = height
	}
	return bits.Len(uint(maxEdge))
}

func pyramidDimension(size, level int) int {
	dimension := size >> level
	if dimension < 1 {
		return 1
	}
	return dimension
}

func buildHiZPyramid(width, height int, depths []float64) ([][]float64, []int, []int, error) {
	if len(depths) != width*height {
		return nil, nil, nil, ErrDepthCount
	}
	for _, depth := range depths {
		if math.IsNaN(depth) || math.IsInf(depth, 0) || depth < 0 || depth > 1 {
			return nil, nil, nil, ErrInvalidDepth
		}
	}

	levelCount := pyramidLevelCount(width, height)
	pyramid := make([][]float64, levelCount)
	layerWidths := make([]int, levelCount)
	layerHeights := make([]int, levelCount)

	finest := make([]float64, len(depths))
	copy(finest, depths)
	pyramid[0] = finest
	layerWidths[0] = width
	layerHeights[0] = height

	for level := 1; level < levelCount; level++ {
		previousWidth := layerWidths[level-1]
		previousHeight := layerHeights[level-1]
		currentWidth := pyramidDimension(width, level)
		currentHeight := pyramidDimension(height, level)
		current := make([]float64, currentWidth*currentHeight)

		for y := 0; y < currentHeight; y++ {
			for x := 0; x < currentWidth; x++ {
				x0 := x * 2
				y0 := y * 2
				x1 := x0 + 1
				y1 := y0 + 1
				if x1 >= previousWidth {
					x1 = previousWidth - 1
				}
				if y1 >= previousHeight {
					y1 = previousHeight - 1
				}

				maxDepth := 0.0
				for tileY := y0; tileY <= y1; tileY++ {
					row := tileY * previousWidth
					for tileX := x0; tileX <= x1; tileX++ {
						depth := pyramid[level-1][row+tileX]
						if depth > maxDepth {
							maxDepth = depth
						}
					}
				}
				current[y*currentWidth+x] = maxDepth
			}
		}

		pyramid[level] = current
		layerWidths[level] = currentWidth
		layerHeights[level] = currentHeight
	}

	return pyramid, layerWidths, layerHeights, nil
}

func normalizeRect(rect Rect) Rect {
	if rect.X0 > rect.X1 {
		rect.X0, rect.X1 = rect.X1, rect.X0
	}
	if rect.Y0 > rect.Y1 {
		rect.Y0, rect.Y1 = rect.Y1, rect.Y0
	}
	return rect
}

func intersectScreenRect(rect Rect, width, height int) (Rect, bool) {
	x0 := rect.X0
	y0 := rect.Y0
	x1 := rect.X1
	y1 := rect.Y1
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > width-1 {
		x1 = width - 1
	}
	if y1 > height-1 {
		y1 = height - 1
	}
	if x0 > x1 || y0 > y1 {
		return Rect{}, false
	}
	return Rect{X0: x0, Y0: y0, X1: x1, Y1: y1}, true
}

func maxTileDepth(layer []float64, width int, tiles Rect) float64 {
	maxDepth := 0.0
	for y := tiles.Y0; y <= tiles.Y1; y++ {
		row := y * width
		for x := tiles.X0; x <= tiles.X1; x++ {
			depth := layer[row+x]
			if depth > maxDepth {
				maxDepth = depth
			}
		}
	}
	return maxDepth
}

func validateSnapshotData(snapshot *snapshotData) error {
	if snapshot.Version != 1 {
		return ErrSnapshot
	}
	if !isPowerOfTwo(snapshot.Width) || !isPowerOfTwo(snapshot.Height) {
		return ErrSnapshot
	}
	if snapshot.MaxSpan < 1 || snapshot.Budget < 0 || snapshot.QueryCount < 0 {
		return ErrSnapshot
	}

	stats := snapshot.Stats
	if stats.Frames < 0 || stats.Queries < 0 || stats.Visible < 0 ||
		stats.Occluded < 0 || stats.Undecided < 0 ||
		stats.StaleRejects < 0 || stats.BudgetReject < 0 {
		return ErrSnapshot
	}
	if stats.Queries != stats.Visible+stats.Occluded+stats.Undecided {
		return ErrSnapshot
	}

	levelCount := pyramidLevelCount(snapshot.Width, snapshot.Height)
	if len(snapshot.Pyramid) != levelCount ||
		len(snapshot.LayerWidths) != levelCount ||
		len(snapshot.LayerHeights) != levelCount {
		return ErrSnapshot
	}

	for level := 0; level < levelCount; level++ {
		width := pyramidDimension(snapshot.Width, level)
		height := pyramidDimension(snapshot.Height, level)
		if snapshot.LayerWidths[level] != width || snapshot.LayerHeights[level] != height {
			return ErrSnapshot
		}
		layer := snapshot.Pyramid[level]
		if len(layer) != width*height {
			return ErrSnapshot
		}
		for _, depth := range layer {
			if math.IsNaN(depth) || math.IsInf(depth, 0) || depth < 0 || depth > 1 {
				return ErrSnapshot
			}
		}
	}

	return nil
}

// NewHiZVisibilityCuller returns a culler for a power of two depth grid.
func NewHiZVisibilityCuller(width, height, maxSpan, budget int) (*HiZVisibilityCuller, error) {
	if !isPowerOfTwo(width) || !isPowerOfTwo(height) {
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
	c.mu.Lock()
	defer c.mu.Unlock()

	pyramid, layerWidths, layerHeights, err := buildHiZPyramid(c.width, c.height, depths)
	if err != nil {
		return err
	}

	c.pyramid = pyramid
	c.layerWidths = layerWidths
	c.layerHeights = layerHeights
	c.builtFrame = frame
	c.currentFrame = frame
	c.queryCount = 0
	c.stats.Frames++
	return nil
}

// NextFrame advances the current frame without rebuilding the pyramid.
func (c *HiZVisibilityCuller) NextFrame(frame int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frame != c.currentFrame+1 {
		return ErrFrameOrder
	}
	c.currentFrame = frame
	c.queryCount = 0
	c.stats.Frames++
	return nil
}

func (c *HiZVisibilityCuller) pyramidFreshLocked() bool {
	frameDistance := c.currentFrame - c.builtFrame
	return frameDistance >= 0 && frameDistance <= 1
}

func (c *HiZVisibilityCuller) selectLayerLocked(screen Rect) (int, Rect) {
	for layer := 0; layer < len(c.pyramid); layer++ {
		tiles := Rect{
			X0: screen.X0 >> layer,
			Y0: screen.Y0 >> layer,
			X1: screen.X1 >> layer,
			Y1: screen.Y1 >> layer,
		}
		coveredX := tiles.X1 - tiles.X0 + 1
		coveredY := tiles.Y1 - tiles.Y0 + 1
		if coveredX <= c.maxSpan && coveredY <= c.maxSpan {
			return layer, tiles
		}
	}

	top := len(c.pyramid) - 1
	return top, Rect{X0: 0, Y0: 0, X1: 0, Y1: 0}
}

// Test answers one occlusion query for an object bound.
func (c *HiZVisibilityCuller) Test(b Bounds) (Verdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rect := normalizeRect(b.Rect)
	screen, onScreen := intersectScreenRect(rect, c.width, c.height)
	if !onScreen {
		if c.queryCount >= c.budget {
			c.stats.Queries++
			c.stats.Undecided++
			c.stats.BudgetReject++
			return VerdictUndecided, nil
		}
		c.queryCount++
		c.stats.Queries++
		c.stats.Visible++
		return VerdictVisible, nil
	}

	if len(c.pyramid) == 0 {
		return VerdictVisible, ErrNoPyramid
	}
	if !c.pyramidFreshLocked() {
		c.stats.StaleRejects++
		return VerdictVisible, ErrStalePyramid
	}
	if c.queryCount >= c.budget {
		c.stats.Queries++
		c.stats.Undecided++
		c.stats.BudgetReject++
		return VerdictUndecided, nil
	}

	layer, tiles := c.selectLayerLocked(screen)
	maxDepth := maxTileDepth(c.pyramid[layer], c.layerWidths[layer], tiles)

	c.queryCount++
	c.stats.Queries++
	if b.NearDepth > maxDepth {
		c.stats.Occluded++
		return VerdictOccluded, nil
	}
	c.stats.Visible++
	return VerdictVisible, nil
}

// LayerFor returns the selected pyramid layer and covered tile rectangle.
func (c *HiZVisibilityCuller) LayerFor(r Rect) (int, Rect, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rect := normalizeRect(r)
	screen, onScreen := intersectScreenRect(rect, c.width, c.height)
	if !onScreen {
		return 0, Rect{}, ErrLayerRange
	}
	if len(c.pyramid) == 0 {
		return 0, Rect{}, ErrNoPyramid
	}
	layer, tiles := c.selectLayerLocked(screen)
	return layer, tiles, nil
}

// DepthAt returns one stored maximum depth of a pyramid layer.
func (c *HiZVisibilityCuller) DepthAt(layer, x, y int) (float64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if layer < 0 || layer >= len(c.pyramid) {
		return 0, ErrLayerRange
	}
	width := c.layerWidths[layer]
	height := c.layerHeights[layer]
	if x < 0 || y < 0 || x >= width || y >= height {
		return 0, ErrLayerRange
	}
	return c.pyramid[layer][y*width+x], nil
}

// LayerCount returns the number of pyramid layers.
func (c *HiZVisibilityCuller) LayerCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pyramid)
}

// Invalidate drops the current pyramid.
func (c *HiZVisibilityCuller) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.pyramid = nil
	c.layerWidths = nil
	c.layerHeights = nil
	c.builtFrame = -1
	c.queryCount = 0
}

// SetBudget replaces the per frame query budget.
func (c *HiZVisibilityCuller) SetBudget(n int) error {
	if n < 0 {
		return ErrBudgetRange
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.budget = n
	return nil
}

// SetMaxSpan replaces the tile span bound used for layer selection.
func (c *HiZVisibilityCuller) SetMaxSpan(n int) error {
	if n < 1 {
		return ErrSpanRange
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxSpan = n
	return nil
}

// Snapshot serializes the culler state.
func (c *HiZVisibilityCuller) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := snapshotData{
		Version:      1,
		Width:        c.width,
		Height:       c.height,
		MaxSpan:      c.maxSpan,
		Budget:       c.budget,
		CurrentFrame: c.currentFrame,
		BuiltFrame:   c.builtFrame,
		QueryCount:   c.queryCount,
		Stats:        c.stats,
		LayerWidths:  append([]int(nil), c.layerWidths...),
		LayerHeights: append([]int(nil), c.layerHeights...),
		Pyramid:      make([][]float64, len(c.pyramid)),
	}
	for layer := range c.pyramid {
		snapshot.Pyramid[layer] = append([]float64(nil), c.pyramid[layer]...)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	return data, nil
}

// Restore replaces the culler state from a snapshot.
func (c *HiZVisibilityCuller) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	if err := validateSnapshotData(&snapshot); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.width = snapshot.Width
	c.height = snapshot.Height
	c.maxSpan = snapshot.MaxSpan
	c.budget = snapshot.Budget
	c.currentFrame = snapshot.CurrentFrame
	c.builtFrame = snapshot.BuiltFrame
	c.queryCount = snapshot.QueryCount
	c.stats = snapshot.Stats
	c.layerWidths = snapshot.LayerWidths
	c.layerHeights = snapshot.LayerHeights
	c.pyramid = snapshot.Pyramid
	return nil
}

// Stats returns a point in time view of the culler counters.
func (c *HiZVisibilityCuller) Stats() CullerStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}
