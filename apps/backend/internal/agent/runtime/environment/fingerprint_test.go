package environment

import (
	"strings"
	"testing"
)

func TestFingerprintDiffReportsAddedRemovedAndChangedKeys(t *testing.T) {
	applied, err := ComputeFingerprint([]Definition{
		{Key: "NPM_TOKEN", SecretID: "secret-a", Origin: RepositoryOrigin("web")},
		{Key: "OLD_TOKEN", SecretID: "secret-old", Origin: RepositoryOrigin("web")},
		{Key: "REGION", Literal: "eu", Origin: OriginExecutorProfile},
	})
	if err != nil {
		t.Fatalf("applied fingerprint: %v", err)
	}
	current, err := ComputeFingerprint([]Definition{
		{Key: "NPM_TOKEN", SecretID: "secret-b", Origin: RepositoryOrigin("web")},
		{Key: "API_KEY", SecretID: "secret-api", Origin: RepositoryOrigin("web")},
		{Key: "REGION", Literal: "eu", Origin: OriginExecutorProfile},
	})
	if err != nil {
		t.Fatalf("current fingerprint: %v", err)
	}

	changes := DiffFingerprints(applied, current, nil)

	want := []Change{
		{Key: "API_KEY", Kind: ChangeAdded},
		{Key: "NPM_TOKEN", Kind: ChangeChanged},
		{Key: "OLD_TOKEN", Kind: ChangeRemoved},
	}
	if len(changes) != len(want) {
		t.Fatalf("changes = %#v, want %#v", changes, want)
	}
	for i := range want {
		if changes[i] != want[i] {
			t.Fatalf("changes[%d] = %#v, want %#v", i, changes[i], want[i])
		}
	}
}

func TestFingerprintIgnoresOriginRenameAndLosingProfileDefault(t *testing.T) {
	applied, err := ComputeFingerprint([]Definition{
		{Key: "TOKEN", SecretID: "secret-a", Origin: RepositoryOrigin("web")},
		{Key: "REGION", Literal: "eu", Origin: OriginExecutorProfile},
		{Key: "REGION", Literal: "us", Origin: OriginAgentProfile},
	})
	if err != nil {
		t.Fatalf("applied fingerprint: %v", err)
	}
	current, err := ComputeFingerprint([]Definition{
		{Key: "TOKEN", SecretID: "secret-a", Origin: RepositoryOrigin("web-renamed")},
		{Key: "REGION", Literal: "eu", Origin: OriginExecutorProfile},
		{Key: "REGION", Literal: "ap", Origin: OriginAgentProfile},
	})
	if err != nil {
		t.Fatalf("current fingerprint: %v", err)
	}

	if changes := DiffFingerprints(applied, current, nil); len(changes) != 0 {
		t.Fatalf("changes = %#v, want none", changes)
	}
}

func TestFingerprintMarksValueChangedSecretReferences(t *testing.T) {
	definitions := []Definition{
		{Key: "TOKEN", SecretID: "secret-a", Origin: RepositoryOrigin("web")},
		{Key: "SHARED", WorkspaceSecretSlotID: "slot-1", WorkspaceID: "ws-1", Origin: OriginAgentProfile},
		{Key: "OTHER", SecretID: "secret-b", Origin: OriginExecutorProfile},
	}
	applied, err := ComputeFingerprint(definitions)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}

	keys := applied.KeysReferencing([]string{SecretReference("secret-a"), SlotReference("ws-1", "slot-1")})
	if strings.Join(keys, ",") != "SHARED,TOKEN" {
		t.Fatalf("referencing keys = %v", keys)
	}
	changes := DiffFingerprints(applied, applied, keys)
	if len(changes) != 2 || changes[0] != (Change{Key: "SHARED", Kind: ChangeChanged}) ||
		changes[1] != (Change{Key: "TOKEN", Kind: ChangeChanged}) {
		t.Fatalf("changes = %#v", changes)
	}
}

func TestFingerprintRejectsConflictsWithLaunchError(t *testing.T) {
	_, err := ComputeFingerprint([]Definition{
		{Key: "TOKEN", SecretID: "secret-a", Origin: RepositoryOrigin("web")},
		{Key: "TOKEN", SecretID: "secret-b", Origin: RepositoryOrigin("api")},
	})
	if err == nil || !strings.Contains(err.Error(), `environment key "TOKEN" has conflicting definitions`) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "secret-a") || strings.Contains(err.Error(), "secret-b") {
		t.Fatalf("error leaks secret ids: %v", err)
	}
}

func TestFingerprintRemovedKeys(t *testing.T) {
	applied, _ := ComputeFingerprint([]Definition{
		{Key: "KEEP", Literal: "1", Origin: OriginExecutorProfile},
		{Key: "DROP", Literal: "2", Origin: OriginExecutorProfile},
	})
	current, _ := ComputeFingerprint([]Definition{{Key: "KEEP", Literal: "3", Origin: OriginExecutorProfile}})
	if removed := RemovedKeys(applied, current); strings.Join(removed, ",") != "DROP" {
		t.Fatalf("removed = %v", removed)
	}
}
