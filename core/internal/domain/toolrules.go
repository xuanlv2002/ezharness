/* 工具审批策略的结构、默认值与覆盖项合并（加载与落盘在 service 层）。 */
package domain

import (
	"encoding/json"
	"slices"
	"strings"
)

/* Level 是审批策略档位。 */
type Level string

const (
	LevelAsk   Level = "ask"   // 每次审批
	LevelBlack Level = "black" // 黑名单审批：名单外放行
	LevelWhite Level = "white" // 白名单免审：名单内放行
	LevelAuto  Level = "auto"  // 全部免审
)

/*
ToolRule 是一条审批策略。Key 是工具名，或"工具名:action"（合并式工具
term_action / browser_action 逐 action 配档，如 term_action:send、
browser_action:eval）。List 匹配语义随档位与名单类型：
白名单=前缀命中即免审（命令词/路径/server 前缀），黑名单=包含命中才拦审。
*/
type ToolRule struct {
	Key   string   `json:"key"`
	Level Level    `json:"level"`
	List  []string `json:"list"`
}

/* 内置默认白名单：终端命令（terminal 与 term_action:send 共用）。 */
var defaultCommandWhite = []string{
	"ls", "cat", "head", "tail", "pwd", // POSIX 只读
	"dir", "type", "cd", "ver", // cmd 只读（Windows 原生 shell）
	"git status", "git diff", "git log", "go test",
}

/* 内置默认白名单：电脑操作允许的应用（exe 名，无害的演示应用）。 */
var defaultCuaWhite = []string{"notepad.exe", "mspaint.exe"}

