package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-19"
)

func newFederationResolver() *impl.FederationTrustResolver {
	return impl.NewFederationTrustResolver(impl.FederationConfig{
		Anchor:        "anchor",
		MaxDepth:      4,
		MaxStatements: 32,
		MaxTrustMarks: 16,
	})
}

func entityStatement(id, issuer, subject, key string, issued, expires uint64, policy map[string]string) impl.EntityStatement {
	return impl.EntityStatement{
		StatementID: id,
		Issuer:      issuer,
		Subject:     subject,
		KeyID:       key,
		Policy:      policy,
		IssuedAt:    issued,
		ExpiresAt:   expires,
	}
}

func mustPutStatement(t *testing.T, r *impl.FederationTrustResolver, st impl.EntityStatement) {
	t.Helper()
	if err := r.PutStatement(st); err != nil {
		t.Fatalf("PutStatement(%+v) failed: %v", st, err)
	}
}

func mustAdvanceFederationTick(t *testing.T, r *impl.FederationTrustResolver, tick uint64) {
	t.Helper()
	if err := r.AdvanceTo(tick); err != nil {
		t.Fatalf("AdvanceTo(%d) failed: %v", tick, err)
	}
}

func mustResolveTrustChain(t *testing.T, r *impl.FederationTrustResolver, entity string) impl.TrustChain {
	t.Helper()
	chain, err := r.Resolve(entity)
	if err != nil {
		t.Fatalf("Resolve(%q) failed: %v", entity, err)
	}
	return chain
}

func TestPutStatementValidation(t *testing.T) {
	r := newFederationResolver()
	invalid := []impl.EntityStatement{
		entityStatement("", "anchor", "a", "ka", 1, 5, nil),
		entityStatement("s1", "", "a", "ka", 1, 5, nil),
		entityStatement("s2", "anchor", "", "ka", 1, 5, nil),
		entityStatement("s3", "a", "a", "ka", 1, 5, nil),
		entityStatement("s4", "anchor", "a", "", 1, 5, nil),
		entityStatement("s5", "anchor", "a", "ka", 5, 5, nil),
		entityStatement("s6", "anchor", "a", "ka", 6, 5, nil),
		entityStatement("s7", "anchor", "a", "ka", 1, 5, map[string]string{"": "x"}),
		entityStatement("s8", "anchor", "a", "ka", 1, 5, map[string]string{"tier": ""}),
		entityStatement("s9", "anchor", "a", "ka", 1, 5, map[string]string{"tier": "a,,b"}),
	}
	for _, st := range invalid {
		if err := r.PutStatement(st); !errors.Is(err, impl.ErrInvalidStatement) {
			t.Fatalf("PutStatement(%+v) error = %v, want ErrInvalidStatement", st, err)
		}
	}
	valid := entityStatement("ok", "anchor", "a", "ka", 1, 5, map[string]string{"tier": "a,b"})
	mustPutStatement(t, r, valid)
	got, ok := r.LookupStatement("ok")
	if !ok {
		t.Fatal("LookupStatement(ok) = missing, want found")
	}
	if got.Issuer != "anchor" || got.Subject != "a" || got.Policy["tier"] != "a,b" {
		t.Fatalf("LookupStatement = %+v, want stored statement", got)
	}
	got.Policy["tier"] = "mutated"
	again, _ := r.LookupStatement("ok")
	if again.Policy["tier"] != "a,b" {
		t.Fatalf("stored policy after mutating copy = %q, want a,b", again.Policy["tier"])
	}
}

func TestPutStatementDuplicateAndLimit(t *testing.T) {
	r := newFederationResolver()
	st := entityStatement("s1", "anchor", "a", "ka", 1, 10, nil)
	mustPutStatement(t, r, st)
	if err := r.PutStatement(st); !errors.Is(err, impl.ErrStatementExists) {
		t.Fatalf("duplicate statement error = %v, want ErrStatementExists", err)
	}
	limited := impl.NewFederationTrustResolver(impl.FederationConfig{
		Anchor:        "anchor",
		MaxDepth:      3,
		MaxStatements: 2,
		MaxTrustMarks: 2,
	})
	mustPutStatement(t, limited, entityStatement("a1", "anchor", "a", "ka", 1, 10, nil))
	mustPutStatement(t, limited, entityStatement("a2", "anchor", "b", "kb", 1, 10, nil))
	if err := limited.PutStatement(entityStatement("a3", "anchor", "c", "kc", 1, 10, nil)); !errors.Is(err, impl.ErrStatementLimit) {
		t.Fatalf("over-limit statement error = %v, want ErrStatementLimit", err)
	}
}

