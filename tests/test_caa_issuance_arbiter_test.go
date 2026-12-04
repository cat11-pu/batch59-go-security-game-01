package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-net-12"
)

func issueRecord(issuer string) impl.CaaRecord {
	return impl.CaaRecord{Tag: "issue", Value: issuer}
}

func issueWildRecord(issuer string) impl.CaaRecord {
	return impl.CaaRecord{Tag: "issuewild", Value: issuer}
}

func TestPutAndLookupNormalizeName(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("Example.COM.", []impl.CaaRecord{issueRecord("ca.example")}, 100); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	set, err := a.Lookup("example.com", 50)
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if set.Name != "example.com" || len(set.Records) != 1 {
		t.Fatalf("Lookup = %+v, want normalized name and one record", set)
	}
	if _, err := a.Lookup("example.com", 100); !errors.Is(err, impl.ErrNoSuchRecordSet) {
		t.Fatalf("expired Lookup error = %v, want ErrNoSuchRecordSet", err)
	}
	if err := a.PutRecordSet("bad name", []impl.CaaRecord{issueRecord("ca.example")}, 100); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("invalid name error = %v, want ErrInvalidName", err)
	}
	if err := a.PutRecordSet("ok.example", []impl.CaaRecord{issueRecord("ca.example")}, 0); !errors.Is(err, impl.ErrInvalidExpiry) {
		t.Fatalf("invalid expiry error = %v, want ErrInvalidExpiry", err)
	}
}

func TestExactIssueMatchAllowsAndIssuesGrant(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("www.example.com", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "www.example.com", Issuer: "ca.example", RequestedAt: 10}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Allowed || decision.MatchedName != "www.example.com" {
		t.Fatalf("decision = %+v, want allowed at exact name", decision)
	}
	if decision.GrantID == "" || decision.ExpiresAt != 60 {
		t.Fatalf("decision grant = %+v, want grant expiring at 60", decision)
	}
}

