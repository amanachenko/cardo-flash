package ui

import (
	"fmt"
	"math"
)

// Week-over-week changes are shown only when the earlier week carries enough volume. With a
// handful of sessions a percentage is noise (+6299% on one session), and the product's own rule
// is that a missing signal reads "—", never a made-up number.
const (
	minPrevSessions  = 3  // sessions, spend, loops
	minPrevToolCalls = 30 // failed calls / 100
	minPrevCommits   = 3  // commits, cost per commit
	minPrevPRs       = 2  // PRs
	steadyPct        = 10 // within ±10% a change reads as "steady", not good or bad
	steadyPoints     = 0.5
)

type changeState int

const (
	changeNone changeState = iota // nothing to compare with: "—"
	changeNew                     // nothing last week, something now: "new"
	changeOK
)

// change is one comparison of this week with the previous one.
type change struct {
	state changeState
	ratio float64 // cur / prev
}

// compare compares cur with prev. prevOK says whether the previous week had enough volume for a
// comparison to mean anything; without it the change is "—".
func compare(cur, prev float64, prevOK bool) change {
	switch {
	case prev == 0 && cur > 0:
		return change{state: changeNew}
	case prev == 0 || !prevOK:
		return change{state: changeNone}
	}
	return change{state: changeOK, ratio: cur / prev}
}

func (c change) ok() bool     { return c.state == changeOK }
func (c change) pct() float64 { return (c.ratio - 1) * 100 }

// text renders the change: "+12.3%", "×14" past tenfold, "new", or "—".
func (c change) text() string {
	switch c.state {
	case changeNew:
		return "new"
	case changeNone:
		return "—"
	}
	if c.ratio >= 10 {
		return fmt.Sprintf("×%.0f", c.ratio)
	}
	return fmt.Sprintf("%+.1f%%", c.pct())
}

// tone says whether the change is good or bad; inverse means lower is better. Small moves are
// neither.
func (c change) tone(inverse bool) (good, bad bool) {
	if !c.ok() || math.Abs(c.pct()) < steadyPct {
		return false, false
	}
	up := c.pct() > 0
	if inverse {
		return !up, up
	}
	return up, !up
}