/*
	DefaultToolRules 内置默认。

只有终端的可执行动作（terminal、term_action:send）与 mcp 有黑白名单；
write_file/edit_file 有路径白名单；其余工具两档（审批/免审）。
*/
func DefaultToolRules() []ToolRule {
	return []ToolRule{
		{Key: "read_file", Level: LevelAuto},
		{Key: "grep", Level: LevelAuto}, // 只读内容搜索
		{Key: "write_file", Level: LevelAsk},
		{Key: "edit_file", Level: LevelAsk},
		{Key: "terminal", Level: LevelWhite, List: defaultCommandWhite},
		/* 共享终端（魔法看板）：生命周期单一档；send 与 terminal 白名单同集，
		read 只读免审 */
		{Key: "term_tab", Level: LevelAsk},
		{Key: "term_action:send", Level: LevelWhite, List: defaultCommandWhite},
		{Key: "term_action:read", Level: LevelAuto},
		/* 共享浏览器：标签开关一档；观察类动作免审，改变页面/外发数据的动作
		（导航、脚本、上传）默认审批。每一项都必须在这里列全——漏掉的 action 在
		needsApprove 里查不到规则会一律要求审批，安全页也不会出现该行。 */
		{Key: "browser_tab", Level: LevelAsk},
		{Key: "browser_action:navigate", Level: LevelAsk},
		{Key: "browser_action:read", Level: LevelAuto},
		{Key: "browser_action:eval", Level: LevelAsk},
		{Key: "browser_action:console", Level: LevelAuto},
		{Key: "browser_action:network", Level: LevelAuto},
		{Key: "browser_action:screenshot", Level: LevelAuto},
		{Key: "browser_action:upload", Level: LevelAsk},
		/* 系统自带：两档，默认免审（save_app 会覆盖应用文件，默认审批） */
		{Key: "task", Level: LevelAuto},
		{Key: "save_app", Level: LevelAsk},
		{Key: "load_app", Level: LevelAuto},             // 只读应用文档
		{Key: "create_openapi_token", Level: LevelAuto}, // 生成 agent 自用的 OpenAPI 令牌
		/* 多媒体统一工具按 action 分档：生成类按次计费且单价高，默认每次
		审批（配额是第二道闸，见 Settings.GenQuota*）；status 只读查询恒免审 */
		{Key: "media:image", Level: LevelAsk},
		{Key: "media:audio", Level: LevelAsk},
		{Key: "media:video", Level: LevelAsk},
		{Key: "media:status", Level: LevelAuto},
		/* 定时回调逐 action：list 只读免审，其余动作默认审批。新增 action
		必须同时列在这里，否则安全页不会出现该行。 */
		{Key: "callback:list", Level: LevelAuto},
		{Key: "callback:create", Level: LevelAsk},
		{Key: "callback:update", Level: LevelAsk},
		{Key: "callback:delete", Level: LevelAsk},
		{Key: "callback:enable", Level: LevelAsk},
		{Key: "callback:disable", Level: LevelAsk},
		{Key: "callback:run", Level: LevelAsk},
		{Key: "sleep", Level: LevelAuto},
		/* 电脑操作（computer use）拆成两类配置：
		   1) 「允许白名单」——key=computer（无 action），名单是应用 exe 名：
		      名单内应用在需审批的动作上免确认卡；名单外的应用弹确认卡，
		      同意后记入本会话已授权列表（同应用本会话内免卡）。
		   2) 「逐 action」——key=computer:<action>，两档：审批 / 免审。
		      免审=不弹卡直接执行；审批=看应用是否在允许白名单（或本会话已授权）。
		   会话审批三档（无审批/跟随/严格）对 computer 不生效，由 cuagate hook 单独判定。 */
		{Key: "computer", Level: LevelWhite, List: defaultCuaWhite},
		{Key: "computer:list_windows", Level: LevelAuto},
		{Key: "computer:activate", Level: LevelAsk},
		{Key: "computer:screenshot", Level: LevelAsk},
		{Key: "computer:click", Level: LevelAsk},
		{Key: "computer:drag", Level: LevelAsk},
		{Key: "computer:scroll", Level: LevelAsk},
		{Key: "computer:type", Level: LevelAsk},
		{Key: "computer:key", Level: LevelAsk},
		{Key: "memory", Level: LevelAuto},      // 提案本身即待审（用户在记忆页审阅），双重审批无意义
		{Key: "plan:new", Level: LevelAuto},    // 新方案走计划确认卡（可编辑/反馈），不再叠一层审批
		{Key: "plan:update", Level: LevelAuto}, // 进度同步免审
		{Key: "plan:clear", Level: LevelAuto},  // 清理免审
		{Key: "ask_user", Level: LevelAuto},
		{Key: "trim_context", Level: LevelAuto},
		{Key: "load_skill", Level: LevelAuto},
		{Key: "model_call", Level: LevelAuto}, // 调模型只读无副作用：默认免审
		{Key: "mcp.*", Level: LevelAsk},
	}
}

/*
ListKindOf 返回该 key 的名单类型：""=无名单能力（只有 审批/免审 两档）；
"path"=文件路径前缀白名单；"command"=终端命令词；"cuaApp"=电脑操作的
允许白名单（应用 exe 名，只有白名单一种形态）；"mcpTool"=server 或
server.tool。前端据此决定展示哪些档位与名单编辑框。
*/
func ListKindOf(key string) string {
	switch key {
	case "write_file", "edit_file":
		return "path"
	case "terminal", "term_action:send":
		return "command"
	case "computer":
		return "cuaApp"
	case "mcp.*":
		return "mcpTool"
	}
	return ""
}

/*
ValidLevel 校验某 key 的档位是否合法：无名单能力只有 审批/免审；
路径白名单只有 白名单（无黑名单）；电脑操作允许白名单固定白名单档；
命令/mcp 四档齐全。
*/
func ValidLevel(key string, lv Level) bool {
	switch ListKindOf(key) {
	case "":
		return lv == LevelAsk || lv == LevelAuto
	case "path":
		return lv == LevelAsk || lv == LevelWhite || lv == LevelAuto
	case "cuaApp":
		return lv == LevelWhite
	default:
		return lv == LevelAsk || lv == LevelBlack || lv == LevelWhite || lv == LevelAuto
	}
}

