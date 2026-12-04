package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sentinel errors reported by the sealed memfd warden.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidConfig    = errors.New("invalid config")
	ErrUnknownSegment   = errors.New("unknown segment")
	ErrBudgetExceeded   = errors.New("owner budget exceeded")
	ErrWritableMappings = errors.New("writable mappings present")
	ErrSealedWrite      = errors.New("segment sealed against writes")
	ErrOutOfRange       = errors.New("range outside segment")
	ErrSealedGrow       = errors.New("segment sealed against growth")
	ErrSealedShrink     = errors.New("segment sealed against shrink")
	ErrUnknownMapping   = errors.New("unknown mapping")
	ErrMapped           = errors.New("segment still mapped")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

const (
	snapshotMagic   = "gsb/batch59-go-safety-sys-13/sealed-memfd-warden"
	snapshotVersion = 1

	segmentIDPrefix = "seg-"
	mappingIDPrefix = "map-"
)

// MemfdConfig carries the per-owner and per-segment limits.
type MemfdConfig struct {
	MaxBytesPerOwner    int64
	MaxSegmentsPerOwner int
	MaxSegmentBytes     int64
}

// SealSet is the additive set of seals held by a segment.
type SealSet struct {
	Write       bool `json:"write"`
	FutureWrite bool `json:"future_write"`
	Shrink      bool `json:"shrink"`
	Grow        bool `json:"grow"`
}

// Segment is the outward view of one sealed memory segment.
type Segment struct {
	ID               string
	Owner            string
	Size             int64
	Seals            SealSet
	WritableMappings int
}

// Mapping identifies one writable mapping of a segment.
type Mapping struct {
	ID        string
	SegmentID string
}

// BudgetUsage is one owner's current consumption.
type BudgetUsage struct {
	Bytes    int64
	Segments int
}

// MemfdStats aggregates the live segments and cumulative counters.
type MemfdStats struct {
	Segments         int
	Bytes            int64
	WritableMappings int
	SealAdds         int
	Released         int
}

// segmentRecord holds the mutable state of one live segment.
type segmentRecord struct {
	id       string
	owner    string
	size     int64
	seals    SealSet
	mappings map[string]struct{}
}

func (r *segmentRecord) view() Segment {
	return Segment{
		ID:               r.id,
		Owner:            r.owner,
		Size:             r.size,
		Seals:            r.seals,
		WritableMappings: len(r.mappings),
	}
}

// SealedMemfdWarden owns segments, seals and owner budgets.
type SealedMemfdWarden struct {
	cfg MemfdConfig
	mu  sync.Mutex

	segments       map[string]*segmentRecord
	usage          map[string]BudgetUsage
	nextSegmentSeq int64
	nextMappingSeq int64

	sealAdds int
	released int
}

// NewSealedMemfdWarden builds an empty warden with the given limits.
func NewSealedMemfdWarden(cfg MemfdConfig) *SealedMemfdWarden {
	return &SealedMemfdWarden{
		cfg:            cfg,
		segments:       make(map[string]*segmentRecord),
		usage:          make(map[string]BudgetUsage),
		nextSegmentSeq: 1,
		nextMappingSeq: 1,
	}
}

// Config returns the limits the warden was built with.
func (w *SealedMemfdWarden) Config() MemfdConfig {
	return w.cfg
}

func configValid(cfg MemfdConfig) bool {
	return cfg.MaxBytesPerOwner > 0 &&
		cfg.MaxSegmentsPerOwner > 0 &&
		cfg.MaxSegmentBytes > 0
}

func parseSeq(id, prefix string) (int64, bool) {
	number, ok := strings.CutPrefix(id, prefix)
	if !ok {
		return 0, false
	}
	seq, err := strconv.ParseInt(number, 10, 64)
	if err != nil || seq <= 0 {
		return 0, false
	}
	return seq, true
}

