package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-other-02"
)

func newSanitizer() *impl.MediaSanitizationController {
	return impl.NewMediaSanitizationController(impl.SanitizeConfig{
		MaxDevices:        8,
		MaxVerifyAttempts: 3,
		MaxSampleBlocks:   4,
		MaxAuditEvents:    128,
	})
}

func registerDevice(t *testing.T, c *impl.MediaSanitizationController, spec impl.DeviceSpec) impl.DeviceState {
	t.Helper()
	st, err := c.RegisterDevice(spec)
	if err != nil {
		t.Fatalf("RegisterDevice(%q) failed: %v", spec.AssetTag, err)
	}
	return st
}

func planDevice(t *testing.T, c *impl.MediaSanitizationController, tag, method string) impl.DeviceState {
	t.Helper()
	st, err := c.PlanSanitization(tag, method)
	if err != nil {
		t.Fatalf("PlanSanitization(%q,%q) failed: %v", tag, method, err)
	}
	return st
}

func applyDevice(t *testing.T, c *impl.MediaSanitizationController, tag, operator string) impl.DeviceState {
	t.Helper()
	st, err := c.ApplySanitization(tag, operator)
	if err != nil {
		t.Fatalf("ApplySanitization(%q) failed: %v", tag, err)
	}
	return st
}

func TestRegisterDeviceCreatesAuditEntry(t *testing.T) {
	c := newSanitizer()
	st := registerDevice(t, c, impl.DeviceSpec{AssetTag: "asset-1", Media: impl.MediaSSD, Class: impl.ClassInternal, SizeGB: 512})
	if st.State != impl.StateRegistered || st.AssetTag != "asset-1" {
		t.Fatalf("state = %+v, want registered asset-1", st)
	}
	if st.Media != impl.MediaSSD || st.Class != impl.ClassInternal || st.SizeGB != 512 {
		t.Fatalf("device = %+v, want ssd/internal/512", st)
	}
	if st.Method != "" || st.Operator != "" || st.Attempts != 0 {
		t.Fatalf("fresh device = %+v, want empty method/operator and zero attempts", st)
	}
	if got := c.DeviceCount(); got != 1 {
		t.Fatalf("device count = %d, want 1", got)
	}
	events := c.Events()
	if len(events) != 1 || events[0].Action != "register" || events[0].To != impl.StateRegistered {
		t.Fatalf("events = %+v, want one register event", events)
	}
	if n, err := c.VerifyAudit(); err != nil || n != 1 {
		t.Fatalf("VerifyAudit = %d, %v; want 1, nil", n, err)
	}
}

func TestRegisterDeviceValidationAndLimit(t *testing.T) {
	c := impl.NewMediaSanitizationController(impl.SanitizeConfig{MaxDevices: 2, MaxVerifyAttempts: 2, MaxSampleBlocks: 4, MaxAuditEvents: 64})
	if _, err := c.RegisterDevice(impl.DeviceSpec{AssetTag: " ", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 1}); !errors.Is(err, impl.ErrInvalidAsset) {
		t.Fatalf("blank tag error = %v, want ErrInvalidAsset", err)
	}
	if _, err := c.RegisterDevice(impl.DeviceSpec{AssetTag: "a1", Media: "floppy", Class: impl.ClassPublic, SizeGB: 1}); !errors.Is(err, impl.ErrInvalidMedia) {
		t.Fatalf("bad media error = %v, want ErrInvalidMedia", err)
	}
	if _, err := c.RegisterDevice(impl.DeviceSpec{AssetTag: "a1", Media: impl.MediaHDD, Class: "top", SizeGB: 1}); !errors.Is(err, impl.ErrInvalidClass) {
		t.Fatalf("bad class error = %v, want ErrInvalidClass", err)
	}
	if _, err := c.RegisterDevice(impl.DeviceSpec{AssetTag: "a1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 0}); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("bad size error = %v, want ErrInvalidSize", err)
	}
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "a1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 1})
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "a2", Media: impl.MediaSSD, Class: impl.ClassInternal, SizeGB: 1})
	if _, err := c.RegisterDevice(impl.DeviceSpec{AssetTag: "a1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 1}); !errors.Is(err, impl.ErrAssetExists) {
		t.Fatalf("duplicate tag error = %v, want ErrAssetExists", err)
	}
	if _, err := c.RegisterDevice(impl.DeviceSpec{AssetTag: "a3", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 1}); !errors.Is(err, impl.ErrAssetLimit) {
		t.Fatalf("asset limit error = %v, want ErrAssetLimit", err)
	}
}

