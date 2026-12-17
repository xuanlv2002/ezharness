/*
AgentService 负责 agent 的装配与重建：provider、hooks、warp、工具集。
文件与终端工具复用 ezloop 的 filetools hook（原生 shell，Windows 为 cmd，
模型适配环境），ezharness 只增补 save_app。

上下文机制：system 由 sysprompt hook 每轮注入（base 段文本唯一归属在
systemprompt.go，session 创建时组装一次；重启从快照还原不重组）。
contextfix 修理残缺历史，offload 卸载大工具结果；压缩（compact）、
系统提醒（remind）、调用链（trace）见 internal/hooks 各文件。
*/
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/xuanlv2002/ezloop/core"
	"github.com/xuanlv2002/ezloop/ext/hook/approve"
	"github.com/xuanlv2002/ezloop/ext/hook/askuser"
	"github.com/xuanlv2002/ezloop/ext/hook/contextfix"
	"github.com/xuanlv2002/ezloop/ext/hook/filetools"
	"github.com/xuanlv2002/ezloop/ext/hook/mcp"
	"github.com/xuanlv2002/ezloop/ext/hook/offload"
	"github.com/xuanlv2002/ezloop/ext/hook/skill"
	"github.com/xuanlv2002/ezloop/ext/hook/skilltool"
	"github.com/xuanlv2002/ezloop/ext/hook/task"
	"github.com/xuanlv2002/ezloop/ext/provider/anthropic"
	"github.com/xuanlv2002/ezloop/ext/provider/openai"
	"github.com/xuanlv2002/ezloop/ext/provider/openairesponses"
	"github.com/xuanlv2002/ezloop/ext/warp/model/modelretry"
	"github.com/xuanlv2002/ezloop/ext/warp/tool/limit"
	"github.com/xuanlv2002/ezloop/ext/warp/tool/safetool"
	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/provider"
	"github.com/xuanlv2002/ezloop/types"
	"github.com/xuanlv2002/ezloop/warp"

	"ezharness/core/internal/builtinskill"
	"ezharness/core/internal/capability"
	"ezharness/core/internal/domain"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/osfs"
	"ezharness/core/internal/tools"
	"ezharness/core/internal/warp/modeldump"
	"ezharness/core/internal/warp/noempty"
	"ezharness/core/internal/warp/reasoningeffort"
	"ezharness/core/internal/warp/sessionctx"
	"ezharness/core/internal/warp/toolarg"
	"ezharness/core/internal/warp/visionguard"
)

/* AgentService 装配领域会话的运行时。 */
type AgentService struct {
	Hub       *domain.Hub
	Term      *TerminalService // 共享终端（魔法看板），可空：term_* 工具与状态注入的前提
	Browser   *BrowserService  // 共享浏览器桥（魔法看板），可空：browser_* 工具注入的前提
	McpRouter *mcp.Router      // 系统级 MCP router（全局单例注入），可空：不装配 mcp hook
	McpAuth   *McpAuthManager  // MCP OAuth 管理器（组 OAuth 配置用），可空
	Callbacks *CallbackService // 定时回调中心，可空：不装配 callback 工具
	Media     *MediaService    // 生成类模型（image/audio/video），可空：不装配生成工具
	Openapi   *OpenapiStore    // OpenAPI 令牌（agent 自建令牌调 /api/open/*），可空
	Cua       *CuaService      // 电脑操作（computer use），可空：不装配 computer 工具
}

/*
buildProvider 按条目协议构造模型 provider：openai（chat/completions）、
responses（OpenAI Responses 格式）、anthropic（Claude Messages）。
三协议 Options 字段对齐（BaseURL/APIKey/Model/Headers）；下发给 provider 的
BaseURL 是完整请求地址 = 路由前缀(BaseURL) + 路由后缀(Suffix)，provider 原样 POST
（不拼接任何路径）；anthropic 额外下 max_tokens 默认值。
*/
func buildProvider(m *domain.ModelEntry) provider.ModelProvider {
	full := m.BaseURL + m.Suffix
	opts := openai.Options{
		BaseURL: full,
		APIKey:  m.APIKey,
		Headers: m.Headers,
		Model:   m.Name,
	}
	switch m.Protocol {
	case domain.ProtocolResponses:
		return openairesponses.New(openairesponses.Options{
			BaseURL: full, APIKey: m.APIKey, Headers: m.Headers, Model: m.Name,
		})
	case domain.ProtocolAnthropic:
		return anthropic.New(anthropic.Options{
			BaseURL: full, APIKey: m.APIKey, Headers: m.Headers, Model: m.Name,
		})
	default:
		return openai.New(opts)
	}
}

/*
	allModelEntries 汇总语言模型条目（model_call/task 按名取模型的取值域）。

生成模型在 MediaConfig，与对话模型彻底分离——不进此取值域。
*/
func allModelEntries(m domain.ModelsConfig) []domain.ModelEntry {
	out := make([]domain.ModelEntry, 0, len(m.Main))
	out = append(out, m.Main...)
	return out
}

