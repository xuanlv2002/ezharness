/*
Package capability 定义 ezharness 的可开关能力：关闭某能力 = 解除它与
agent 的结合（工具、内建技能、指南、hook），页面与人工操作不受影响。
定义是代码里的常量，用户只存"关掉了哪些"（settings.json 的
disabledCapabilities），默认全部开启；Locked 的能力（技能、MCP、OpenAPI）
暂时不允许关闭，只作为能力清单的一部分展示。
*/
package capability

import "slices"

/* 能力标识（设置、基线、前端菜单共用）。 */
const (
	Apps      = "apps"      // 快应用
	Callbacks = "callbacks" // 定时回调
	Media     = "media"     // 多媒体生成
	Memory    = "memory"    // 长期记忆
	Cua       = "cua"       // 电脑操作（compute use）
	Term      = "term"      // 共享终端
	Browser   = "browser"   // 共享浏览器
	Skills    = "skills"    // 技能库（核心能力，暂不允许关闭）
	Mcp       = "mcp"       // MCP（核心能力，暂不允许关闭）
	OpenAPI   = "openapi"   // OpenAPI（核心能力，暂不允许关闭）
)

/* Def 是一个能力的定义：名称、说明与关闭时会一并移除的 agent 侧内容。 */
type Def struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Desc    string   `json:"desc"`
	Locked  bool     `json:"locked,omitempty"`  // 不可关闭（暂列为基础能力）
	Tools   []string `json:"tools,omitempty"`   // 移除的工具名
	Skills  []string `json:"skills,omitempty"`  // 关闭的内建技能目录名
	Prompts []string `json:"prompts,omitempty"` // 关闭时停用的能力指南（<tool-guide>，含用法与清单）
}

/* Defs 返回全部能力定义（顺序即前端展示顺序；可关闭的在前面，基础能力在后）。 */
func Defs() []Def {
	return []Def{
		{ID: Apps, Name: "快应用", Desc: "agent 用 save_app 构建、load_app 调用快应用；关闭后仍可打开已装好的应用。",
			Tools: []string{"save_app", "load_app"}, Skills: []string{"quick-app"}, Prompts: []string{"guide-apps"}},
		{ID: Callbacks, Name: "定时回调", Desc: "agent 用 callback 工具管理定时任务；关闭后调度器与回调页照常运行，已有任务继续触发。",
			Tools: []string{"callback"}, Skills: []string{"callback"}, Prompts: []string{"guide-callback"}},
		{ID: Media, Name: "多媒体", Desc: "agent 用 media 工具生成图片/语音/视频；关闭后多媒体页与 OpenAPI 仍可手动生成。",
			Tools: []string{"media"}, Skills: []string{"media"}, Prompts: []string{"guide-media"}},
		{ID: Memory, Name: "长期记忆", Desc: "agent 用 memory 工具读写 user/soul/项目记忆；关闭后工具、技能与记忆指南移除，长期记忆页仍可查看编辑。",
			Tools: []string{"memory"}, Skills: []string{"memory"}, Prompts: []string{"guide-memory"}},
		{ID: Cua, Name: "电脑操作", Desc: "agent 用 computer 工具操控桌面应用；关闭后在「电脑操作」页的权限配置保留。",
			Tools: []string{"computer"}, Skills: []string{"computer-use"}, Prompts: []string{"guide-cua"}},
		{ID: Term, Name: "共享终端", Desc: "agent 用 term_tab / term_action 操作看板里的共享终端；关闭后工作区抽屉的终端仍可手动使用。",
			Tools: []string{"term_tab", "term_action"}, Skills: []string{"term"}, Prompts: []string{"guide-term"}},
		{ID: Browser, Name: "共享浏览器", Desc: "agent 用 browser_tab / browser_action 操控共享浏览器标签；关闭后工作区抽屉的浏览器仍可手动使用。",
			Tools: []string{"browser_tab", "browser_action"}, Skills: []string{"browser"}, Prompts: []string{"guide-browser"}},
		{ID: Skills, Name: "技能", Desc: "技能库与 load_skill（内建技能在技能页可单独启停）。基础能力，暂不允许关闭。",
			Locked: true, Tools: []string{"load_skill"}, Prompts: []string{"guide-skills"}},
		{ID: Mcp, Name: "MCP", Desc: "外部 MCP 服务（mcp_router）。基础能力，暂不允许关闭。",
			Locked: true, Tools: []string{"mcp_router"}, Prompts: []string{"guide-mcp"}},
		{ID: OpenAPI, Name: "OpenAPI", Desc: "agent 用 create_openapi_token 生成令牌，脚本/快应用调本机 /api/open/*。基础能力，暂不允许关闭。",
			Locked: true, Tools: []string{"create_openapi_token"}, Prompts: []string{"guide-openapi"}},
	}
}

/* Find 按 id 取能力定义（未知返回 nil）。 */
func Find(id string) *Def {
	for _, d := range Defs() {
		if d.ID == id {
			return &d
		}
	}
	return nil
}

/* IsEnabled 判断能力是否开启（Locked 恒开；disabled 为已关闭的能力 id 列表）。 */
func IsEnabled(disabled []string, id string) bool {
	if d := Find(id); d != nil && d.Locked {
		return true
	}
	return !slices.Contains(disabled, id)
}

/* EnabledIDs 返回开启的能力 id（顺序同 Defs）。 */
func EnabledIDs(disabled []string) []string {
	var out []string
	for _, d := range Defs() {
		if IsEnabled(disabled, d.ID) {
			out = append(out, d.ID)
		}
	}
	return out
}

/* DisabledSkillIDs 返回因能力关闭而失效的内建技能目录名。 */
func DisabledSkillIDs(disabled []string) []string {
	var out []string
	for _, d := range Defs() {
		if !IsEnabled(disabled, d.ID) {
			out = append(out, d.Skills...)
		}
	}
	return out
}

/* SkillCapability 返回内建技能所属的能力 id（无归属返回空 = 核心技能）。 */
func SkillCapability(dir string) string {
	for _, d := range Defs() {
		if slices.Contains(d.Skills, dir) {
			return d.ID
		}
	}
	return ""
}
