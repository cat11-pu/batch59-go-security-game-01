package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-net-14"
)

var originNow = time.Date(2026, 9, 14, 8, 30, 0, 0, time.UTC)

func newOriginValidator(max int) *impl.BgpOriginValidator {
	v := impl.NewBgpOriginValidator(impl.ValidatorConfig{MaxAuthorizations: max})
	v.SetNow(originNow)
	return v
}

func originROA(prefix string, maxLength int, as uint32) impl.RouteOriginAuthorization {
	return impl.RouteOriginAuthorization{
		Prefix:    prefix,
		MaxLength: maxLength,
		OriginAS:  as,
		NotBefore: originNow.Add(-2 * time.Hour),
		NotAfter:  originNow.Add(6 * time.Hour),
	}
}

func mustLoadOriginTable(t *testing.T, v *impl.BgpOriginValidator, roas ...impl.RouteOriginAuthorization) {
	t.Helper()
	if err := v.LoadTable(roas); err != nil {
		t.Fatalf("LoadTable failed: %v", err)
	}
}

func TestValidateRequiresLoadedTable(t *testing.T) {
	v := newOriginValidator(8)
	if got := v.Config().MaxAuthorizations; got != 8 {
		t.Fatalf("Config().MaxAuthorizations = %d, want 8", got)
	}
	if _, err := v.Validate(impl.Announcement{Prefix: "10.1.0.0/16", OriginAS: 64501}); !errors.Is(err, impl.ErrTableNotLoaded) {
		t.Fatalf("Validate before load error = %v, want ErrTableNotLoaded", err)
	}
	if status := v.TableStatus(); status.State != impl.TableNotLoaded {
		t.Fatalf("status before load = %+v, want state %q", status, impl.TableNotLoaded)
	}
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501))
	result, err := v.Validate(impl.Announcement{Prefix: "10.1.0.0/16", OriginAS: 64501})
	if err != nil {
		t.Fatalf("Validate after load error = %v", err)
	}
	if result.Verdict != impl.VerdictValid {
		t.Fatalf("verdict = %q, want %q", result.Verdict, impl.VerdictValid)
	}
}

func TestLoadTableRejectsMalformedEntries(t *testing.T) {
	v := newOriginValidator(8)
	cases := []impl.RouteOriginAuthorization{
		{Prefix: "not-a-prefix", MaxLength: 24, OriginAS: 64501, NotBefore: originNow, NotAfter: originNow.Add(time.Hour)},
		{Prefix: "10.0.0.0/8", MaxLength: 24, OriginAS: 0, NotBefore: originNow, NotAfter: originNow.Add(time.Hour)},
		originROA("10.0.0.0/16", 8, 64501),
		originROA("10.0.0.0/8", 40, 64501),
		{Prefix: "10.0.0.0/8", MaxLength: 24, OriginAS: 64501, NotBefore: originNow, NotAfter: originNow},
		{Prefix: "10.0.0.0/8", MaxLength: 24, OriginAS: 64501},
	}
	for i, roa := range cases {
		if err := v.LoadTable([]impl.RouteOriginAuthorization{roa}); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if got := v.AuthorizationCount(); got != 0 {
		t.Fatalf("authorization count after rejected loads = %d, want 0", got)
	}
	if status := v.TableStatus(); status.State != impl.TableNotLoaded {
		t.Fatalf("status after rejected loads = %+v, want state %q", status, impl.TableNotLoaded)
	}
}

func TestLoadTableIsAtomicAndRejectsDuplicates(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501))
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count = %d, want 1", got)
	}
	duplicate := []impl.RouteOriginAuthorization{
		originROA("10.0.0.0/8", 24, 64501),
		originROA("10.0.0.0/8", 24, 64501),
	}
	if err := v.LoadTable(duplicate); !errors.Is(err, impl.ErrAuthorizationExists) {
		t.Fatalf("duplicate load error = %v, want ErrAuthorizationExists", err)
	}
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after duplicate load = %d, want 1", got)
	}
	invalid := []impl.RouteOriginAuthorization{
		originROA("192.0.2.0/24", 32, 64510),
		originROA("192.0.2.0/24", 8, 64510),
	}
	if err := v.LoadTable(invalid); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid load error = %v, want ErrInvalidRequest", err)
	}
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after invalid load = %d, want 1", got)
	}
	records := v.Authorizations()
	if len(records) != 1 || records[0].Prefix != "10.0.0.0/8" {
		t.Fatalf("records after failed loads = %+v, want the original 10.0.0.0/8", records)
	}
	mustLoadOriginTable(t, v, originROA("192.0.2.0/24", 32, 64510))
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after replacement = %d, want 1", got)
	}
}

