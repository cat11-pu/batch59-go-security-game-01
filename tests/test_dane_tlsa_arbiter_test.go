package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-net-01"
)

var daneNow = time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)

func newDaneArbiter(maxRecords int, maxTTL time.Duration) *impl.DaneTlsaArbiter {
	a := impl.NewDaneTlsaArbiter(impl.DaneConfig{MaxRecordsPerService: maxRecords, MaxTTL: maxTTL})
	a.SetNow(daneNow)
	return a
}

func daneService(host string) impl.ServiceKey {
	return impl.ServiceKey{Host: host, Port: 443, Transport: "tcp"}
}

func tlsa(usage, selector, matching int, data string) impl.TlsaRecord {
	return impl.TlsaRecord{Usage: usage, Selector: selector, Matching: matching, Data: data}
}

func validPublication(service impl.ServiceKey) impl.TlsaPublication {
	return impl.TlsaPublication{
		Service:       service,
		Records:       []impl.TlsaRecord{tlsa(3, 0, 0, "leaf-cert")},
		Authenticated: true,
		TTL:           time.Minute,
	}
}

func mustPublish(t *testing.T, a *impl.DaneTlsaArbiter, pub impl.TlsaPublication) impl.TlsaPolicy {
	t.Helper()
	policy, err := a.Publish(pub)
	if err != nil {
		t.Fatalf("Publish(%+v) failed: %v", pub.Service, err)
	}
	return policy
}

func TestPublishValidatesServiceAndRecords(t *testing.T) {
	a := newDaneArbiter(8, 0)
	base := validPublication(daneService("tls.example.test"))

	bad := base
	bad.Service.Host = " "
	if _, err := a.Publish(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank host error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Service.Port = 0
	if _, err := a.Publish(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Service.Port = 70000
	if _, err := a.Publish(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized port error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Service.Transport = "sctp"
	if _, err := a.Publish(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unsupported transport error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Records = nil
	if _, err := a.Publish(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty records error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.TTL = 0
	if _, err := a.Publish(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidRequest", err)
	}
	for _, record := range []impl.TlsaRecord{
		tlsa(4, 0, 0, "x"),
		tlsa(3, 2, 0, "x"),
		tlsa(3, 0, 3, "x"),
	} {
		bad = base
		bad.Records = []impl.TlsaRecord{record}
		if _, err := a.Publish(bad); !errors.Is(err, impl.ErrUnsupportedRecord) {
			t.Fatalf("record %+v error = %v, want ErrUnsupportedRecord", record, err)
		}
	}
	bad = base
	bad.Records = []impl.TlsaRecord{tlsa(3, 0, 0, " ")}
	if _, err := a.Publish(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank association error = %v, want ErrInvalidRequest", err)
	}
	if stats := a.Stats(); stats.Services != 0 || stats.Records != 0 {
		t.Fatalf("stats after rejected publications = %+v, want an empty arbiter", stats)
	}
}

func TestPublishDedupesAndEnforcesRecordBudget(t *testing.T) {
	a := newDaneArbiter(2, 0)
	service := daneService("tls.example.test")
	pub := validPublication(service)
	pub.Records = []impl.TlsaRecord{
		tlsa(3, 0, 0, "assoc-a"),
		tlsa(3, 0, 0, "assoc-a"),
		tlsa(3, 0, 0, "assoc-b"),
	}
	policy := mustPublish(t, a, pub)
	if len(policy.Records) != 2 {
		t.Fatalf("stored records = %d, want 2 after collapsing the exact duplicate", len(policy.Records))
	}
	overflow := validPublication(service)
	overflow.Records = []impl.TlsaRecord{
		tlsa(3, 0, 0, "assoc-a"),
		tlsa(3, 0, 0, "assoc-b"),
		tlsa(3, 0, 0, "assoc-c"),
	}
	if _, err := a.Publish(overflow); !errors.Is(err, impl.ErrRecordBudget) {
		t.Fatalf("overflow error = %v, want ErrRecordBudget", err)
	}
	stored, ok := a.Lookup(service)
	if !ok || len(stored.Records) != 2 || stored.Generation != 1 {
		t.Fatalf("policy after rejected publication = %+v/%v, want the generation 1 record set", stored, ok)
	}
	verdict, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{
		CertID: "assoc-a", SPKIID: "assoc-a", CertSHA256: "assoc-a", SPKISHA256: "assoc-a",
		CertSHA512: "assoc-a", SPKISHA512: "assoc-a",
	}})
	if err != nil || verdict.Record.Data != "assoc-a" {
		t.Fatalf("evaluation after rejected publication = %+v/%v, want assoc-a", verdict, err)
	}
}

func TestEvaluateUnknownServiceAndWithdraw(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	if _, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}); !errors.Is(err, impl.ErrNoPolicy) {
		t.Fatalf("unknown service error = %v, want ErrNoPolicy", err)
	}
	mustPublish(t, a, validPublication(service))
	if err := a.Withdraw(daneService("missing.example.test")); !errors.Is(err, impl.ErrNoPolicy) {
		t.Fatalf("withdraw unknown service error = %v, want ErrNoPolicy", err)
	}
	if err := a.Withdraw(service); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if _, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}); !errors.Is(err, impl.ErrNoPolicy) {
		t.Fatalf("evaluation after withdraw error = %v, want ErrNoPolicy", err)
	}
	if stats := a.Stats(); stats.Services != 0 {
		t.Fatalf("services after withdraw = %d, want 0", stats.Services)
	}
}

