package main

import "testing"

func TestWarpHeaderMode(t *testing.T) {
	if got := warpHeaderMode("none", "jc=4,jmin=40"); got != "свой профиль AWG" {
		t.Fatalf("%q", got)
	}
	if got := warpHeaderMode("quic", ""); got != "mask=quic" {
		t.Fatalf("%q", got)
	}
}