func segmentSeq(id string) int64 {
	seq, _ := parseSeq(id, segmentIDPrefix)
	return seq
}

// Create allocates one segment under an owner budget.
func (w *SealedMemfdWarden) Create(owner string, size int64, seals SealSet) (Segment, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.segments == nil {
		w.segments = make(map[string]*segmentRecord)
	}
	if w.usage == nil {
		w.usage = make(map[string]BudgetUsage)
	}
	if w.nextSegmentSeq <= 0 {
		w.nextSegmentSeq = 1
	}
	if w.nextMappingSeq <= 0 {
		w.nextMappingSeq = 1
	}

	if !configValid(w.cfg) {
		return Segment{}, ErrInvalidConfig
	}
	if owner == "" || size <= 0 || size > w.cfg.MaxSegmentBytes {
		return Segment{}, ErrInvalidRequest
	}

	used := w.usage[owner]
	if used.Segments >= w.cfg.MaxSegmentsPerOwner || used.Bytes+size > w.cfg.MaxBytesPerOwner {
		return Segment{}, ErrBudgetExceeded
	}

	segmentID := fmt.Sprintf("%s%d", segmentIDPrefix, w.nextSegmentSeq)
	w.nextSegmentSeq++

	record := &segmentRecord{
		id:       segmentID,
		owner:    owner,
		size:     size,
		seals:    seals,
		mappings: make(map[string]struct{}),
	}
	w.segments[segmentID] = record

	used.Bytes += size
	used.Segments++
	w.usage[owner] = used

	return record.view(), nil
}

// AddSeal adds seals to one segment. Seals are monotonic: the request is
// unioned with the existing set, and a fully repeated request succeeds.
func (w *SealedMemfdWarden) AddSeal(segmentID string, seals SealSet) (Segment, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.segments[segmentID]
	if !ok {
		return Segment{}, ErrUnknownSegment
	}

	next := record.seals
	next.Write = next.Write || seals.Write
	next.FutureWrite = next.FutureWrite || seals.FutureWrite
	next.Shrink = next.Shrink || seals.Shrink
	next.Grow = next.Grow || seals.Grow

	// Adjudicate the write seal against live writable mappings inside the
	// same critical section used by MapWritable. The two outcomes can
	// therefore never both succeed.
	if next.Write && len(record.mappings) > 0 {
		return Segment{}, ErrWritableMappings
	}

	added := 0
	if seals.Write && !record.seals.Write {
		added++
	}
	if seals.FutureWrite && !record.seals.FutureWrite {
		added++
	}
	if seals.Shrink && !record.seals.Shrink {
		added++
	}
	if seals.Grow && !record.seals.Grow {
		added++
	}

	record.seals = next
	w.sealAdds += added

	return record.view(), nil
}

// Write checks one direct write against the segment seals and bounds.
func (w *SealedMemfdWarden) Write(segmentID string, offset, length int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.segments[segmentID]
	if !ok {
		return ErrUnknownSegment
	}
	if record.seals.Write || record.seals.FutureWrite {
		return ErrSealedWrite
	}
	if offset < 0 || length < 0 || length > record.size-offset {
		return ErrOutOfRange
	}
	return nil
}

// Truncate resizes one segment subject to seals and owner budget.
func (w *SealedMemfdWarden) Truncate(segmentID string, size int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.segments[segmentID]
	if !ok {
		return ErrUnknownSegment
	}

	// Resizing to the current size is a no-op that seals never block.
	if size == record.size {
		return nil
	}

	if size > record.size {
		if record.seals.Grow {
			return ErrSealedGrow
		}
	} else {
		if record.seals.Shrink {
			return ErrSealedShrink
		}
	}

	if size <= 0 || size > w.cfg.MaxSegmentBytes {
		return ErrInvalidRequest
	}

	used := w.usage[record.owner]
	if size > record.size {
		delta := size - record.size
		if used.Bytes+delta > w.cfg.MaxBytesPerOwner {
			return ErrBudgetExceeded
		}
	}

	used.Bytes += size - record.size
	record.size = size
	w.usage[record.owner] = used

	return nil
}