func TestEvaluateFailsClosedOnPolicyTrust(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	chain := impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}

	pub := validPublication(service)
	pub.Authenticated = false
	mustPublish(t, a, pub)
	if _, err := a.Evaluate(service, chain); !errors.Is(err, impl.ErrInsecurePolicy) {
		t.Fatalf("insecure policy error = %v, want ErrInsecurePolicy", err)
	}

	pub = validPublication(service)
	pub.Bogus = true
	mustPublish(t, a, pub)
	if _, err := a.Evaluate(service, chain); !errors.Is(err, impl.ErrBogusPolicy) {
		t.Fatalf("bogus policy error = %v, want ErrBogusPolicy", err)
	}

	pub = validPublication(service)
	pub.Bogus = true
	pub.Authenticated = false
	mustPublish(t, a, pub)
	if _, err := a.Evaluate(service, chain); !errors.Is(err, impl.ErrBogusPolicy) {
		t.Fatalf("bogus and insecure policy error = %v, want ErrBogusPolicy", err)
	}
	if stats := a.Stats(); stats.Rejected != 3 || stats.Matched != 0 {
		t.Fatalf("stats = %+v, want three rejections", stats)
	}
}

func TestEvaluateDaneEELeafMatch(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	pub := validPublication(service)
	pub.Records = []impl.TlsaRecord{tlsa(3, 0, 0, "leaf-cert")}
	policy := mustPublish(t, a, pub)
	verdict, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{
		CertID: "leaf-cert", SPKIID: "leaf-spki", CertSHA256: "leaf-256", SPKISHA256: "spki-256",
		CertSHA512: "leaf-512", SPKISHA512: "spki-512",
	}})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Record != pub.Records[0] {
		t.Fatalf("verdict record = %+v, want %+v", verdict.Record, pub.Records[0])
	}
	if verdict.Generation != policy.Generation || verdict.ChainPosition != 0 {
		t.Fatalf("verdict identity = %+v, want generation %d at the leaf", verdict, policy.Generation)
	}
	if !verdict.ExpiresAt.Equal(daneNow.Add(time.Minute)) {
		t.Fatalf("verdict expiry = %v, want %v", verdict.ExpiresAt, daneNow.Add(time.Minute))
	}
	if stats := a.Stats(); stats.Matched != 1 {
		t.Fatalf("matched = %d, want 1", stats.Matched)
	}
}

