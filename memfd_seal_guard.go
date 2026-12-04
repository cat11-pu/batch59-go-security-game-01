package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

var (
	ErrNoHandle      = errors.New("handle not found")
	ErrHandleClosed  = errors.New("handle closed")
	ErrDuplicateName = errors.New("duplicate name")
	ErrInvalidName   = errors.New("invalid name")
	ErrInvalidSize   = errors.New("invalid size")
	ErrSizeLimit     = errors.New("size limit exceeded")
	ErrFileLimit     = errors.New("file limit exceeded")
	ErrInvalidSeal   = errors.New("invalid seal")
	ErrSealed        = errors.New("seal set sealed")
	ErrWriteMapping  = errors.New("writable mapping present")
	ErrWriteDenied   = errors.New("write denied")
	ErrResizeDenied  = errors.New("resize denied")
	ErrExecDenied    = errors.New("exec denied")
	ErrMappingLimit  = errors.New("write mapping limit exceeded")
	ErrNoMapping     = errors.New("no writable mapping")
	ErrMappingActive = errors.New("writable mapping active")
	ErrOutOfRange    = errors.New("range out of bounds")
	ErrSnapshot      = errors.New("invalid snapshot")
)

// SealSet is a bit set of memory file seals.
type SealSet uint32

const (
	SealShrink SealSet = 1 << iota
	SealGrow
	SealWrite
	SealExec
	SealFutureWrite
	SealSeal
)

// AllSeals contains every defined seal bit.
const AllSeals = SealShrink | SealGrow | SealWrite | SealExec | SealFutureWrite | SealSeal

// Has reports whether any bit in want is present in s.
func (s SealSet) Has(want SealSet) bool { return s&want != 0 }

// SealConfig bounds the ledger.
type SealConfig struct {
	MaxFiles         int
	MaxSize          int64
	MaxWriteMappings int
}

// SealStats is a point in time view of the ledger counters.
type SealStats struct {
	Files           int
	Closed          int
	SealedFiles     int
	WriteMappings   int
	AddSealOps      int
	DeniedWrites    int
	DeniedResizes   int
	DeniedExecs     int
	RejectedCreates int
}

type sealFile struct {
	name     string
	size     int64
	seals    SealSet
	mappings int
}

// MemfdSealGuard tracks memory file seals, writable mappings and access verdicts.
type MemfdSealGuard struct {
	mu    sync.Mutex
	cfg   SealConfig
	next  int
	files map[int]*sealFile
	stats SealStats
}

// NewMemfdSealGuard returns an empty ledger with the supplied bounds.
func NewMemfdSealGuard(cfg SealConfig) *MemfdSealGuard {
	if cfg.MaxFiles <= 0 {
		cfg.MaxFiles = 8
	}
	if cfg.MaxSize <= 0 {
		cfg.MaxSize = 1 << 20
	}
	if cfg.MaxWriteMappings < 0 {
		cfg.MaxWriteMappings = 0
	}
	return &MemfdSealGuard{
		cfg:   cfg,
		next:  1,
		files: make(map[int]*sealFile),
	}
}

// Create registers a new memory file and returns its handle.
func (g *MemfdSealGuard) Create(name string, size int64) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if name == "" {
		g.stats.RejectedCreates++
		return 0, ErrInvalidName
	}
	if size < 0 {
		g.stats.RejectedCreates++
		return 0, ErrInvalidSize
	}
	if size > g.cfg.MaxSize {
		g.stats.RejectedCreates++
		return 0, ErrSizeLimit
	}
	for _, f := range g.files {
		if f.name == name {
			g.stats.RejectedCreates++
			return 0, ErrDuplicateName
		}
	}
	if len(g.files) >= g.cfg.MaxFiles {
		g.stats.RejectedCreates++
		return 0, ErrFileLimit
	}

	handle := g.next
	g.next++
	g.files[handle] = &sealFile{name: name, size: size}
	return handle, nil
}

