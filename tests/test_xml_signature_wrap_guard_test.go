package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-vuln-01"
)

var xmlNow = time.Date(2026, 9, 14, 14, 0, 0, 0, time.UTC)

func newXmlGuard(maxElements, maxTransforms int, ttl time.Duration) *impl.XmlSignatureWrapGuard {
	g := impl.NewXmlSignatureWrapGuard(impl.XmlGuardConfig{
		MaxElements:   maxElements,
		MaxTransforms: maxTransforms,
		BindingTTL:    ttl,
	})
	g.SetNow(xmlNow)
	return g
}

func signedDocument() impl.XmlDocument {
	return impl.XmlDocument{Elements: []impl.XmlElement{
		{ID: "response", Parent: -1, Tag: "Response", Digest: "digest-response"},
		{ID: "assertion", Parent: 0, Tag: "Assertion", Digest: "digest-assertion"},
		{ID: "sig", Parent: 0, Tag: "Signature", Digest: "digest-signature"},
		{ID: "ext", Parent: 0, Tag: "Extensions", Digest: "digest-extensions"},
	}}
}

func mustRegisterXml(t *testing.T, g *impl.XmlSignatureWrapGuard, doc impl.XmlDocument) string {
	t.Helper()
	id, err := g.RegisterDocument(doc)
	if err != nil {
		t.Fatalf("RegisterDocument failed: %v", err)
	}
	return id
}

