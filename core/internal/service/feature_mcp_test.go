package service

import (
	"context"
	"strings"
	"testing"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
)

/*
MCP 清单与技能清单同处理：全部已配置的 server 都列出——启用的带描述，
停用的只列名并标「已停用」（有/没有与启用/停用是两件事）。
*/
func TestMcpGuideListsAllServers(t *testing.T) {
	t.Chdir(t.TempDir())
	fsys := osfs.OS{}
	data := `{"servers":[
		{"name":"ctx7","description":"查库文档","type":"http","url":"http://x"},
		{"name":"windows-mcp","description":"操作 Windows","type":"stdio","command":"python","enabled":false}
	]}`
	if err := fsys.Write(context.Background(), "mcp.json", []byte(data)); err != nil {
		t.Fatal(err)
	}
	g := mcpGuide(fsys)
	if !strings.Contains(g, "- ctx7: 查库文档") {
		t.Fatalf("enabled server missing: %s", g)
	}
	if !strings.Contains(g, "未启用（不可调用，列名仅供识别，不要尝试）：windows-mcp") {
		t.Fatalf("disabled server should be one simple line: %s", g)
	}
	if strings.Contains(g, "windows-mcp: ") {
		t.Fatalf("disabled server should not carry description: %s", g)
	}
}

/* 技能清单同样：停用的技能逐条列名并标「已停用」。 */
func TestSkillsGuideListsDisabledInline(t *testing.T) {
	t.Chdir(t.TempDir())
	st := domain.DefaultSettings()
	st.DisabledSkills = []string{"quick-app"}
	g := skillsGuide(context.Background(), osfs.OS{}, st)
	if !strings.Contains(g, "未启用（不可用，load_skill 会拒绝，不要尝试；用户需要时会在技能页启用）：quick-app") {
		t.Fatalf("disabled skill should be one simple line: %s", g)
	}
	if strings.Contains(g, "- quick-app〔内建〕") {
		t.Fatalf("disabled skill should not appear as enabled: %s", g)
	}
}
