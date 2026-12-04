package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

const (
	resolverSnapshotVersion = 1
	maxLocaleLength         = 35
	maxCatalogKeys          = 4096
	maxCatalogKeyLength     = 128
	maxCatalogValueBytes    = 4096
	minFallbackDepth        = 1
	maxFallbackDepth        = 8
)

// Sentinel errors reported by the locale fallback resolver.
var (
	ErrInvalidConfig    = errors.New("invalid resolver configuration")
	ErrInvalidLocale    = errors.New("invalid locale identifier")
	ErrFallbackDepth    = errors.New("fallback chain exceeds maximum depth")
	ErrCatalogLimit     = errors.New("catalog key limit exceeded")
	ErrInvalidEntry     = errors.New("invalid catalog entry")
	ErrNothingToPublish = errors.New("no staged catalog to publish")
	ErrVersionOrder     = errors.New("catalog version must strictly increase")
	ErrMissingKey       = errors.New("key missing from the fallback chain")
	ErrInvalidPlayer    = errors.New("invalid player identifier")
	ErrSnapshotVersion  = errors.New("unsupported resolver snapshot version")
)

// CatalogInfo describes one published catalog generation.
type CatalogInfo struct {
	Version uint64
	Locales []string
	Keys    int
}

// ResolvedText is the result of one key lookup.
type ResolvedText struct {
	Key     string
	Text    string
	Locale  string
	Depth   int
	Missing []string
}

// ResolverSnapshot is the serializable state of the resolver.
type ResolverSnapshot struct {
	Version       int
	ActiveVersion uint64
	Catalogs      map[string]map[string]string
	Players       map[string]string
	Generations   uint64
}

// ResolverStats is a read-only summary of resolver activity.
type ResolverStats struct {
	Generations uint64
	Locales     int
	Keys        int
	Resolves    uint64
	Misses      uint64
}

// LocaleFallbackResolver owns locale normalization, catalogs and player bindings.
type LocaleFallbackResolver struct {
	mu            sync.Mutex
	defaultLocale string
	maxDepth      int
	activeVersion uint64
	catalogs      map[string]map[string]string
	staged        map[string]map[string]string
	players       map[string]string
	stats         ResolverStats
}

// NewLocaleFallbackResolver builds an empty resolver with a default locale.
func NewLocaleFallbackResolver(defaultLocale string, maxDepth int) (*LocaleFallbackResolver, error) {
	normalized, err := normalizeLocale(defaultLocale)
	if err != nil || maxDepth < minFallbackDepth || maxDepth > maxFallbackDepth {
		return nil, ErrInvalidConfig
	}

	return &LocaleFallbackResolver{
		defaultLocale: normalized,
		maxDepth:      maxDepth,
		catalogs:      make(map[string]map[string]string),
		staged:        make(map[string]map[string]string),
		players:       make(map[string]string),
	}, nil
}

// NormalizeLocale canonicalizes one locale identifier.
func (r *LocaleFallbackResolver) NormalizeLocale(locale string) (string, error) {
	return normalizeLocale(locale)
}

// FallbackChain returns the deduplicated lookup chain for one locale.
func (r *LocaleFallbackResolver) FallbackChain(locale string) ([]string, error) {
	normalized, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	return r.fallbackChain(normalized)
}

// StageCatalog stages one complete locale catalog without publishing it.
func (r *LocaleFallbackResolver) StageCatalog(locale string, entries map[string]string) error {
	normalized, err := normalizeLocale(locale)
	if err != nil {
		return err
	}
	catalog, err := validateCatalog(entries)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.staged[normalized] = catalog
	return nil
}

// PublishCatalog atomically publishes all staged catalogs as one generation.
func (r *LocaleFallbackResolver) PublishCatalog(version uint64) (CatalogInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if version <= r.activeVersion {
		return CatalogInfo{}, ErrVersionOrder
	}
	if len(r.staged) == 0 {
		return CatalogInfo{}, ErrNothingToPublish
	}

	locales := make([]string, 0, len(r.staged))
	keys := 0
	for locale, catalog := range r.staged {
		locales = append(locales, locale)
		keys += len(catalog)
	}
	sort.Strings(locales)

	// Swapping the complete map is the publication step. Readers either see the
	// previous map or the new one, never a mixture of both generations.
	r.catalogs = r.staged
	r.staged = make(map[string]map[string]string)
	r.activeVersion = version
	r.stats.Generations++

	return CatalogInfo{Version: version, Locales: locales, Keys: keys}, nil
}

