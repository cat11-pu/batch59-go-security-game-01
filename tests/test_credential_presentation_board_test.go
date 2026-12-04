package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-20"
)

func newPresentationBoard() *impl.CredentialPresentationBoard {
	return impl.NewCredentialPresentationBoard(impl.PresentationConfig{
		MaxIssuerKeys:          4,
		MaxCredentials:         8,
		MaxClaimsPerCredential: 8,
		MaxDisclosedClaims:     4,
		MaxChallenges:          8,
		MaxPresentations:       8,
		MaxStatusEntries:       8,
	})
}

func presentationClaims() map[string]string {
	return map[string]string{
		"name":   "alice",
		"email":  "alice@example.test",
		"role":   "admin",
		"team":   "blue",
		"region": "west",
		"zone":   "a",
	}
}

func mustRegisterIssuerKey(t *testing.T, b *impl.CredentialPresentationBoard, issuer, key string, from, until uint64) {
	t.Helper()
	if err := b.RegisterIssuer(issuer, key, from, until); err != nil {
		t.Fatalf("RegisterIssuer(%q, %q, %d, %d) failed: %v", issuer, key, from, until, err)
	}
}

func mustRegisterCredential(t *testing.T, b *impl.CredentialPresentationBoard, cred impl.Credential) {
	t.Helper()
	if err := b.RegisterCredential(cred); err != nil {
		t.Fatalf("RegisterCredential(%+v) failed: %v", cred, err)
	}
}

func mustPublishStatus(t *testing.T, b *impl.CredentialPresentationBoard, issuer string, version uint64, revoked []int) {
	t.Helper()
	if err := b.PublishStatusList(issuer, version, revoked); err != nil {
		t.Fatalf("PublishStatusList(%q, %d, %v) failed: %v", issuer, version, revoked, err)
	}
}

func mustAdvancePresentationTick(t *testing.T, b *impl.CredentialPresentationBoard, tick uint64) {
	t.Helper()
	if err := b.AdvanceTo(tick); err != nil {
		t.Fatalf("AdvanceTo(%d) failed: %v", tick, err)
	}
}

func mustIssueChallenge(t *testing.T, b *impl.CredentialPresentationBoard, subject, audience string, expires uint64) impl.Challenge {
	t.Helper()
	challenge, err := b.IssueChallenge(subject, audience, expires)
	if err != nil {
		t.Fatalf("IssueChallenge(%q, %q, %d) failed: %v", subject, audience, expires, err)
	}
	return challenge
}

func presentationRequest(id, credID, subject, audience, nonce string, disclosed, required []string) impl.PresentationRequest {
	return impl.PresentationRequest{
		PresentationID:  id,
		CredentialID:    credID,
		SubjectID:       subject,
		Audience:        audience,
		Nonce:           nonce,
		DisclosedClaims: disclosed,
		RequiredClaims:  required,
	}
}

func mustPresent(t *testing.T, b *impl.CredentialPresentationBoard, req impl.PresentationRequest) impl.PresentationResult {
	t.Helper()
	result, err := b.Present(req)
	if err != nil {
		t.Fatalf("Present(%+v) failed: %v", req, err)
	}
	return result
}

func defaultCredential(id string, statusIndex int) impl.Credential {
	return impl.Credential{
		CredentialID: id,
		IssuerID:     "issuer",
		KeyID:        "key-1",
		SubjectID:    "alice",
		Claims:       presentationClaims(),
		IssuedAt:     0,
		ExpiresAt:    50,
		StatusIndex:  statusIndex,
	}
}

func setupPresentation(t *testing.T) (*impl.CredentialPresentationBoard, impl.Credential) {
	t.Helper()
	b := newPresentationBoard()
	mustRegisterIssuerKey(t, b, "issuer", "key-1", 0, 100)
	cred := defaultCredential("cred-1", 0)
	mustRegisterCredential(t, b, cred)
	mustPublishStatus(t, b, "issuer", 1, nil)
	return b, cred
}

