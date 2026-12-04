package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-net-10"
)

func newBuilder() *impl.ChainConstraintBuilder {
	return impl.NewChainConstraintBuilder(impl.Config{MaxDepth: 6, MaxCertificates: 16})
}

func mkCert(id, subject, issuer string, isCA bool, pathLen int, notBefore, notAfter int64) impl.Certificate {
	return impl.Certificate{
		ID:        id,
		Subject:   subject,
		Issuer:    issuer,
		IsCA:      isCA,
		PathLen:   pathLen,
		NotBefore: notBefore,
		NotAfter:  notAfter,
		SigAlg:    "RS256",
	}
}

func addCert(t *testing.T, b *impl.ChainConstraintBuilder, cert impl.Certificate) {
	t.Helper()
	if err := b.AddCertificate(cert); err != nil {
		t.Fatalf("add certificate %s: %v", cert.ID, err)
	}
}

func addChain(t *testing.T, b *impl.ChainConstraintBuilder) (root, intermediate, leaf impl.Certificate) {
	t.Helper()
	root = mkCert("root", "root", "root", true, 1, 100, 200)
	intermediate = mkCert("int", "int", "root", true, 0, 100, 200)
	leaf = mkCert("leaf", "leaf", "int", false, -1, 100, 200)
	leaf.EKUs = []string{"serverAuth"}
	addCert(t, b, root)
	addCert(t, b, intermediate)
	addCert(t, b, leaf)
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("add anchor: %v", err)
	}
	return root, intermediate, leaf
}

func TestAddCertificateValidatesFields(t *testing.T) {
	b := newBuilder()
	bad := []impl.Certificate{
		{Subject: "s", Issuer: "i", IsCA: true, PathLen: -1, NotBefore: 1, NotAfter: 2, SigAlg: "RS256"},
		{ID: "a", Issuer: "i", IsCA: true, PathLen: -1, NotBefore: 1, NotAfter: 2, SigAlg: "RS256"},
		{ID: "a", Subject: "s", IsCA: true, PathLen: -1, NotBefore: 1, NotAfter: 2, SigAlg: "RS256"},
		{ID: "a", Subject: "s", Issuer: "i", IsCA: true, PathLen: -2, NotBefore: 1, NotAfter: 2, SigAlg: "RS256"},
		{ID: "a", Subject: "s", Issuer: "i", IsCA: true, PathLen: -1, NotBefore: 3, NotAfter: 2, SigAlg: "RS256"},
		{ID: "a", Subject: "s", Issuer: "i", IsCA: false, PathLen: 0, NotBefore: 1, NotAfter: 2, SigAlg: "RS256"},
	}
	for i, cert := range bad {
		if err := b.AddCertificate(cert); !errors.Is(err, impl.ErrInvalidCertificate) {
			t.Fatalf("case %d err = %v, want ErrInvalidCertificate", i, err)
		}
	}
	good := mkCert("root", "root", "root", true, 1, 100, 200)
	addCert(t, b, good)
}

func TestAddCertificateDuplicateAndLimit(t *testing.T) {
	b := impl.NewChainConstraintBuilder(impl.Config{MaxDepth: 4, MaxCertificates: 1})
	addCert(t, b, mkCert("a", "a", "a", true, -1, 1, 2))
	if err := b.AddCertificate(mkCert("a", "a", "a", true, -1, 1, 2)); !errors.Is(err, impl.ErrCertExists) {
		t.Fatalf("duplicate err = %v, want ErrCertExists", err)
	}
	if certs := b.Certificates(); len(certs) != 1 || certs[0].ID != "a" {
		t.Fatalf("certificates = %+v, want [a]", certs)
	}
	if err := b.AddCertificate(mkCert("b", "b", "b", true, -1, 1, 2)); !errors.Is(err, impl.ErrCertLimit) {
		t.Fatalf("limit err = %v, want ErrCertLimit", err)
	}
}

func TestAddAnchorRequiresCAAndIsIdempotent(t *testing.T) {
	b := newBuilder()
	addCert(t, b, mkCert("leaf", "leaf", "root", false, -1, 100, 200))
	if err := b.AddAnchor("leaf"); !errors.Is(err, impl.ErrNotCA) {
		t.Fatalf("non-ca anchor err = %v, want ErrNotCA", err)
	}
	addCert(t, b, mkCert("root", "root", "root", true, -1, 100, 200))
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("add anchor: %v", err)
	}
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("repeat anchor: %v", err)
	}
	if err := b.AddAnchor("ghost"); !errors.Is(err, impl.ErrCertNotFound) {
		t.Fatalf("unknown anchor err = %v, want ErrCertNotFound", err)
	}
	anchors := b.Anchors()
	if len(anchors) != 1 || anchors[0] != "root" {
		t.Fatalf("anchors = %+v, want [root]", anchors)
	}
}

