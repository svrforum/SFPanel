package notify

import (
	"encoding/json"
	"testing"
	"time"
)

func TestItemID(t *testing.T) {
	since := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	id := ItemID(KindContainerFailed, "web", since)
	if id != ItemID(KindContainerFailed, "web", since.In(time.FixedZone("KST", 9*3600))) {
		t.Error("one moment in two zones is two items")
	}
	for name, other := range map[string]string{
		"kind":                 ItemID(KindContainerUnhealthy, "web", since),
		"subject":              ItemID(KindContainerFailed, "web2", since),
		"since":                ItemID(KindContainerFailed, "web", since.Add(time.Second)),
		"where one word stops": ItemID(KindContainerFailed+"w", "eb", since),
	} {
		if other == id {
			t.Errorf("another %s has the same id", name)
		}
	}
}

func TestNewReport_HasNoNullList(t *testing.T) {
	b, err := json.Marshal(NewReport(time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"now":"2026-12-24T13:00:00Z","problems":[],"suggestions":[],"dismissed":[],"sessions":[],"working":0,"guessing":0,"muted":[],"unread":[]}`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}
