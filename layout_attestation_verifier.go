package task

import (
	"errors"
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

type LayoutAttestationVerifier struct {
	layout LayoutSpec
}

func NewLayoutAttestationVerifier(layout LayoutSpec) (*LayoutAttestationVerifier, error) {
	return &LayoutAttestationVerifier{layout: layout}, nil
}

func (v *LayoutAttestationVerifier) Layout() LayoutSpec {
	return v.layout
}

func (v *LayoutAttestationVerifier) SetNow(now time.Time) {
}

func (v *LayoutAttestationVerifier) SubmitLink(link LinkRecord) error {
	return ErrNotImplemented
}

func (v *LayoutAttestationVerifier) StepState(stepName string) (StepState, bool) {
	return StepState{}, false
}

func (v *LayoutAttestationVerifier) LinkCount(stepName string) int {
	return 0
}

func (v *LayoutAttestationVerifier) VerifyStep(stepName string) (StepResult, error) {
	return StepResult{}, ErrNotImplemented
}

func (v *LayoutAttestationVerifier) Verify() (LayoutResult, error) {
	return LayoutResult{}, ErrNotImplemented
}

func (v *LayoutAttestationVerifier) Stats() LayoutStats {
	return LayoutStats{}
}

func (v *LayoutAttestationVerifier) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

func (v *LayoutAttestationVerifier) Restore(data []byte) error {
	return ErrNotImplemented
}
