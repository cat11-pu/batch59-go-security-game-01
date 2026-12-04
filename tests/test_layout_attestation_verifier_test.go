package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-vuln-08"
)

func newVerifier(t *testing.T, layout impl.LayoutSpec) *impl.LayoutAttestationVerifier {
	t.Helper()
	v, err := impl.NewLayoutAttestationVerifier(layout)
	if err != nil {
		t.Fatalf("NewLayoutAttestationVerifier: %v", err)
	}
	return v
}

func twoStepLayout(expires time.Time) impl.LayoutSpec {
	return impl.LayoutSpec{
		Steps: []impl.StepSpec{
			{Name: "build", Functionaries: []string{"f1", "f2"}, Threshold: 2, ArtifactRule: "MATCH"},
			{Name: "package", Functionaries: []string{"f3"}, Threshold: 1, ArtifactRule: "MATCH"},
		},
		ExpiresAt: expires,
	}
}

func makeLink(id, step, functionary string, at time.Time, materials, products []string) impl.LinkRecord {
	return impl.LinkRecord{
		LinkID:        id,
		StepName:      step,
		FunctionaryID: functionary,
		KeyID:         "key-" + functionary,
		Signature:     "sig-" + functionary,
		SignedAt:      at,
		Materials:     materials,
		Products:      products,
	}
}

func submit(t *testing.T, v *impl.LayoutAttestationVerifier, link impl.LinkRecord) {
	t.Helper()
	if err := v.SubmitLink(link); err != nil {
		t.Fatalf("SubmitLink(%s): %v", link.LinkID, err)
	}
}

func TestLayoutConfigRejectsEmptySteps(t *testing.T) {
	_, err := impl.NewLayoutAttestationVerifier(impl.LayoutSpec{ExpiresAt: time.Unix(5000, 0)})
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("want ErrBadConfig, got %v", err)
	}
}

func TestLayoutConfigRejectsThreshold(t *testing.T) {
	layout := impl.LayoutSpec{
		Steps: []impl.StepSpec{
			{Name: "build", Functionaries: []string{"f1"}, Threshold: 2, ArtifactRule: "MATCH"},
		},
		ExpiresAt: time.Unix(5000, 0),
	}
	_, err := impl.NewLayoutAttestationVerifier(layout)
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("want ErrBadConfig, got %v", err)
	}
}

func TestLayoutSubmitUnknownStep(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	err := v.SubmitLink(makeLink("l1", "ghost", "f1", t0, nil, nil))
	if !errors.Is(err, impl.ErrUnknownStep) {
		t.Fatalf("want ErrUnknownStep, got %v", err)
	}
}

func TestLayoutSubmitUnauthorizedFunctionary(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	err := v.SubmitLink(makeLink("l1", "build", "f9", t0, nil, nil))
	if !errors.Is(err, impl.ErrUnauthorizedFunctionary) {
		t.Fatalf("want ErrUnauthorizedFunctionary, got %v", err)
	}
}

func TestLayoutSubmitAfterExpiry(t *testing.T) {
	t0 := time.Unix(1000, 0)
	expires := t0.Add(time.Hour)
	v := newVerifier(t, twoStepLayout(expires))
	v.SetNow(expires)
	err := v.SubmitLink(makeLink("l1", "build", "f1", t0, nil, nil))
	if !errors.Is(err, impl.ErrLayoutExpired) {
		t.Fatalf("want ErrLayoutExpired, got %v", err)
	}
}

func TestLayoutSubmitFutureSignature(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	err := v.SubmitLink(makeLink("l1", "build", "f1", t0.Add(time.Minute), nil, nil))
	if !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest, got %v", err)
	}
}

func TestLayoutVerifyHappyPath(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, []string{"src"}, []string{"bin"}))
	submit(t, v, makeLink("l2", "build", "f2", t0, []string{"src"}, []string{"bin"}))
	submit(t, v, makeLink("l3", "package", "f3", t0, []string{"bin"}, []string{"pkg"}))

	result, err := v.Verify()
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if len(result.Steps) != 2 || !result.Steps[0].Satisfied || !result.Steps[1].Satisfied {
		t.Fatalf("result = %+v", result)
	}
}