func TestAddAuthorizationEnforcesQuota(t *testing.T) {
	v := newOriginValidator(2)
	if err := v.AddAuthorization(originROA("10.0.0.0/8", 24, 64501)); !errors.Is(err, impl.ErrTableNotLoaded) {
		t.Fatalf("add before load error = %v, want ErrTableNotLoaded", err)
	}
	mustLoadOriginTable(t, v)
	if err := v.AddAuthorization(originROA("10.0.0.0/8", 24, 64501)); err != nil {
		t.Fatalf("first add failed: %v", err)
	}
	if err := v.AddAuthorization(originROA("10.0.0.0/8", 24, 64501)); !errors.Is(err, impl.ErrAuthorizationExists) {
		t.Fatalf("duplicate add error = %v, want ErrAuthorizationExists", err)
	}
	if err := v.AddAuthorization(originROA("192.0.2.0/24", 32, 64510)); err != nil {
		t.Fatalf("second add failed: %v", err)
	}
	if err := v.AddAuthorization(originROA("198.51.100.0/24", 32, 64511)); !errors.Is(err, impl.ErrAuthorizationQuota) {
		t.Fatalf("third add error = %v, want ErrAuthorizationQuota", err)
	}
	if got := v.AuthorizationCount(); got != 2 {
		t.Fatalf("authorization count = %d, want 2", got)
	}
}

func TestValidateMatchingOriginIsValid(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501), originROA("192.0.2.0/24", 28, 64510))
	result, err := v.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501})
	if err != nil {
		t.Fatalf("Validate error = %v", err)
	}
	if result.Verdict != impl.VerdictValid {
		t.Fatalf("verdict = %q, want %q", result.Verdict, impl.VerdictValid)
	}
	if result.MatchedPrefix != "10.0.0.0/8" || result.MatchedAS != 64501 {
		t.Fatalf("matched record = %q/%d, want 10.0.0.0/8/64501", result.MatchedPrefix, result.MatchedAS)
	}
	if result.Prefix != "10.1.2.0/20" || result.OriginAS != 64501 {
		t.Fatalf("result announcement = %q/%d, want 10.1.2.0/20/64501", result.Prefix, result.OriginAS)
	}
	if result.Reason == "" {
		t.Fatal("valid verdict carries an empty reason")
	}
}

func TestValidateOriginMismatchIsInvalid(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501))
	result, err := v.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64502})
	if err != nil {
		t.Fatalf("Validate error = %v", err)
	}
	if result.Verdict != impl.VerdictInvalid {
		t.Fatalf("verdict = %q, want %q", result.Verdict, impl.VerdictInvalid)
	}
	if result.Reason == "" {
		t.Fatal("invalid verdict carries an empty reason")
	}
}

