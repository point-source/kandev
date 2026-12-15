package lifecycle

import (
	"slices"
	"sync"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
)

// appliedEnvironment is the configured-source fingerprint of the environment
// the current agent process received, plus secret values known to have
// changed since. references lists, per key, further sources whose change
// alters the key's value: a slot and the secret it pointed at. It holds secret
// identities and stays in memory only.
type appliedEnvironment struct {
	mu           sync.Mutex
	known        bool
	fingerprint  runtimeenv.Fingerprint
	references   map[string][]string
	valueChanged map[string]struct{}
	// pendingUnset names keys the next agent configure removes from the
	// agentctl instance's accumulated environment.
	pendingUnset []string
}

func (e *AgentExecution) setAppliedEnvironment(fingerprint runtimeenv.Fingerprint, references map[string][]string) {
	if e == nil {
		return
	}
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	e.applied.known = true
	e.applied.fingerprint = fingerprint
	e.applied.references = references
	e.applied.valueChanged = nil
}

func (e *AgentExecution) clearAppliedEnvironment() {
	if e == nil {
		return
	}
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	e.applied.known = false
	e.applied.fingerprint = nil
	e.applied.references = nil
	e.applied.valueChanged = nil
}

// appliedEnvironmentSnapshot returns a copy of the fingerprint and the sorted
// keys whose secret value changed. known is false when no fingerprint exists.
func (e *AgentExecution) appliedEnvironmentSnapshot() (runtimeenv.Fingerprint, []string, bool) {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	if !e.applied.known {
		return nil, nil, false
	}
	fingerprint := make(runtimeenv.Fingerprint, len(e.applied.fingerprint))
	for key, identity := range e.applied.fingerprint {
		fingerprint[key] = identity
	}
	changed := make([]string, 0, len(e.applied.valueChanged))
	for key := range e.applied.valueChanged {
		changed = append(changed, key)
	}
	return fingerprint, changed, true
}

func (e *AgentExecution) markAppliedReferencesChanged(refs []string) bool {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	if !e.applied.known {
		return false
	}
	keys := e.applied.fingerprint.KeysReferencing(refs)
	for key, keyRefs := range e.applied.references {
		if referencesAny(keyRefs, refs) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return false
	}
	if e.applied.valueChanged == nil {
		e.applied.valueChanged = make(map[string]struct{}, len(keys))
	}
	for _, key := range keys {
		e.applied.valueChanged[key] = struct{}{}
	}
	return true
}

func referencesAny(have, wanted []string) bool {
	for _, ref := range have {
		if slices.Contains(wanted, ref) {
			return true
		}
	}
	return false
}

// replaceRuntimeEnvironmentForReload swaps the runtime snapshot and records
// the keys the next configure must remove from the agentctl instance.
func (e *AgentExecution) replaceRuntimeEnvironmentForReload(env map[string]string, unset []string) {
	e.setRuntimeEnvironment(env)
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	e.applied.pendingUnset = append([]string(nil), unset...)
}

// pendingUnsetEnvironment returns the pending removals that configureEnv does
// not set again.
func (e *AgentExecution) pendingUnsetEnvironment(configureEnv map[string]string) []string {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	var keys []string
	for _, key := range e.applied.pendingUnset {
		if _, set := configureEnv[key]; !set {
			keys = append(keys, key)
		}
	}
	return keys
}

func (e *AgentExecution) clearPendingUnsetEnvironment() {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	e.applied.pendingUnset = nil
}
