package main

import (
	"slices"
	"testing"
)

func TestCommittedBaselineIsCurrent(t *testing.T) {
	if err := run("..", true); err != nil {
		t.Fatal(err)
	}
}

func TestRank(t *testing.T) {
	chunks := []chunk{
		{docID: "z", counts: map[string]int{"prom": 1}, length: 1},
		{docID: "a", counts: map[string]int{"prom": 1}, length: 1},
		{docID: "long", counts: map[string]int{"prom": 1, "kurs": 9}, length: 10},
		{docID: "other", counts: map[string]int{"kurs": 1}, length: 1},
	}
	got := rank(chunks, "PROM?")
	if want := []string{"a", "z", "long"}; !slices.Equal(got, want) {
		t.Errorf("rank = %v, want %v", got, want)
	}
}

func TestTerms(t *testing.T) {
	// The first word has a decomposed o with an acute accent.
	got := terms("Po\u0301ł-noc KF-12_x")
	if want := []string{"pół", "noc", "kf", "12", "x"}; !slices.Equal(got, want) {
		t.Errorf("terms = %q, want %q", got, want)
	}
}
