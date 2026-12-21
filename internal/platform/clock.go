package platform

import "time"

// Clock is the real wall clock (port.Clock). Tests replace it to make time stand still; nothing
// outside internal/platform may call time.Now (ARCH.md).
type Clock struct{}

// Now returns the current wall time.
func (Clock) Now() time.Time { return time.Now() }
