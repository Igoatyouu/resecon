package main

import (
	"testing"

	"github.com/Igoatyouu/resecon/internal/engine"
)

func TestMovedStatus(t *testing.T) {
	st := []engine.Status{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}}
	names := func(s []engine.Status) (o string) {
		for _, x := range s {
			o += x.Name
		}
		return
	}
	for _, c := range []struct {
		from, to int
		want     string
	}{
		{0, 0, "abcd"}, {0, 3, "bcda"}, {3, 0, "dabc"}, {1, 2, "acbd"}, {2, 1, "acbd"}, {0, 9, "bcda"}, {9, 0, "abcd"},
	} {
		if got := names(movedStatus(st, c.from, c.to)); got != c.want {
			t.Errorf("move %d->%d = %s, want %s", c.from, c.to, got, c.want)
		}
	}
	if names(st) != "abcd" {
		t.Errorf("input modified: %s", names(st))
	}
}