// Close retires a handle.
func (g *MemfdSealGuard) Close(handle int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return err
	}
	if f.mappings > 0 {
		return ErrMappingActive
	}
	delete(g.files, handle)
	g.stats.Closed++
	return nil
}

// Seals returns the current seal set of a handle.
func (g *MemfdSealGuard) Seals(handle int) (SealSet, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return 0, err
	}
	return f.seals, nil
}

// AddSeals applies a group of seals atomically.
func (g *MemfdSealGuard) AddSeals(handle int, seals SealSet) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return err
	}
	if seals&^AllSeals != 0 {
		return ErrInvalidSeal
	}
	if seals.Has(SealSeal) && seals != SealSeal {
		return ErrInvalidSeal
	}

	newBits := seals &^ f.seals
	if f.seals.Has(SealSeal) {
		if newBits != 0 {
			return ErrSealed
		}
		g.stats.AddSealOps++
		return nil
	}

	if seals.Has(SealWrite) && f.mappings > 0 {
		return ErrWriteMapping
	}

	wasUnsealed := f.seals == 0
	f.seals |= seals
	if wasUnsealed && f.seals != 0 {
		g.stats.SealedFiles++
	}
	g.stats.AddSealOps++
	return nil
}

// AddWriteMapping records a writable mapping of a handle.
func (g *MemfdSealGuard) AddWriteMapping(handle int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return err
	}
	if f.seals.Has(SealWrite | SealFutureWrite) {
		return ErrWriteDenied
	}
	if g.totalMappingsLocked() >= g.cfg.MaxWriteMappings {
		return ErrMappingLimit
	}
	f.mappings++
	return nil
}

// RemoveWriteMapping releases a writable mapping of a handle.
func (g *MemfdSealGuard) RemoveWriteMapping(handle int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return err
	}
	if f.mappings == 0 {
		return ErrNoMapping
	}
	f.mappings--
	return nil
}

// CheckWrite decides whether a write range is permitted.
func (g *MemfdSealGuard) CheckWrite(handle int, offset, length int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return err
	}
	if offset < 0 || length < 0 || offset > f.size || length > f.size-offset {
		g.stats.DeniedWrites++
		return ErrOutOfRange
	}
	if f.seals.Has(SealWrite) {
		g.stats.DeniedWrites++
		return ErrWriteDenied
	}
	return nil
}

// CheckResize decides whether a size change is permitted.
func (g *MemfdSealGuard) CheckResize(handle int, newSize int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return err
	}
	if newSize < 0 {
		return ErrInvalidSize
	}
	if newSize == f.size {
		return nil
	}
	if newSize > g.cfg.MaxSize {
		g.stats.DeniedResizes++
		return ErrSizeLimit
	}
	if newSize < f.size && f.seals.Has(SealShrink) {
		g.stats.DeniedResizes++
		return ErrResizeDenied
	}
	if newSize > f.size && f.seals.Has(SealGrow) {
		g.stats.DeniedResizes++
		return ErrResizeDenied
	}
	return nil
}

// CheckExec decides whether execution is permitted.
func (g *MemfdSealGuard) CheckExec(handle int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, err := g.lookupLocked(handle)
	if err != nil {
		return err
	}
	if f.seals.Has(SealExec) {
		g.stats.DeniedExecs++
		return ErrExecDenied
	}
	return nil
}