func TestLayoutStepPending(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, []string{"src"}, []string{"bin"}))
	if _, err := v.VerifyStep("build"); !errors.Is(err, impl.ErrStepPending) {
		t.Fatalf("want ErrStepPending, got %v", err)
	}
}

func TestLayoutDuplicateLinkIdempotent(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	link := makeLink("l1", "build", "f1", t0, []string{"src"}, []string{"bin"})
	submit(t, v, link)
	submit(t, v, link)
	if count := v.LinkCount("build"); count != 1 {
		t.Fatalf("link count = %d, want 1", count)
	}
}

func TestLayoutDuplicateLinkConflict(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, []string{"src"}, []string{"bin"}))
	changed := makeLink("l1", "build", "f1", t0, []string{"src"}, []string{"other"})
	if err := v.SubmitLink(changed); !errors.Is(err, impl.ErrLinkConflict) {
		t.Fatalf("want ErrLinkConflict, got %v", err)
	}
}

func TestLayoutSameFunctionaryConflict(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, []string{"src"}, []string{"bin"}))
	if err := v.SubmitLink(makeLink("l1b", "build", "f1", t0, []string{"src"}, []string{"bin"})); !errors.Is(err, impl.ErrLinkConflict) {
		t.Fatalf("want ErrLinkConflict, got %v", err)
	}
}

func TestLayoutSatisfiedRejectsNewLink(t *testing.T) {
	t0 := time.Unix(1000, 0)
	layout := impl.LayoutSpec{
		Steps: []impl.StepSpec{
			{Name: "build", Functionaries: []string{"f1", "f2"}, Threshold: 1, ArtifactRule: "ALLOW_ANY"},
		},
		ExpiresAt: t0.Add(time.Hour),
	}
	v := newVerifier(t, layout)
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, nil, nil))
	if err := v.SubmitLink(makeLink("l2", "build", "f2", t0, nil, nil)); !errors.Is(err, impl.ErrStepSatisfied) {
		t.Fatalf("want ErrStepSatisfied, got %v", err)
	}
}

func TestLayoutArtifactChainBroken(t *testing.T) {
	t0 := time.Unix(1000, 0)
	layout := impl.LayoutSpec{
		Steps: []impl.StepSpec{
			{Name: "build", Functionaries: []string{"f1"}, Threshold: 1, ArtifactRule: "MATCH"},
			{Name: "package", Functionaries: []string{"f2"}, Threshold: 1, ArtifactRule: "MATCH"},
		},
		ExpiresAt: t0.Add(time.Hour),
	}
	v := newVerifier(t, layout)
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, nil, []string{"bin"}))
	submit(t, v, makeLink("l2", "package", "f2", t0, []string{"other"}, nil))
	if _, err := v.Verify(); !errors.Is(err, impl.ErrArtifactChain) {
		t.Fatalf("want ErrArtifactChain, got %v", err)
	}
}

func TestLayoutArtifactChainMatched(t *testing.T) {
	t0 := time.Unix(1000, 0)
	layout := impl.LayoutSpec{
		Steps: []impl.StepSpec{
			{Name: "build", Functionaries: []string{"f1"}, Threshold: 1, ArtifactRule: "MATCH"},
			{Name: "package", Functionaries: []string{"f2"}, Threshold: 1, ArtifactRule: "MATCH"},
		},
		ExpiresAt: t0.Add(time.Hour),
	}
	v := newVerifier(t, layout)
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, nil, []string{"bin", "lib"}))
	submit(t, v, makeLink("l2", "package", "f2", t0, []string{"bin"}, nil))
	if _, err := v.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestLayoutSnapshotRestore(t *testing.T) {
	t0 := time.Unix(1000, 0)
	v := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	v.SetNow(t0)
	submit(t, v, makeLink("l1", "build", "f1", t0, []string{"src"}, []string{"bin"}))
	submit(t, v, makeLink("l2", "build", "f2", t0, []string{"src"}, []string{"bin"}))
	submit(t, v, makeLink("l3", "package", "f3", t0, []string{"bin"}, []string{"pkg"}))

	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := newVerifier(t, twoStepLayout(t0.Add(time.Hour)))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := restored.Verify(); err != nil {
		t.Fatalf("Verify after restore: %v", err)
	}
}