func TestRegisterIssuerValidationDuplicateAndLimit(t *testing.T) {
	b := newPresentationBoard()
	invalid := [][4]interface{}{
		{"", "key", uint64(0), uint64(10)},
		{"issuer", "", uint64(0), uint64(10)},
		{"issuer", "key", uint64(10), uint64(10)},
		{"issuer", "key", uint64(11), uint64(10)},
	}
	for _, item := range invalid {
		issuer := item[0].(string)
		key := item[1].(string)
		from := item[2].(uint64)
		until := item[3].(uint64)
		if err := b.RegisterIssuer(issuer, key, from, until); !errors.Is(err, impl.ErrInvalidIssuer) {
			t.Fatalf("RegisterIssuer(%q, %q, %d, %d) error = %v, want ErrInvalidIssuer", issuer, key, from, until, err)
		}
	}
	mustRegisterIssuerKey(t, b, "issuer", "key-1", 0, 10)
	if err := b.RegisterIssuer("issuer", "key-1", 0, 10); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate issuer key error = %v, want ErrIssuerExists", err)
	}
	got, ok := b.LookupIssuer("issuer", "key-1")
	if !ok {
		t.Fatal("LookupIssuer = missing, want found")
	}
	if got.ValidFrom != 0 || got.ValidUntil != 10 || got.Revoked {
		t.Fatalf("issuer key = %+v, want valid 0..10", got)
	}
	got.Revoked = true
	again, _ := b.LookupIssuer("issuer", "key-1")
	if again.Revoked {
		t.Fatal("stored issuer key changed by mutating lookup copy")
	}

	limited := impl.NewCredentialPresentationBoard(impl.PresentationConfig{
		MaxIssuerKeys:          2,
		MaxCredentials:         4,
		MaxClaimsPerCredential: 4,
		MaxDisclosedClaims:     2,
		MaxChallenges:          4,
		MaxPresentations:       4,
		MaxStatusEntries:       4,
	})
	mustRegisterIssuerKey(t, limited, "issuer", "a", 0, 10)
	mustRegisterIssuerKey(t, limited, "issuer", "b", 0, 10)
	if err := limited.RegisterIssuer("other", "c", 0, 10); !errors.Is(err, impl.ErrIssuerLimit) {
		t.Fatalf("over-limit issuer key error = %v, want ErrIssuerLimit", err)
	}
}

func TestRegisterCredentialValidation(t *testing.T) {
	b := newPresentationBoard()
	mustRegisterIssuerKey(t, b, "issuer", "key-1", 0, 10)
	mustRegisterIssuerKey(t, b, "later", "key-late", 5, 10)

	invalid := []impl.Credential{
		{CredentialID: "", IssuerID: "issuer", KeyID: "key-1", SubjectID: "alice", Claims: presentationClaims(), IssuedAt: 0, ExpiresAt: 10},
		{CredentialID: "c1", IssuerID: "", KeyID: "key-1", SubjectID: "alice", Claims: presentationClaims(), IssuedAt: 0, ExpiresAt: 10},
		{CredentialID: "c2", IssuerID: "issuer", KeyID: "", SubjectID: "alice", Claims: presentationClaims(), IssuedAt: 0, ExpiresAt: 10},
		{CredentialID: "c3", IssuerID: "issuer", KeyID: "key-1", SubjectID: "", Claims: presentationClaims(), IssuedAt: 0, ExpiresAt: 10},
		{CredentialID: "c4", IssuerID: "issuer", KeyID: "key-1", SubjectID: "alice", Claims: map[string]string{}, IssuedAt: 0, ExpiresAt: 10},
		{CredentialID: "c5", IssuerID: "issuer", KeyID: "key-1", SubjectID: "alice", Claims: map[string]string{"": "x"}, IssuedAt: 0, ExpiresAt: 10},
		{CredentialID: "c6", IssuerID: "issuer", KeyID: "key-1", SubjectID: "alice", Claims: presentationClaims(), IssuedAt: 10, ExpiresAt: 10},
		{CredentialID: "c7", IssuerID: "issuer", KeyID: "key-1", SubjectID: "alice", Claims: presentationClaims(), IssuedAt: 0, ExpiresAt: 10, StatusIndex: -1},
		{CredentialID: "c8", IssuerID: "issuer", KeyID: "key-1", SubjectID: "alice", Claims: presentationClaims(), IssuedAt: 10, ExpiresAt: 20},
		{CredentialID: "c9", IssuerID: "later", KeyID: "key-late", SubjectID: "alice", Claims: presentationClaims(), IssuedAt: 4, ExpiresAt: 20},
	}
	for _, cred := range invalid {
		if err := b.RegisterCredential(cred); !errors.Is(err, impl.ErrInvalidCredential) {
			t.Fatalf("RegisterCredential(%+v) error = %v, want ErrInvalidCredential", cred, err)
		}
	}
	unknown := defaultCredential("unknown-key", 0)
	unknown.IssuerID = "missing"
	if err := b.RegisterCredential(unknown); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer key error = %v, want ErrIssuerUnknown", err)
	}
	valid := defaultCredential("cred-1", 0)
	mustRegisterCredential(t, b, valid)
	if err := b.RevokeIssuerKey("issuer", "key-1"); err != nil {
		t.Fatalf("RevokeIssuerKey failed: %v", err)
	}
	revokedKeyCred := defaultCredential("cred-2", 1)
	if err := b.RegisterCredential(revokedKeyCred); !errors.Is(err, impl.ErrIssuerRevoked) {
		t.Fatalf("credential on revoked key error = %v, want ErrIssuerRevoked", err)
	}
}

