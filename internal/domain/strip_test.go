package domain

import "testing"

func kinds(s string) []Kind {
	out := make([]Kind, len(s))
	for i := range s {
		out[i] = Kind(s[i])
	}
	return out
}

func str(ks []Kind) string {
	b := make([]byte, len(ks))
	for i, k := range ks {
		b[i] = byte(k)
	}
	return string(b)
}

func TestDownsampleKeepsShortSessionsAsIs(t *testing.T) {
	if got := str(Downsample(kinds("uatex"), 10)); got != "uatex" {
		t.Fatalf("got %q", got)
	}
}

func TestDownsampleOneErrorInALongStretchDoesNotTurnItRed(t *testing.T) {
	// 10 turns per tick, one error each: 10% is below ErrorShare.
	in := kinds("ttttttttxt" + "ttttttttxt")
	if got := str(Downsample(in, 2)); got != "tt" {
		t.Fatalf("got %q, want tt", got)
	}
}

func TestDownsampleMostlyFailingStretchIsRed(t *testing.T) {
	in := kinds("txtxtxtttt" + "aaaaaaaaaa")
	if got := str(Downsample(in, 2)); got != "xa" {
		t.Fatalf("got %q, want xa", got)
	}
}

func TestDownsampleTiesPreferEditsThenPrompts(t *testing.T) {
	if got := str(Downsample(kinds("etet"+"uaua"), 2)); got != "eu" {
		t.Fatalf("got %q, want eu", got)
	}
}

func TestProjectsGroupsAndSortsBySize(t *testing.T) {
	ps := Projects([]Session{{Project: "a", SizeBytes: 1}, {Project: "b", SizeBytes: 5}, {Project: "a", SizeBytes: 2}})
	if len(ps) != 2 || ps[0].Name != "b" || ps[1].Sessions != 2 || ps[1].SizeBytes != 3 {
		t.Fatalf("got %+v", ps)
	}
}