func TestResolveDirectChainAndPolicy(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-b", "anchor", "b", "kb", 0, 10, map[string]string{"tier": "a,b"}))
	mustPutStatement(t, r, entityStatement("st-a", "b", "a", "ka", 0, 8, map[string]string{"tier": "b,c", "region": "x,y"}))
	mustAdvanceFederationTick(t, r, 5)

	chain := mustResolveTrustChain(t, r, "a")
	if chain.Entity != "a" || chain.Anchor != "anchor" {
		t.Fatalf("chain endpoints = %q -> %q, want a -> anchor", chain.Entity, chain.Anchor)
	}
	if len(chain.StatementIDs) != 2 || chain.StatementIDs[0] != "st-a" || chain.StatementIDs[1] != "st-b" {
		t.Fatalf("statement order = %v, want [st-a st-b]", chain.StatementIDs)
	}
	if chain.ExpiresAt != 8 {
		t.Fatalf("chain ExpiresAt = %d, want 8", chain.ExpiresAt)
	}
	if got := chain.Policy["tier"]; got != "b" {
		t.Fatalf("chain tier policy = %q, want b", got)
	}
	if got := chain.Policy["region"]; got != "x,y" {
		t.Fatalf("chain region policy = %q, want x,y", got)
	}
	policy, err := r.EffectivePolicy("a")
	if err != nil {
		t.Fatalf("EffectivePolicy failed: %v", err)
	}
	if policy["tier"] != "b" || policy["region"] != "x,y" {
		t.Fatalf("EffectivePolicy = %v, want tier b and region x,y", policy)
	}
}

func TestResolveRejectsMissingAndExpired(t *testing.T) {
	empty := newFederationResolver()
	if _, err := empty.Resolve("a"); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("resolve without statements error = %v, want ErrNoTrustPath", err)
	}
	mustPutStatement(t, empty, entityStatement("orphan", "b", "a", "ka", 0, 10, nil))
	if _, err := empty.Resolve("a"); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("resolve orphan error = %v, want ErrNoTrustPath", err)
	}
	expired := newFederationResolver()
	mustPutStatement(t, expired, entityStatement("st-b", "anchor", "b", "kb", 0, 3, nil))
	mustPutStatement(t, expired, entityStatement("st-a", "b", "a", "ka", 0, 10, nil))
	mustAdvanceFederationTick(t, expired, 3)
	if _, err := expired.Resolve("a"); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("resolve expired chain error = %v, want ErrNoTrustPath", err)
	}
	notYet := newFederationResolver()
	mustPutStatement(t, notYet, entityStatement("st-b", "anchor", "b", "kb", 0, 10, nil))
	mustPutStatement(t, notYet, entityStatement("st-a", "b", "a", "ka", 6, 10, nil))
	mustAdvanceFederationTick(t, notYet, 5)
	if _, err := notYet.Resolve("a"); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("resolve future chain error = %v, want ErrNoTrustPath", err)
	}
}

func TestResolveDepthLimit(t *testing.T) {
	exact := impl.NewFederationTrustResolver(impl.FederationConfig{
		Anchor:        "anchor",
		MaxDepth:      2,
		MaxStatements: 8,
		MaxTrustMarks: 4,
	})
	mustPutStatement(t, exact, entityStatement("st-b", "anchor", "b", "kb", 0, 10, nil))
	mustPutStatement(t, exact, entityStatement("st-a", "b", "a", "ka", 0, 10, nil))
	if chain := mustResolveTrustChain(t, exact, "a"); len(chain.StatementIDs) != 2 {
		t.Fatalf("exact-depth chain length = %d, want 2", len(chain.StatementIDs))
	}
	over := impl.NewFederationTrustResolver(impl.FederationConfig{
		Anchor:        "anchor",
		MaxDepth:      2,
		MaxStatements: 8,
		MaxTrustMarks: 4,
	})
	mustPutStatement(t, over, entityStatement("st-c", "anchor", "c", "kc", 0, 10, nil))
	mustPutStatement(t, over, entityStatement("st-b", "c", "b", "kb", 0, 10, nil))
	mustPutStatement(t, over, entityStatement("st-a", "b", "a", "ka", 0, 10, nil))
	if _, err := over.Resolve("a"); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("over-depth resolve error = %v, want ErrNoTrustPath", err)
	}
}

