package lifecycle

import "sync"

// environmentChange is one observed change to the values behind refs.
type environmentChange struct {
	epoch uint64
	refs  []string
}

// environmentChangeLog numbers value changes and, while an environment
// capture is in flight, keeps them so the capture can mark keys whose value
// changed after its read. A capture reads values before the execution records
// them, so a change to a newly bound reference would otherwise match nothing.
type environmentChangeLog struct {
	mu       sync.Mutex
	epoch    uint64
	inFlight int
	changes  []environmentChange
}

// begin starts a capture. readAt is the epoch before the capture reads any
// value; end must be called once the capture is recorded or abandoned.
func (l *environmentChangeLog) begin() (readAt uint64, end func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.inFlight++
	var once sync.Once
	return l.epoch, func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.inFlight--
			if l.inFlight == 0 {
				l.changes = nil
			}
		})
	}
}

// record numbers a change and keeps it for in-flight captures.
func (l *environmentChangeLog) record(refs []string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.epoch++
	if l.inFlight > 0 {
		l.changes = append(l.changes, environmentChange{epoch: l.epoch, refs: append([]string(nil), refs...)})
	}
	return l.epoch
}

// since returns the changes recorded after readAt.
func (l *environmentChangeLog) since(readAt uint64) []environmentChange {
	l.mu.Lock()
	defer l.mu.Unlock()
	var changes []environmentChange
	for _, change := range l.changes {
		if change.epoch > readAt {
			changes = append(changes, change)
		}
	}
	return changes
}