// Snapshot serializes the ledger state.
func (g *MemfdSealGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	st := g.statsLocked()
	files := make([]snapFile, 0, len(g.files))
	for handle, f := range g.files {
		files = append(files, snapFile{
			handle:   handle,
			name:     f.name,
			size:     f.size,
			seals:    f.seals,
			mappings: f.mappings,
		})
	}
	next := g.next
	g.mu.Unlock()

	sort.Slice(files, func(i, j int) bool { return files[i].handle < files[j].handle })

	body := make([]byte, 0, 64+len(files)*32)
	body = append(body, snapshotMagic...)
	body = binary.BigEndian.AppendUint32(body, snapshotVersion)
	body = appendSnapshotInt(body, int64(next))
	for _, v := range []int{
		st.Files, st.Closed, st.SealedFiles, st.WriteMappings,
		st.AddSealOps, st.DeniedWrites, st.DeniedResizes, st.DeniedExecs,
		st.RejectedCreates,
	} {
		body = appendSnapshotInt(body, int64(v))
	}
	body = binary.BigEndian.AppendUint32(body, uint32(len(files)))
	for _, f := range files {
		body = appendSnapshotInt(body, int64(f.handle))
		body = binary.BigEndian.AppendUint32(body, uint32(len(f.name)))
		body = append(body, f.name...)
		body = appendSnapshotInt(body, f.size)
		body = binary.BigEndian.AppendUint32(body, uint32(f.seals))
		body = appendSnapshotInt(body, int64(f.mappings))
	}
	out := make([]byte, 0, len(body)+4)
	out = append(out, body...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(body))
	return out, nil
}