func TestValidateWithoutCoveringIsUnknown(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501))
	result, err := v.Validate(impl.Announcement{Prefix: "192.0.2.0/24", OriginAS: 64501})
	if err != nil {
		t.Fatalf("Validate error = %v", err)
	}
	if result.Verdict != impl.VerdictUnknown {
		t.Fatalf("verdict = %q, want %q", result.Verdict, impl.VerdictUnknown)
	}
	if result.MatchedPrefix != "" || result.MatchedAS != 0 {
		t.Fatalf("unknown verdict matched = %q/%d, want no matched record", result.MatchedPrefix, result.MatchedAS)
	}
	if result.Reason == "" {
		t.Fatal("unknown verdict carries an empty reason")
	}
	empty := newOriginValidator(8)
	mustLoadOriginTable(t, empty)
	emptyResult, err := empty.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501})
	if err != nil {
		t.Fatalf("Validate on empty table error = %v", err)
	}
	if emptyResult.Verdict != impl.VerdictUnknown {
		t.Fatalf("empty table verdict = %q, want %q", emptyResult.Verdict, impl.VerdictUnknown)
	}
}

func TestValidateRejectsPrefixesOutsideAuthorization(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501))
	cases := []impl.Announcement{
		{Prefix: "10.1.2.0/25", OriginAS: 64501},
		{Prefix: "2001:db8::/48", OriginAS: 64501},
		{Prefix: "11.1.0.0/16", OriginAS: 64501},
	}
	for i, ann := range cases {
		result, err := v.Validate(ann)
		if err != nil {
			t.Fatalf("case %d Validate error = %v", i, err)
		}
		if result.Verdict != impl.VerdictUnknown {
			t.Fatalf("case %d verdict = %q, want %q", i, result.Verdict, impl.VerdictUnknown)
		}
	}
}

func TestRevokeAuthorizationRemovesAndBlocksReAdd(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501), originROA("192.0.2.0/24", 32, 64510))
	if err := v.RevokeAuthorization("10.0.0.0/8", 24, 64501); err != nil {
		t.Fatalf("RevokeAuthorization failed: %v", err)
	}
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after revoke = %d, want 1", got)
	}
	if status := v.TableStatus(); status.Revoked != 1 {
		t.Fatalf("revoked count = %d, want 1", status.Revoked)
	}
	if err := v.RevokeAuthorization("10.0.0.0/8", 24, 64501); !errors.Is(err, impl.ErrAuthorizationNotFound) {
		t.Fatalf("second revoke error = %v, want ErrAuthorizationNotFound", err)
	}
	if err := v.AddAuthorization(originROA("10.0.0.0/8", 24, 64501)); !errors.Is(err, impl.ErrAuthorizationRevoked) {
		t.Fatalf("re-add revoked key error = %v, want ErrAuthorizationRevoked", err)
	}
	reload := []impl.RouteOriginAuthorization{
		originROA("10.0.0.0/8", 24, 64501),
		originROA("192.0.2.0/24", 32, 64510),
	}
	if err := v.LoadTable(reload); !errors.Is(err, impl.ErrAuthorizationRevoked) {
		t.Fatalf("reload with revoked key error = %v, want ErrAuthorizationRevoked", err)
	}
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after rejected reload = %d, want 1", got)
	}
	result, err := v.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501})
	if err != nil {
		t.Fatalf("Validate after revoke error = %v", err)
	}
	if result.Verdict != impl.VerdictUnknown {
		t.Fatalf("verdict after revoke = %q, want %q", result.Verdict, impl.VerdictUnknown)
	}
}