func TestNonMatchingIssuerDeniesWithoutGrant(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("www.example.com", []impl.CaaRecord{issueRecord("ca.other")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "www.example.com", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed || decision.GrantID != "" {
		t.Fatalf("decision = %+v, want denied without grant", decision)
	}
}

func TestParentClimbFindsIssuer(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("example.com", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "www.example.com", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Allowed || decision.MatchedName != "example.com" {
		t.Fatalf("decision = %+v, want allowed at parent", decision)
	}
}

func TestBlockingRecordSetStopsClimb(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("www.example.com", []impl.CaaRecord{issueRecord("ca.other")}, 1000); err != nil {
		t.Fatalf("PutRecordSet exact failed: %v", err)
	}
	if err := a.PutRecordSet("example.com", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet parent failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "www.example.com", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed || decision.MatchedName != "www.example.com" {
		t.Fatalf("decision = %+v, want denied at exact blocking set", decision)
	}
}

func TestEmptyIssueValueDenies(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("empty.example.com", []impl.CaaRecord{issueRecord("")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "empty.example.com", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("decision = %+v, want denied for empty issuer", decision)
	}
}

func TestWildcardUsesIssueWildWhenPresent(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	records := []impl.CaaRecord{issueRecord("ca.example"), issueWildRecord("ca.wild")}
	if err := a.PutRecordSet("wild.example.com", records, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	allowed, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "wild.example.com", Issuer: "ca.wild", Wildcard: true}, 10)
	if err != nil {
		t.Fatalf("Evaluate allowed failed: %v", err)
	}
	if !allowed.Allowed {
		t.Fatalf("wildcard decision = %+v, want allowed", allowed)
	}
	denied, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r2", Domain: "wild.example.com", Issuer: "ca.example", Wildcard: true}, 10)
	if err != nil {
		t.Fatalf("Evaluate denied failed: %v", err)
	}
	if denied.Allowed {
		t.Fatalf("wildcard issue decision = %+v, want denied because issuewild takes precedence", denied)
	}
}

func TestWildcardFallsBackToIssue(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("fallback.example.com", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "fallback.example.com", Issuer: "ca.example", Wildcard: true}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("decision = %+v, want allowed by issue fallback", decision)
	}
}

func TestWildcardIssueWildDeniesNonMatching(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	records := []impl.CaaRecord{issueRecord("ca.example"), issueWildRecord("ca.other")}
	if err := a.PutRecordSet("blockwild.example.com", records, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "blockwild.example.com", Issuer: "ca.example", Wildcard: true}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("decision = %+v, want denied because issuewild exists and does not match", decision)
	}
}

func TestUnknownNonCriticalTagIsIgnored(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	records := []impl.CaaRecord{
		{Tag: "iodef", Value: "mailto:security@example.com"},
		{Tag: "unknown", Value: "v", Critical: false},
		issueRecord("ca.example"),
	}
	if err := a.PutRecordSet("tags.example.com", records, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "tags.example.com", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("decision = %+v, want allowed with non-critical unknown tag", decision)
	}
}

func TestAliasChainFollowedToTarget(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.SetAlias("www.alias.example", "edge.alias.net"); err != nil {
		t.Fatalf("SetAlias failed: %v", err)
	}
	if err := a.PutRecordSet("edge.alias.net", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "www.alias.example", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Allowed || decision.MatchedName != "edge.alias.net" {
		t.Fatalf("decision = %+v, want allowed at alias target", decision)
	}
	if err := a.SetAlias("self.example", "self.example"); !errors.Is(err, impl.ErrAliasLoop) {
		t.Fatalf("self alias error = %v, want ErrAliasLoop", err)
	}
}

func TestAliasLoopRejected(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.SetAlias("a.example", "b.example"); err != nil {
		t.Fatalf("SetAlias failed: %v", err)
	}
	if err := a.SetAlias("b.example", "a.example"); err != nil {
		t.Fatalf("SetAlias failed: %v", err)
	}
	if _, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "a.example", Issuer: "ca.example"}, 10); !errors.Is(err, impl.ErrAliasLoop) {
		t.Fatalf("alias loop error = %v, want ErrAliasLoop", err)
	}
}

func TestGrantConsumeOnceAndBinding(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("consume.example.com", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "consume.example.com", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if err := a.ConsumeGrant(decision.GrantID, "consume.example.com", "ca.other", false, 20); !errors.Is(err, impl.ErrGrantBinding) {
		t.Fatalf("binding error = %v, want ErrGrantBinding", err)
	}
	if err := a.ConsumeGrant(decision.GrantID, "consume.example.com", "ca.example", false, 20); err != nil {
		t.Fatalf("ConsumeGrant failed: %v", err)
	}
	if err := a.ConsumeGrant(decision.GrantID, "consume.example.com", "ca.example", false, 21); !errors.Is(err, impl.ErrGrantUsed) {
		t.Fatalf("second ConsumeGrant error = %v, want ErrGrantUsed", err)
	}
	if err := a.ConsumeGrant("missing", "consume.example.com", "ca.example", false, 21); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown grant error = %v, want ErrGrantNotFound", err)
	}
}

func TestDuplicateRequestReturnsSameGrant(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("dup.example.com", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	req := impl.IssuanceRequest{RequestID: "r1", Domain: "dup.example.com", Issuer: "ca.example"}
	first, err := a.Evaluate(req, 10)
	if err != nil {
		t.Fatalf("first Evaluate failed: %v", err)
	}
	second, err := a.Evaluate(req, 11)
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	if first.GrantID == "" || first.GrantID != second.GrantID {
		t.Fatalf("grant ids = %q and %q, want the same non-empty grant", first.GrantID, second.GrantID)
	}
	stats, err := a.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.GrantsIssued != 1 {
		t.Fatalf("Stats.GrantsIssued = %d, want 1", stats.GrantsIssued)
	}
}

func TestSnapshotRestorePreservesGrantUsage(t *testing.T) {
	a := impl.NewCaaIssuanceArbiter(4, 50, 8)
	if err := a.PutRecordSet("snap.example.com", []impl.CaaRecord{issueRecord("ca.example")}, 1000); err != nil {
		t.Fatalf("PutRecordSet failed: %v", err)
	}
	decision, err := a.Evaluate(impl.IssuanceRequest{RequestID: "r1", Domain: "snap.example.com", Issuer: "ca.example"}, 10)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if err := a.ConsumeGrant(decision.GrantID, "snap.example.com", "ca.example", false, 20); err != nil {
		t.Fatalf("ConsumeGrant failed: %v", err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := a.ConsumeGrant(decision.GrantID, "snap.example.com", "ca.example", false, 21); !errors.Is(err, impl.ErrGrantUsed) {
		t.Fatalf("ConsumeGrant after restore error = %v, want ErrGrantUsed", err)
	}
	if set, err := a.Lookup("snap.example.com", 30); err != nil || len(set.Records) != 1 {
		t.Fatalf("Lookup after restore = %+v, %v; want one record", set, err)
	}
}