func TestEvaluateDaneEESpkiDigestMatch(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	pub := validPublication(service)
	pub.Records = []impl.TlsaRecord{
		tlsa(3, 1, 1, "AABB"),
		tlsa(3, 1, 2, "CCDD"),
	}
	mustPublish(t, a, pub)
	both := impl.PresentedChain{Leaf: impl.CertView{SPKISHA256: "aabb", SPKISHA512: "ccdd"}}
	verdict, err := a.Evaluate(service, both)
	if err != nil {
		t.Fatalf("Evaluate with both digests failed: %v", err)
	}
	if verdict.Record.Matching != 1 {
		t.Fatalf("selected matching = %d, want the lower matching type 1", verdict.Record.Matching)
	}
	onlyLong := impl.PresentedChain{Leaf: impl.CertView{SPKISHA256: "ffff", SPKISHA512: "ccdd"}}
	verdict, err = a.Evaluate(service, onlyLong)
	if err != nil {
		t.Fatalf("Evaluate with only the 512 bit digest failed: %v", err)
	}
	if verdict.Record.Matching != 2 {
		t.Fatalf("selected matching = %d, want matching type 2", verdict.Record.Matching)
	}
	if _, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{SPKISHA256: "ffff", SPKISHA512: "eeee"}}); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("mismatched digests error = %v, want ErrNoMatch", err)
	}
}

func TestEvaluateDaneTAMatchesIssuerOnly(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	pub := validPublication(service)
	pub.Records = []impl.TlsaRecord{tlsa(2, 0, 0, "issuer-cert")}
	mustPublish(t, a, pub)
	chain := impl.PresentedChain{
		Leaf:    impl.CertView{CertID: "leaf-cert"},
		Issuers: []impl.CertView{{CertID: "issuer-cert"}},
	}
	verdict, err := a.Evaluate(service, chain)
	if err != nil {
		t.Fatalf("issuer association failed: %v", err)
	}
	if verdict.ChainPosition != 1 {
		t.Fatalf("chain position = %d, want 1 for the first issuer", verdict.ChainPosition)
	}
	leafOnly := impl.PresentedChain{Leaf: impl.CertView{CertID: "issuer-cert"}}
	if _, err := a.Evaluate(service, leafOnly); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("leaf-only association error = %v, want ErrNoMatch", err)
	}
	otherIssuer := impl.PresentedChain{
		Leaf:    impl.CertView{CertID: "leaf-cert"},
		Issuers: []impl.CertView{{CertID: "other-cert"}},
	}
	if _, err := a.Evaluate(service, otherIssuer); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("unrelated issuer error = %v, want ErrNoMatch", err)
	}
}

func TestEvaluatePKIXUsagesRequireTrust(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	pub := validPublication(service)
	pub.Records = []impl.TlsaRecord{tlsa(0, 0, 0, "leaf-cert")}
	mustPublish(t, a, pub)
	leaf := impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}
	if _, err := a.Evaluate(service, leaf); !errors.Is(err, impl.ErrNotPkixTrusted) {
		t.Fatalf("untrusted pkix-ee error = %v, want ErrNotPkixTrusted", err)
	}
	leaf.PKIXTrusted = true
	verdict, err := a.Evaluate(service, leaf)
	if err != nil || verdict.ChainPosition != 0 {
		t.Fatalf("trusted pkix-ee verdict = %+v/%v, want the leaf", verdict, err)
	}

	pub = validPublication(service)
	pub.Records = []impl.TlsaRecord{tlsa(1, 0, 0, "issuer-cert")}
	mustPublish(t, a, pub)
	chain := impl.PresentedChain{
		Leaf:    impl.CertView{CertID: "leaf-cert"},
		Issuers: []impl.CertView{{CertID: "issuer-cert"}},
	}
	if _, err := a.Evaluate(service, chain); !errors.Is(err, impl.ErrNotPkixTrusted) {
		t.Fatalf("untrusted pkix-ta error = %v, want ErrNotPkixTrusted", err)
	}
	chain.PKIXTrusted = true
	verdict, err = a.Evaluate(service, chain)
	if err != nil || verdict.ChainPosition != 1 {
		t.Fatalf("trusted pkix-ta verdict = %+v/%v, want the first issuer", verdict, err)
	}
}

func TestEvaluateMismatchAndStats(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	mustPublish(t, a, validPublication(service))
	if _, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{CertID: "other-cert"}}); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("mismatch error = %v, want ErrNoMatch", err)
	}
	stats := a.Stats()
	if stats.Rejected != 1 || stats.Matched != 0 || stats.Services != 1 {
		t.Fatalf("stats after mismatch = %+v, want one rejection", stats)
	}
	if _, ok := a.Lookup(service); !ok {
		t.Fatal("mismatch removed the policy")
	}
	if _, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}); err != nil {
		t.Fatalf("evaluation after mismatch failed: %v", err)
	}
	if stats := a.Stats(); stats.Matched != 1 {
		t.Fatalf("matched = %d, want 1", stats.Matched)
	}
}

