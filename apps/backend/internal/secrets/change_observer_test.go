package secrets

import (
	"context"
	"net/http"
	"testing"
)

func TestHandlerNotifiesSecretChangesAfterSuccessfulUpdateAndDelete(t *testing.T) {
	svc := newSecretsHandlerService(t, nil, nil, nil)
	var changed []string
	svc.SetChangeObserver(func(_ context.Context, id string) { changed = append(changed, id) })
	router := newSecretsHTTPRouter(t, svc)
	id := seedGlobalViaService(t, svc, "NPM", "old")

	if rec := doTransferHTTP(t, router, http.MethodPut, "/api/v1/secrets/missing", `{"value":"x"}`); rec.Code < 400 {
		t.Fatalf("missing update status = %d", rec.Code)
	}
	if len(changed) != 0 {
		t.Fatalf("failed update notified %v", changed)
	}
	if rec := doTransferHTTP(t, router, http.MethodPut, "/api/v1/secrets/"+id, `{"value":"new"}`); rec.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doTransferHTTP(t, router, http.MethodDelete, "/api/v1/secrets/"+id+"?force=true", ""); rec.Code >= 300 {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(changed) != 2 || changed[0] != id || changed[1] != id {
		t.Fatalf("changed = %v, want update and delete of %s", changed, id)
	}
}

// Renaming a secret does not change what a running agent received, so it
// must not mark sessions stale.
func TestHandlerDoesNotNotifyForANameOnlyUpdate(t *testing.T) {
	svc := newSecretsHandlerService(t, nil, nil, nil)
	var changed []string
	svc.SetChangeObserver(func(_ context.Context, id string) { changed = append(changed, id) })
	router := newSecretsHTTPRouter(t, svc)
	id := seedGlobalViaService(t, svc, "NPM", "old")

	if rec := doTransferHTTP(t, router, http.MethodPut, "/api/v1/secrets/"+id, `{"name":"NPM publish"}`); rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(changed) != 0 {
		t.Fatalf("rename notified %v", changed)
	}
}