func TestRegisterDocumentRejectsMalformedTrees(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	if _, err := g.RegisterDocument(impl.XmlDocument{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty document error = %v, want ErrInvalidRequest", err)
	}
	cases := []struct {
		name string
		doc  impl.XmlDocument
		want error
	}{
		{"blank id", impl.XmlDocument{Elements: []impl.XmlElement{{ID: " ", Parent: -1, Tag: "Response", Digest: "d"}}}, impl.ErrMalformedDocument},
		{"blank tag", impl.XmlDocument{Elements: []impl.XmlElement{{ID: "root", Parent: -1, Tag: " ", Digest: "d"}}}, impl.ErrMalformedDocument},
		{"blank digest", impl.XmlDocument{Elements: []impl.XmlElement{{ID: "root", Parent: -1, Tag: "Response", Digest: " "}}}, impl.ErrMalformedDocument},
		{"two roots", impl.XmlDocument{Elements: []impl.XmlElement{
			{ID: "root-a", Parent: -1, Tag: "Response", Digest: "a"},
			{ID: "root-b", Parent: -1, Tag: "Response", Digest: "b"},
		}}, impl.ErrMalformedDocument},
		{"missing root", impl.XmlDocument{Elements: []impl.XmlElement{
			{ID: "child", Parent: 0, Tag: "Assertion", Digest: "a"},
		}}, impl.ErrMalformedDocument},
		{"parent ahead", impl.XmlDocument{Elements: []impl.XmlElement{
			{ID: "root", Parent: -1, Tag: "Response", Digest: "a"},
			{ID: "child", Parent: 2, Tag: "Assertion", Digest: "b"},
		}}, impl.ErrMalformedDocument},
		{"duplicate id", impl.XmlDocument{Elements: []impl.XmlElement{
			{ID: "same", Parent: -1, Tag: "Response", Digest: "a"},
			{ID: "same", Parent: 0, Tag: "Assertion", Digest: "b"},
		}}, impl.ErrDuplicateID},
	}
	for _, test := range cases {
		if _, err := g.RegisterDocument(test.doc); !errors.Is(err, test.want) {
			t.Fatalf("%s error = %v, want %v", test.name, err, test.want)
		}
	}
	if stats := g.Stats(); stats.Documents != 0 {
		t.Fatalf("documents after rejected registrations = %d, want 0", stats.Documents)
	}
}

func TestRegisterDocumentEnforcesElementBudget(t *testing.T) {
	g := newXmlGuard(2, 0, time.Minute)
	if _, err := g.RegisterDocument(signedDocument()); !errors.Is(err, impl.ErrElementBudget) {
		t.Fatalf("oversized document error = %v, want ErrElementBudget", err)
	}
	small := impl.XmlDocument{Elements: []impl.XmlElement{
		{ID: "response", Parent: -1, Tag: "Response", Digest: "digest-response"},
		{ID: "assertion", Parent: 0, Tag: "Assertion", Digest: "digest-assertion"},
	}}
	if _, err := g.RegisterDocument(small); err != nil {
		t.Fatalf("document at the budget failed: %v", err)
	}
	if stats := g.Stats(); stats.Documents != 1 {
		t.Fatalf("documents = %d, want 1", stats.Documents)
	}
}

func TestRegisterDocumentFingerprintIsStable(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := signedDocument()
	first := mustRegisterXml(t, g, document)
	if first == "" {
		t.Fatal("RegisterDocument returned an empty fingerprint")
	}
	second, err := g.RegisterDocument(document)
	if err != nil || second != first {
		t.Fatalf("second registration = %q/%v, want %q", second, err, first)
	}
	info, ok := g.DocumentInfo(first)
	if !ok {
		t.Fatal("DocumentInfo missed the registered document")
	}
	info.Elements[0].Tag = "Tampered"
	again, ok := g.DocumentInfo(first)
	if !ok || again.Elements[0].Tag != "Response" {
		t.Fatalf("DocumentInfo copy = %+v/%v, want the original root tag", again, ok)
	}
	document.Elements[1].Digest = "digest-changed"
	third, err := g.RegisterDocument(document)
	if err != nil || third == first {
		t.Fatalf("changed document fingerprint = %q/%v, want a new value", third, err)
	}
	if _, ok := g.DocumentInfo("document-missing"); ok {
		t.Fatal("DocumentInfo found an unknown document")
	}
	if stats := g.Stats(); stats.Documents != 2 {
		t.Fatalf("documents = %d, want 2", stats.Documents)
	}
}

func TestVerifyRejectsUnknownDocumentAndReference(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	if _, err := g.Verify("document-missing", impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "d"}); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown document error = %v, want ErrDocumentNotFound", err)
	}
	document := mustRegisterXml(t, g, signedDocument())
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "https://example.test/assertion", Digest: "digest-assertion"}); !errors.Is(err, impl.ErrUnsupportedReference) {
		t.Fatalf("external reference error = %v, want ErrUnsupportedReference", err)
	}
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#", Digest: "digest-assertion"}); !errors.Is(err, impl.ErrUnsupportedReference) {
		t.Fatalf("empty fragment error = %v, want ErrUnsupportedReference", err)
	}
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "assertion", Digest: "digest-assertion"}); !errors.Is(err, impl.ErrUnsupportedReference) {
		t.Fatalf("bare identifier error = %v, want ErrUnsupportedReference", err)
	}
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#missing", Digest: "digest-assertion"}); !errors.Is(err, impl.ErrUnknownReference) {
		t.Fatalf("unknown fragment error = %v, want ErrUnknownReference", err)
	}
}

func TestVerifyRejectsDigestMismatch(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "wrong-digest"}); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("mismatched digest error = %v, want ErrDigestMismatch", err)
	}
	if stats := g.Stats(); stats.Bindings != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection and no binding", stats)
	}
}