// Restore replaces the ledger state from a snapshot.
func (g *MemfdSealGuard) Restore(data []byte) error {
	if len(data) < snapshotHeaderSize+4 {
		return ErrSnapshot
	}
	body := data[:len(data)-4]
	if crc32.ChecksumIEEE(body) != binary.BigEndian.Uint32(data[len(data)-4:]) {
		return ErrSnapshot
	}

	parsed, err := parseSnapshot(body, g.cfg)
	if err != nil {
		return ErrSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.next = parsed.next
	g.files = parsed.files
	g.stats = parsed.stats
	return nil
}

// Stats returns a point in time view of the ledger counters.
func (g *MemfdSealGuard) Stats() SealStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

func (g *MemfdSealGuard) lookupLocked(handle int) (*sealFile, error) {
	if f, ok := g.files[handle]; ok {
		return f, nil
	}
	if handle > 0 && handle < g.next {
		return nil, ErrHandleClosed
	}
	return nil, ErrNoHandle
}

func (g *MemfdSealGuard) totalMappingsLocked() int {
	total := 0
	for _, f := range g.files {
		total += f.mappings
	}
	return total
}

func (g *MemfdSealGuard) statsLocked() SealStats {
	st := g.stats
	st.Files = len(g.files)
	st.Closed = g.next - 1 - len(g.files)
	st.SealedFiles = 0
	st.WriteMappings = 0
	for _, f := range g.files {
		st.WriteMappings += f.mappings
		if f.seals != 0 {
			st.SealedFiles++
		}
	}
	return st
}

const (
	snapshotMagic      = "MSEALG01"
	snapshotVersion    = uint32(1)
	snapshotHeaderSize = len(snapshotMagic) + 4
)

type snapFile struct {
	handle   int
	name     string
	size     int64
	seals    SealSet
	mappings int
}

type parsedSnapshot struct {
	next  int
	files map[int]*sealFile
	stats SealStats
}

func appendSnapshotInt(dst []byte, v int64) []byte {
	return binary.BigEndian.AppendUint64(dst, uint64(v))
}

func parseSnapshot(body []byte, cfg SealConfig) (*parsedSnapshot, error) {
	if len(body) < snapshotHeaderSize || string(body[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrSnapshot
	}
	version := binary.BigEndian.Uint32(body[len(snapshotMagic):snapshotHeaderSize])
	if version != snapshotVersion {
		return nil, ErrSnapshot
	}

	pos := snapshotHeaderSize
	readUint32 := func() (uint32, bool) {
		if pos > len(body) || len(body)-pos < 4 {
			return 0, false
		}
		v := binary.BigEndian.Uint32(body[pos : pos+4])
		pos += 4
		return v, true
	}
	readInt64 := func() (int64, bool) {
		if pos > len(body) || len(body)-pos < 8 {
			return 0, false
		}
		v := int64(binary.BigEndian.Uint64(body[pos : pos+8]))
		pos += 8
		return v, true
	}
	readBytes := func(n uint32) ([]byte, bool) {
		if uint64(n) > uint64(len(body)-pos) {
			return nil, false
		}
		v := body[pos : pos+int(n)]
		pos += int(n)
		return v, true
	}

	next64, ok := readInt64()
	if !ok || next64 < 1 || next64 > int64(maxIntValue()) {
		return nil, ErrSnapshot
	}
	next := int(next64)

	statValues := make([]int, 9)
	for i := range statValues {
		v, ok := readInt64()
		if !ok || v < 0 || v > int64(maxIntValue()) {
			return nil, ErrSnapshot
		}
		statValues[i] = int(v)
	}
	stats := SealStats{
		Files:           statValues[0],
		Closed:          statValues[1],
		SealedFiles:     statValues[2],
		WriteMappings:   statValues[3],
		AddSealOps:      statValues[4],
		DeniedWrites:    statValues[5],
		DeniedResizes:   statValues[6],
		DeniedExecs:     statValues[7],
		RejectedCreates: statValues[8],
	}

	fileCount, ok := readUint32()
	const minFileEntrySize = 8 + 4 + 1 + 8 + 4 + 8
	if !ok || int64(fileCount) > int64(cfg.MaxFiles) || int(fileCount) > (len(body)-pos)/minFileEntrySize {
		return nil, ErrSnapshot
	}
	files := make(map[int]*sealFile, int(fileCount))
	names := make(map[string]struct{}, int(fileCount))
	totalMappings := int64(0)
	sealedFiles := 0
	for i := uint32(0); i < fileCount; i++ {
		handle64, ok := readInt64()
		if !ok || handle64 < 1 || handle64 >= next64 || handle64 > int64(maxIntValue()) {
			return nil, ErrSnapshot
		}
		handle := int(handle64)
		if _, exists := files[handle]; exists {
			return nil, ErrSnapshot
		}
		nameLen, ok := readUint32()
		if !ok || nameLen == 0 {
			return nil, ErrSnapshot
		}
		nameBytes, ok := readBytes(nameLen)
		if !ok {
			return nil, ErrSnapshot
		}
		name := string(nameBytes)
		if _, exists := names[name]; exists {
			return nil, ErrSnapshot
		}
		names[name] = struct{}{}

		size, ok := readInt64()
		if !ok || size < 0 || size > cfg.MaxSize {
			return nil, ErrSnapshot
		}
		sealsValue, ok := readUint32()
		if !ok {
			return nil, ErrSnapshot
		}
		seals := SealSet(sealsValue)
		if seals&^AllSeals != 0 {
			return nil, ErrSnapshot
		}
		mappings, ok := readInt64()
		if !ok || mappings < 0 || mappings > int64(maxIntValue()) {
			return nil, ErrSnapshot
		}
		if seals.Has(SealWrite) && mappings > 0 {
			return nil, ErrSnapshot
		}
		if mappings > int64(cfg.MaxWriteMappings)-totalMappings {
			return nil, ErrSnapshot
		}
		totalMappings += mappings
		if seals != 0 {
			sealedFiles++
		}
		files[handle] = &sealFile{
			name:     name,
			size:     size,
			seals:    seals,
			mappings: int(mappings),
		}
	}
	if pos != len(body) {
		return nil, ErrSnapshot
	}

	if stats.Files != len(files) ||
		stats.Closed != next-1-len(files) ||
		stats.SealedFiles != sealedFiles ||
		stats.WriteMappings != int(totalMappings) {
		return nil, ErrSnapshot
	}

	return &parsedSnapshot{next: next, files: files, stats: stats}, nil
}

func maxIntValue() int {
	return int(^uint(0) >> 1)
}