func TestBuildSimpleChain(t *testing.T) {
	b := newBuilder()
	addChain(t, b)
	res, err := b.Build("leaf", []string{"serverAuth"}, 150)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if res.LeafID != "leaf" || res.Depth != 3 || res.AnchorID != "root" || res.CheckedAt != 150 {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Path) != 3 || res.Path[0] != "leaf" || res.Path[1] != "int" || res.Path[2] != "root" {
		t.Fatalf("path = %+v", res.Path)
	}
	last, ok := b.LastChain()
	if !ok || last.AnchorID != "root" {
		t.Fatalf("last chain = %+v,%v", last, ok)
	}
}

func TestBuildRejectsMissingIssuer(t *testing.T) {
	b := newBuilder()
	addCert(t, b, mkCert("leaf", "leaf", "ghost", false, -1, 100, 200))
	if _, err := b.Build("leaf", nil, 150); !errors.Is(err, impl.ErrNoPath) {
		t.Fatalf("missing issuer err = %v, want ErrNoPath", err)
	}
	if _, err := b.Build("unknown", nil, 150); !errors.Is(err, impl.ErrCertNotFound) {
		t.Fatalf("unknown leaf err = %v, want ErrCertNotFound", err)
	}
}

func TestBuildRejectsExpiredCertificate(t *testing.T) {
	b := newBuilder()
	root := mkCert("root", "root", "root", true, 1, 100, 200)
	intermediate := mkCert("int", "int", "root", true, 0, 100, 120)
	leaf := mkCert("leaf", "leaf", "int", false, -1, 100, 200)
	addCert(t, b, root)
	addCert(t, b, intermediate)
	addCert(t, b, leaf)
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	if _, err := b.Build("leaf", nil, 150); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired err = %v, want ErrExpired", err)
	}
}

func TestBuildEnforcesEKU(t *testing.T) {
	b := newBuilder()
	root, intermediate, leaf := addChain(t, b)
	intermediate.EKUs = []string{"clientAuth"}
	leaf.EKUs = []string{"serverAuth"}
	b = newBuilder()
	root.EKUs = nil
	addCert(t, b, root)
	addCert(t, b, intermediate)
	addCert(t, b, leaf)
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	if _, err := b.Build("leaf", []string{"serverAuth"}, 150); !errors.Is(err, impl.ErrEKU) {
		t.Fatalf("ca eku err = %v, want ErrEKU", err)
	}
	if _, err := b.Build("leaf", []string{"clientAuth"}, 150); !errors.Is(err, impl.ErrEKU) {
		t.Fatalf("leaf eku err = %v, want ErrEKU", err)
	}
}

func TestBuildEnforcesPermittedDNS(t *testing.T) {
	b := newBuilder()
	root, intermediate, leaf := addChain(t, b)
	root.Constraints = impl.NameConstraints{PermittedDNS: []string{"example.com"}}
	intermediate.DNSNames = []string{"int.example.com"}
	leaf.DNSNames = []string{"api.example.com"}
	b = newBuilder()
	addCert(t, b, root)
	addCert(t, b, intermediate)
	addCert(t, b, leaf)
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	if _, err := b.Build("leaf", nil, 150); err != nil {
		t.Fatalf("permitted name build: %v", err)
	}
}

func TestBuildEnforcesExcludedDNS(t *testing.T) {
	b := newBuilder()
	root, intermediate, leaf := addChain(t, b)
	root.Constraints = impl.NameConstraints{ExcludedDNS: []string{"blocked.example.com"}}
	leaf.DNSNames = []string{"x.blocked.example.com"}
	b = newBuilder()
	addCert(t, b, root)
	addCert(t, b, intermediate)
	addCert(t, b, leaf)
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	if _, err := b.Build("leaf", nil, 150); !errors.Is(err, impl.ErrNameConstraint) {
		t.Fatalf("excluded name err = %v, want ErrNameConstraint", err)
	}
}