/*
ToolRuleDef 是一条**配置项定义**：这个工具/动作可以怎么配。只在代码里
（DefaultToolRuleDefs），随版本发布，永不落盘。
*/
type ToolRuleDef struct {
	Key      string   `json:"key"`                   // 工具名或"工具名:action"
	Tool     string   `json:"tool"`                  // 所属工具（分组用）
	Action   string   `json:"action,omitempty"`      // 合并式工具的动作名
	Level    Level    `json:"defaultLevel"`          // 默认档位
	List     []string `json:"defaultList,omitempty"` // 默认名单（白名单档才有）
	ListKind string   `json:"listKind"`              // 名单类型：""|"path"|"command"|"mcpTool"
	Desc     string   `json:"desc"`                  // 这一项是干什么的（一句话）
	Order    int      `json:"order"`                 // 展示顺序（小在前）
}

/*
	DefaultToolRuleDefs 给出全部配置项定义（代码即配置项全集）。

顺序即 DefaultToolRules 的书写顺序——新增工具/动作时在表里插到合适的位置，
安全页就显示在那里，前端不再自己维护排序表。
*/
/* ToolRuleValue 是一条**配置值**：用户给某个配置项设的档位与名单。只有这个落盘。 */
type ToolRuleValue struct {
	Level Level    `json:"level"`
	List  []string `json:"list,omitempty"`
}

func DefaultToolRuleDefs() []ToolRuleDef {
	rules := DefaultToolRules()
	out := make([]ToolRuleDef, 0, len(rules))
	for i, r := range rules {
		tool, action, _ := strings.Cut(r.Key, ":")
		if tool == "mcp" {
			tool, action = "mcp_router", "*"
		}
		out = append(out, ToolRuleDef{
			Key: r.Key, Tool: tool, Action: action, Level: r.Level, List: r.List,
			ListKind: ListKindOf(r.Key), Desc: ruleDescs[r.Key], Order: i,
		})
	}
	return out
}

/* ruleDescs 是每个配置项的一句话说明（安全页展示）。 */
var ruleDescs = map[string]string{
	"read_file":                 "按行读取文件（图片按多模态读取）",
	"grep":                      "文件内容搜索（只读）",
	"write_file":                "写文件（覆盖）",
	"edit_file":                 "对既有文件做查找替换",
	"terminal":                  "执行一条很快出结果的命令",
	"term_tab":                  "新建 / 关闭共享终端",
	"term_action:send":          "向共享终端打字",
	"term_action:read":          "读取共享终端的屏幕内容（只读）",
	"browser_tab":               "新建 / 切换 / 关闭浏览器标签",
	"browser_action:navigate":   "打开网址",
	"browser_action:read":       "读取页面内容（只读）",
	"browser_action:eval":       "在页面里执行 JS",
	"browser_action:console":    "读取页面控制台（只读）",
	"browser_action:network":    "读取页面网络请求（只读）",
	"browser_action:screenshot": "截图（只读）",
	"browser_action:upload":     "向页面上传本机文件",
	"task":                      "派生分身执行子任务",
	"save_app":                  "保存快应用清单与前端",
	"load_app":                  "读取快应用调用文档（只读）",
	"create_openapi_token":      "生成 agent 自用的 OpenAPI 令牌",
	"memory":                    "提交长期记忆 / 项目记忆变更（提案在通知栏确认）",
	"plan:new":                  "提交任务计划（走计划确认卡）",
	"plan:update":               "更新计划进度",
	"plan:clear":                "清除当前计划",
	"model_call":                "一次性调用指定模型（识别 / 翻译 / 改写）",
	"media:image":               "文生图（贵价：默认每次审批 + 每日配额）",
	"media:audio":               "文本转语音（贵价：默认每次审批 + 每日配额）",
	"media:video":               "文生视频（最贵：默认每次审批 + 配额最低）",
	"media:status":              "查询多媒体生成任务状态（只读）",
	"callback:list":             "查看定时回调清单（只读）",
	"callback:create":           "创建定时回调",
	"callback:update":           "修改定时回调配置",
	"callback:delete":           "删除定时回调及其全部触发记录",
	"callback:enable":           "启用定时回调并重算下次运行",
	"callback:disable":          "停用定时回调",
	"callback:run":              "立即执行一次（不改变计划，可能有副作用）",
	"sleep":                     "定时阻塞等待",
	"computer":                  "允许白名单：名单内应用在需审批的动作上免确认卡（exe 名；名单外弹确认卡，同意后本会话免卡）",
	"computer:list_windows":     "列出可见窗口（只读）",
	"computer:activate":         "把窗口切到前台",
	"computer:screenshot":       "截图窗口并返回图片",
	"computer:click":            "在窗口内点击",
	"computer:drag":             "在窗口内拖拽",
	"computer:scroll":           "在窗口内滚轮",
	"computer:type":             "向窗口输入文本",
	"computer:key":              "向窗口发送组合键",
	"ask_user":                  "向用户提问收集信息",
	"trim_context":              "模型整理压缩上下文",
	"load_skill":                "加载技能指令集",
	"mcp.*":                     "MCP 工具调用（名单填 server 或 server.tool；发现类恒免审）",
}