func TestPolicyExpiryAndSweep(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	mustPublish(t, a, validPublication(service))
	chain := impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}
	a.SetNow(daneNow.Add(time.Minute))
	if _, err := a.Evaluate(service, chain); !errors.Is(err, impl.ErrPolicyExpired) {
		t.Fatalf("evaluation at expiry edge = %v, want ErrPolicyExpired", err)
	}
	if got := a.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := a.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	if _, err := a.Evaluate(service, chain); !errors.Is(err, impl.ErrPolicyExpired) {
		t.Fatalf("evaluation after sweep = %v, want ErrPolicyExpired", err)
	}
	if stats := a.Stats(); stats.Services != 0 {
		t.Fatalf("services after sweep = %d, want 0", stats.Services)
	}
	republished := mustPublish(t, a, validPublication(service))
	if republished.Generation != 2 {
		t.Fatalf("republished generation = %d, want 2", republished.Generation)
	}
	if _, err := a.Evaluate(service, chain); err != nil {
		t.Fatalf("evaluation after republication failed: %v", err)
	}
}

func TestTTLClampedAndLookupCopy(t *testing.T) {
	a := newDaneArbiter(8, time.Minute)
	service := daneService("tls.example.test")
	pub := validPublication(service)
	pub.TTL = time.Hour
	policy := mustPublish(t, a, pub)
	if !policy.ExpiresAt.Equal(daneNow.Add(time.Minute)) {
		t.Fatalf("clamped expiry = %v, want %v", policy.ExpiresAt, daneNow.Add(time.Minute))
	}
	policy.Records[0].Data = "tampered"
	stored, ok := a.Lookup(service)
	if !ok || stored.Records[0].Data != "leaf-cert" {
		t.Fatalf("Lookup after external mutation = %+v/%v, want leaf-cert", stored, ok)
	}
	if _, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}); err != nil {
		t.Fatalf("evaluation after copy mutation failed: %v", err)
	}
}

func TestRepublishReplacesPolicy(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	first := mustPublish(t, a, validPublication(service))
	oldChain := impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}
	if _, err := a.Evaluate(service, oldChain); err != nil {
		t.Fatalf("evaluation of the first policy failed: %v", err)
	}
	pub := validPublication(service)
	pub.Records = []impl.TlsaRecord{tlsa(3, 0, 0, "replacement-cert")}
	second := mustPublish(t, a, pub)
	if second.Generation != first.Generation+1 {
		t.Fatalf("replacement generation = %d, want %d", second.Generation, first.Generation+1)
	}
	if _, err := a.Evaluate(service, oldChain); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("evaluation of the retired record = %v, want ErrNoMatch", err)
	}
	if _, err := a.Evaluate(service, impl.PresentedChain{Leaf: impl.CertView{CertID: "replacement-cert"}}); err != nil {
		t.Fatalf("evaluation of the replacement failed: %v", err)
	}
	stored, ok := a.Lookup(service)
	if !ok || len(stored.Records) != 1 || stored.Records[0].Data != "replacement-cert" {
		t.Fatalf("stored replacement = %+v/%v, want one replacement record", stored, ok)
	}
	if stats := a.Stats(); stats.Services != 1 || stats.Records != 1 {
		t.Fatalf("stats = %+v, want one service with one record", stats)
	}
}