/* findModelEntry 按名在对话槽里找条目（已关闭的视同不存在——task 分身只能选可用清单内的模型）。 */
func findModelEntry(m domain.ModelsConfig, name string) *domain.ModelEntry {
	all := allModelEntries(m)
	for i := range all {
		if all[i].Name == name && !all[i].Disabled {
			return &all[i]
		}
	}
	return nil
}

/*
	modelFactoryOf 产出 task 分身的模型工厂：按名取条目现造 provider，

未知名字返回 nil（task 把"unknown model"作为工具结果回传，模型自纠）。
包级函数而非内联闭包：Assemble 里 provider 是局部变量，会遮蔽 provider 包名。
*/
func modelFactoryOf(hub *domain.Hub) func(string) provider.ModelProvider {
	return func(name string) provider.ModelProvider {
		if e := findModelEntry(hub.ModelsSnapshot(), name); e != nil {
			return buildProvider(e)
		}
		return nil
	}
}

/* OneShotInvoke 用指定模型条目做一次无工具请求并返回文本（model_call 工具与 HTTP /api/open/model/call 共用）。 */
func OneShotInvoke(ctx context.Context, entry domain.ModelEntry, req types.ModelRequest) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	resp, err := buildProvider(&entry).Invoke(ctx, &req)
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

/* absSkillsDir 技能库的绝对路径（提示里给模型的路径一律绝对）。 */
func absSkillsDir() string {
	abs, err := filepath.Abs(hooks.SkillsDir)
	if err != nil {
		return hooks.SkillsDir
	}
	return filepath.ToSlash(abs)
}

