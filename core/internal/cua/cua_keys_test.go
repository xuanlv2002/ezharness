package cua

import "testing"

func TestKeyNeedsForeground(t *testing.T) {
	cases := map[string]bool{
		"ctrl+a":       true,
		"Ctrl+Shift+S": true,
		"alt+f4":       true,
		"win+d":        true,
		"enter":        false,
		"tab":          false,
		"a":            false,
		"ctrl":         true,
	}
	for k, want := range cases {
		if got := KeyNeedsForeground(k); got != want {
			t.Errorf("KeyNeedsForeground(%q)=%v want %v", k, got, want)
		}
	}
}