// MapWritable opens one writable mapping on a segment.
func (w *SealedMemfdWarden) MapWritable(segmentID string) (Mapping, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.segments[segmentID]
	if !ok {
		return Mapping{}, ErrUnknownSegment
	}
	if record.seals.Write || record.seals.FutureWrite {
		return Mapping{}, ErrSealedWrite
	}

	mappingID := fmt.Sprintf("%s%d", mappingIDPrefix, w.nextMappingSeq)
	w.nextMappingSeq++
	record.mappings[mappingID] = struct{}{}

	return Mapping{ID: mappingID, SegmentID: segmentID}, nil
}

// UnmapWritable closes one writable mapping. Segment and mapping IDs must
// match simultaneously.
func (w *SealedMemfdWarden) UnmapWritable(segmentID, mappingID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.segments[segmentID]
	if !ok {
		return ErrUnknownMapping
	}
	if _, ok := record.mappings[mappingID]; !ok {
		return ErrUnknownMapping
	}
	delete(record.mappings, mappingID)
	return nil
}

// Release frees one segment and returns its budget.
func (w *SealedMemfdWarden) Release(segmentID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.segments[segmentID]
	if !ok {
		return ErrUnknownSegment
	}
	if len(record.mappings) > 0 {
		return ErrMapped
	}

	delete(w.segments, segmentID)

	used := w.usage[record.owner]
	used.Bytes -= record.size
	used.Segments--
	if used.Segments <= 0 {
		delete(w.usage, record.owner)
	} else {
		w.usage[record.owner] = used
	}

	w.released++
	return nil
}

// SegmentInfo returns one segment copy.
func (w *SealedMemfdWarden) SegmentInfo(segmentID string) (Segment, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.segments[segmentID]
	if !ok {
		return Segment{}, false
	}
	return record.view(), true
}

// Usage returns one owner's current consumption.
func (w *SealedMemfdWarden) Usage(owner string) BudgetUsage {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.usage[owner]
}

// Stats counts the live segments and cumulative activity.
func (w *SealedMemfdWarden) Stats() MemfdStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := MemfdStats{
		Segments: len(w.segments),
		SealAdds: w.sealAdds,
		Released: w.released,
	}
	for _, record := range w.segments {
		stats.Bytes += record.size
		stats.WritableMappings += len(record.mappings)
	}
	return stats
}

type snapshotEnvelope struct {
	Magic          string            `json:"magic"`
	Version        int               `json:"version"`
	NextSegmentSeq int64             `json:"next_segment_seq"`
	NextMappingSeq int64             `json:"next_mapping_seq"`
	SealAdds       int               `json:"seal_adds"`
	Released       int               `json:"released"`
	Segments       []snapshotSegment `json:"segments"`
}

type snapshotSegment struct {
	ID       string   `json:"id"`
	Owner    string   `json:"owner"`
	Size     int64    `json:"size"`
	Seals    SealSet  `json:"seals"`
	Mappings []string `json:"mappings"`
}