func TestVerifyRejectsUnsupportedTransforms(t *testing.T) {
	g := newXmlGuard(0, 1, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	base := impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"}
	unsupported := base
	unsupported.Transforms = []string{"unknown-transform"}
	if _, err := g.Verify(document, unsupported); !errors.Is(err, impl.ErrUnsupportedTransform) {
		t.Fatalf("unknown transform error = %v, want ErrUnsupportedTransform", err)
	}
	duplicated := base
	duplicated.Transforms = []string{"c14n", "c14n"}
	if _, err := g.Verify(document, duplicated); !errors.Is(err, impl.ErrUnsupportedTransform) {
		t.Fatalf("duplicate transform error = %v, want ErrUnsupportedTransform", err)
	}
	tooMany := base
	tooMany.Transforms = []string{"c14n", "exc-c14n"}
	if _, err := g.Verify(document, tooMany); !errors.Is(err, impl.ErrUnsupportedTransform) {
		t.Fatalf("transform budget error = %v, want ErrUnsupportedTransform", err)
	}
	accepted := base
	accepted.Transforms = []string{"c14n"}
	if _, err := g.Verify(document, accepted); err != nil {
		t.Fatalf("supported transform failed: %v", err)
	}
}

func TestVerifyAcceptsSignedAssertion(t *testing.T) {
	g := newXmlGuard(0, 0, 2*time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	binding, err := g.Verify(document, impl.XmlSignatureRef{
		ReferenceURI: "#assertion",
		Transforms:   []string{"c14n", "enveloped-signature"},
		Digest:       "digest-assertion",
	})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if binding.ElementIndex != 1 || binding.ElementID != "assertion" || binding.Tag != "Assertion" {
		t.Fatalf("binding target = %+v, want element index 1 tagged Assertion", binding)
	}
	if binding.ParentIndex != 0 || binding.DocumentID != document || binding.Consumed || binding.Expired {
		t.Fatalf("binding metadata = %+v, want an unconsumed child of the root", binding)
	}
	if !binding.ExpiresAt.Equal(xmlNow.Add(2 * time.Minute)) {
		t.Fatalf("binding expiry = %v, want %v", binding.ExpiresAt, xmlNow.Add(2*time.Minute))
	}
	info, ok := g.BindingInfo(binding.BindingID)
	if !ok || info.ElementID != "assertion" || info.Consumed {
		t.Fatalf("BindingInfo = %+v/%v, want the new binding", info, ok)
	}
	if stats := g.Stats(); stats.Documents != 1 || stats.Bindings != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one document and one binding", stats)
	}
}

func TestVerifyAcceptsRootReference(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	binding, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#response", Digest: "digest-response"})
	if err != nil {
		t.Fatalf("Verify root failed: %v", err)
	}
	if binding.ElementIndex != 0 || binding.ElementID != "response" || binding.Tag != "Response" || binding.ParentIndex != -1 {
		t.Fatalf("root binding = %+v, want the document root", binding)
	}
}

func TestVerifyRejectsSignatureElementAndUncoveredTag(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#sig", Digest: "digest-signature"}); !errors.Is(err, impl.ErrSignatureReference) {
		t.Fatalf("signature element reference error = %v, want ErrSignatureReference", err)
	}
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#ext", Digest: "digest-extensions"}); !errors.Is(err, impl.ErrNotSignedRoot) {
		t.Fatalf("uncovered tag error = %v, want ErrNotSignedRoot", err)
	}
	if stats := g.Stats(); stats.Rejected != 2 || stats.Bindings != 0 {
		t.Fatalf("stats = %+v, want two rejections", stats)
	}
}

func TestConsumeMarksBindingUsedOnce(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	binding, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if err := g.Consume(binding.BindingID, 1); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	info, ok := g.BindingInfo(binding.BindingID)
	if !ok || !info.Consumed {
		t.Fatalf("BindingInfo = %+v/%v, want a consumed binding", info, ok)
	}
	if err := g.Consume(binding.BindingID, 1); !errors.Is(err, impl.ErrBindingUsed) {
		t.Fatalf("second Consume error = %v, want ErrBindingUsed", err)
	}
	if stats := g.Stats(); stats.Consumed != 1 {
		t.Fatalf("consumed = %d, want 1", stats.Consumed)
	}
	if _, ok := g.BindingInfo("binding-missing"); ok {
		t.Fatal("BindingInfo found an unknown binding")
	}
}

func TestConsumeDetectsElementSubstitution(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	binding, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if err := g.Consume(binding.BindingID, 2); !errors.Is(err, impl.ErrWrapDetected) {
		t.Fatalf("substituted element error = %v, want ErrWrapDetected", err)
	}
	info, ok := g.BindingInfo(binding.BindingID)
	if !ok || info.Consumed {
		t.Fatalf("binding after failed consumption = %+v/%v, want unconsumed", info, ok)
	}
	if err := g.Consume(binding.BindingID, 1); err != nil {
		t.Fatalf("correct Consume after rejection failed: %v", err)
	}
	if stats := g.Stats(); stats.Consumed != 1 {
		t.Fatalf("consumed = %d, want 1", stats.Consumed)
	}
}