func TestPlanMethodAdequacy(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "public", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "internal", Media: impl.MediaHDD, Class: impl.ClassInternal, SizeGB: 100})
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "secret", Media: impl.MediaSSD, Class: impl.ClassSecret, SizeGB: 100})
	if st := planDevice(t, c, "public", impl.MethodClear); st.State != impl.StatePlanned || st.Method != impl.MethodClear {
		t.Fatalf("public clear plan = %+v, want planned clear", st)
	}
	if _, err := c.PlanSanitization("internal", impl.MethodClear); !errors.Is(err, impl.ErrMethodInsufficient) {
		t.Fatalf("internal clear error = %v, want ErrMethodInsufficient", err)
	}
	if st := planDevice(t, c, "internal", impl.MethodPurge); st.Method != impl.MethodPurge {
		t.Fatalf("internal purge plan = %+v, want purge", st)
	}
	if _, err := c.PlanSanitization("secret", impl.MethodPurge); !errors.Is(err, impl.ErrMethodInsufficient) {
		t.Fatalf("secret purge error = %v, want ErrMethodInsufficient", err)
	}
	if st := planDevice(t, c, "secret", impl.MethodDestroy); st.Method != impl.MethodDestroy {
		t.Fatalf("secret destroy plan = %+v, want destroy", st)
	}
}

func TestPlanStateAndMethodValidation(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "asset-1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	if _, err := c.PlanSanitization("missing", impl.MethodClear); !errors.Is(err, impl.ErrAssetNotFound) {
		t.Fatalf("missing asset error = %v, want ErrAssetNotFound", err)
	}
	if _, err := c.PlanSanitization("asset-1", "wipe"); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("invalid method error = %v, want ErrInvalidMethod", err)
	}
	planDevice(t, c, "asset-1", impl.MethodClear)
	if _, err := c.PlanSanitization("asset-1", impl.MethodPurge); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("second plan error = %v, want ErrInvalidState", err)
	}
}

func TestApplySanitizationRules(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "asset-1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	if _, err := c.ApplySanitization("asset-1", "op-1"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("apply before plan error = %v, want ErrInvalidState", err)
	}
	planDevice(t, c, "asset-1", impl.MethodClear)
	if _, err := c.ApplySanitization("asset-1", " "); !errors.Is(err, impl.ErrInvalidOperator) {
		t.Fatalf("blank operator error = %v, want ErrInvalidOperator", err)
	}
	st := applyDevice(t, c, "asset-1", "op-1")
	if st.State != impl.StateSanitized || st.Operator != "op-1" {
		t.Fatalf("applied state = %+v, want sanitized by op-1", st)
	}
	events := c.Events()
	if len(events) != 3 || events[2].Action != "apply" || events[2].To != impl.StateSanitized {
		t.Fatalf("events = %+v, want register/plan/apply", events)
	}
}

func TestVerificationSuccess(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "asset-1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "asset-1", impl.MethodClear)
	applyDevice(t, c, "asset-1", "op-1")
	st, err := c.RecordVerification("asset-1", impl.SampleResult{BlocksRead: 3})
	if err != nil {
		t.Fatalf("RecordVerification failed: %v", err)
	}
	if st.State != impl.StateVerified || st.Attempts != 1 || st.SampleBlocks != 3 {
		t.Fatalf("verified state = %+v, want verified with one attempt and 3 blocks", st)
	}
	if n, err := c.VerifyAudit(); err != nil || n != 4 {
		t.Fatalf("VerifyAudit = %d, %v; want 4, nil", n, err)
	}
}

func TestResidualVerificationFailsAndReplan(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "asset-1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "asset-1", impl.MethodPurge)
	applyDevice(t, c, "asset-1", "op-1")
	if _, err := c.RecordVerification("asset-1", impl.SampleResult{BlocksRead: 2, Residual: true}); !errors.Is(err, impl.ErrResidualData) {
		t.Fatalf("residual verification error = %v, want ErrResidualData", err)
	}
	st, ok := c.Device("asset-1")
	if !ok || st.State != impl.StateFailed || st.Attempts != 1 {
		t.Fatalf("state after residual = %+v ok=%v, want failed attempt 1", st, ok)
	}
	planDevice(t, c, "asset-1", impl.MethodPurge)
	applyDevice(t, c, "asset-1", "op-2")
	st, err := c.RecordVerification("asset-1", impl.SampleResult{BlocksRead: 2})
	if err != nil || st.State != impl.StateVerified || st.Attempts != 2 {
		t.Fatalf("second verification = %+v, %v; want verified attempt 2", st, err)
	}
}