func TestCredentialDuplicateAndLimit(t *testing.T) {
	b, _ := setupPresentation(t)
	if err := b.RegisterCredential(defaultCredential("cred-1", 1)); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	limited := impl.NewCredentialPresentationBoard(impl.PresentationConfig{
		MaxIssuerKeys:          2,
		MaxCredentials:         2,
		MaxClaimsPerCredential: 8,
		MaxDisclosedClaims:     4,
		MaxChallenges:          4,
		MaxPresentations:       4,
		MaxStatusEntries:       4,
	})
	mustRegisterIssuerKey(t, limited, "issuer", "key-1", 0, 100)
	mustRegisterCredential(t, limited, defaultCredential("c1", 0))
	mustRegisterCredential(t, limited, defaultCredential("c2", 1))
	if err := limited.RegisterCredential(defaultCredential("c3", 2)); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("over-limit credential error = %v, want ErrCredentialLimit", err)
	}
}

func TestRevokeIssuerKeyBlocksPresentation(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)
	if err := b.RevokeIssuerKey("issuer", "key-1"); err != nil {
		t.Fatalf("RevokeIssuerKey failed: %v", err)
	}
	key, ok := b.LookupIssuer("issuer", "key-1")
	if !ok || !key.Revoked {
		t.Fatalf("issuer key after revoke = %+v, %v; want revoked", key, ok)
	}
	req := presentationRequest("pres-1", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name"}, nil)
	if _, err := b.Present(req); !errors.Is(err, impl.ErrIssuerRevoked) {
		t.Fatalf("present with revoked issuer key error = %v, want ErrIssuerRevoked", err)
	}
}