/*
MergeToolRules 把**配置值**叠到代码里的默认上，返回运行时用的完整策略表。

配置项与配置值彻底分开：项（有哪些工具/动作、默认是什么）只在代码里；文件
里只有值（toolRules.json → map[key]ToolRuleValue）。所以：

  - 新增工具/动作：所有人的安全页自动出现这一项，值是代码默认
  - 删除工具/动作：值表里的旧键合并时被忽略，下次保存自然消失
  - 文件缺失/损坏/是旧格式：等于没有改过任何项，全默认直接可用
*/
func MergeToolRules(values map[string]ToolRuleValue) []ToolRule {
	defaults := DefaultToolRules()
	out := make([]ToolRule, len(defaults))
	for i, d := range defaults {
		if v, ok := values[d.Key]; ok && ValidLevel(d.Key, v.Level) {
			out[i] = ToolRule{Key: d.Key, Level: v.Level, List: v.List}
		} else {
			out[i] = d
		}
	}
	return out
}

/* DiffToolRules 从完整策略表算出配置值：只保留与默认不同的项。 */
func DiffToolRules(rules []ToolRule) map[string]ToolRuleValue {
	defaults := DefaultToolRules()
	byKey := make(map[string]ToolRule, len(defaults))
	for _, d := range defaults {
		byKey[d.Key] = d
	}
	out := map[string]ToolRuleValue{}
	for _, r := range rules {
		d, known := byKey[r.Key]
		if !known {
			continue
		}
		if r.Level == d.Level && slices.Equal(r.List, d.List) {
			continue
		}
		out[r.Key] = ToolRuleValue{Level: r.Level, List: r.List}
	}
	return out
}

/*
LoadToolRuleValues 解析值表文件：{"key": {"level": "...", "list": [...]}}。

兼容一次性迁移：旧版存的是**完整策略表数组** [{key,level,list},...]。遇到数组
按"每一行都是值"读入——但这样等于"全部项都改过"，与默认相同的也会落盘。
所以调用方（LoadToolRules）合并后紧接着重新算差异，文件下次保存就收敛成纯值表。
解析不了、为空：没有改过任何项。
*/
func LoadToolRuleValues(data []byte) map[string]ToolRuleValue {
	var values map[string]ToolRuleValue
	if json.Unmarshal(data, &values) == nil {
		return values
	}
	// 旧格式：完整表数组
	var legacy []ToolRule
	if json.Unmarshal(data, &legacy) != nil {
		return nil
	}
	values = make(map[string]ToolRuleValue, len(legacy))
	for _, r := range legacy {
		if r.Key != "" {
			values[r.Key] = ToolRuleValue{Level: r.Level, List: r.List}
		}
	}
	return values
}
