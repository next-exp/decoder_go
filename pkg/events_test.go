package decoder

import "testing"

func TestTriggerCodeFromReadout(t *testing.T) {
	for _, code := range []uint16{0, 1, 3, 9} {
		for _, order := range [][]uint16{{0, 1, 2}, {2, 0, 1}, {3, 2}} {
			var e EventType
			for _, fec := range order {
				if fec == 2 {
					e.recordTriggerCode(fec, 7)
				} else {
					e.recordTriggerCode(fec, code)
				}
			}
			if e.Error || e.TriggerType != code {
				t.Fatalf("order %v: got %d error=%v, want %d", order, e.TriggerType, e.Error, code)
			}
		}
	}
	var e EventType
	e.recordTriggerCode(2, 3)
	if e.Error || e.TriggerType != 3 {
		t.Fatal("lost TRG-only code")
	}
	e.recordTriggerCode(0, 1)
	e.recordTriggerCode(1, 9)
	if !e.Error {
		t.Fatal("conflicting readout codes accepted")
	}
}