func TestPublishStatusListValidationAndVersion(t *testing.T) {
	b := impl.NewCredentialPresentationBoard(impl.PresentationConfig{
		MaxIssuerKeys:          2,
		MaxCredentials:         4,
		MaxClaimsPerCredential: 8,
		MaxDisclosedClaims:     4,
		MaxChallenges:          4,
		MaxPresentations:       4,
		MaxStatusEntries:       2,
	})
	mustRegisterIssuerKey(t, b, "issuer", "key-1", 0, 100)
	if err := b.PublishStatusList("missing", 1, nil); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer status error = %v, want ErrIssuerUnknown", err)
	}
	if err := b.PublishStatusList("issuer", 0, nil); !errors.Is(err, impl.ErrInvalidStatusList) {
		t.Fatalf("zero version error = %v, want ErrInvalidStatusList", err)
	}
	if err := b.PublishStatusList("issuer", 1, []int{-1}); !errors.Is(err, impl.ErrInvalidStatusList) {
		t.Fatalf("negative index error = %v, want ErrInvalidStatusList", err)
	}
	if err := b.PublishStatusList("issuer", 1, []int{1, 1}); !errors.Is(err, impl.ErrInvalidStatusList) {
		t.Fatalf("duplicate index error = %v, want ErrInvalidStatusList", err)
	}
	if err := b.PublishStatusList("issuer", 1, []int{1, 2, 3}); !errors.Is(err, impl.ErrInvalidStatusList) {
		t.Fatalf("over-limit status entries error = %v, want ErrInvalidStatusList", err)
	}
	mustPublishStatus(t, b, "issuer", 2, []int{2, 1})
	version, indices, ok := b.StatusList("issuer")
	if !ok || version != 2 {
		t.Fatalf("StatusList = %d, %v, %v; want version 2", version, indices, ok)
	}
	if len(indices) != 2 || indices[0] != 1 || indices[1] != 2 {
		t.Fatalf("status indices = %v, want sorted [1 2]", indices)
	}
	indices[0] = 99
	_, again, _ := b.StatusList("issuer")
	if again[0] != 1 {
		t.Fatalf("stored status index after mutating copy = %d, want 1", again[0])
	}
	if err := b.PublishStatusList("issuer", 2, nil); !errors.Is(err, impl.ErrStatusVersion) {
		t.Fatalf("same version error = %v, want ErrStatusVersion", err)
	}
	if err := b.PublishStatusList("issuer", 1, nil); !errors.Is(err, impl.ErrStatusVersion) {
		t.Fatalf("lower version error = %v, want ErrStatusVersion", err)
	}
}

func TestStatusListAndDirectRevocation(t *testing.T) {
	b, credOne := setupPresentation(t)
	mustRegisterCredential(t, b, defaultCredential("cred-2", 1))
	mustPublishStatus(t, b, "issuer", 2, []int{1})

	challengeTwo := mustIssueChallenge(t, b, "alice", "aud", 10)
	reqTwo := presentationRequest("pres-two", "cred-2", "alice", "aud", challengeTwo.Nonce, []string{"name"}, nil)
	if _, err := b.Present(reqTwo); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("status-revoked present error = %v, want ErrCredentialRevoked", err)
	}

	challengeOne := mustIssueChallenge(t, b, "alice", "aud", 10)
	reqOne := presentationRequest("pres-one", credOne.CredentialID, "alice", "aud", challengeOne.Nonce, []string{"name"}, nil)
	if _, err := b.Present(reqOne); err != nil {
		t.Fatalf("unrevoked present failed: %v", err)
	}

	if err := b.RevokeCredential("cred-1"); err != nil {
		t.Fatalf("RevokeCredential(cred-1) failed: %v", err)
	}
	challengeAfter := mustIssueChallenge(t, b, "alice", "aud", 10)
	reqAfter := presentationRequest("pres-after", "cred-1", "alice", "aud", challengeAfter.Nonce, []string{"name"}, nil)
	if _, err := b.Present(reqAfter); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("direct-revoked present error = %v, want ErrCredentialRevoked", err)
	}
	if err := b.RevokeCredential("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("revoke missing credential error = %v, want ErrCredentialNotFound", err)
	}
}

