package share

import (
	"time"
)

// WaitForCondition polls until condition returns true or the timeout
// elapses.  It fails t if the condition is not met within the timeout.
//
// This helper is shared between the e2e and eval test suites.
func WaitForCondition(t TestingT, timeout time.Duration, poll time.Duration, condition func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(poll)
	}
	if !condition() {
		t.Fatalf("condition not met within %s: %s", timeout, msg)
	}
}