func TestSampleBudgetAndWitness(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "disk", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "disk", impl.MethodClear)
	applyDevice(t, c, "disk", "op-1")
	if _, err := c.RecordVerification("disk", impl.SampleResult{BlocksRead: 5}); !errors.Is(err, impl.ErrSampleBudget) {
		t.Fatalf("over sample budget error = %v, want ErrSampleBudget", err)
	}
	if _, err := c.RecordVerification("disk", impl.SampleResult{BlocksRead: 0}); !errors.Is(err, impl.ErrSampleBudget) {
		t.Fatalf("zero sample error = %v, want ErrSampleBudget", err)
	}
	if st, _ := c.Device("disk"); st.State != impl.StateSanitized {
		t.Fatalf("state after rejected samples = %+v, want sanitized", st)
	}
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "secret", Media: impl.MediaSSD, Class: impl.ClassSecret, SizeGB: 100})
	planDevice(t, c, "secret", impl.MethodDestroy)
	applyDevice(t, c, "secret", "op-1")
	if _, err := c.RecordVerification("secret", impl.SampleResult{}); !errors.Is(err, impl.ErrInvalidWitness) {
		t.Fatalf("missing witness error = %v, want ErrInvalidWitness", err)
	}
	if st, err := c.RecordVerification("secret", impl.SampleResult{Witness: "w-1"}); err != nil || st.State != impl.StateVerified {
		t.Fatalf("destroy verification = %+v, %v; want verified", st, err)
	}
}

func TestFailSanitizationAndDowngrade(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "asset-1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "asset-1", impl.MethodPurge)
	applyDevice(t, c, "asset-1", "op-1")
	if _, err := c.FailSanitization("asset-1", " "); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("blank reason error = %v, want ErrInvalidReason", err)
	}
	st, err := c.FailSanitization("asset-1", "device error")
	if err != nil || st.State != impl.StateFailed {
		t.Fatalf("fail sanitization = %+v, %v; want failed", st, err)
	}
	if _, err := c.PlanSanitization("asset-1", impl.MethodClear); !errors.Is(err, impl.ErrMethodDowngrade) {
		t.Fatalf("downgrade error = %v, want ErrMethodDowngrade", err)
	}
	if st := planDevice(t, c, "asset-1", impl.MethodPurge); st.State != impl.StatePlanned {
		t.Fatalf("replan state = %+v, want planned", st)
	}
}

func TestReleaseDeviceRules(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "clear", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "clear", impl.MethodClear)
	applyDevice(t, c, "clear", "op-1")
	if _, err := c.ReleaseDevice("clear", "site-a"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("release before verify error = %v, want ErrInvalidState", err)
	}
	if _, err := c.RecordVerification("clear", impl.SampleResult{BlocksRead: 2}); err != nil {
		t.Fatalf("verify clear failed: %v", err)
	}
	st, err := c.ReleaseDevice("clear", "site-a")
	if err != nil || st.State != impl.StateReleased {
		t.Fatalf("release clear = %+v, %v; want released", st, err)
	}
	if _, ok := c.Device("clear"); ok {
		t.Fatal("released device still visible")
	}
	if _, err := c.ReleaseDevice("clear", "site-a"); !errors.Is(err, impl.ErrAssetRetired) {
		t.Fatalf("repeat release error = %v, want ErrAssetRetired", err)
	}

	registerDevice(t, c, impl.DeviceSpec{AssetTag: "destroy", Media: impl.MediaSSD, Class: impl.ClassSecret, SizeGB: 100})
	planDevice(t, c, "destroy", impl.MethodDestroy)
	applyDevice(t, c, "destroy", "op-2")
	if _, err := c.RecordVerification("destroy", impl.SampleResult{Witness: "w-1"}); err != nil {
		t.Fatalf("verify destroy failed: %v", err)
	}
	st, err = c.ReleaseDevice("destroy", "shredder")
	if err != nil || st.State != impl.StateDestroyed {
		t.Fatalf("release destroy = %+v, %v; want destroyed", st, err)
	}
	if got := c.DeviceCount(); got != 0 {
		t.Fatalf("device count = %d, want 0", got)
	}
}