func TestIssueChallengeValidationAndLimit(t *testing.T) {
	b := impl.NewCredentialPresentationBoard(impl.PresentationConfig{
		MaxIssuerKeys:          2,
		MaxCredentials:         4,
		MaxClaimsPerCredential: 8,
		MaxDisclosedClaims:     4,
		MaxChallenges:          2,
		MaxPresentations:       4,
		MaxStatusEntries:       4,
	})
	if _, err := b.IssueChallenge("", "aud", 10); !errors.Is(err, impl.ErrInvalidChallenge) {
		t.Fatalf("blank subject challenge error = %v, want ErrInvalidChallenge", err)
	}
	if _, err := b.IssueChallenge("alice", "", 10); !errors.Is(err, impl.ErrInvalidChallenge) {
		t.Fatalf("blank audience challenge error = %v, want ErrInvalidChallenge", err)
	}
	if _, err := b.IssueChallenge("alice", "aud", 0); !errors.Is(err, impl.ErrInvalidChallenge) {
		t.Fatalf("zero expiry challenge error = %v, want ErrInvalidChallenge", err)
	}
	first := mustIssueChallenge(t, b, "alice", "aud", 10)
	second := mustIssueChallenge(t, b, "alice", "aud", 10)
	if first.Nonce == "" || first.Nonce == second.Nonce {
		t.Fatalf("challenge nonces = %q, %q; want distinct non-empty", first.Nonce, second.Nonce)
	}
	if _, err := b.IssueChallenge("alice", "aud", 10); !errors.Is(err, impl.ErrChallengeBudget) {
		t.Fatalf("over-limit challenge error = %v, want ErrChallengeBudget", err)
	}
	got, ok := b.LookupChallenge(first.Nonce)
	if !ok {
		t.Fatal("LookupChallenge = missing, want found")
	}
	if got.SubjectID != "alice" || got.Audience != "aud" || got.ExpiresAt != 10 || got.Used {
		t.Fatalf("challenge = %+v, want fresh alice/aud exp 10", got)
	}
	got.Used = true
	again, _ := b.LookupChallenge(first.Nonce)
	if again.Used {
		t.Fatal("stored challenge changed by mutating lookup copy")
	}
}

func TestPresentationHappyPathSelectiveDisclosure(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)
	req := presentationRequest("pres-1", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name", "email"}, []string{"name"})
	result := mustPresent(t, b, req)
	if result.Duplicate {
		t.Fatalf("first presentation marked duplicate: %+v", result)
	}
	if result.PresentationID != "pres-1" || result.CredentialID != cred.CredentialID || result.SubjectID != "alice" {
		t.Fatalf("result identity = %+v, want pres-1/cred-1/alice", result)
	}
	if result.IssuerID != "issuer" || result.KeyID != "key-1" || result.Audience != "aud" {
		t.Fatalf("result binding = %+v, want issuer/key-1/aud", result)
	}
	if len(result.DisclosedClaims) != 2 {
		t.Fatalf("disclosed claims = %v, want exactly name and email", result.DisclosedClaims)
	}
	if result.DisclosedClaims["name"] != "alice" || result.DisclosedClaims["email"] != "alice@example.test" {
		t.Fatalf("disclosed values = %v, want name and email values", result.DisclosedClaims)
	}
	if _, ok := result.DisclosedClaims["role"]; ok {
		t.Fatalf("undisclosed role leaked: %v", result.DisclosedClaims)
	}
	if result.VerifiedAt != 0 {
		t.Fatalf("VerifiedAt = %d, want 0", result.VerifiedAt)
	}
	stats := b.Stats()
	if stats.Presentations != 1 || stats.UsedChallenges != 1 {
		t.Fatalf("stats = %+v, want one presentation and one used challenge", stats)
	}
}

