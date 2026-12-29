package check

import (
	"testing"
	"time"
)

// AlwaysUseRelated turns on related tests for a suite that is already quick.
func AlwaysUseRelated(t *testing.T) {
	before := slow
	slow = time.Nanosecond
	t.Cleanup(func() { slow = before })
}

// GiveUpQuickly shortens the time a pull may take.
func GiveUpQuickly(t *testing.T) {
	before := grace
	grace = 300 * time.Millisecond
	t.Cleanup(func() { grace = before })
}

// CopiesFor lets a test ask how many copies a machine gets.
var CopiesFor = copiesFor
