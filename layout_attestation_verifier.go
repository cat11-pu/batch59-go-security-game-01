package task

import (
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"sync"
	"time"
)

var (
	ErrNotImplemented          = errors.New("not implemented")
	ErrInvalidRequest          = errors.New("invalid request")
	ErrBadConfig               = errors.New("bad config")
	ErrUnknownStep             = errors.New("unknown step")
	ErrUnauthorizedFunctionary = errors.New("unauthorized functionary")
	ErrLinkConflict            = errors.New("link conflict")
	ErrStepSatisfied           = errors.New("step already satisfied")
	ErrStepPending             = errors.New("step pending")
	ErrArtifactChain           = errors.New("artifact chain broken")
	ErrLayoutExpired           = errors.New("layout expired")
	ErrLinkExpired             = errors.New("link expired")
	ErrBadSnapshot             = errors.New("bad snapshot")
)

const (
	ArtifactRuleMatch    = "MATCH"
	ArtifactRuleAllowAny = "ALLOW_ANY"
)

type StepSpec struct {
	Name          string
	Functionaries []string
	Threshold     int
	ArtifactRule  string
}

type LayoutSpec struct {
	Steps     []StepSpec
	ExpiresAt time.Time
}

type LinkRecord struct {
	LinkID        string
	StepName      string
	FunctionaryID string
	KeyID         string
	Signature     string
	SignedAt      time.Time
	Materials     []string
	Products      []string
}

type StepState struct {
	Name            string
	DistinctSigners int
	Links           int
	Satisfied       bool
}

type StepResult struct {
	Name            string
	Satisfied       bool
	DistinctSigners int
	Materials       []string
	Products        []string
}

type LayoutResult struct {
	Steps      []StepResult
	VerifiedAt time.Time
}

type LayoutStats struct {
	Steps     int
	Satisfied int
	Links     int
	Artifacts int
}

type stepRuntime struct {
	spec       StepSpec
	linksByID  map[string]LinkRecord
	linkByFunc map[string]string
	materials  map[string]struct{}
	products   map[string]struct{}
	satisfied  bool
}

type LayoutAttestationVerifier struct {
	mu     sync.RWMutex
	layout LayoutSpec
	steps  map[string]*stepRuntime
	order  []string
	now    time.Time
}

func validateLayout(layout LayoutSpec) error {
	if len(layout.Steps) == 0 {
		return ErrBadConfig
	}
	seen := make(map[string]struct{}, len(layout.Steps))
	for _, step := range layout.Steps {
		if step.Name == "" {
			return ErrBadConfig
		}
		if _, ok := seen[step.Name]; ok {
			return ErrBadConfig
		}
		seen[step.Name] = struct{}{}
		if len(step.Functionaries) == 0 {
			return ErrBadConfig
		}
		if step.Threshold < 1 || step.Threshold > len(step.Functionaries) {
			return ErrBadConfig
		}
		if step.ArtifactRule != ArtifactRuleMatch && step.ArtifactRule != ArtifactRuleAllowAny {
			return ErrBadConfig
		}
	}
	return nil
}

func newStepRuntime(spec StepSpec) *stepRuntime {
	return &stepRuntime{
		spec:       spec,
		linksByID:  make(map[string]LinkRecord),
		linkByFunc: make(map[string]string),
		materials:  make(map[string]struct{}),
		products:   make(map[string]struct{}),
	}
}

func NewLayoutAttestationVerifier(layout LayoutSpec) (*LayoutAttestationVerifier, error) {
	if err := validateLayout(layout); err != nil {
		return nil, err
	}
	v := &LayoutAttestationVerifier{
		layout: layout,
		steps:  make(map[string]*stepRuntime, len(layout.Steps)),
		order:  make([]string, 0, len(layout.Steps)),
	}
	for _, spec := range layout.Steps {
		v.order = append(v.order, spec.Name)
		v.steps[spec.Name] = newStepRuntime(spec)
	}
	return v, nil
}

func (v *LayoutAttestationVerifier) Layout() LayoutSpec {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.layout
}

func (v *LayoutAttestationVerifier) SetNow(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.now = now
}

func (v *LayoutAttestationVerifier) currentNow() time.Time {
	if v.now.IsZero() {
		return time.Now()
	}
	return v.now
}