func TestClaimErrorsAndDisclosureBudget(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)

	unknown := presentationRequest("pres-unknown", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"missing"}, nil)
	if _, err := b.Present(unknown); !errors.Is(err, impl.ErrUnknownClaim) {
		t.Fatalf("unknown claim error = %v, want ErrUnknownClaim", err)
	}
	missingRequired := presentationRequest("pres-missing", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name"}, []string{"email"})
	if _, err := b.Present(missingRequired); !errors.Is(err, impl.ErrClaimMissing) {
		t.Fatalf("missing required error = %v, want ErrClaimMissing", err)
	}
	tooMany := presentationRequest("pres-many", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name", "email", "role", "team", "region"}, nil)
	if _, err := b.Present(tooMany); !errors.Is(err, impl.ErrDisclosureBudget) {
		t.Fatalf("disclosure budget error = %v, want ErrDisclosureBudget", err)
	}
	valid := presentationRequest("pres-valid", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name", "email"}, []string{"email"})
	result := mustPresent(t, b, valid)
	if len(result.DisclosedClaims) != 2 {
		t.Fatalf("valid presentation claims = %v, want two claims", result.DisclosedClaims)
	}
}

func TestSubjectCredentialAndChallengeErrors(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)

	unknownCred := presentationRequest("pres-no-cred", "missing", "alice", "aud", challenge.Nonce, []string{"name"}, nil)
	if _, err := b.Present(unknownCred); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	wrongSubject := presentationRequest("pres-wrong-subject", cred.CredentialID, "bob", "aud", challenge.Nonce, []string{"name"}, nil)
	if _, err := b.Present(wrongSubject); !errors.Is(err, impl.ErrSubjectMismatch) {
		t.Fatalf("subject mismatch error = %v, want ErrSubjectMismatch", err)
	}
	unknownNonce := presentationRequest("pres-no-challenge", cred.CredentialID, "alice", "aud", "missing", []string{"name"}, nil)
	if _, err := b.Present(unknownNonce); !errors.Is(err, impl.ErrChallengeMissing) {
		t.Fatalf("unknown challenge error = %v, want ErrChallengeMissing", err)
	}
	wrongAudience := presentationRequest("pres-wrong-aud", cred.CredentialID, "alice", "other", challenge.Nonce, []string{"name"}, nil)
	if _, err := b.Present(wrongAudience); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("audience mismatch error = %v, want ErrChallengeMismatch", err)
	}
	otherChallenge := mustIssueChallenge(t, b, "bob", "aud", 10)
	wrongChallengeSubject := presentationRequest("pres-other-subject", cred.CredentialID, "alice", "aud", otherChallenge.Nonce, []string{"name"}, nil)
	if _, err := b.Present(wrongChallengeSubject); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("challenge subject mismatch error = %v, want ErrChallengeMismatch", err)
	}
}

func TestCredentialTimeBoundary(t *testing.T) {
	b := newPresentationBoard()
	mustRegisterIssuerKey(t, b, "issuer", "key-1", 0, 100)
	cred := impl.Credential{
		CredentialID: "cred-time",
		IssuerID:     "issuer",
		KeyID:        "key-1",
		SubjectID:    "alice",
		Claims:       presentationClaims(),
		IssuedAt:     5,
		ExpiresAt:    10,
		StatusIndex:  0,
	}
	mustRegisterCredential(t, b, cred)
	mustPublishStatus(t, b, "issuer", 1, nil)

	mustAdvancePresentationTick(t, b, 4)
	challengeBefore := mustIssueChallenge(t, b, "alice", "aud", 20)
	before := presentationRequest("pres-before", "cred-time", "alice", "aud", challengeBefore.Nonce, []string{"name"}, nil)
	if _, err := b.Present(before); !errors.Is(err, impl.ErrCredentialNotYetValid) {
		t.Fatalf("before issue error = %v, want ErrCredentialNotYetValid", err)
	}

	mustAdvancePresentationTick(t, b, 5)
	challengeInside := mustIssueChallenge(t, b, "alice", "aud", 20)
	inside := presentationRequest("pres-inside", "cred-time", "alice", "aud", challengeInside.Nonce, []string{"name"}, nil)
	if _, err := b.Present(inside); err != nil {
		t.Fatalf("present at issued tick failed: %v", err)
	}

	mustAdvancePresentationTick(t, b, 10)
	challengeExpired := mustIssueChallenge(t, b, "alice", "aud", 20)
	expired := presentationRequest("pres-expired", "cred-time", "alice", "aud", challengeExpired.Nonce, []string{"name"}, nil)
	if _, err := b.Present(expired); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("at credential expiry error = %v, want ErrCredentialExpired", err)
	}
}

func TestChallengeSingleUseAndExpiry(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)
	req := presentationRequest("pres-1", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name"}, nil)
	if _, err := b.Present(req); err != nil {
		t.Fatalf("first present failed: %v", err)
	}
	replay := presentationRequest("pres-2", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name"}, nil)
	if _, err := b.Present(replay); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("used challenge error = %v, want ErrChallengeUsed", err)
	}

	short := mustIssueChallenge(t, b, "alice", "aud", 5)
	mustAdvancePresentationTick(t, b, 5)
	expired := presentationRequest("pres-expired", cred.CredentialID, "alice", "aud", short.Nonce, []string{"name"}, nil)
	if _, err := b.Present(expired); !errors.Is(err, impl.ErrChallengeExpired) {
		t.Fatalf("expired challenge error = %v, want ErrChallengeExpired", err)
	}
}

