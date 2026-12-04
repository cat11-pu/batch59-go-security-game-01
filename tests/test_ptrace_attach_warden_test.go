package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-sys-10"
)

func newWarden() *impl.PtraceAttachWarden {
	return impl.NewPtraceAttachWarden(impl.Config{
		MaxTargets:   8,
		MaxTracees:   8,
		MaxPerTracer: 4,
		MaxEvents:    32,
		YamaScope:    1,
	})
}

func regTarget(t *testing.T, w *impl.PtraceAttachWarden, pid, uid, parent int, dumpable bool, ns string) {
	t.Helper()
	if err := w.RegisterTarget(impl.Target{
		PID: pid, UID: uid, ParentPID: parent, Dumpable: dumpable, UserNS: ns,
	}); err != nil {
		t.Fatalf("register target %d: %v", pid, err)
	}
}

func attachOK(t *testing.T, w *impl.PtraceAttachWarden, req impl.AttachRequest) impl.AttachResult {
	t.Helper()
	res, err := w.Attach(req)
	if err != nil {
		t.Fatalf("attach %s: %v", req.RequestID, err)
	}
	return res
}

func TestRegisterTargetValidatesAndLimits(t *testing.T) {
	w := impl.NewPtraceAttachWarden(impl.Config{
		MaxTargets: 1, MaxTracees: 4, MaxPerTracer: 2, MaxEvents: 8, YamaScope: 1,
	})
	bad := []impl.Target{
		{PID: 0, UID: 1, ParentPID: 1, Dumpable: true, UserNS: "ns"},
		{PID: 1, UID: -1, ParentPID: 1, Dumpable: true, UserNS: "ns"},
		{PID: 1, UID: 1, ParentPID: 0, Dumpable: true, UserNS: "ns"},
		{PID: 1, UID: 1, ParentPID: 1, Dumpable: true, UserNS: ""},
	}
	for i, target := range bad {
		if err := w.RegisterTarget(target); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d err = %v, want ErrInvalidRequest", i, err)
		}
	}
	regTarget(t, w, 10, 1000, 1, true, "ns")
	if err := w.RegisterTarget(impl.Target{PID: 10, UID: 1000, ParentPID: 1, Dumpable: true, UserNS: "ns"}); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate err = %v, want ErrTargetExists", err)
	}
	if err := w.UnregisterTarget(10); err != nil {
		t.Fatalf("unregister target: %v", err)
	}
	if err := w.UnregisterTarget(10); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unregister unknown err = %v, want ErrTargetNotFound", err)
	}
	regTarget(t, w, 10, 1000, 1, true, "ns")
	if err := w.RegisterTarget(impl.Target{PID: 11, UID: 1000, ParentPID: 1, Dumpable: true, UserNS: "ns"}); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("limit err = %v, want ErrTargetLimit", err)
	}
}

func TestSetYamaScope(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative scope err = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetYamaScope(4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("large scope err = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetYamaScope(2); err != nil {
		t.Fatalf("set scope 2: %v", err)
	}
	if got := w.Config().YamaScope; got != 2 {
		t.Fatalf("scope = %d, want 2", got)
	}
}

func TestAttachClassicAllowsSameUID(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns")
	res := attachOK(t, w, impl.AttachRequest{
		RequestID: "a1", TracerPID: 200, TracerUID: 1000, TargetPID: 100,
		SameUserNS: true,
	})
	if !res.Allowed || res.TraceeCount != 1 {
		t.Fatalf("result = %+v", res)
	}
	if tracer, ok := w.TracedBy(100); !ok || tracer != 200 {
		t.Fatalf("traced by = %d,%v, want 200,true", tracer, ok)
	}
	tracees := w.Tracees(200)
	if len(tracees) != 1 || tracees[0] != 100 {
		t.Fatalf("tracees = %+v, want [100]", tracees)
	}
}

func TestAttachRestrictedAllowsOnlyParentOrCap(t *testing.T) {
	w := newWarden()
	regTarget(t, w, 100, 1000, 10, true, "ns")
	regTarget(t, w, 101, 1000, 10, true, "ns")
	if err := w.SetYamaScope(1); err != nil {
		t.Fatalf("scope: %v", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "parent", TracerPID: 10, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "stranger", TracerPID: 11, TracerUID: 1000, TargetPID: 101, SameUserNS: true,
	}); !errors.Is(err, impl.ErrYamaDenied) {
		t.Fatalf("stranger err = %v, want ErrYamaDenied", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "cap", TracerPID: 11, TracerUID: 1000, TargetPID: 101,
		CapSysPtrace: true, SameUserNS: true,
	})
}

func TestAttachAdminScopeRequiresCap(t *testing.T) {
	w := newWarden()
	regTarget(t, w, 100, 1000, 10, true, "ns")
	regTarget(t, w, 101, 1000, 10, true, "ns")
	if err := w.SetYamaScope(2); err != nil {
		t.Fatalf("scope: %v", err)
	}
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "no-cap", TracerPID: 10, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	}); !errors.Is(err, impl.ErrYamaDenied) {
		t.Fatalf("no cap err = %v, want ErrYamaDenied", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "cap", TracerPID: 10, TracerUID: 1000, TargetPID: 101,
		CapSysPtrace: true, SameUserNS: true,
	})
}

