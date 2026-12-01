package issue

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Key uniquely identifies an open issue: the service plus the event reason
// and involved object. Repeated events with the same key append, they do
// not open a new issue.
type Key struct {
	Service           string
	Reason            string
	InvolvedKind      string
	InvolvedNamespace string
	InvolvedName      string
}

func (k Key) String() string {
	return k.Service + "|" + k.Reason + "|" + k.InvolvedKind + "/" + k.InvolvedNamespace + "/" + k.InvolvedName
}

// EventRef is a compact pointer back to a Kubernetes Event.
type EventRef struct {
	EventNamespace string
	EventName      string
	Reason         string
	Note           string
	Count          int32
	At             time.Time
}

// Change is one recorded severity move (or attempted decision).
type Change struct {
	From        Severity
	To          Severity
	Reason      string
	Probability float64
	Model       string
	At          time.Time
}

// ServiceInfo is the graph view of a service stored with the issue.
// Blast is kept for ingest and must not be passed to the decision model.
type ServiceInfo struct {
	Name            string
	Namespace       string
	QN              string
	Description     string
	Blast           float64
	Team            string
	Domain          string
	Tier            int
	TierKnown       bool
	Dependents      int
	DependentsKnown bool
	Upstream        []string
	Downstream      []string
}

// Issue is an in-memory (and x-ray-remembered) incident record.
type Issue struct {
	ID               string
	Workspace        string
	Key              Key
	StartingSeverity Severity
	Severity         Severity
	Service          ServiceInfo
	Events           []EventRef
	History          []Change
	Created          time.Time
	Updated          time.Time
}

// Store is an in-memory issue store, keyed by Key.
type Store struct {
	mu    sync.Mutex
	byKey map[Key]*Issue
	byID  map[string]*Issue
	seq   atomic.Uint64
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{
		byKey: make(map[Key]*Issue),
		byID:  make(map[string]*Issue),
	}
}

// OpenOrAppend returns the existing issue for key, appending ev, or opens a
// new one at starting severity. isNew is true only when a new issue is created.
func (s *Store) OpenOrAppend(key Key, workspace string, svc ServiceInfo, ev EventRef, starting Severity, now time.Time) (Issue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if iss, ok := s.byKey[key]; ok {
		iss.Events = append(iss.Events, ev)
		iss.Updated = now
		if svc.QN != "" {
			iss.Service = svc
		}
		return cloneIssue(iss), false
	}
	id := fmt.Sprintf("iss-%d", s.seq.Add(1))
	iss := &Issue{
		ID:               id,
		Workspace:        workspace,
		Key:              key,
		StartingSeverity: starting,
		Severity:         starting,
		Service:          svc,
		Events:           []EventRef{ev},
		Created:          now,
		Updated:          now,
	}
	s.byKey[key] = iss
	s.byID[id] = iss
	return cloneIssue(iss), true
}

// Get returns a copy of the issue with id, or false if it is unknown.
func (s *Store) Get(id string) (Issue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byID[id]
	if !ok {
		return Issue{}, false
	}
	return cloneIssue(iss), true
}

// RecordChange applies a severity change and appends a history entry.
func (s *Store) RecordChange(id string, to Severity, reason, model string, probability float64, now time.Time) (Issue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byID[id]
	if !ok {
		return Issue{}, false
	}
	ch := Change{From: iss.Severity, To: to, Reason: reason, Probability: probability, Model: model, At: now}
	iss.History = append(iss.History, ch)
	iss.Severity = to
	iss.Updated = now
	return cloneIssue(iss), true
}

// RecentForService returns copies of issues for a service, newest first, up to limit.
// Severity fields are included on the Issue value; callers that build a
// decision prompt must not forward them.
func (s *Store) RecentForService(service string, limit int) []Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Issue
	for _, iss := range s.byKey {
		if iss.Key.Service == service {
			out = append(out, cloneIssue(iss))
		}
	}
	// newest first
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Updated.After(out[i].Updated) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func cloneIssue(iss *Issue) Issue {
	c := *iss
	if iss.Events != nil {
		c.Events = append([]EventRef(nil), iss.Events...)
	}
	if iss.History != nil {
		c.History = append([]Change(nil), iss.History...)
	}
	c.Service.Upstream = append([]string(nil), iss.Service.Upstream...)
	c.Service.Downstream = append([]string(nil), iss.Service.Downstream...)
	return c
}
