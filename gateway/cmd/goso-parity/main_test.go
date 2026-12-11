// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package main

import "testing"

func TestWindowInterval(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"24h", "24 hours"},
		{"1d", "24 hours"},
		{"7d", "168 hours"},
		{"168h", "168 hours"},
	} {
		got, err := windowInterval(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("%s -> %q, %v (want %q)", tc.in, got, err, tc.want)
		}
	}
	if _, err := windowInterval("30d"); err == nil {
		t.Fatal("expected unsupported window error")
	}
}