func TestConsumeRejectsUnknownAndExpiredBindings(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	if err := g.Consume("binding-missing", 0); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("unknown binding error = %v, want ErrBindingNotFound", err)
	}
	document := mustRegisterXml(t, g, signedDocument())
	binding, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	g.SetNow(xmlNow.Add(time.Minute))
	if err := g.Consume(binding.BindingID, 1); !errors.Is(err, impl.ErrBindingExpired) {
		t.Fatalf("expired binding error = %v, want ErrBindingExpired", err)
	}
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	info, ok := g.BindingInfo(binding.BindingID)
	if !ok || !info.Expired {
		t.Fatalf("binding after sweep = %+v/%v, want expired", info, ok)
	}
	if stats := g.Stats(); stats.Consumed != 0 || stats.Bindings != 1 {
		t.Fatalf("stats = %+v, want one binding and no consumption", stats)
	}
}

func TestConcurrentConsumeSingleWinner(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	binding, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.Consume(binding.BindingID, 1)
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrBindingUsed):
		default:
			t.Fatalf("concurrent consume error = %v, want nil or ErrBindingUsed", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted consumptions = %d, want exactly 1", accepted)
	}
	if stats := g.Stats(); stats.Consumed != 1 {
		t.Fatalf("consumed = %d, want 1", stats.Consumed)
	}
}

func TestSnapshotRestorePreservesBindings(t *testing.T) {
	g := newXmlGuard(0, 0, 10*time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	assertion, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"})
	if err != nil {
		t.Fatalf("Verify assertion failed: %v", err)
	}
	root, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#response", Digest: "digest-response"})
	if err != nil {
		t.Fatalf("Verify root failed: %v", err)
	}
	if err := g.Consume(assertion.BindingID, 1); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newXmlGuard(0, 0, 10*time.Minute)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	first, ok := restored.BindingInfo(assertion.BindingID)
	if !ok || !first.Consumed {
		t.Fatalf("restored consumed binding = %+v/%v, want consumed", first, ok)
	}
	second, ok := restored.BindingInfo(root.BindingID)
	if !ok || second.Consumed {
		t.Fatalf("restored open binding = %+v/%v, want unconsumed", second, ok)
	}
	if err := restored.Consume(second.BindingID, 0); err != nil {
		t.Fatalf("consume after restore failed: %v", err)
	}
	if _, err := restored.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"}); err != nil {
		t.Fatalf("verify after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := restored.BindingInfo(second.BindingID)
	if !ok || !after.Consumed {
		t.Fatalf("binding after bad restore = %+v/%v, want still consumed", after, ok)
	}
}

func TestStatsCountDocumentsBindingsAndRejections(t *testing.T) {
	g := newXmlGuard(0, 0, time.Minute)
	document := mustRegisterXml(t, g, signedDocument())
	binding, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "digest-assertion"})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if _, err := g.Verify(document, impl.XmlSignatureRef{ReferenceURI: "#assertion", Digest: "wrong"}); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("bad digest error = %v, want ErrDigestMismatch", err)
	}
	if _, err := g.Verify(document, impl.XmlSignatureRef{
		ReferenceURI: "#assertion",
		Digest:       "digest-assertion",
		Transforms:   []string{"unknown"},
	}); !errors.Is(err, impl.ErrUnsupportedTransform) {
		t.Fatalf("bad transform error = %v, want ErrUnsupportedTransform", err)
	}
	if err := g.Consume(binding.BindingID, 1); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	stats := g.Stats()
	if stats.Documents != 1 || stats.Bindings != 1 || stats.Consumed != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want one document, one binding, one consumption and two rejections", stats)
	}
}
