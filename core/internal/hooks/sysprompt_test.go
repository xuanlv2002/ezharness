package hooks

import (
	"strings"
	"testing"
)

/*
冻结的 guide 附录：SetGuides 后 Prompt 含附录，且多次调用不变；
base/summary 变更（compact）时附录仍保留。追加式上下文要求同 session 的
system 不随资源开关重算。
*/
func TestSysPromptGuidesFrozen(t *testing.T) {
	s := NewSysPrompt("base", "")
	s.SetIdentityFn(func() string { return "<session>\nid\n</session>" })
	s.SetGuides("<tool-guide>\nA\n</tool-guide>")
	p1 := s.Prompt()
	if !strings.Contains(p1, "<tool-guide>\nA\n</tool-guide>") {
		t.Fatalf("guides missing: %q", p1)
	}
	if s.Prompt() != p1 {
		t.Fatal("Prompt must be stable across calls")
	}
	if s.Guides() != "<tool-guide>\nA\n</tool-guide>" {
		t.Fatalf("Guides() = %q", s.Guides())
	}
	// compact 热更 base/summary：附录不丢
	s.Set("base2", "<compact-summary>\nsum\n</compact-summary>")
	p2 := s.Prompt()
	if !strings.Contains(p2, "base2") || !strings.Contains(p2, "sum") || !strings.Contains(p2, "<tool-guide>") {
		t.Fatalf("after Set: %q", p2)
	}
}