func isBlank(s string) bool {
	return s == ""
}

func (v *LayoutAttestationVerifier) SubmitLink(link LinkRecord) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	now := v.currentNow()

	if isBlank(link.LinkID) || isBlank(link.StepName) || isBlank(link.FunctionaryID) ||
		isBlank(link.KeyID) || isBlank(link.Signature) {
		return ErrInvalidRequest
	}

	if !v.layout.ExpiresAt.IsZero() {
		if !now.Before(v.layout.ExpiresAt) {
			return ErrLayoutExpired
		}
		if !link.SignedAt.Before(v.layout.ExpiresAt) {
			return ErrLinkExpired
		}
	}

	if link.SignedAt.After(now) {
		return ErrInvalidRequest
	}

	rt, ok := v.steps[link.StepName]
	if !ok {
		return ErrUnknownStep
	}

	authorized := false
	for _, functionary := range rt.spec.Functionaries {
		if functionary == link.FunctionaryID {
			authorized = true
			break
		}
	}
	if !authorized {
		return ErrUnauthorizedFunctionary
	}

	if existing, ok := rt.linksByID[link.LinkID]; ok {
		if !reflect.DeepEqual(existing, link) {
			return ErrLinkConflict
		}
		return nil
	}

	if _, ok := rt.linkByFunc[link.FunctionaryID]; ok {
		return ErrLinkConflict
	}

	if rt.satisfied {
		return ErrStepSatisfied
	}

	rt.linksByID[link.LinkID] = link
	rt.linkByFunc[link.FunctionaryID] = link.LinkID
	for _, material := range link.Materials {
		rt.materials[material] = struct{}{}
	}
	for _, product := range link.Products {
		rt.products[product] = struct{}{}
	}
	if len(rt.linkByFunc) >= rt.spec.Threshold {
		rt.satisfied = true
	}
	return nil
}

func sortedSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for item := range set {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

func (v *LayoutAttestationVerifier) StepState(stepName string) (StepState, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	rt, ok := v.steps[stepName]
	if !ok {
		return StepState{}, false
	}
	return StepState{
		Name:            rt.spec.Name,
		DistinctSigners: len(rt.linkByFunc),
		Links:           len(rt.linksByID),
		Satisfied:       rt.satisfied,
	}, true
}

func (v *LayoutAttestationVerifier) LinkCount(stepName string) int {
	v.mu.RLock()
	defer v.mu.RUnlock()
	rt, ok := v.steps[stepName]
	if !ok {
		return 0
	}
	return len(rt.linksByID)
}

func (v *LayoutAttestationVerifier) evaluateStep(rt *stepRuntime, prev *stepRuntime) (StepResult, error) {
	result := StepResult{
		Name:            rt.spec.Name,
		Satisfied:       rt.satisfied,
		DistinctSigners: len(rt.linkByFunc),
		Materials:       sortedSet(rt.materials),
		Products:        sortedSet(rt.products),
	}
	if !rt.satisfied {
		return result, ErrStepPending
	}
	if prev != nil && rt.spec.ArtifactRule == ArtifactRuleMatch {
		for material := range rt.materials {
			if _, ok := prev.products[material]; !ok {
				return result, ErrArtifactChain
			}
		}
	}
	return result, nil
}

func (v *LayoutAttestationVerifier) VerifyStep(stepName string) (StepResult, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	index := -1
	for i, name := range v.order {
		if name == stepName {
			index = i
			break
		}
	}
	if index < 0 {
		return StepResult{}, ErrUnknownStep
	}
	var prev *stepRuntime
	if index > 0 {
		prev = v.steps[v.order[index-1]]
	}
	return v.evaluateStep(v.steps[stepName], prev)
}

func (v *LayoutAttestationVerifier) Verify() (LayoutResult, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	result := LayoutResult{
		Steps:      make([]StepResult, 0, len(v.order)),
		VerifiedAt: v.currentNow(),
	}
	var prev *stepRuntime
	for _, name := range v.order {
		rt := v.steps[name]
		stepResult, err := v.evaluateStep(rt, prev)
		result.Steps = append(result.Steps, stepResult)
		if err != nil {
			return result, err
		}
		prev = rt
	}
	return result, nil
}

func (v *LayoutAttestationVerifier) Stats() LayoutStats {
	v.mu.RLock()
	defer v.mu.RUnlock()
	stats := LayoutStats{Steps: len(v.order)}
	artifacts := make(map[string]struct{})
	for _, name := range v.order {
		rt := v.steps[name]
		if rt.satisfied {
			stats.Satisfied++
		}
		stats.Links += len(rt.linksByID)
		for artifact := range rt.materials {
			artifacts[artifact] = struct{}{}
		}
		for artifact := range rt.products {
			artifacts[artifact] = struct{}{}
		}
	}
	stats.Artifacts = len(artifacts)
	return stats
}

type snapshotFormat struct {
	Version  int            `json:"version"`
	Layout   LayoutSpec     `json:"layout"`
	Now      time.Time      `json:"now"`
	StepSnap []stepSnapshot `json:"steps"`
}

type stepSnapshot struct {
	Name      string       `json:"name"`
	Satisfied bool         `json:"satisfied"`
	Links     []LinkRecord `json:"links"`
}

func (v *LayoutAttestationVerifier) Snapshot() ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	snap := snapshotFormat{
		Version:  1,
		Layout:   v.layout,
		Now:      v.now,
		StepSnap: make([]stepSnapshot, 0, len(v.order)),
	}
	for _, name := range v.order {
		rt := v.steps[name]
		links := make([]LinkRecord, 0, len(rt.linksByID))
		for _, link := range rt.linksByID {
			links = append(links, link)
		}
		sort.Slice(links, func(i, j int) bool { return links[i].LinkID < links[j].LinkID })
		snap.StepSnap = append(snap.StepSnap, stepSnapshot{
			Name:      name,
			Satisfied: rt.satisfied,
			Links:     links,
		})
	}
	return json.Marshal(snap)
}