func TestRecordSelectionIsDeterministic(t *testing.T) {
	presented := impl.PresentedChain{Leaf: impl.CertView{
		CertID: "leaf-cert", SPKIID: "spki-a", CertSHA256: "leaf-256", SPKISHA256: "spki-a",
		CertSHA512: "leaf-512", SPKISHA512: "hash-b",
	}}
	records := []impl.TlsaRecord{
		tlsa(3, 1, 2, "hash-b"),
		tlsa(3, 0, 0, "leaf-cert"),
		tlsa(3, 1, 1, "spki-a"),
	}
	reversed := []impl.TlsaRecord{records[2], records[1], records[0]}

	a := newDaneArbiter(8, 0)
	pub := validPublication(daneService("tls.example.test"))
	pub.Records = records
	mustPublish(t, a, pub)
	first, err := a.Evaluate(daneService("tls.example.test"), presented)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if first.Record != tlsa(3, 0, 0, "leaf-cert") {
		t.Fatalf("selected record = %+v, want the lowest tuple", first.Record)
	}

	b := newDaneArbiter(8, 0)
	pub.Records = reversed
	mustPublish(t, b, pub)
	second, err := b.Evaluate(daneService("tls.example.test"), presented)
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	if second.Record != first.Record {
		t.Fatalf("record selection depends on publication order: %+v vs %+v", second.Record, first.Record)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	a := newDaneArbiter(8, 0)
	serviceA := daneService("a.example.test")
	serviceB := daneService("b.example.test")
	longLived := validPublication(serviceA)
	longLived.TTL = 10 * time.Minute
	mustPublish(t, a, longLived)
	shortLived := validPublication(serviceB)
	shortLived.TTL = time.Minute
	mustPublish(t, a, shortLived)
	a.SetNow(daneNow.Add(time.Minute))
	if got := a.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDaneArbiter(8, 0)
	restored.SetNow(daneNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	chainA := impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}
	if _, err := restored.Evaluate(serviceA, chainA); err != nil {
		t.Fatalf("evaluation of restored policy failed: %v", err)
	}
	if _, err := restored.Evaluate(serviceB, impl.PresentedChain{Leaf: impl.CertView{CertID: "leaf-cert"}}); !errors.Is(err, impl.ErrPolicyExpired) {
		t.Fatalf("restored expiry tombstone error = %v, want ErrPolicyExpired", err)
	}
	if got := restored.SweepExpired(); got != 0 {
		t.Fatalf("SweepExpired after restore = %d, want 0", got)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Evaluate(serviceA, chainA); err != nil {
		t.Fatalf("policy lost after bad restore: %v", err)
	}
}

func TestConcurrentEvaluateDuringRepublish(t *testing.T) {
	a := newDaneArbiter(8, 0)
	service := daneService("tls.example.test")
	oldPub := validPublication(service)
	oldPub.TTL = 10 * time.Minute
	oldPub.Records = []impl.TlsaRecord{tlsa(3, 1, 1, "old-hash")}
	oldPolicy := mustPublish(t, a, oldPub)

	newPub := validPublication(service)
	newPub.TTL = 20 * time.Minute
	newPub.Records = []impl.TlsaRecord{tlsa(3, 1, 2, "new-hash")}
	newExpiry := daneNow.Add(20 * time.Minute)
	chain := impl.PresentedChain{Leaf: impl.CertView{
		SPKISHA256: "old-hash", SPKISHA512: "new-hash",
	}}

	const workers = 24
	var wg sync.WaitGroup
	verdicts := make(chan impl.Verdict, workers)
	errs := make(chan error, workers)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := a.Publish(newPub); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := a.Evaluate(service, chain)
			if err != nil {
				errs <- err
				return
			}
			verdicts <- verdict
		}()
	}
	wg.Wait()
	close(errs)
	close(verdicts)
	for err := range errs {
		t.Fatalf("concurrent publish or evaluate error = %v, want nil", err)
	}
	count := 0
	for verdict := range verdicts {
		count++
		switch verdict.Record.Matching {
		case 1:
			if !verdict.ExpiresAt.Equal(oldPolicy.ExpiresAt) || verdict.Record.Data != "old-hash" {
				t.Fatalf("old policy verdict = %+v, want expiry %v and old-hash", verdict, oldPolicy.ExpiresAt)
			}
		case 2:
			if !verdict.ExpiresAt.Equal(newExpiry) || verdict.Record.Data != "new-hash" {
				t.Fatalf("new policy verdict = %+v, want expiry %v and new-hash", verdict, newExpiry)
			}
		default:
			t.Fatalf("unexpected verdict record = %+v", verdict.Record)
		}
	}
	if count != workers {
		t.Fatalf("evaluations = %d, want %d", count, workers)
	}
	stored, ok := a.Lookup(service)
	if !ok || stored.Generation != 2 || len(stored.Records) != 1 || stored.Records[0].Data != "new-hash" {
		t.Fatalf("final policy = %+v/%v, want the replacement record", stored, ok)
	}
}