func TestRevokeTableIsTerminal(t *testing.T) {
	v := newOriginValidator(8)
	if _, err := v.RevokeTable(); !errors.Is(err, impl.ErrTableNotLoaded) {
		t.Fatalf("revoke before load error = %v, want ErrTableNotLoaded", err)
	}
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501), originROA("192.0.2.0/24", 32, 64510))
	before, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot before revoke error = %v", err)
	}
	count, err := v.RevokeTable()
	if err != nil {
		t.Fatalf("RevokeTable error = %v", err)
	}
	if count != 2 {
		t.Fatalf("revoked count = %d, want 2", count)
	}
	if status := v.TableStatus(); status.State != impl.TableRevoked || status.Authorizations != 0 {
		t.Fatalf("status after revoke = %+v, want revoked with no records", status)
	}
	if _, err := v.RevokeTable(); !errors.Is(err, impl.ErrTableRevoked) {
		t.Fatalf("second revoke error = %v, want ErrTableRevoked", err)
	}
	if err := v.LoadTable(nil); !errors.Is(err, impl.ErrTableRevoked) {
		t.Fatalf("load after revoke error = %v, want ErrTableRevoked", err)
	}
	if _, err := v.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501}); !errors.Is(err, impl.ErrTableRevoked) {
		t.Fatalf("validate after revoke error = %v, want ErrTableRevoked", err)
	}
	if err := v.Restore(before); !errors.Is(err, impl.ErrTableRevoked) {
		t.Fatalf("restore before-revoke snapshot error = %v, want ErrTableRevoked", err)
	}
	revokedSnapshot, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after revoke error = %v", err)
	}
	fresh := newOriginValidator(8)
	if err := fresh.Restore(revokedSnapshot); err != nil {
		t.Fatalf("Restore revoked snapshot error = %v", err)
	}
	if _, err := fresh.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501}); !errors.Is(err, impl.ErrTableRevoked) {
		t.Fatalf("validate on restored revoked table error = %v, want ErrTableRevoked", err)
	}
	if err := fresh.LoadTable(nil); !errors.Is(err, impl.ErrTableRevoked) {
		t.Fatalf("load on restored revoked table error = %v, want ErrTableRevoked", err)
	}
}

func TestSweepExpiredRemovesExpiredOnly(t *testing.T) {
	v := newOriginValidator(8)
	expired := impl.RouteOriginAuthorization{
		Prefix:    "10.0.0.0/8",
		MaxLength: 24,
		OriginAS:  64501,
		NotBefore: originNow.Add(-4 * time.Hour),
		NotAfter:  originNow,
	}
	active := originROA("192.0.2.0/24", 28, 64510)
	mustLoadOriginTable(t, v, expired, active)
	result, err := v.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501})
	if err != nil {
		t.Fatalf("Validate with expired record error = %v", err)
	}
	if result.Verdict != impl.VerdictUnknown {
		t.Fatalf("verdict with expired record = %q, want %q", result.Verdict, impl.VerdictUnknown)
	}
	if got := v.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after sweep = %d, want 1", got)
	}
	if got := v.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	valid, err := v.Validate(impl.Announcement{Prefix: "192.0.2.0/26", OriginAS: 64510})
	if err != nil {
		t.Fatalf("Validate after sweep error = %v", err)
	}
	if valid.Verdict != impl.VerdictValid {
		t.Fatalf("verdict after sweep = %q, want %q", valid.Verdict, impl.VerdictValid)
	}
}