func TestBuildEnforcesPathLen(t *testing.T) {
	b := newBuilder()
	root := mkCert("root", "root", "root", true, 2, 100, 200)
	upper := mkCert("upper", "upper", "root", true, 0, 100, 200)
	lower := mkCert("lower", "lower", "upper", true, 0, 100, 200)
	leaf := mkCert("leaf", "leaf", "lower", false, -1, 100, 200)
	addCert(t, b, root)
	addCert(t, b, upper)
	addCert(t, b, lower)
	addCert(t, b, leaf)
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	if _, err := b.Build("leaf", nil, 150); !errors.Is(err, impl.ErrPathLen) {
		t.Fatalf("path len err = %v, want ErrPathLen", err)
	}
}

func TestBuildRejectsDisallowedSignatureAlgorithm(t *testing.T) {
	b := newBuilder()
	root, intermediate, leaf := addChain(t, b)
	intermediate.AllowedSigAlgs = []string{"ES256"}
	b = newBuilder()
	addCert(t, b, root)
	addCert(t, b, intermediate)
	addCert(t, b, leaf)
	if err := b.AddAnchor("root"); err != nil {
		t.Fatalf("anchor: %v", err)
	}
	if _, err := b.Build("leaf", nil, 150); !errors.Is(err, impl.ErrSigAlg) {
		t.Fatalf("sig alg err = %v, want ErrSigAlg", err)
	}
}

func TestBuildEnforcesDepthBudget(t *testing.T) {
	b := impl.NewChainConstraintBuilder(impl.Config{MaxDepth: 2, MaxCertificates: 8})
	root, intermediate, leaf := addChain(t, b)
	_ = root
	_ = intermediate
	_ = leaf
	if _, err := b.Build("leaf", nil, 150); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("depth err = %v, want ErrDepthExceeded", err)
	}
}

func TestBuildChoosesShortestCrossSignedPath(t *testing.T) {
	b := newBuilder()
	rootA := mkCert("rootA", "rootA", "rootA", true, 2, 100, 200)
	rootB := mkCert("rootB", "rootB", "rootB", true, 2, 100, 200)
	issuerA := mkCert("issuerA", "issuer", "rootA", true, 0, 100, 200)
	issuerB := mkCert("issuerB", "issuer", "issuerC", true, 0, 100, 200)
	issuerC := mkCert("issuerC", "issuerC", "rootB", true, 1, 100, 200)
	leaf := mkCert("leaf", "leaf", "issuer", false, -1, 100, 200)
	for _, cert := range []impl.Certificate{rootA, rootB, issuerA, issuerB, issuerC, leaf} {
		addCert(t, b, cert)
	}
	if err := b.AddAnchor("rootA"); err != nil {
		t.Fatalf("anchor A: %v", err)
	}
	if err := b.AddAnchor("rootB"); err != nil {
		t.Fatalf("anchor B: %v", err)
	}
	res, err := b.Build("leaf", nil, 150)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(res.Path) != 3 || res.Path[1] != "issuerA" || res.Path[2] != "rootA" {
		t.Fatalf("path = %+v, want shortest through issuerA", res.Path)
	}
}

func TestBuildFailureKeepsLastChain(t *testing.T) {
	b := newBuilder()
	addChain(t, b)
	good, err := b.Build("leaf", nil, 150)
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	addCert(t, b, mkCert("late", "late", "int", false, -1, 100, 120))
	if _, err := b.Build("late", nil, 150); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired build err = %v, want ErrExpired", err)
	}
	last, ok := b.LastChain()
	if !ok || last.AnchorID != good.AnchorID || len(last.Path) != len(good.Path) {
		t.Fatalf("last chain changed: %+v vs %+v", last, good)
	}
	st := b.Stats()
	if st.Builds != 1 || st.Failures != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	b := newBuilder()
	addChain(t, b)
	if _, err := b.Build("leaf", nil, 150); err != nil {
		t.Fatalf("build: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	addCert(t, b, mkCert("extra", "extra", "root", false, -1, 100, 200))
	if _, err := b.Build("extra", nil, 150); err != nil {
		t.Fatalf("build extra: %v", err)
	}
	if err := b.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, ok := b.Certificate("extra"); ok {
		t.Fatal("extra certificate survived restore")
	}
	last, ok := b.LastChain()
	if !ok || last.LeafID != "leaf" {
		t.Fatalf("restored last chain = %+v,%v", last, ok)
	}
	before := b.Stats()
	if err := b.Restore([]byte("bad")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore err = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats changed after bad restore: %+v vs %+v", before, after)
	}
}