// Snapshot exports segments, mappings and counters. The warden config is
// intentionally excluded: a restored warden keeps its own limits.
func (w *SealedMemfdWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	records := make([]*segmentRecord, 0, len(w.segments))
	for _, record := range w.segments {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		return segmentSeq(records[i].id) < segmentSeq(records[j].id)
	})

	envelope := snapshotEnvelope{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		NextSegmentSeq: w.nextSegmentSeq,
		NextMappingSeq: w.nextMappingSeq,
		SealAdds:       w.sealAdds,
		Released:       w.released,
		Segments:       make([]snapshotSegment, 0, len(records)),
	}

	for _, record := range records {
		mappingIDs := make([]string, 0, len(record.mappings))
		for mappingID := range record.mappings {
			mappingIDs = append(mappingIDs, mappingID)
		}
		sort.Strings(mappingIDs)

		envelope.Segments = append(envelope.Segments, snapshotSegment{
			ID:       record.id,
			Owner:    record.owner,
			Size:     record.size,
			Seals:    record.seals,
			Mappings: mappingIDs,
		})
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode sealed memfd snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole warden state from a snapshot. Any malformed or
// locally incompatible payload is rejected with ErrBadSnapshot before the
// current state is touched.
func (w *SealedMemfdWarden) Restore(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if envelope.NextSegmentSeq < 1 || envelope.NextMappingSeq < 1 ||
		envelope.SealAdds < 0 || envelope.Released < 0 {
		return ErrBadSnapshot
	}

	segments := make(map[string]*segmentRecord, len(envelope.Segments))
	usage := make(map[string]BudgetUsage)
	seenSegmentIDs := make(map[string]struct{}, len(envelope.Segments))
	seenMappingIDs := make(map[string]struct{})

	maxSegmentSeq := int64(0)
	maxMappingSeq := int64(0)
	cfgOK := configValid(w.cfg)

	for _, item := range envelope.Segments {
		segmentNumber, ok := parseSeq(item.ID, segmentIDPrefix)
		if !ok {
			return ErrBadSnapshot
		}
		if _, duplicate := seenSegmentIDs[item.ID]; duplicate {
			return ErrBadSnapshot
		}
		seenSegmentIDs[item.ID] = struct{}{}
		if segmentNumber > maxSegmentSeq {
			maxSegmentSeq = segmentNumber
		}

		if item.Owner == "" || item.Size <= 0 {
			return ErrBadSnapshot
		}
		if cfgOK && item.Size > w.cfg.MaxSegmentBytes {
			return ErrBadSnapshot
		}

		mappings := make(map[string]struct{}, len(item.Mappings))
		for _, mappingID := range item.Mappings {
			mappingNumber, ok := parseSeq(mappingID, mappingIDPrefix)
			if !ok {
				return ErrBadSnapshot
			}
			if _, duplicate := mappings[mappingID]; duplicate {
				return ErrBadSnapshot
			}
			if _, duplicate := seenMappingIDs[mappingID]; duplicate {
				return ErrBadSnapshot
			}
			seenMappingIDs[mappingID] = struct{}{}
			mappings[mappingID] = struct{}{}
			if mappingNumber > maxMappingSeq {
				maxMappingSeq = mappingNumber
			}
		}

		// The hard write seal cannot coexist with live writable mappings.
		if item.Seals.Write && len(mappings) > 0 {
			return ErrBadSnapshot
		}

		segments[item.ID] = &segmentRecord{
			id:       item.ID,
			owner:    item.Owner,
			size:     item.Size,
			seals:    item.Seals,
			mappings: mappings,
		}

		used := usage[item.Owner]
		used.Bytes += item.Size
		used.Segments++
		if cfgOK && (used.Segments > w.cfg.MaxSegmentsPerOwner || used.Bytes > w.cfg.MaxBytesPerOwner) {
			return ErrBadSnapshot
		}
		usage[item.Owner] = used
	}

	// Never reuse an ID that a restored segment or mapping already owns.
	nextSegmentSeq := envelope.NextSegmentSeq
	if nextSegmentSeq <= maxSegmentSeq {
		nextSegmentSeq = maxSegmentSeq + 1
	}
	nextMappingSeq := envelope.NextMappingSeq
	if nextMappingSeq <= maxMappingSeq {
		nextMappingSeq = maxMappingSeq + 1
	}

	w.segments = segments
	w.usage = usage
	w.nextSegmentSeq = nextSegmentSeq
	w.nextMappingSeq = nextMappingSeq
	w.sealAdds = envelope.SealAdds
	w.released = envelope.Released

	return nil
}
