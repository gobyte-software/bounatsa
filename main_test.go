package main

import "testing"

func TestGuessDark(t *testing.T) {
	for in, want := range map[string]bool{
		"":             true,
		"15;0":         true,
		"0;15":         false,
		"0;default":    true,
		"12;7":         false,
		"15;default;0": true,
	} {
		if got := guessDark(in); got != want {
			t.Errorf("guessDark(%q) = %v, want %v", in, got, want)
		}
	}
}