func TestIdempotentPresentationSameID(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)
	req := presentationRequest("pres-1", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name", "email"}, []string{"name"})
	first := mustPresent(t, b, req)
	again := mustPresent(t, b, req)
	if !again.Duplicate {
		t.Fatalf("replayed presentation = %+v, want Duplicate=true", again)
	}
	if again.PresentationID != first.PresentationID || len(again.DisclosedClaims) != len(first.DisclosedClaims) {
		t.Fatalf("replayed result = %+v, want original %+v", again, first)
	}
	stats := b.Stats()
	if stats.Presentations != 1 || stats.UsedChallenges != 1 {
		t.Fatalf("stats after replay = %+v, want one presentation and one used challenge", stats)
	}
	if stored, ok := b.LookupPresentation("pres-1"); !ok || len(stored.DisclosedClaims) != 2 {
		t.Fatalf("LookupPresentation = %+v, %v; want stored result", stored, ok)
	}
}

func TestSnapshotRestoreAndTickRegression(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)
	req := presentationRequest("pres-1", cred.CredentialID, "alice", "aud", challenge.Nonce, []string{"name", "email"}, nil)
	if _, err := b.Present(req); err != nil {
		t.Fatalf("present before snapshot failed: %v", err)
	}
	mustAdvancePresentationTick(t, b, 1)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPresentationBoard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Tick(); got != 1 {
		t.Fatalf("restored Tick = %d, want 1", got)
	}
	if stored, ok := restored.LookupPresentation("pres-1"); !ok || len(stored.DisclosedClaims) != 2 {
		t.Fatalf("restored presentation = %+v, %v; want two claims", stored, ok)
	}
	if storedChallenge, ok := restored.LookupChallenge(challenge.Nonce); !ok || !storedChallenge.Used {
		t.Fatalf("restored challenge = %+v, %v; want used", storedChallenge, ok)
	}
	if err := restored.AdvanceTo(0); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("regressing AdvanceTo error = %v, want ErrTickRegression", err)
	}
	mustAdvancePresentationTick(t, restored, 1)
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.LookupPresentation("pres-1"); !ok {
		t.Fatal("presentation lost after malformed Restore")
	}
}

func TestConcurrentPresentationSameChallengeSingleWinner(t *testing.T) {
	b, cred := setupPresentation(t)
	challenge := mustIssueChallenge(t, b, "alice", "aud", 10)

	const workers = 16
	var wg sync.WaitGroup
	type outcome struct {
		result impl.PresentationResult
		err    error
	}
	outcomes := make(chan outcome, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			req := presentationRequest(
				fmt.Sprintf("pres-%02d", index),
				cred.CredentialID,
				"alice",
				"aud",
				challenge.Nonce,
				[]string{"name"},
				nil,
			)
			result, err := b.Present(req)
			outcomes <- outcome{result: result, err: err}
		}(i)
	}
	wg.Wait()
	close(outcomes)

	winners := 0
	for item := range outcomes {
		if item.err == nil {
			winners++
			if item.result.Duplicate || item.result.DisclosedClaims["name"] != "alice" {
				t.Fatalf("winning presentation = %+v, want fresh alice claim", item.result)
			}
			continue
		}
		if !errors.Is(item.err, impl.ErrChallengeUsed) {
			t.Fatalf("losing presentation error = %v, want ErrChallengeUsed", item.err)
		}
	}
	if winners != 1 {
		t.Fatalf("winning presentations = %d, want exactly 1", winners)
	}
	stats := b.Stats()
	if stats.Presentations != 1 || stats.UsedChallenges != 1 {
		t.Fatalf("stats after race = %+v, want one presentation and one used challenge", stats)
	}
}
