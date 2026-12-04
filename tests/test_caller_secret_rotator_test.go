package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-11"
)

func secretConfig(maxCallers, maxSecrets, grace int) impl.SecretConfig {
	return impl.SecretConfig{MaxCallers: maxCallers, MaxSecretsPerCaller: maxSecrets, GraceTicks: grace}
}

func newRotator(cfg impl.SecretConfig) *impl.CallerSecretRotator {
	return impl.NewCallerSecretRotator(cfg)
}

func mustRegister(t *testing.T, r *impl.CallerSecretRotator, id string, tick int) {
	t.Helper()
	if err := r.RegisterCaller(id, tick); err != nil {
		t.Fatalf("RegisterCaller(%q) failed: %v", id, err)
	}
}

func mustRotate(t *testing.T, r *impl.CallerSecretRotator, caller, secret, requestID string, tick int) impl.RotationResult {
	t.Helper()
	result, err := r.Rotate(caller, secret, requestID, tick)
	if err != nil {
		t.Fatalf("Rotate(%q, %q) failed: %v", caller, requestID, err)
	}
	return result
}

func TestRegisterCallerRejectsDuplicate(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	if err := r.RegisterCaller("svc-a", 1); !errors.Is(err, impl.ErrCallerExists) {
		t.Fatalf("duplicate caller error = %v, want ErrCallerExists", err)
	}
	if got := r.Callers(); len(got) != 1 || got[0] != "svc-a" {
		t.Fatalf("callers = %v, want [svc-a]", got)
	}
}

func TestRegisterCallerBudget(t *testing.T) {
	r := newRotator(secretConfig(1, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	if err := r.RegisterCaller("svc-b", 1); !errors.Is(err, impl.ErrCallerBudget) {
		t.Fatalf("caller budget error = %v, want ErrCallerBudget", err)
	}
	if got := r.Callers(); len(got) != 1 {
		t.Fatalf("callers = %v, want one", got)
	}
}

func TestRotateInitialSecret(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	result := mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	if result.Epoch != 1 || len(result.Retired) != 0 {
		t.Fatalf("initial rotation = %+v, want epoch 1 with no retired epochs", result)
	}
	verified, err := r.Verify("svc-a", "secret-one", 0)
	if err != nil {
		t.Fatalf("Verify initial secret failed: %v", err)
	}
	if !verified.Valid || verified.Epoch != 1 || verified.State != impl.SecretActive {
		t.Fatalf("initial verify = %+v, want active epoch 1", verified)
	}
	epochs := r.ActiveEpochs("svc-a")
	if len(epochs) != 1 || epochs[0] != 1 {
		t.Fatalf("active epochs = %v, want [1]", epochs)
	}
	if got := r.SecretCount("svc-a"); got != 1 {
		t.Fatalf("secret count = %d, want 1", got)
	}
}

func TestRotateRetiresPrevious(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 5))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 10)
	result := mustRotate(t, r, "svc-a", "secret-two", "req-2", 20)
	if result.Epoch != 2 || len(result.Retired) != 1 || result.Retired[0] != 1 {
		t.Fatalf("second rotation = %+v, want epoch 2 retiring [1]", result)
	}
	epochs := r.ActiveEpochs("svc-a")
	if len(epochs) != 2 || epochs[0] != 1 || epochs[1] != 2 {
		t.Fatalf("active epochs = %v, want [1 2]", epochs)
	}
	old, err := r.Verify("svc-a", "secret-one", 24)
	if err != nil || !old.Valid || old.State != impl.SecretRetiring {
		t.Fatalf("old secret before retire = %+v, %v; want valid retiring", old, err)
	}
}