func TestAttachRejectsUIDMismatchWithoutCap(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns")
	regTarget(t, w, 101, 1000, 1, true, "ns")
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "mismatch", TracerPID: 200, TracerUID: 2000, TargetPID: 100, SameUserNS: true,
	}); !errors.Is(err, impl.ErrUIDMismatch) {
		t.Fatalf("uid mismatch err = %v, want ErrUIDMismatch", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "cap", TracerPID: 200, TracerUID: 2000, TargetPID: 101,
		CapSysPtrace: true, SameUserNS: true,
	})
}

func TestAttachRejectsNonDumpableWithoutCap(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, false, "ns")
	regTarget(t, w, 101, 1000, 1, false, "ns")
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "nodump", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	}); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("dumpable err = %v, want ErrNotDumpable", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "cap", TracerPID: 200, TracerUID: 1000, TargetPID: 101,
		CapSysPtrace: true, SameUserNS: true,
	})
}

func TestAttachRejectsNamespaceMismatchWithoutCap(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns-a")
	regTarget(t, w, 101, 1000, 1, true, "ns-b")
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "ns", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: false,
	}); !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("namespace err = %v, want ErrNamespaceMismatch", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "cap", TracerPID: 200, TracerUID: 1000, TargetPID: 101,
		CapSysPtrace: true, SameUserNS: false,
	})
}

