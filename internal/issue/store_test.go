package issue

import (
	"testing"
	"time"
)

func TestOpenOrAppendDedup(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	key := Key{Service: "api", Reason: "Failed", InvolvedKind: "Pod", InvolvedNamespace: "ns", InvolvedName: "api-x"}
	svc := ServiceInfo{Name: "api", Blast: 0.4}
	ev1 := EventRef{EventName: "e1", Reason: "Failed", Note: "pull", At: now}
	iss, isNew := s.OpenOrAppend(key, "ws", svc, ev1, Warning, now)
	if !isNew || iss.ID == "" || iss.Severity != Warning || iss.StartingSeverity != Warning {
		t.Fatalf("first open: %+v isNew=%v", iss, isNew)
	}
	id := iss.ID
	ev2 := EventRef{EventName: "e2", Reason: "Failed", Note: "pull", At: now.Add(time.Minute)}
	iss2, isNew2 := s.OpenOrAppend(key, "ws", svc, ev2, Critical, now.Add(time.Minute))
	if isNew2 {
		t.Fatal("expected append, not a new issue")
	}
	if iss2.ID != id {
		t.Fatalf("id changed: %s vs %s", iss2.ID, id)
	}
	if iss2.StartingSeverity != Warning || iss2.Severity != Warning {
		t.Fatalf("starting severity must be sticky: %+v", iss2)
	}
	if len(iss2.Events) != 2 {
		t.Fatalf("events = %d, want 2", len(iss2.Events))
	}
}

func TestRecordChange(t *testing.T) {
	s := NewStore()
	now := time.Unix(0, 0).UTC()
	key := Key{Service: "api", Reason: "Failed"}
	iss, _ := s.OpenOrAppend(key, "ws", ServiceInfo{Name: "api"}, EventRef{Note: "x"}, Warning, now)
	got, ok := s.RecordChange(iss.ID, Critical, "user impact", "gemini-decision-1", 0.8, now.Add(time.Second))
	if !ok {
		t.Fatal("missing issue")
	}
	if got.Severity != Critical || len(got.History) != 1 {
		t.Fatalf("change: %+v", got)
	}
	if got.History[0].From != Warning || got.History[0].To != Critical {
		t.Fatalf("history: %+v", got.History[0])
	}
}