func TestSecretBudgetRollsBack(t *testing.T) {
	r := newRotator(secretConfig(4, 1, 100))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	if _, err := r.Rotate("svc-a", "secret-two", "req-2", 1); !errors.Is(err, impl.ErrSecretBudget) {
		t.Fatalf("secret budget error = %v, want ErrSecretBudget", err)
	}
	if got := r.SecretCount("svc-a"); got != 1 {
		t.Fatalf("secret count after budget rejection = %d, want 1", got)
	}
	epochs := r.ActiveEpochs("svc-a")
	if len(epochs) != 1 || epochs[0] != 1 {
		t.Fatalf("active epochs after budget rejection = %v, want [1]", epochs)
	}
}

func TestVerifyActiveAndRetiring(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 5))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 10)
	mustRotate(t, r, "svc-a", "secret-two", "req-2", 20)
	active, err := r.Verify("svc-a", "secret-two", 20)
	if err != nil || !active.Valid || active.Epoch != 2 || active.State != impl.SecretActive {
		t.Fatalf("active verify = %+v, %v; want active epoch 2", active, err)
	}
	if _, err := r.Verify("svc-a", "wrong-secret", 20); !errors.Is(err, impl.ErrBadSecret) {
		t.Fatalf("wrong secret error = %v, want ErrBadSecret", err)
	}
	if _, err := r.Verify("svc-missing", "secret-two", 20); !errors.Is(err, impl.ErrInvalidCaller) {
		t.Fatalf("unknown caller error = %v, want ErrInvalidCaller", err)
	}
}

func TestRetiringExpiresAtBoundary(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 5))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	mustRotate(t, r, "svc-a", "secret-two", "req-2", 1)
	before, err := r.Verify("svc-a", "secret-one", 5)
	if err != nil || !before.Valid || before.State != impl.SecretRetiring {
		t.Fatalf("verify before retire = %+v, %v; want valid retiring", before, err)
	}
	if _, err := r.Verify("svc-a", "secret-one", 6); !errors.Is(err, impl.ErrSecretExpired) {
		t.Fatalf("boundary verify error = %v, want ErrSecretExpired", err)
	}
	active, err := r.Verify("svc-a", "secret-two", 6)
	if err != nil || !active.Valid || active.Epoch != 2 {
		t.Fatalf("active verify after boundary = %+v, %v; want epoch 2", active, err)
	}
}

func TestRevokeRejectsAndIsIdempotent(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	if err := r.Revoke("svc-a", 1, 0); err != nil {
		t.Fatalf("first Revoke failed: %v", err)
	}
	if _, err := r.Verify("svc-a", "secret-one", 0); !errors.Is(err, impl.ErrSecretRevoked) {
		t.Fatalf("revoked verify error = %v, want ErrSecretRevoked", err)
	}
	if err := r.Revoke("svc-a", 1, 0); err != nil {
		t.Fatalf("idempotent Revoke failed: %v", err)
	}
	if got := r.ActiveEpochs("svc-a"); len(got) != 0 {
		t.Fatalf("active epochs after revoke = %v, want empty", got)
	}
	if got := r.SecretCount("svc-a"); got != 1 {
		t.Fatalf("secret count after revoke = %d, want retained record 1", got)
	}
	if err := r.Revoke("svc-a", 9, 0); !errors.Is(err, impl.ErrInvalidEpoch) {
		t.Fatalf("unknown epoch revoke error = %v, want ErrInvalidEpoch", err)
	}
}

func TestRevokeFreesSecretBudget(t *testing.T) {
	r := newRotator(secretConfig(4, 1, 100))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	if err := r.Revoke("svc-a", 1, 0); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	result := mustRotate(t, r, "svc-a", "secret-two", "req-2", 1)
	if result.Epoch != 2 {
		t.Fatalf("rotation after revoke epoch = %d, want 2", result.Epoch)
	}
	verified, err := r.Verify("svc-a", "secret-two", 1)
	if err != nil || !verified.Valid || verified.Epoch != 2 {
		t.Fatalf("verify after revoke and rotation = %+v, %v; want epoch 2 valid", verified, err)
	}
}

