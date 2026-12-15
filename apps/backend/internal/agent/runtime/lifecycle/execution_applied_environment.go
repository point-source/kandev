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
// identities and stays in memory only. valueChanged maps each key to the
// environmentChangeLog epoch that marked it.
type appliedEnvironment struct {
	mu           sync.Mutex
	known        bool
	fingerprint  runtimeenv.Fingerprint
	references   map[string][]string
	valueChanged map[string]uint64
	// pendingUnset names keys the next agent configure removes from the
	// agentctl instance's accumulated environment.
	pendingUnset []string
	// preferredShell holds the preferred-shell values the launch applied, nil
	// when the launch applied none. A reload applies the same values.
	preferredShell map[string]string
	// removed lists the keys reloads removed and have not set again. Shells
	// started outside agentctl strip them from the environment they inherit.
	removed []string
}

// recordRemovedEnvironment adds the keys a reload removed and drops keys the
// reloaded environment sets again.
func (e *AgentExecution) recordRemovedEnvironment(unset []string, env map[string]string) {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	next := make([]string, 0, len(e.applied.removed)+len(unset))
	for _, key := range append(slices.Clone(e.applied.removed), unset...) {
		if _, set := env[key]; !set && !slices.Contains(next, key) {
			next = append(next, key)
		}
	}
	e.applied.removed = next
}

// RemovedEnvironmentKeys returns the keys environment reloads removed from the
// session, which a shell must not inherit from its host process.
func (e *AgentExecution) RemovedEnvironmentKeys() []string {
	if e == nil {
		return nil
	}
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	return slices.Clone(e.applied.removed)
}

func (e *AgentExecution) setPreferredShellEnvironment(env map[string]string) {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	e.applied.preferredShell = cloneStringMap(env)
}

// preferredShellEnvironment returns the preferred-shell values the launch
// applied, or nil when it applied none.
func (e *AgentExecution) preferredShellEnvironment() map[string]string {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	return cloneStringMap(e.applied.preferredShell)
}

// setAppliedEnvironment records the environment an agent process received.
// readAt is the change epoch taken before its values were read: changes marked
// later, and later changes to references the new record uses, may not be in
// the process, so they stay recorded.
func (e *AgentExecution) setAppliedEnvironment(fingerprint runtimeenv.Fingerprint, references map[string][]string, readAt uint64, later []environmentChange) {
	if e == nil {
		return
	}
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	e.applied.known = true
	e.applied.fingerprint = fingerprint
	e.applied.references = references
	for key, epoch := range e.applied.valueChanged {
		if epoch <= readAt {
			delete(e.applied.valueChanged, key)
		}
	}
	for _, change := range later {
		e.applied.markKeysLocked(change.refs, change.epoch)
	}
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

// markAppliedReferencesChanged marks the applied keys that use refs as
// changed at epoch and reports whether any matched.
func (e *AgentExecution) markAppliedReferencesChanged(refs []string, epoch uint64) bool {
	e.applied.mu.Lock()
	defer e.applied.mu.Unlock()
	if !e.applied.known {
		return false
	}
	return e.applied.markKeysLocked(refs, epoch)
}

func (a *appliedEnvironment) markKeysLocked(refs []string, epoch uint64) bool {
	keys := a.fingerprint.KeysReferencing(refs)
	for key, keyRefs := range a.references {
		if referencesAny(keyRefs, refs) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return false
	}
	if a.valueChanged == nil {
		a.valueChanged = make(map[string]uint64, len(keys))
	}
	for _, key := range keys {
		a.valueChanged[key] = epoch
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