func TestAttachRejectsSecondTracerAndIsIdempotentForSame(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns")
	first := attachOK(t, w, impl.AttachRequest{
		RequestID: "first", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	again := attachOK(t, w, impl.AttachRequest{
		RequestID: "again", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	if !again.Duplicate || again.TraceeCount != first.TraceeCount {
		t.Fatalf("repeat attach = %+v", again)
	}
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "other", TracerPID: 201, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	}); !errors.Is(err, impl.ErrAlreadyTraced) {
		t.Fatalf("second tracer err = %v, want ErrAlreadyTraced", err)
	}
	if st := w.Stats(); st.Attachments != 1 || st.Denials != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestAttachEnforcesQuotas(t *testing.T) {
	w := impl.NewPtraceAttachWarden(impl.Config{
		MaxTargets: 4, MaxTracees: 4, MaxPerTracer: 1, MaxEvents: 16, YamaScope: 0,
	})
	regTarget(t, w, 100, 1000, 1, true, "ns")
	regTarget(t, w, 101, 1000, 1, true, "ns")
	attachOK(t, w, impl.AttachRequest{
		RequestID: "one", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "two", TracerPID: 200, TracerUID: 1000, TargetPID: 101, SameUserNS: true,
	}); !errors.Is(err, impl.ErrTracerQuota) {
		t.Fatalf("per-tracer quota err = %v, want ErrTracerQuota", err)
	}
	global := impl.NewPtraceAttachWarden(impl.Config{
		MaxTargets: 4, MaxTracees: 1, MaxPerTracer: 4, MaxEvents: 16, YamaScope: 0,
	})
	regTarget(t, global, 100, 1000, 1, true, "ns")
	regTarget(t, global, 101, 1000, 1, true, "ns")
	attachOK(t, global, impl.AttachRequest{
		RequestID: "g1", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	if _, err := global.Attach(impl.AttachRequest{
		RequestID: "g2", TracerPID: 201, TracerUID: 1000, TargetPID: 101, SameUserNS: true,
	}); !errors.Is(err, impl.ErrGlobalQuota) {
		t.Fatalf("global quota err = %v, want ErrGlobalQuota", err)
	}
}

func TestDetachRulesAndQuotaRelease(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns")
	regTarget(t, w, 101, 1000, 1, true, "ns")
	if err := w.Detach(200, 100, "d0"); !errors.Is(err, impl.ErrNotTraced) {
		t.Fatalf("detach untraced err = %v, want ErrNotTraced", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "a1", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	if err := w.Detach(201, 100, "d1"); !errors.Is(err, impl.ErrNotTracer) {
		t.Fatalf("wrong tracer err = %v, want ErrNotTracer", err)
	}
	if err := w.Detach(200, 100, "d2"); err != nil {
		t.Fatalf("detach: %v", err)
	}
	if _, ok := w.TracedBy(100); ok {
		t.Fatal("relationship survived detach")
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "a2", TracerPID: 201, TracerUID: 1000, TargetPID: 101, SameUserNS: true,
	})
}

func TestAttachRequestIDIdempotentAndConflict(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns")
	regTarget(t, w, 101, 1000, 1, true, "ns")
	req := impl.AttachRequest{
		RequestID: "same", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	}
	first := attachOK(t, w, req)
	second := attachOK(t, w, req)
	if !second.Duplicate || second.TraceeCount != first.TraceeCount {
		t.Fatalf("second = %+v, first = %+v", second, first)
	}
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "same", TracerPID: 200, TracerUID: 1000, TargetPID: 101, SameUserNS: true,
	}); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflict err = %v, want ErrRequestConflict", err)
	}
}

func TestExecNormalKeepsRelationship(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns")
	attachOK(t, w, impl.AttachRequest{
		RequestID: "a1", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	if err := w.Exec(100, false, "e1"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if tracer, ok := w.TracedBy(100); !ok || tracer != 200 {
		t.Fatalf("trace lost after normal exec: %d,%v", tracer, ok)
	}
	target, ok := w.Target(100)
	if !ok || !target.Dumpable {
		t.Fatalf("target after exec = %+v,%v", target, ok)
	}
	if err := w.Exec(100, false, "e1"); err != nil {
		t.Fatalf("repeat exec: %v", err)
	}
	if st := w.Stats(); st.Execs != 1 {
		t.Fatalf("exec count = %d, want 1", st.Execs)
	}
}

func TestEventsRetainRecentBudget(t *testing.T) {
	w := impl.NewPtraceAttachWarden(impl.Config{
		MaxTargets: 4, MaxTracees: 4, MaxPerTracer: 4, MaxEvents: 3, YamaScope: 0,
	})
	regTarget(t, w, 100, 1000, 1, true, "ns")
	regTarget(t, w, 101, 1000, 1, true, "ns")
	attachOK(t, w, impl.AttachRequest{
		RequestID: "e1", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "e2", TracerPID: 200, TracerUID: 2000, TargetPID: 101, SameUserNS: true,
	}); !errors.Is(err, impl.ErrUIDMismatch) {
		t.Fatalf("denied attach err = %v, want ErrUIDMismatch", err)
	}
	attachOK(t, w, impl.AttachRequest{
		RequestID: "e3", TracerPID: 201, TracerUID: 1000, TargetPID: 101, SameUserNS: true,
	})
	if _, err := w.Attach(impl.AttachRequest{
		RequestID: "e4", TracerPID: 202, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	}); !errors.Is(err, impl.ErrAlreadyTraced) {
		t.Fatalf("second tracer err = %v, want ErrAlreadyTraced", err)
	}
	events := w.Events()
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	for i := 1; i < len(events); i++ {
		if events[i].Seq != events[i-1].Seq+1 {
			t.Fatalf("event sequence gap: %+v", events)
		}
	}
	if events[0].Seq != 2 || events[2].Seq != 4 {
		t.Fatalf("event sequences = %d..%d, want 2..4", events[0].Seq, events[2].Seq)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	w := newWarden()
	if err := w.SetYamaScope(0); err != nil {
		t.Fatalf("scope: %v", err)
	}
	regTarget(t, w, 100, 1000, 1, true, "ns")
	attachOK(t, w, impl.AttachRequest{
		RequestID: "a1", TracerPID: 200, TracerUID: 1000, TargetPID: 100, SameUserNS: true,
	})
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if err := w.Detach(200, 100, "d1"); err != nil {
		t.Fatalf("detach: %v", err)
	}
	if _, ok := w.TracedBy(100); ok {
		t.Fatal("relationship missing before restore check")
	}
	if err := w.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if tracer, ok := w.TracedBy(100); !ok || tracer != 200 {
		t.Fatalf("restored relation = %d,%v", tracer, ok)
	}
	if got := w.Config().YamaScope; got != 0 {
		t.Fatalf("restored scope = %d, want 0", got)
	}
	before := w.Stats()
	if err := w.Restore([]byte("bad")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore err = %v, want ErrBadSnapshot", err)
	}
	if after := w.Stats(); after != before {
		t.Fatalf("stats changed after bad restore: %+v vs %+v", before, after)
	}
}
