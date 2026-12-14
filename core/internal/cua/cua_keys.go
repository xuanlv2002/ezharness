package cua

import "strings"

/*
KeyNeedsForeground 判断组合键是否带修饰键（ctrl/alt/shift/win）。
后台 PostMessage 无法携带修饰键状态（记事本等应用实测 ctrl+a 后台无效），
这类组合键一律走前台 SendInput（自动切前台），避免先白跑一次后台。
*/
func KeyNeedsForeground(keys string) bool {
	for _, p := range strings.Split(keys, "+") {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "ctrl", "control", "alt", "shift", "win", "cmd":
			return true
		}
	}
	return false
}