func TestAuditChainIsOrderedAndCopy(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "asset-1", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "asset-1", impl.MethodClear)
	applyDevice(t, c, "asset-1", "op-1")
	if _, err := c.RecordVerification("asset-1", impl.SampleResult{BlocksRead: 2}); err != nil {
		t.Fatalf("verify failed: %v", err)
	}
	events := c.Events()
	if len(events) != 4 {
		t.Fatalf("event count = %d, want 4", len(events))
	}
	for i, e := range events {
		if e.Seq != i+1 {
			t.Fatalf("event %d seq = %d, want %d", i, e.Seq, i+1)
		}
		if i > 0 && e.PrevHash != events[i-1].Hash {
			t.Fatalf("event %d prev hash = %q, want %q", i, e.PrevHash, events[i-1].Hash)
		}
	}
	if n, err := c.VerifyAudit(); err != nil || n != 4 {
		t.Fatalf("VerifyAudit = %d, %v; want 4, nil", n, err)
	}
	events[0].Detail = "tampered"
	if n, err := c.VerifyAudit(); err != nil || n != 4 {
		t.Fatalf("VerifyAudit after copy mutation = %d, %v; want 4, nil", n, err)
	}
}

func TestSnapshotRestorePreservesSanitization(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "live", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "live", impl.MethodClear)
	applyDevice(t, c, "live", "op-1")
	if _, err := c.RecordVerification("live", impl.SampleResult{BlocksRead: 2}); err != nil {
		t.Fatalf("verify failed: %v", err)
	}
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "ready", Media: impl.MediaSSD, Class: impl.ClassInternal, SizeGB: 200})
	planDevice(t, c, "ready", impl.MethodPurge)
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "gone", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 50})
	planDevice(t, c, "gone", impl.MethodClear)
	applyDevice(t, c, "gone", "op-2")
	if _, err := c.RecordVerification("gone", impl.SampleResult{BlocksRead: 1}); err != nil {
		t.Fatalf("verify gone failed: %v", err)
	}
	if _, err := c.ReleaseDevice("gone", "site-b"); err != nil {
		t.Fatalf("release gone failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSanitizer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.DeviceCount(); got != 2 {
		t.Fatalf("restored device count = %d, want 2", got)
	}
	st, ok := restored.Device("live")
	if !ok || st.State != impl.StateVerified || st.Attempts != 1 {
		t.Fatalf("restored live = %+v ok=%v, want verified attempt 1", st, ok)
	}
	st, ok = restored.Device("ready")
	if !ok || st.State != impl.StatePlanned || st.Method != impl.MethodPurge {
		t.Fatalf("restored ready = %+v ok=%v, want planned purge", st, ok)
	}
	if n, err := restored.VerifyAudit(); err != nil || n != 11 {
		t.Fatalf("restored VerifyAudit = %d, %v; want 11, nil", n, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "keep", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	before := c.DeviceCount()
	if err := c.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := c.DeviceCount(); got != before {
		t.Fatalf("device count after bad restore = %d, want %d", got, before)
	}
	if _, err := c.VerifyAudit(); err != nil {
		t.Fatalf("audit after bad restore failed: %v", err)
	}
}

func TestConcurrentApplySingleWinner(t *testing.T) {
	c := newSanitizer()
	registerDevice(t, c, impl.DeviceSpec{AssetTag: "race", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100})
	planDevice(t, c, "race", impl.MethodClear)
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := c.ApplySanitization("race", "op")
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrInvalidState):
		default:
			t.Fatalf("concurrent apply error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("apply winners = %d, want 1", wins)
	}
}

func TestConcurrentRegisterSingleWinner(t *testing.T) {
	c := newSanitizer()
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := c.RegisterDevice(impl.DeviceSpec{AssetTag: "same", Media: impl.MediaHDD, Class: impl.ClassPublic, SizeGB: 100 + n})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrAssetExists):
		default:
			t.Fatalf("concurrent register error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("register winners = %d, want 1", wins)
	}
	if got := c.DeviceCount(); got != 1 {
		t.Fatalf("device count = %d, want 1", got)
	}
}
