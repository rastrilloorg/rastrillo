package outbox

import (
	"fmt"
	"testing"
)

// The names pile up for as long as the process lives, and a statement
// takes only so many values.
func TestManyUnknownKindsDoNotStopTheDrain(t *testing.T) {
	box, database, _ := newBox(t)
	box.mu.Lock()
	for number := range 70_000 {
		box.reported[fmt.Sprint("old-", number)] = true
	}
	box.mu.Unlock()
	rec := &recorder{}
	add(t, box, Register(box, receiptKind(rec.send)), "o7", order{7})
	drain(t, box)
	if state := rowOf(t, database, "o7").State; state != "sent" {
		t.Errorf("o7 is %s", state)
	}
}