func (v *LayoutAttestationVerifier) Restore(data []byte) error {
	var snap snapshotFormat
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateLayout(snap.Layout); err != nil {
		return ErrBadSnapshot
	}

	steps := make(map[string]*stepRuntime, len(snap.Layout.Steps))
	order := make([]string, 0, len(snap.Layout.Steps))
	satisfiedByStep := make(map[string]bool, len(snap.StepSnap))
	linksByStep := make(map[string][]LinkRecord, len(snap.StepSnap))

	for _, stepSnap := range snap.StepSnap {
		satisfiedByStep[stepSnap.Name] = stepSnap.Satisfied
		linksByStep[stepSnap.Name] = stepSnap.Links
	}

	for _, spec := range snap.Layout.Steps {
		if _, ok := steps[spec.Name]; ok {
			return ErrBadSnapshot
		}
		order = append(order, spec.Name)
		rt := newStepRuntime(spec)
		authorized := make(map[string]struct{}, len(spec.Functionaries))
		for _, functionary := range spec.Functionaries {
			authorized[functionary] = struct{}{}
		}
		seenLinkIDs := make(map[string]struct{})
		for _, link := range linksByStep[spec.Name] {
			if link.LinkID == "" || link.StepName != spec.Name {
				return ErrBadSnapshot
			}
			if _, ok := seenLinkIDs[link.LinkID]; ok {
				return ErrBadSnapshot
			}
			seenLinkIDs[link.LinkID] = struct{}{}
			if _, ok := authorized[link.FunctionaryID]; !ok {
				return ErrBadSnapshot
			}
			if _, ok := rt.linkByFunc[link.FunctionaryID]; ok {
				return ErrBadSnapshot
			}
			rt.linksByID[link.LinkID] = link
			rt.linkByFunc[link.FunctionaryID] = link.LinkID
			for _, material := range link.Materials {
				rt.materials[material] = struct{}{}
			}
			for _, product := range link.Products {
				rt.products[product] = struct{}{}
			}
		}
		if satisfiedByStep[spec.Name] || len(rt.linkByFunc) >= spec.Threshold {
			rt.satisfied = true
		}
		steps[spec.Name] = rt
	}

	v.mu.Lock()
	v.layout = snap.Layout
	v.steps = steps
	v.order = order
	v.now = snap.Now
	v.mu.Unlock()
	return nil
}
