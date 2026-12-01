package schedule

import "testing"

func TestStopIsIdempotent(t *testing.T) {
	r := New(22, 0, true)
	r.Start(func() {})
	r.Stop()
	r.Stop()
}

func TestUpdateAfterStopDoesNotPanic(t *testing.T) {
	r := New(22, 0, false)
	r.Start(func() {})
	r.Stop()
	r.Update(21, 30, true)
	r.Stop()
}
