package ui

import (
	"context"
	"errors"
	"testing"
)

type kvSettings map[string]string

func (k kvSettings) Get(_ context.Context, key string) (string, error) {
	v, ok := k[key]
	if !ok {
		return "", errors.New("unset")
	}
	return v, nil
}

func TestFloorNeverGoesBelowFive(t *testing.T) {
	for v, want := range map[string]int{"": 5, "x": 5, "2": 5, "0": 5, "3": 5, "4": 5, "5": 5, "8": 8} {
		s := kvSettings{}
		if v != "" {
			s[KeyMinGroupSize] = v
		}
		if got := floor(context.Background(), s); got != want {
			t.Errorf("min_group_size=%q: floor %d, want %d", v, got, want)
		}
	}
}

// An imported demo database holds real people's sessions, so a floor of 1 stored there by an
// older import reads as five, like everywhere else.
func TestDemoDatabaseFloorNeverGoesBelowFive(t *testing.T) {
	for _, s := range []kvSettings{
		{KeyDemoDB: "true", KeyMinGroupSize: "1"},
		{KeyDemoDB: "true", KeyDemoScenario: "acme", KeyMinGroupSize: "3"},
		{KeyMinGroupSize: "1"},
	} {
		if got := floor(context.Background(), s); got != 5 {
			t.Errorf("%v: floor %d, want 5", s, got)
		}
	}
}
