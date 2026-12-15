package environment

import "sort"

// Fingerprint identifies the configured source of each environment key without
// holding plaintext secret values. It is kept in backend memory only: entries
// can contain secret identities, which must never reach events or clients.
type Fingerprint map[string]string

// ChangeKind classifies how one configured key differs between fingerprints.
type ChangeKind string

const (
	ChangeAdded   ChangeKind = "added"
	ChangeRemoved ChangeKind = "removed"
	ChangeChanged ChangeKind = "changed"
)

// Change names one environment key whose configured source differs.
type Change struct {
	Key  string     `json:"key"`
	Kind ChangeKind `json:"kind"`
}

// SecretReference is the fingerprint identity of a direct secret binding.
func SecretReference(secretID string) string {
	return definitionIdentity(Definition{SecretID: secretID})
}

// SlotReference is the fingerprint identity of a workspace secret slot.
func SlotReference(workspaceID, slotID string) string {
	return definitionIdentity(Definition{WorkspaceID: workspaceID, WorkspaceSecretSlotID: slotID})
}

// ComputeFingerprint applies launch selection to configured definitions and
// records the winning source identity of each ordinary key. Indexed Git
// configuration keys are composed by Kandev and are not configured bindings.
func ComputeFingerprint(definitions []Definition) (Fingerprint, error) {
	ordinary, _ := splitIndexedDefinitions(definitions)
	selected, _, err := selectDefinitions(ordinary)
	if err != nil {
		return nil, err
	}
	fingerprint := make(Fingerprint, len(selected))
	for key, definition := range selected {
		fingerprint[key] = definitionIdentity(definition)
	}
	return fingerprint, nil
}

// KeysReferencing returns the sorted keys whose source is one of refs.
func (f Fingerprint) KeysReferencing(refs []string) []string {
	wanted := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		wanted[ref] = struct{}{}
	}
	keys := make([]string, 0)
	for key, identity := range f {
		if _, ok := wanted[identity]; ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// DiffFingerprints compares applied and current sources by key. valueChanged
// names applied keys whose source identity is unchanged but whose secret value
// changed after the fingerprint was taken.
func DiffFingerprints(applied, current Fingerprint, valueChanged []string) []Change {
	changedValues := make(map[string]struct{}, len(valueChanged))
	for _, key := range valueChanged {
		changedValues[key] = struct{}{}
	}
	changes := make([]Change, 0)
	for key, identity := range applied {
		currentIdentity, ok := current[key]
		switch {
		case !ok:
			changes = append(changes, Change{Key: key, Kind: ChangeRemoved})
		case currentIdentity != identity:
			changes = append(changes, Change{Key: key, Kind: ChangeChanged})
		default:
			if _, changed := changedValues[key]; changed {
				changes = append(changes, Change{Key: key, Kind: ChangeChanged})
			}
		}
	}
	for key := range current {
		if _, ok := applied[key]; !ok {
			changes = append(changes, Change{Key: key, Kind: ChangeAdded})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Key < changes[j].Key })
	return changes
}

// RemovedKeys returns the sorted keys present in applied but not in current.
func RemovedKeys(applied, current Fingerprint) []string {
	removed := make([]string, 0)
	for key := range applied {
		if _, ok := current[key]; !ok {
			removed = append(removed, key)
		}
	}
	sort.Strings(removed)
	return removed
}