// Resolve looks up one key along the locale fallback chain.
func (r *LocaleFallbackResolver) Resolve(locale, key string) (ResolvedText, error) {
	normalized, err := normalizeLocale(locale)
	if err != nil {
		return ResolvedText{}, err
	}
	chain, err := r.fallbackChain(normalized)
	if err != nil {
		return ResolvedText{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var missing []string
	for depth, chainLocale := range chain {
		catalog, loaded := r.catalogs[chainLocale]
		if loaded {
			if text, ok := catalog[key]; ok {
				r.stats.Resolves++
				return ResolvedText{
					Key:     key,
					Text:    text,
					Locale:  chainLocale,
					Depth:   depth,
					Missing: missing,
				}, nil
			}
		}
		missing = append(missing, chainLocale)
	}

	r.stats.Misses++
	return ResolvedText{Key: key, Missing: missing}, ErrMissingKey
}

// SetActiveLocale binds one player to a locale.
func (r *LocaleFallbackResolver) SetActiveLocale(playerID, locale string) error {
	if strings.TrimSpace(playerID) == "" {
		return ErrInvalidPlayer
	}
	normalized, err := normalizeLocale(locale)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.players[playerID] = normalized
	return nil
}

// ActiveLocale reports the locale bound to one player.
func (r *LocaleFallbackResolver) ActiveLocale(playerID string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	locale, ok := r.players[playerID]
	return locale, ok
}

// Snapshot captures published catalogs, player bindings and the active version.
func (r *LocaleFallbackResolver) Snapshot() (ResolverSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return ResolverSnapshot{
		Version:       resolverSnapshotVersion,
		ActiveVersion: r.activeVersion,
		Catalogs:      cloneCatalogs(r.catalogs),
		Players:       clonePlayers(r.players),
		Generations:   r.stats.Generations,
	}, nil
}

// Restore replaces published catalogs, player bindings and the active version.
func (r *LocaleFallbackResolver) Restore(s ResolverSnapshot) error {
	if s.Version != resolverSnapshotVersion {
		return ErrSnapshotVersion
	}

	catalogs, err := validateSnapshotCatalogs(s.Catalogs)
	if err != nil {
		return err
	}
	players := clonePlayers(s.Players)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.activeVersion = s.ActiveVersion
	r.catalogs = catalogs
	r.staged = make(map[string]map[string]string)
	r.players = players
	r.stats = ResolverStats{Generations: s.Generations}
	return nil
}

// Stats reports resolver counters and the size of the active generation.
func (r *LocaleFallbackResolver) Stats() ResolverStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := r.stats
	stats.Locales = len(r.catalogs)
	stats.Keys = 0
	for _, catalog := range r.catalogs {
		stats.Keys += len(catalog)
	}
	return stats
}

func normalizeLocale(locale string) (string, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(locale), "_", "-")
	normalized = strings.ToLower(normalized)
	if normalized == "" || len(normalized) > maxLocaleLength {
		return "", ErrInvalidLocale
	}

	for _, segment := range strings.Split(normalized, "-") {
		if segment == "" {
			return "", ErrInvalidLocale
		}
		for i := 0; i < len(segment); i++ {
			c := segment[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
				return "", ErrInvalidLocale
			}
		}
	}
	return normalized, nil
}

func (r *LocaleFallbackResolver) fallbackChain(normalized string) ([]string, error) {
	segments := strings.Split(normalized, "-")
	chain := make([]string, 0, len(segments)+1)
	seen := make(map[string]struct{}, len(segments)+1)
	add := func(locale string) {
		if locale == "" {
			return
		}
		if _, ok := seen[locale]; ok {
			return
		}
		seen[locale] = struct{}{}
		chain = append(chain, locale)
	}

	// The exact identifier is always tried first. Extension singletons and all
	// subtags to their right are skipped as a group in later fallback levels.
	add(normalized)

	baseEnd := len(segments)
	for i, segment := range segments {
		if len(segment) == 1 {
			baseEnd = i
			break
		}
	}
	if baseEnd < len(segments) {
		add(strings.Join(segments[:baseEnd], "-"))
	}
	for baseEnd > 1 {
		baseEnd--
		add(strings.Join(segments[:baseEnd], "-"))
	}

	add(r.defaultLocale)
	if len(chain) > r.maxDepth {
		return nil, ErrFallbackDepth
	}
	return chain, nil
}

func validateCatalog(entries map[string]string) (map[string]string, error) {
	if len(entries) > maxCatalogKeys {
		return nil, ErrCatalogLimit
	}

	catalog := make(map[string]string, len(entries))
	for key, value := range entries {
		if len(key) == 0 || len(key) > maxCatalogKeyLength || !validCatalogKey(key) {
			return nil, ErrInvalidEntry
		}
		if len(value) > maxCatalogValueBytes || strings.TrimSpace(value) == "" {
			return nil, ErrInvalidEntry
		}
		catalog[key] = value
	}
	return catalog, nil
}

func validCatalogKey(key string) bool {
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c < 'a' || c > 'z') &&
			(c < 'A' || c > 'Z') &&
			(c < '0' || c > '9') &&
			c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func validateSnapshotCatalogs(catalogs map[string]map[string]string) (map[string]map[string]string, error) {
	result := make(map[string]map[string]string, len(catalogs))
	for locale, entries := range catalogs {
		normalized, err := normalizeLocale(locale)
		if err != nil || normalized != locale {
			return nil, ErrInvalidLocale
		}
		catalog, err := validateCatalog(entries)
		if err != nil {
			return nil, err
		}
		result[normalized] = catalog
	}
	return result, nil
}

func cloneCatalogs(catalogs map[string]map[string]string) map[string]map[string]string {
	result := make(map[string]map[string]string, len(catalogs))
	for locale, entries := range catalogs {
		result[locale] = make(map[string]string, len(entries))
		for key, value := range entries {
			result[locale][key] = value
		}
	}
	return result
}

func clonePlayers(players map[string]string) map[string]string {
	result := make(map[string]string, len(players))
	for playerID, locale := range players {
		result[playerID] = locale
	}
	return result
}