func TestCycleDoesNotResolve(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-ab", "b", "a", "ka", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-ba", "a", "b", "kb", 0, 10, nil))
	if _, err := r.Resolve("a"); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("cyclic resolve error = %v, want ErrNoTrustPath", err)
	}
}

func TestMultiplePathsShortestThenLexicographic(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-ab", "b", "a", "ka", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-ba", "anchor", "b", "kb", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-ae", "e", "a", "ka", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-ea", "anchor", "e", "ke", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-ac", "c", "a", "ka", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-cd", "d", "c", "kc", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-da", "anchor", "d", "kd", 0, 10, nil))

	chain := mustResolveTrustChain(t, r, "a")
	if len(chain.StatementIDs) != 2 {
		t.Fatalf("chosen chain length = %d, want shortest 2", len(chain.StatementIDs))
	}
	if chain.StatementIDs[0] != "st-ab" || chain.StatementIDs[1] != "st-ba" {
		t.Fatalf("chosen chain = %v, want lexicographically first [st-ab st-ba]", chain.StatementIDs)
	}
}

func TestPolicyIntersectionAndConflict(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-b", "anchor", "b", "kb", 0, 10, map[string]string{"tier": "a,b,c"}))
	mustPutStatement(t, r, entityStatement("st-a", "b", "a", "ka", 0, 10, map[string]string{"tier": "b,c,d", "region": "r1,r2"}))
	policy, err := r.EffectivePolicy("a")
	if err != nil {
		t.Fatalf("EffectivePolicy failed: %v", err)
	}
	if policy["tier"] != "b,c" {
		t.Fatalf("tier intersection = %q, want b,c", policy["tier"])
	}
	if policy["region"] != "r1,r2" {
		t.Fatalf("region policy = %q, want r1,r2", policy["region"])
	}

	conflict := newFederationResolver()
	mustPutStatement(t, conflict, entityStatement("st-b", "anchor", "b", "kb", 0, 10, map[string]string{"tier": "a,b"}))
	mustPutStatement(t, conflict, entityStatement("st-a", "b", "a", "ka", 0, 10, map[string]string{"tier": "c,d"}))
	if _, err := conflict.Resolve("a"); !errors.Is(err, impl.ErrPolicyConflict) {
		t.Fatalf("policy conflict error = %v, want ErrPolicyConflict", err)
	}
}

func TestRevokedEntityBlocksChain(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-b", "anchor", "b", "kb", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-a", "b", "a", "ka", 0, 10, nil))
	if err := r.RevokeEntity("b"); err != nil {
		t.Fatalf("RevokeEntity(b) failed: %v", err)
	}
	if _, err := r.Resolve("a"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("resolve through revoked entity error = %v, want ErrRevoked", err)
	}
	if got := r.Stats().RevokedEntities; got != 1 {
		t.Fatalf("RevokedEntities = %d, want 1", got)
	}
}

func TestRevokedStatementBlocksChain(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-b", "anchor", "b", "kb", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-a", "b", "a", "ka", 0, 10, nil))
	if err := r.RevokeStatement("st-a"); err != nil {
		t.Fatalf("RevokeStatement(st-a) failed: %v", err)
	}
	if _, err := r.Resolve("a"); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("resolve with revoked statement error = %v, want ErrNoTrustPath", err)
	}
	if got := r.Stats().RevokedStatements; got != 1 {
		t.Fatalf("RevokedStatements = %d, want 1", got)
	}
}