func TestPruneExpiredAndRevoked(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 5))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	mustRotate(t, r, "svc-a", "secret-two", "req-2", 1)
	if err := r.Revoke("svc-a", 2, 1); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if got := r.Prune(6); got != 2 {
		t.Fatalf("Prune(6) = %d, want 2", got)
	}
	if got := r.SecretCount("svc-a"); got != 0 {
		t.Fatalf("secret count after prune = %d, want 0", got)
	}
	if got := r.ActiveEpochs("svc-a"); len(got) != 0 {
		t.Fatalf("active epochs after prune = %v, want empty", got)
	}
	result := mustRotate(t, r, "svc-a", "secret-three", "req-3", 7)
	if result.Epoch != 3 {
		t.Fatalf("epoch after prune = %d, want 3", result.Epoch)
	}
}

func TestRotationRequestIsIdempotent(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	first := mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	second := mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	if second.Epoch != first.Epoch || len(second.Retired) != len(first.Retired) {
		t.Fatalf("replayed rotation = %+v, want %+v", second, first)
	}
	if got := r.SecretCount("svc-a"); got != 1 {
		t.Fatalf("secret count after replay = %d, want 1", got)
	}
}

func TestRequestConflictOnDifferentSecret(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	if _, err := r.Rotate("svc-a", "secret-two", "req-1", 1); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("reused request id error = %v, want ErrRequestConflict", err)
	}
	if got := r.SecretCount("svc-a"); got != 1 {
		t.Fatalf("secret count after request conflict = %d, want 1", got)
	}
}

func TestSameTickSecondRotationConflict(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 5)
	if _, err := r.Rotate("svc-a", "secret-two", "req-2", 5); !errors.Is(err, impl.ErrRotationConflict) {
		t.Fatalf("same tick rotation error = %v, want ErrRotationConflict", err)
	}
	epochs := r.ActiveEpochs("svc-a")
	if len(epochs) != 1 || epochs[0] != 1 {
		t.Fatalf("active epochs after same tick conflict = %v, want [1]", epochs)
	}
}

func TestConcurrentSameRequestOneEpoch(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 10))
	mustRegister(t, r, "svc-a", 0)
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan impl.RotationResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := r.Rotate("svc-a", "secret-one", "req-race", 0)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Rotate error = %v, want nil", err)
		}
	}
	var first impl.RotationResult
	count := 0
	for result := range results {
		if count == 0 {
			first = result
		}
		if result.Epoch != first.Epoch {
			t.Fatalf("concurrent epoch = %d, want %d", result.Epoch, first.Epoch)
		}
		count++
	}
	if count != workers {
		t.Fatalf("returned results = %d, want %d", count, workers)
	}
	if got := r.SecretCount("svc-a"); got != 1 {
		t.Fatalf("secret count after concurrent request = %d, want 1", got)
	}
	if epochs := r.ActiveEpochs("svc-a"); len(epochs) != 1 || epochs[0] != 1 {
		t.Fatalf("active epochs after concurrent request = %v, want [1]", epochs)
	}
}

func TestSnapshotRestorePreservesEpochAndMemo(t *testing.T) {
	r := newRotator(secretConfig(4, 4, 5))
	mustRegister(t, r, "svc-a", 0)
	mustRotate(t, r, "svc-a", "secret-one", "req-1", 0)
	second := mustRotate(t, r, "svc-a", "secret-two", "req-2", 1)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRotator(secretConfig(4, 4, 5))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if epochs := restored.ActiveEpochs("svc-a"); len(epochs) != 2 || epochs[0] != 1 || epochs[1] != 2 {
		t.Fatalf("restored active epochs = %v, want [1 2]", epochs)
	}
	replayed := mustRotate(t, restored, "svc-a", "secret-two", "req-2", 1)
	if replayed.Epoch != second.Epoch {
		t.Fatalf("replayed epoch after restore = %d, want %d", replayed.Epoch, second.Epoch)
	}
	if got := restored.SecretCount("svc-a"); got != 2 {
		t.Fatalf("restored secret count = %d, want 2", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}