func TestValidateBatchPreservesOrder(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501), originROA("192.0.2.0/24", 28, 64510))
	announcements := []impl.Announcement{
		{Prefix: "10.1.2.0/20", OriginAS: 64501},
		{Prefix: "10.2.0.0/16", OriginAS: 64502},
		{Prefix: "198.51.100.0/24", OriginAS: 64510},
	}
	results, err := v.ValidateBatch(announcements)
	if err != nil {
		t.Fatalf("ValidateBatch error = %v", err)
	}
	if len(results) != len(announcements) {
		t.Fatalf("result count = %d, want %d", len(results), len(announcements))
	}
	want := []string{impl.VerdictValid, impl.VerdictInvalid, impl.VerdictUnknown}
	for i, verdict := range want {
		if results[i].Verdict != verdict {
			t.Fatalf("result %d verdict = %q, want %q", i, results[i].Verdict, verdict)
		}
		if results[i].Prefix != announcements[i].Prefix || results[i].OriginAS != announcements[i].OriginAS {
			t.Fatalf("result %d announcement = %q/%d, want %q/%d", i, results[i].Prefix, results[i].OriginAS, announcements[i].Prefix, announcements[i].OriginAS)
		}
	}
	if _, err := v.ValidateBatch([]impl.Announcement{{Prefix: "bad", OriginAS: 64501}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid batch error = %v, want ErrInvalidRequest", err)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501), originROA("192.0.2.0/24", 28, 64510))
	if err := v.RevokeAuthorization("10.0.0.0/8", 24, 64501); err != nil {
		t.Fatalf("RevokeAuthorization failed: %v", err)
	}
	statusBefore := v.TableStatus()
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v", err)
	}
	restored := newOriginValidator(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v", err)
	}
	if got := restored.Config().MaxAuthorizations; got != 8 {
		t.Fatalf("restored quota = %d, want 8", got)
	}
	statusAfter := restored.TableStatus()
	if statusAfter.State != impl.TableLoaded || statusAfter.Authorizations != statusBefore.Authorizations || statusAfter.Revoked != statusBefore.Revoked || statusAfter.Generation != statusBefore.Generation {
		t.Fatalf("restored status = %+v, want %+v", statusAfter, statusBefore)
	}
	if err := restored.AddAuthorization(originROA("10.0.0.0/8", 24, 64501)); !errors.Is(err, impl.ErrAuthorizationRevoked) {
		t.Fatalf("re-add revoked key after restore error = %v, want ErrAuthorizationRevoked", err)
	}
	result, err := restored.Validate(impl.Announcement{Prefix: "192.0.2.0/26", OriginAS: 64510})
	if err != nil {
		t.Fatalf("Validate after restore error = %v", err)
	}
	if result.Verdict != impl.VerdictValid {
		t.Fatalf("verdict after restore = %q, want %q", result.Verdict, impl.VerdictValid)
	}
	mustLoadOriginTable(t, restored, originROA("203.0.113.0/24", 28, 64512))
	if got := restored.TableStatus().Generation; got <= statusBefore.Generation {
		t.Fatalf("generation after reload = %d, want greater than %d", got, statusBefore.Generation)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	v := newOriginValidator(8)
	mustLoadOriginTable(t, v, originROA("10.0.0.0/8", 24, 64501))
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after bad restores = %d, want 1", got)
	}
	result, err := v.Validate(impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501})
	if err != nil {
		t.Fatalf("Validate after bad restores error = %v", err)
	}
	if result.Verdict != impl.VerdictValid {
		t.Fatalf("verdict after bad restores = %q, want %q", result.Verdict, impl.VerdictValid)
	}
}

func TestConcurrentReloadAndValidate(t *testing.T) {
	v := newOriginValidator(8)
	tableA := []impl.RouteOriginAuthorization{originROA("10.0.0.0/8", 24, 64501)}
	tableB := []impl.RouteOriginAuthorization{originROA("10.0.0.0/8", 24, 64502)}
	mustLoadOriginTable(t, v, tableA...)
	announcement := impl.Announcement{Prefix: "10.1.2.0/20", OriginAS: 64501}
	const readers = 16
	const rounds = 8
	var wg sync.WaitGroup
	errs := make(chan error, readers+1)
	verdicts := make(chan string, readers*rounds)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			if err := v.LoadTable(tableB); err != nil {
				errs <- err
				return
			}
			if err := v.LoadTable(tableA); err != nil {
				errs <- err
				return
			}
		}
	}()
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < rounds; j++ {
				result, err := v.Validate(announcement)
				if err != nil {
					errs <- err
					return
				}
				verdicts <- result.Verdict
			}
		}()
	}
	wg.Wait()
	close(errs)
	close(verdicts)
	for err := range errs {
		t.Fatalf("concurrent operation error = %v", err)
	}
	count := 0
	for verdict := range verdicts {
		count++
		if verdict != impl.VerdictValid && verdict != impl.VerdictInvalid {
			t.Fatalf("concurrent verdict = %q, want valid or invalid", verdict)
		}
	}
	if count != readers*rounds {
		t.Fatalf("collected verdicts = %d, want %d", count, readers*rounds)
	}
	if got := v.AuthorizationCount(); got != 1 {
		t.Fatalf("authorization count after concurrent reload = %d, want 1", got)
	}
}