func TestTrustMarksOnlyFromAnchorAndUnexpired(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-b", "anchor", "b", "kb", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-a", "b", "a", "ka", 0, 10, nil))
	if err := r.PutTrustMark(impl.TrustMark{MarkID: "m1", Subject: "a", Issuer: "anchor", ExpiresAt: 10}); err != nil {
		t.Fatalf("PutTrustMark(m1) failed: %v", err)
	}
	if err := r.PutTrustMark(impl.TrustMark{MarkID: "m2", Subject: "a", Issuer: "anchor", ExpiresAt: 3}); err != nil {
		t.Fatalf("PutTrustMark(m2) failed: %v", err)
	}
	if err := r.PutTrustMark(impl.TrustMark{MarkID: "bad", Subject: "a", Issuer: "b", ExpiresAt: 10}); !errors.Is(err, impl.ErrInvalidTrustMark) {
		t.Fatalf("non-anchor mark error = %v, want ErrInvalidTrustMark", err)
	}
	mustAdvanceFederationTick(t, r, 5)
	marks, err := r.TrustMarks("a")
	if err != nil {
		t.Fatalf("TrustMarks(a) failed: %v", err)
	}
	if len(marks) != 1 || marks[0].MarkID != "m1" {
		t.Fatalf("trust marks = %+v, want only unexpired m1", marks)
	}
}

func TestTrustMarkDuplicateAndLimit(t *testing.T) {
	r := impl.NewFederationTrustResolver(impl.FederationConfig{
		Anchor:        "anchor",
		MaxDepth:      3,
		MaxStatements: 8,
		MaxTrustMarks: 2,
	})
	mark := impl.TrustMark{MarkID: "m1", Subject: "a", Issuer: "anchor", ExpiresAt: 10}
	if err := r.PutTrustMark(mark); err != nil {
		t.Fatalf("first PutTrustMark failed: %v", err)
	}
	if err := r.PutTrustMark(mark); !errors.Is(err, impl.ErrTrustMarkExists) {
		t.Fatalf("duplicate trust mark error = %v, want ErrTrustMarkExists", err)
	}
	if err := r.PutTrustMark(impl.TrustMark{MarkID: "m2", Subject: "b", Issuer: "anchor", ExpiresAt: 10}); err != nil {
		t.Fatalf("second PutTrustMark failed: %v", err)
	}
	if err := r.PutTrustMark(impl.TrustMark{MarkID: "m3", Subject: "c", Issuer: "anchor", ExpiresAt: 10}); !errors.Is(err, impl.ErrTrustMarkLimit) {
		t.Fatalf("over-limit trust mark error = %v, want ErrTrustMarkLimit", err)
	}
}

func TestAdvanceRejectsTickRegression(t *testing.T) {
	r := newFederationResolver()
	mustAdvanceFederationTick(t, r, 5)
	if got := r.Tick(); got != 5 {
		t.Fatalf("Tick = %d, want 5", got)
	}
	if err := r.AdvanceTo(4); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("regressing AdvanceTo error = %v, want ErrTickRegression", err)
	}
	mustAdvanceFederationTick(t, r, 5)
	if got := r.Tick(); got != 5 {
		t.Fatalf("Tick after equal advance = %d, want 5", got)
	}
}

func TestSnapshotRestorePreservesGraphAndTombstones(t *testing.T) {
	r := newFederationResolver()
	mustPutStatement(t, r, entityStatement("st-b", "anchor", "b", "kb", 0, 10, nil))
	mustPutStatement(t, r, entityStatement("st-a", "b", "a", "ka", 0, 10, nil))
	mustAdvanceFederationTick(t, r, 4)
	if err := r.RevokeEntity("b"); err != nil {
		t.Fatalf("RevokeEntity(b) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFederationResolver()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Tick(); got != 4 {
		t.Fatalf("restored Tick = %d, want 4", got)
	}
	if _, err := restored.Resolve("a"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("restored revoked chain error = %v, want ErrRevoked", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Resolve("a"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("state after malformed Restore changed: %v", err)
	}
}

func TestConcurrentPutStatementSingleWinner(t *testing.T) {
	r := newFederationResolver()
	st := entityStatement("same", "anchor", "a", "ka", 0, 10, nil)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- r.PutStatement(st)
		}()
	}
	wg.Wait()
	close(errs)
	winners := 0
	for err := range errs {
		if err == nil {
			winners++
			continue
		}
		if !errors.Is(err, impl.ErrStatementExists) {
			t.Fatalf("losing PutStatement error = %v, want ErrStatementExists", err)
		}
	}
	if winners != 1 {
		t.Fatalf("winning PutStatement calls = %d, want exactly 1", winners)
	}
}
