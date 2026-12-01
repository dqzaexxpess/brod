package core

import (
	"strings"
	"testing"
)

func TestOrderByScore(t *testing.T) {
	got := orderByScore([]string{"a", "b", "c", "d"}, map[string]float64{"b": 3, "c": 9})
	want := []string{"c", "b", "a", "d"} // с оценкой: по убыванию; без оценки: в конце в прежнем порядке
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("порядок %v, ждали %v", got, want)
		}
	}
	if in := []string{"x", "y"}; orderByScore(in, nil)[0] != "x" || in[0] != "x" {
		t.Fatal("без оценок порядок прежний, исходный срез не меняется")
	}
}

func TestGeoOwnerNote(t *testing.T) {
	if n := geoOwnerNote(geoInput{OtherVPN: true}); !strings.Contains(n, "другой VPN") {
		t.Fatalf("под чужим VPN: %s", n)
	}
	if n := geoOwnerNote(geoInput{}); !strings.Contains(n, "адреса узла") {
		t.Fatalf("обычный случай: %s", n)
	}
}