/*
	renderMemoryItems 渲染条目集合为 "- [id] text（更新于 YYYY-MM-DD）" 行

（按更新时间新→旧排序；空集合给占位符）。
*/
func renderMemoryItems(items []hooks.MemoryItem) string {
	if len(items) == 0 {
		return "（暂无）"
	}
	sorted := make([]hooks.MemoryItem, len(items))
	copy(sorted, items)
	slices.SortStableFunc(sorted, func(a, b hooks.MemoryItem) int {
		return b.UpdatedAt.Compare(a.UpdatedAt) // 新的在前
	})
	var b strings.Builder
	for _, it := range sorted {
		b.WriteString("- [" + it.ID + "] " + strings.ReplaceAll(it.Text, "\n", " ") + memoryUpdatedHint(it.UpdatedAt) + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

/*
	memoryUpdatedHint 渲染条目的更新日期（零值给空）。给绝对日期而非"距今

X"：system 段每 session 组装一次并固化，相对时长会随对话进行越变越不准，
绝对日期永不漂移，由模型自己与每轮 <agent_status> 的当前时间比对。
*/
func memoryUpdatedHint(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return "（更新于 " + t.Format("2006-01-02") + "）"
}

/* Assemble 按配置装配 agent 并注入会话（主模型取 models main 启用条目）。 */
func (a *AgentService) Assemble(s *domain.Session, st domain.Settings) {
	ctx := context.Background()
	maxIters := 64 // 单轮最大模型迭代次数（设置页可配；0/负数回落默认 64，上限 512）
	if st.MaxIterations > 0 {
		maxIters = st.MaxIterations
	}
	if maxIters > 512 {
		maxIters = 512
	}
	/* 卸载阈值同样回落代码里的出厂值：零值设置快照不能把默认打回 ezloop 的 4096 */
	offloadTh := st.OffloadThreshold
	if offloadTh <= 0 {
		offloadTh = domain.DefaultOffloadThreshold
	}
	// 功能装配：每个功能（featureList）自带工具与指南，能力关闭时整项跳过

	prefs := s.Sess.Prefs()
	main := a.Hub.ModelsSnapshot().ResolveMain(prefs.ActiveModel)
	if main == nil {
		main = &domain.ModelEntry{}
	}
	// 会话一旦装配就钉住当时生效的模型：之后改全局默认不再牵动它（每个
	// 会话一套）。被删除/关闭的显式选择不覆盖，重新开启即恢复。
	if prefs.ActiveModel == "" && main.Name != "" {
		prefs.ActiveModel = main.Name
		s.Sess.SetPrefs(prefs)
		_ = hooks.SavePrefs(context.Background(), s.Fsys, s.ID, prefs)
	}
	provider := buildProvider(main)

	// system 每 session 固定（追加式上下文）：
	//   会话已有 SysPrompt 直接复用（compact 热更过的状态是本 session 的真相）；
	//   恢复的会话从快照还原（base + summary + 冻结的 guide 附录）；
	//   新会话组装一次后固定，直到 compact 创建新 session。
	// guide 附录（技能/快应用/回调/多媒体/记忆/MCP 清单与各工具指南）也在
	// 创建时求值时冻结进 SysPrompt——轮内开关资源不重算 system，变化只经
	// <resource_change> 追加告知（否则 system 每轮都变，破坏 prompt 缓存与
	// 追加式上下文）。
	var sys *hooks.SysPrompt
	freezeGuides := false
	if sp := s.SysPromptRef(); sp != nil {
		sys = sp
	} else if snap := s.Snapshot(); snap != nil {
		sys = hooks.NewSysPrompt(snap.SystemBase, snap.SummaryBlock)
		if snap.SystemGuides != "" {
			sys.SetGuides(snap.SystemGuides)
		} else {
			// 旧快照没有冻结的 guides 字段：按当前状态求值一次并冻结（之后同 session 不变）
			freezeGuides = true
		}
	} else {
		sys = hooks.NewSysPrompt(buildSystemBase(ctx, st, s.Fsys, a.Hub.ModelsSnapshot()), "")
		freezeGuides = true
	}
	s.SetSysP(sys)
	sys.SetIdentityFn(func() string { return hooks.SessionIdentityBlock(s.ID) }) // 会话身份：ID+存档路径（trim 折叠后的回忆入口）
	s.Sess.BindSys(sys, main.Name)

	// 审批三档（本会话，实时读取即改即生效）：off 工具免审（跳过通用安全审批，提问/计划/电脑操作/接管请求照常弹框）/ strict 全审 / '' 跟随安全配置
	approver, approveCh := approve.New(func(c *types.ToolCall) bool {
		if c.Name == "computer" {
			return false // 电脑操作不走通用审批：由 cuagate hook 按电脑操作页允许访问规则单独判定（与控制台三档无关）
		}
		switch s.Sess.Prefs().ApproveMode {
		case "off":
			return false
		case "strict":
			return true
		}
		return a.needsApprove(c)
	})
	asker, answerCh := askuser.New()
	planner, planCh := hooks.NewPlanConfirm()
	// 接管审批：目标终端/浏览器页面已被用户接管时，AI 写操作弹独立的「接管请求」审批框
	// （同意→释放用户锁让本次调用继续；拒绝→短路交回模型），与通用安全审批无关
	takeoverGate, takeoverCh := hooks.NewTakeoverGate(&takeoverProbe{term: a.Term, browser: a.Browser})
	// 电脑操作接管闸：action=active 必弹「接管电脑」确认卡，同意后本轮进入接管态（同步给 CuaService：overlay + Esc 退出接管）；
	// 接管态内有副作用的动作按应用 exe 名判定：白名单（安全页 computer 规则）或本会话已同意 → 直接放行，否则弹应用授权卡
	cuaGate, cuaCh := hooks.NewCuaGate(
		func(action, app string) bool { return cuaNeedsApprove(s, a, action, app) },
		func(app string, whitelist bool) {
			if whitelist {
				_ = addCuaWhitelist(a, s.Fsys, app)
			}
		},
		func(active bool, app string) {
			if a.Cua != nil {
				a.Cua.SetTakeover(s.RootID, active, app)
			}
		})
	if a.Cua != nil {
		// Esc 退出接管：把该会话的 gate 退出函数登记给 CuaService（等同 action=cancel，不取消本轮）
		a.Cua.RegisterGate(s.RootID, cuaGate.Deactivate)
	}

	window := main.ContextWindow
	if window <= 0 {
		window = 128000 // 条目未填窗口时的兜底
	}
	s.Sess.BindCtx(func() (int, int) { return s.CtxTokens(), window })
	disabledSkills := func() []string {
		cur := a.Hub.SettingsSnapshot()
		return append(slices.Clone(cur.DisabledSkills), capability.DisabledSkillIDs(cur.DisabledCapabilities)...)
	}
	// 终端/浏览器是进程生命周期态(重启即失),不进 system 固定段,每轮快照现查；能力关闭时不注入
	termsBrief := func() []string {
		if a.Term == nil || !capability.IsEnabled(a.Hub.SettingsSnapshot().DisabledCapabilities, capability.Term) {
			return nil
		}
		var out []string
		for _, t := range a.Term.List() {
			label := t.Name
			if d := briefSeg(t.Desc, 60); d != "" {
				label += "（" + d + "）"
			}
			out = append(out, label+"["+t.ID+"]")
		}
		return out
	}
	tabsBrief := func() []string {
		if a.Browser == nil || !capability.IsEnabled(a.Hub.SettingsSnapshot().DisabledCapabilities, capability.Browser) {
			return nil
		}
		return a.Browser.TabsBrief()
	}
	remindHook := hooks.NewRemind(s.Fsys, s.Sess,
		func() int { return s.CtxTokens() },
		window,
		func() []hooks.StatusMcp { return mcpStatusList(s.Fsys) },
		disabledSkills,
		termsBrief,
		tabsBrief,
	)
	// 主模型摘要（快照行 + 变更基线共用）：换模型 Reassemble 后读新快照，
	// 轮首 diff 出「切换模型到 …」与 skill/mcp 同通道进上下文
	remindHook.SetModelBrief(func() string {
		m := a.Hub.ModelsSnapshot().ResolveMain(s.Sess.Prefs().ActiveModel)
		if m == nil || m.Name == "" {
			return ""
		}
		if m.Vision {
			return m.Name + "（支持视觉）"
		}
		return m.Name + "（不支持视觉）"
	})
	// 可选模型清单（与 skill/mcp 同构）：新增/移除随资源变更进上下文；
	// 清单本体在 system 的 <models> 固定段（session 组装时存储）
	remindHook.SetModelList(func() []hooks.StatusMcp { return modelStatusList(a.Hub.ModelsSnapshot()) })
	// 启停基线：停用名单与启用清单互补，区分「新增/移除」与「启用/停用」
	remindHook.SetMcpOff(func() []string { return mcpOffList(s.Fsys) })
	remindHook.SetModelOff(func() []string { return modelOffNames(a.Hub.ModelsSnapshot()) })
	// 能力开关基线：关闭/开启能力经 resource_change 追加告知（已存在会话的 base 不会重建）
	remindHook.SetCapabilities(func() []string {
		return capability.EnabledIDs(a.Hub.SettingsSnapshot().DisabledCapabilities)
	})
	// 多媒体能力清单（三类槽的生效模型）：进 guide-media；
	// 启用/关闭/切模型随 resource_change 告知进行中的会话
	remindHook.SetMedia(func() []hooks.StatusMcp { return mediaStatusList(a.Hub.MediaSnapshot()) })
	// 计划按分支根持久化（compact 换代不丢），每轮注入 agent_status
	remindHook.SetPlanRoot(s.RootID)
	traceHook := hooks.NewTrace(s.Fsys, s.Sess, func() string { return main.Name })
	trimHook := hooks.NewTrim(provider, traceHook,
		window*st.TrimPercent/100, // 水位=窗口百分比，随模型自适应（换模型 Reassemble 重算）
		window,                    // 模型窗口（整理提示展示水位比例用）
		func() string { return hooks.SessionArchivePath(s.ID) }, // 摘要里给出原文存档绝对路径
	)

	// 本会话主模型视觉能力实时判断（换模型 Reassemble 后随会话偏好即时生效）
	mainVision := func() bool {
		m := a.Hub.ModelsSnapshot().ResolveMain(s.Sess.Prefs().ActiveModel)
		return m != nil && m.Vision
	}
	// read_file 图片分支裁决：开视觉 → 走标记→OnLoop 转图片消息（持久化）；
	// 未开 → 模型无法处理图片
	readImage := func(path, _ string) (string, bool) {
		if mainVision() {
			return "", true
		}
		return fmt.Sprintf("[当前模型无多模态能力，无法读取图片 %s；如需识别图片请在设置·模型为主模型勾选\"支持视觉\"]", path), false
	}

	// visionguard 最内层（紧贴 provider）：无视觉模型每次实际请求（含 retry）
	// 剥历史图片消息（请求视图，落盘不动，换回多模态自动恢复）
	// 思考档位：请求侧覆盖（闭包实时读本会话偏好，输入框切换即改即生效）
	effortWarp := reasoningeffort.Warp(func() string { return s.Sess.Prefs().ReasoningEffort })
	// 重试：退避 0.5s 起指数翻倍（0.5/1/2/4/8/16/32/64s，共 8 次退避、
	// 总尝试 9 次）——并发分身挤出的 429 要等得起；不设总时间上限
	retryWarp := modelretry.Warp(func(o *modelretry.Options) {
		o.MaxAttempts = 9
		o.BaseDelay = 500 * time.Millisecond
	})
	modelWarps := []warp.ModelHandler{modeldump.Warp(), effortWarp, retryWarp, noempty.Warp(), visionguard.Warp(mainVision)}
	agentTools := []types.Tool{tools.Sleep()}
	// model_call：把一次性子任务（识别/翻译/改写）交给指定模型；视觉任务走这里
	agentTools = append(agentTools, tools.ModelCall(s.Fsys,
		func() []domain.ModelEntry { return allModelEntries(a.Hub.ModelsSnapshot()) },
		func() *domain.ModelEntry { return a.Hub.ModelsSnapshot().ResolveMain(s.Sess.Prefs().ActiveModel) },
		OneShotInvoke))
	// plan：会话级任务计划（落盘 + plan.update 事件驱动输入框上方进度面板）
	agentTools = append(agentTools, tools.Plan(s.Fsys, s.RootID, func(p *hooks.SessionPlan) {
		var data json.RawMessage
		if p != nil {
			if b, err := json.Marshal(p); err == nil {
				data = b
			}
		}
		if data == nil {
			data = json.RawMessage("null")
		}
		s.Publish(domain.Event{Type: "plan.update", Ts: time.Now().UnixMilli(), Data: data})
	}))
	if a.Browser != nil {
		a.Browser.SetVisionProbe(mainVision) // 截图返回形态随主模型视觉能力实时裁决
	}
	// 电脑操作（computer use）：截图返回形态随主模型视觉能力实时裁决；
	// 权限与审批由 cuagate hook 处理，工具本身只管执行
	if a.Cua != nil {
		a.Cua.SetVisionProbe(mainVision)
	}
	toolNames := []string{
		"read_file", "grep", "write_file", "edit_file", "terminal", "sleep",
		askuser.ToolName, task.ToolName,
		"mcp_router", hooks.TrimTool, skilltool.ToolName,
		"model_call", "plan",
	}
	// 逐项装配功能：工具、指南与额外 hook 都由功能自己提供
	env := featureEnv{a: a, s: s, cuaGate: cuaGate}
	var featureHooks []hook.Hook
	var guideTexts []string
	if freezeGuides {
		guideTexts = append(guideTexts, tools.PlanGuide())
	}
	for _, f := range featureList() {
		if !featureEnabled(st, f.id) {
			continue
		}
		if f.tools != nil {
			ts := f.tools(env)
			for _, t := range ts {
				toolNames = append(toolNames, t.Name())
			}
			agentTools = append(agentTools, ts...)
		}
		if freezeGuides && f.guides != nil {
			for _, g := range f.guides(env) {
				if gh, ok := g.(hook.GuideHook); ok {
					if txt := gh.Guide(); txt != "" {
						guideTexts = append(guideTexts, txt)
					}
				}
			}
		}
		if f.hooks != nil {
			featureHooks = append(featureHooks, f.hooks(env)...)
		}
	}
	if freezeGuides {
		sys.SetGuides(strings.Join(guideTexts, "\n\n"))
	}
	// 工具表基线：能力开关后工具增删经 <tool_change> 告知会话
	remindHook.SetToolList(func() []string { return slices.Clone(toolNames) })
	mcpHook, mcpAuthCh := NewMcpHook(context.Background(), s.Fsys, a.McpRouter, a.McpAuth)
	agentHooks := []hook.Hook{
		sys, // startHooks 首位：system 唯一来源（base+身份+摘要+冻结 guide 附录）
	}
	agentHooks = append(agentHooks, featureHooks...)
	agentHooks = append(agentHooks,
		traceHook,                    // toolStart 首位：task/ask_user/load_skill 等 OnToolStart 内干活的 hook 返回 Skip 会短路后续 hook，观测层必须排在它们前面才有 span
		hooks.NewLoopGuard(maxIters), // 循环护栏：trace 后、Skip 型 hook 前——同签名重复先提醒后拦截,轮数压力线强收敛
		contextfix.New(),
		filetools.New(s.Fsys, filetools.WithWorkDir(ResolveWorkDir(st.WorkDir)), filetools.WithImageHandler(readImage)),
		skilltool.New(s.Fsys, absSkillsDir(), disabledSkills, // 绝对目录：load_skill 返回的技能路径被模型直接拿去读写
			skilltool.WithExtra(func() []skill.Skill { // 内建技能按当前能力开关现查（不落磁盘，直接进 load_skill 名称表）
				return builtinskill.EnabledSkills(a.Hub.SettingsSnapshot().DisabledCapabilities)
			})),
		remindHook,         // 系统提醒：变更段插 <resource_change>? + 快照段插 agent_status；OnEnd 收尾 <end_reason>
		hooks.NewRefFile(), // 有引用轮次在输入前插 <reference_file> 结构化告知（附件+文件页标注统一，模型按需 read_file）
		approver,
		asker,
		planner, // 计划确认排在审批之后：用户给 plan 开了审批就先弹审批，拒绝即短路，计划卡不出现
		takeoverGate, // 接管审批：目标已被用户接管时弹接管请求框（独立于人机审批）
	)
	agentHooks = append(agentHooks, featureHooks...)
	agentHooks = append(agentHooks,
		task.New(task.WithModelFactory(modelFactoryOf(a.Hub)),
			// 子会话存档地址随结果回传，主模型可按需 read_file 回查过程
			task.WithSessionRef(func(forkID string) string {
				p, err := filepath.Abs(filepath.Join(hooks.SessionsDir, s.Sess.ID(), "forks", forkID))
				if err != nil {
					return ""
				}
				return filepath.ToSlash(p)
			})),
		mcpHook,
		offload.New(s.Fsys, offload.WithThreshold(offloadTh),
			/* 头、尾摘要各随阈值分档但封顶（默认 512，最大 1KB），
			   避免阈值调大后卸载结果仍占满上下文。 */
			func(o *offload.Options) { o.Head = offloadHead(offloadTh) },
			offload.WithSkip(askuser.ToolName, task.ToolName, skilltool.ToolName), offload.WithReplayTool("read_file"),
			offload.WithAbs(func(p string) string { // 提示给绝对路径：模型不知道 FS 挂载基准，按工作目录拼相对路径必错
				if abs, err := filepath.Abs(p); err == nil {
					return filepath.ToSlash(abs)
				}
				return p
			})), // load_skill 返回的指令集是后续行动依据,卸载再回读纯浪费
		hooks.NewOffloadHint(),                       // 卸载摘要后补一句：大结果用 grep 定位行号再读，不必整篇回读
		hooks.NewGuard(s.Fsys, window, dataDirAbs()), // 窗口余量兜底：offload 豁免名单（read_file 等）的大结果放不下时卸载，须在 offload 之后
		trimHook, // OnLoop 回边水位整理（就地截断，立即生效），OnToolStart 拦模型主动整理
		/* 轮结束：释放本会话这一轮锁定的终端与浏览器页面 */
		hooks.NewReleaseOwner(a.Term, a.Browser, sessionIDOf(s)),
		s.Sess, // 最后落盘
	)
	agent := core.NewAgent(provider,
		core.WithModelWarp(modelWarps...),
		core.WithToolWarp(toolarg.Warp(s.Fsys), limit.Warp(4), safetool.Warp(),
			sessionctx.Warp(sessionIDOf(s), sessionNameOf(s))), // 会话身份进 ctx：共享终端的占用与互斥据此判断
		core.WithTools(agentTools...),
		core.WithHooks(agentHooks...),
		core.WithLoopParams(core.LoopParams{MaxIterations: maxIters}),
		core.WithStreaming(true),
	)

	s.Attach(domain.Wiring{
		Agent:     agent,
		Provider:  provider,
		ApproveCh: approveCh,
		AnswerCh:  answerCh,
		PlanCh:    planCh,
		CuaCh:     cuaCh,
		TakeoverCh: takeoverCh,
		McpAuthCh: mcpAuthCh,
		Trace:     traceHook,
		ToolNames: toolNames,
	})
}

/*
sessionIDOf 给工具调用提供**唯一**的会话标识（占用互斥与释放的键）。

不能用标题：标题来自本代首条用户消息，不同会话很可能同名（都发“你好”、从
同一话题分出两个分支），拿标题当键会让互斥失效、轮结束释放还会把别人的锁
放掉。
*/
func sessionIDOf(s *domain.Session) func() string {
	// 用 RootID（分支根）：compact 换代后 ID 会变，共享终端/浏览器的归属与释放
	// 不能因为换代就对不上（旧占用认不回来、轮结束释放不掉）
	return func() string { return s.RootID }
}

/*
sessionNameOf 给工具调用提供人可读的展示名（只用于拒绝提示）。

优先标题（人看得懂），为空回落 id；分身（fork）沿用所属线根的标题并注明，
模型据此知道是谁在占用共享资源。
*/
func sessionNameOf(s *domain.Session) func() string {
	return func() string {
		label := strings.TrimSpace(s.Sess.Title())
		if label == "" {
			label = s.ID
		}
		if s.ID != s.RootID && s.RootID != "" {
			label += "（分身）"
		}
		return "会话 " + label
	}
}

/*
	Reassemble 重建全部存活分支的 agent（配置变更后；运行中的分支

跳过——保留旧 wiring 到其轮结束，下次变更追平）。活动分支 busy
仍返回 ErrBusy 保持前端提示语义。
*/
func (a *AgentService) Reassemble(st domain.Settings) error {
	if s := a.Hub.ActiveSession(); s != nil && s.Busy() {
		return domain.ErrBusy
	}
	for _, s := range a.Hub.Sessions() {
		if s.Busy() {
			continue
		}
		a.Assemble(s, st)
	}
	return nil
}

// offloadHead 返回卸载后头、尾各保留的字节数：随阈值分档但封顶。
// 默认阈值 10240 → 每侧 1024 字节（封顶）；极小阈值下每侧不超过阈值一半。卸载的目的是缩小上下文，摘要若与阈值
// 等长，多个大结果很快又把上下文灌满，模型仍要 read_file 补细节，
// 等于两头都输。
func offloadHead(threshold int) int {
	if threshold <= 0 {
		threshold = domain.DefaultOffloadThreshold
	}
	head := threshold / 8
	if head < 256 {
		head = 256
	}
	if head > 1024 {
		head = 1024
	}
	if head > threshold/2 {
		head = threshold / 2
	}
	return head
}

/*
	needsApprove 按审批策略判定。

查表键是工具名；合并式工具（term_action / browser_action）先试
"工具名:action"。只读清单类动作恒免审；未知工具默认审批。运行时读设置
快照——它是"内置默认 ← 覆盖项"合并后的完整表（LoadToolRules），改策略即时
生效（无需重建 agent）。
*/
func (a *AgentService) needsApprove(c *types.ToolCall) bool {
	name, action := ruleKeyOf(c)
	if c.Name == "mcp_router" && (action == "mcp_list" || action == "tool_list") {
		return false // 发现类只读无副作用，恒免审
	}
	if (name == "browser_tab" || name == "term_tab") && action == "list" {
		return false // 标签清单只读无副作用，恒免审（new/open/close 才是管控面）
	}
	if name == "media" && action != "" && action != "status" && a.Media != nil && !a.Media.HasCapability(action) {
		return false // 未配置的能力调用只会得到“当前无此能力”的告知，无副作用，不打扰用户审批
	}
	rule := findRule(a.Hub.ToolRulesSnapshot(), name, action)
	if rule == nil {
		return true
	}
	switch rule.Level {
	case domain.LevelAuto:
		return false
	case domain.LevelAsk:
		return true
	case domain.LevelWhite, domain.LevelBlack:
		// 名单档仅有名单能力的 key 支持（命令 / 路径 / mcp）；其余按需审批兜底
		if domain.ListKindOf(rule.Key) == "" {
			return true
		}
		hit := matchRuleList(rule.List, rule.Level, rule.Key, c.Args)
		if rule.Level == domain.LevelWhite {
			return !hit
		}
		return hit
	}
	return true
}

/*
	cuaNeedsApprove 判定接管态内一次有副作用动作的目标应用是否需弹确认卡（只读动作不经此判定）。

	看安全页「电脑操作」规则（key=computer，名单=应用 exe 名）：
	  white（默认）= 名单内免确认 / 名单外弹确认卡；auto（免审）= 全部免确认。
	本会话已同意过的应用由 CuaGate 自己记（不放这里）。
*/
func cuaNeedsApprove(s *domain.Session, a *AgentService, action, app string) bool {
	_ = s
	_ = action
	var rule *domain.ToolRule
	for _, r := range a.Hub.ToolRulesSnapshot() {
		if r.Key == "computer" {
			rr := r
			rule = &rr
			break
		}
	}
	if rule == nil {
		return true
	}
	if rule.Level == domain.LevelAuto {
		return false
	}
	return !tools.CuaAppInList(app, rule.List)
}

/*
	addCuaWhitelist 把应用加入电脑操作页「允许访问」的白名单并落盘（key=computer）。
	原本就是白名单：名单内追加；原本是免审：置为白名单档，名单以该应用起步。改完即时生效。
*/
func addCuaWhitelist(a *AgentService, fsys osfs.OS, app string) error {
	if app == "" {
		return nil
	}
	rules := a.Hub.ToolRulesSnapshot()
	out := make([]domain.ToolRule, len(rules))
	copy(out, rules)
	found := false
	for i := range out {
		if out[i].Key != "computer" {
			continue
		}
		found = true
		if out[i].Level != domain.LevelWhite {
			out[i].List = nil
		}
		out[i].Level = domain.LevelWhite
		if !tools.CuaAppInList(app, out[i].List) {
			out[i].List = append(append([]string{}, out[i].List...), app)
		}
	}
	if !found {
		out = append(out, domain.ToolRule{Key: "computer", Level: domain.LevelWhite, List: []string{app}})
	}
	if err := SaveToolRules(context.Background(), fsys, out); err != nil {
		return err
	}
	a.Hub.ApplyToolRules(out)
	return nil
}

/*
ruleKeyOf 归一调用的查表基准：mcp_router 二段式映射为 mcp.* 伪工具；
其余返回 (工具名, action)（无 action 字段的工具 action 为空）。
*/
func ruleKeyOf(c *types.ToolCall) (string, string) {
	action := callAction(c.Args)
	if c.Name == "mcp_router" {
		return "mcp.*", action
	}
	return c.Name, action
}

/* callAction 从参数取 action（无该字段的工具返回空串）。 */
func callAction(args json.RawMessage) string {
	var a struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(args, &a)
	return a.Action
}

/* findRule 先按 "工具名:action" 精确查，再按工具名查。 */
func findRule(rules []domain.ToolRule, name, action string) *domain.ToolRule {
	if action != "" {
		key := name + ":" + action
		for i := range rules {
			if rules[i].Key == key {
				return &rules[i]
			}
		}
	}
	for i := range rules {
		if rules[i].Key == name {
			return &rules[i]
		}
	}
	return nil
}

/*
matchRuleList 判定调用是否命中名单，语义随名单类型与档位：
command 白名单=前缀（命令以名单词开头，词边界=结尾或空白）、黑名单=包含；
path 白名单=路径前缀（分隔符归一，Windows 忽略大小写）；无黑名单；
mcp 白名单=server 或 server.tool 精确/整站点边界、黑名单=子串包含。
*/
func matchRuleList(list []string, level domain.Level, ruleKey string, args json.RawMessage) bool {
	white := level == domain.LevelWhite
	switch domain.ListKindOf(ruleKey) {
	case "command":
		var a struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(args, &a)
		return matchCommand(list, white, strings.TrimSpace(a.Command))
	case "path":
		var a struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(args, &a)
		return matchPathPrefix(list, a.Path)
	case "mcpTool":
		var a struct {
			Server string `json:"server"`
			Tool   string `json:"tool"`
		}
		_ = json.Unmarshal(args, &a)
		key := a.Server
		if a.Tool != "" {
			key = a.Server + "." + a.Tool
		}
		return matchMcp(list, white, key)
	}
	return false
}

/*
shellMeta 是白名单免审的否决字符：拼接（; && || &）、管道、子命令
（$() 与反引号）、重定向（< >）和换行都可能在名单词之后改变语义，
出现即转审批（宁误拦不漏拦）。
*/
const shellMeta = ";&|`$<>\n\r"

/* matchCommand 终端命令词：白名单前缀命中（词边界），黑名单包含命中。 */
func matchCommand(list []string, white bool, cmd string) bool {
	if cmd == "" {
		return false
	}
	if white && strings.ContainsAny(cmd, shellMeta) {
		return false
	}
	for _, e := range list {
		if white {
			if cmd == e || (strings.HasPrefix(cmd, e) && isSpaceByte(cmd[len(e)])) {
				return true
			}
		} else if strings.Contains(cmd, e) {
			return true
		}
	}
	return false
}

/* matchPathPrefix 路径白名单：前缀命中即免审（分隔符归一，Windows 忽略大小写）。 */
func matchPathPrefix(list []string, path string) bool {
	if path == "" {
		return false
	}
	p := filepath.ToSlash(filepath.Clean(path))
	for _, e := range list {
		pre := filepath.ToSlash(filepath.Clean(e))
		if runtime.GOOS == "windows" {
			if strings.HasPrefix(strings.ToLower(p), strings.ToLower(pre)) {
				return true
			}
		} else if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

/* matchMcp server.tool：白名单精确/整站点前缀（点边界），黑名单子串包含。 */
func matchMcp(list []string, white bool, key string) bool {
	if key == "" {
		return false
	}
	for _, e := range list {
		if white {
			if key == e || strings.HasPrefix(key, e+".") {
				return true
			}
		} else if strings.Contains(key, e) {
			return true
		}
	}
	return false
}

/* isSpaceByte 命令词边界字符（空白）。 */
func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' }

/*
dataDirAbs 返回数据目录的绝对路径（进程 cwd 即数据目录，启动时 chdir 过去）。

给路径提示用：模型拿到的必须是能直接喂给 read_file / file:// 的绝对路径。
*/
func dataDirAbs() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	if abs, err := filepath.Abs(wd); err == nil {
		return abs
	}
	return wd
}

/*
ResolveWorkDir 把工作目录配置解析为绝对路径：空 = 数据目录下 workspace/
（模型草稿与命令产物落这里，不与 models.json/sessions/ 等数据文件混放），
相对 = 相对数据目录；目录不存在则创建（terminal 与共享终端的执行目录必须存在）。
*/
func ResolveWorkDir(spec string) string {
	wd, err := os.Getwd() // 进程 cwd 即数据目录（启动时 chdir）
	if err != nil {
		wd = "."
	}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		spec = filepath.Join(wd, "workspace")
	} else if !filepath.IsAbs(spec) {
		spec = filepath.Join(wd, spec) // 相对路径按数据目录解析
	}
	abs, err := filepath.Abs(spec)
	if err != nil {
		return spec
	}
	_ = os.MkdirAll(abs, 0o755)
	return abs
}

/* briefSeg 清单条目的补充段（终端 desc / 标签 title）压平截断，防伪造行与超长。 */
func briefSeg(s string, max int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

/* mcpStatusList 返回启用的 MCP 清单（remind 变更基线与 available 清单用）。 */
func mcpStatusList(fsys osfs.OS) []hooks.StatusMcp {
	f := loadMcpFileOrNil(context.Background(), fsys)
	if f == nil {
		return nil
	}
	out := make([]hooks.StatusMcp, 0, len(f.Servers))
	for _, srv := range f.Servers {
		if !srv.IsEnabled() {
			continue
		}
		out = append(out, hooks.StatusMcp{Name: srv.Name, Desc: srv.Description})
	}
	return out
}

/* mcpOffList 返回已停用 server 名（与 mcpStatusList 互补，启停基线 diff 用）。 */
func mcpOffList(fsys osfs.OS) []string {
	f := loadMcpFileOrNil(context.Background(), fsys)
	if f == nil {
		return nil
	}
	var out []string
	for _, srv := range f.Servers {
		if !srv.IsEnabled() {
			out = append(out, srv.Name)
		}
	}
	return out
}

/* modelOffNames 返回对话槽中被关闭（disabled）的模型名（与 modelStatusList 互补）。 */
func modelOffNames(mc domain.ModelsConfig) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range allModelEntries(mc) {
		if e.Name == "" || !e.Disabled || seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		out = append(out, e.Name)
	}
	return out
}

/*
	modelStatusList 汇总可选对话模型（主槽，名字+视觉能力），供 <models> 段

与资源清单共用。生成类模型不进对话模型清单——它们是「能力槽」，经统一的
media 工具使用，清单在 guide-media。
*/
func modelStatusList(mc domain.ModelsConfig) []hooks.StatusMcp {
	seen := map[string]bool{}
	var out []hooks.StatusMcp
	for _, e := range mc.Main {
		if e.Name == "" || seen[e.Name] || e.Disabled {
			continue
		}
		seen[e.Name] = true
		v := "不支持视觉"
		if e.Vision {
			v = "支持视觉"
		}
		out = append(out, hooks.StatusMcp{Name: e.Name, Desc: "对话槽 · " + v})
	}
	return out
}

/*
	mediaStatusList 汇总三类多媒体能力的生效模型，供 guide-media 与资源

变更使用；未配置的能力给「（未配置）」占位（三种能力固定列出，模型据此
直接回复「当前无 X 能力」，不必试探调用）。
*/
func mediaStatusList(mc domain.MediaConfig) []hooks.StatusMcp {
	kinds := []struct {
		name    string
		entries []domain.ModelEntry
	}{
		{"图片生成", mc.Image},
		{"语音合成", mc.Audio},
		{"视频生成", mc.Video},
	}
	out := make([]hooks.StatusMcp, 0, len(kinds))
	for _, k := range kinds {
		model := "（未启用）"
		if e := domain.ActiveSlot(k.entries); e != nil && e.Name != "" {
			model = e.Name
		}
		out = append(out, hooks.StatusMcp{Name: k.name, Desc: model})
	}
	return out
}
