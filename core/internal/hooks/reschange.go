/*
reschange 是 remind hook 的变更段：轮首对比 session 资源基线
（skills/tools/mcps/models/media/apps/memory/projects/callbacks/caps），有变化
才产出按资源类别分标签的变更记录（<capability_change> / <tool_change> /
<skill_change> / <mcp_change> / <model_change> / <media_change> / <app_change> /
<callback_change> / <memory_change>），由 remind.OnStart 汇总为
<resource_change> 消息与 resource.change 事件。

每个标签里：变更条目（"- " 开头）+ 该类别的变更后可用清单（available_* 一行，
只列名字，描述在 system 提示词/tool-guide 里）。基线（ResSnapshot）持久化
随 session：sessionstore 落盘、restoreFrom 还原，重启不重复报。首轮只建基线
不 diff（迁移/新建会话不算变更）。旧格式基线（V 不等）视为未建，静默重建。

追加式上下文原则：所有状态变化如实记录——能力关闭时，其辖下的技能/工具/
记忆/快应用/回调在各自的标签里逐条报告停用或移除；重新开启时同样如实报告
恢复。不做基线冻结。
*/
package hooks

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/xuanlv2002/ezloop/ext/fs"
	"github.com/xuanlv2002/ezloop/ext/hook/skill"

	"ezharness/core/internal/builtinskill"
	"ezharness/core/internal/callback"
	"ezharness/core/internal/capability"
	"ezharness/core/internal/quickapp"
)

/* StatusMcp 是状态基线与 available 清单用的 MCP 服务摘要。 */
type StatusMcp struct {
	Name string
	Desc string
}

/* StatusApp 是快应用基线与 available 清单摘要。 */
type StatusApp struct {
	Name        string
	Title       string
	Version     string
	Description string
	Callable    bool
}

/* ResChangeSection 是一个资源类别的变更段：Tag 为标签名（如 skill_change），Lines 为正文行。 */
type ResChangeSection struct {
	Tag   string   `json:"tag"`
	Lines []string `json:"lines"`
}

/* 各类别的标签名。 */
const (
	TagCapabilityChange = "capability_change"
	TagToolChange       = "tool_change"
	TagSkillChange      = "skill_change"
	TagMcpChange        = "mcp_change"
	TagModelChange      = "model_change"
	TagMediaChange      = "media_change"
	TagAppChange        = "app_change"
	TagCallbackChange   = "callback_change"
	TagMemoryChange     = "memory_change"
)

/* disabledCaps 返回当前关闭的能力 id（h.caps 未注入时视为全开）。 */
func (h *Remind) disabledCaps() []string {
	if h.caps == nil {
		return nil
	}
	enabled := h.caps()
	var off []string
	for _, d := range capability.Defs() {
		if !slices.Contains(enabled, d.ID) {
			off = append(off, d.ID)
		}
	}
	return off
}

func (h *Remind) buildChanges(ctx context.Context) []ResChangeSection {
	var off []string
	if h.disabled != nil {
		off = h.disabled()
	}
	isOff := func(path string) bool { return slices.Contains(off, skill.DirOf(path)) }
	disabledCaps := h.disabledCaps()
	capOn := func(id string) bool { return capability.IsEnabled(disabledCaps, id) }
	enabledCaps := capability.EnabledIDs(disabledCaps)

	prev := h.store.ResSnap()
	hasPrev := prev != nil && prev.V == resSnapV

	var sections []ResChangeSection
	add := func(tag string, lines []string) {
		if len(lines) > 0 {
			sections = append(sections, ResChangeSection{Tag: tag, Lines: lines})
		}
	}

	// ── 能力开关 ──
	if hasPrev {
		items := diffCapabilities(prev.Caps, enabledCaps)
		if len(items) > 0 {
			items = append(items, "enabled_capabilities: "+joinOrNone(enableNames(enabledCaps)))
			add(TagCapabilityChange, items)
		}
	}

	// ── 工具：以 agent 实际工具表为基线，启停能力会带来工具的增删 ──
	var tools []string
	if h.toolList != nil {
		tools = slices.Clone(h.toolList())
		sort.Strings(tools)
	}
	if hasPrev {
		var lines []string
		var added, removed []string
		for _, t := range tools {
			if !slices.Contains(prev.Tools, t) {
				added = append(added, t)
			}
		}
		for _, t := range prev.Tools {
			if !slices.Contains(tools, t) {
				removed = append(removed, t)
			}
		}
		if len(added) > 0 {
			lines = append(lines, "- 开启工具 "+strings.Join(added, "、"))
		}
		if len(removed) > 0 {
			lines = append(lines, "- 关闭工具 "+strings.Join(removed, "、"))
		}
		if len(lines) > 0 {
			lines = append(lines, "available_tools: "+joinOrNone(tools))
			add(TagToolChange, lines)
		}
	}

	// ── 技能：内建全量（能力关闭的内建技能记为停用）+ 用户技能，启停分列 ──
	type skillRow struct {
		name, desc string
		off        bool
	}
	var rows []skillRow
	for _, s := range builtinskill.AllSkills() {
		dir := skill.DirOf(s.Path)
		capOff := false
		if id := capability.SkillCapability(dir); id != "" && !capOn(id) {
			capOff = true
		}
		rows = append(rows, skillRow{name: s.Name, desc: s.Description, off: capOff || isOff(s.Path)})
	}
	if loaded, err := skill.LoadDir(ctx, h.fsys, SkillsDir); err == nil {
		for _, s := range loaded {
			if slices.ContainsFunc(rows, func(x skillRow) bool { return x.name == s.Name }) {
				continue
			}
			rows = append(rows, skillRow{name: s.Name, desc: s.Description, off: isOff(s.Path)})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	var onNames, offNames []string
	descOf := map[string]string{}
	for _, r := range rows {
		if r.off {
			offNames = append(offNames, r.name)
			continue
		}
		onNames = append(onNames, r.name)
		descOf[r.name] = r.desc
	}
	if hasPrev {
		d := diffToggleSet(prev.Skills, prev.SkillsOff, onNames, offNames)
		lines := d.lines("技能", func(name string) string { return descOf[name] })
		if len(lines) > 0 {
			lines = append(lines, "available_skills: "+joinOrNone(onNames))
			if len(offNames) > 0 {
				lines = append(lines, "disabled_skills: "+strings.Join(offNames, "、"))
			}
			add(TagSkillChange, lines)
		}
	}

	// ── MCP 服务 ──
	var mcps []StatusMcp
	var mcpsOff []string
	if h.mcpList != nil {
		mcps = h.mcpList()
		sort.Slice(mcps, func(i, j int) bool { return mcps[i].Name < mcps[j].Name })
		if h.mcpOff != nil {
			mcpsOff = notIn(h.mcpOff(), names(mcps))
			sort.Strings(mcpsOff)
		}
	}
	if hasPrev {
		d := diffToggleSet(prev.Mcps, prev.McpsOff, names(mcps), mcpsOff)
		md := map[string]string{}
		for _, m := range mcps {
			md[m.Name] = m.Desc
		}
		lines := d.lines("MCP 服务", func(name string) string { return md[name] })
		if len(lines) > 0 {
			lines = append(lines, "available_mcps: "+joinOrNone(names(mcps)))
			if len(mcpsOff) > 0 {
				lines = append(lines, "disabled_mcps: "+strings.Join(mcpsOff, "、"))
			}
			add(TagMcpChange, lines)
		}
	}

	// ── 可选模型 + 主模型切换 ──
	var models []StatusMcp
	var modelsOff []string
	if h.modelList != nil {
		models = h.modelList()
		sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
		if h.modelOff != nil {
			modelsOff = notIn(h.modelOff(), names(models))
			sort.Strings(modelsOff)
		}
	}
	curModel := ""
	if h.model != nil {
		curModel = h.model()
	}
	if hasPrev {
		var lines []string
		if prev.Model != "" && curModel != "" && curModel != prev.Model {
			lines = append(lines, "- 切换模型到 "+curModel)
		}
		d := diffToggleSet(prev.Models, prev.ModelsOff, names(models), modelsOff)
		md := map[string]string{}
		for _, m := range models {
			md[m.Name] = m.Desc
		}
		lines = append(lines, d.lines("模型", func(name string) string { return md[name] })...)
		if len(lines) > 0 {
			lines = append(lines, "available_models: "+joinOrNone(names(models)))
			if len(modelsOff) > 0 {
				lines = append(lines, "disabled_models: "+strings.Join(modelsOff, "、"))
			}
			add(TagModelChange, lines)
		}
	}

	// ── 多媒体：能力关闭时签名置空（如实报告停用），重新开启报告恢复 ──
	var mediaList []StatusMcp
	var mediaSigs []string
	if capOn(capability.Media) {
		if h.media != nil {
			mediaList = h.media()
		}
		for _, m := range mediaList {
			mediaSigs = append(mediaSigs, m.Name+"|"+m.Desc)
		}
	}
	if hasPrev {
		items := diffMediaSignatures(prev.Media, mediaSigs)
		if len(items) > 0 {
			lines := bulletize(items)
			if len(mediaList) > 0 {
				parts := make([]string, 0, len(mediaList))
				for _, m := range mediaList {
					parts = append(parts, m.Name+"="+descOrNone(m.Desc))
				}
				lines = append(lines, "available_media: "+strings.Join(parts, "；"))
			}
			add(TagMediaChange, lines)
		}
	}

	// ── 长期记忆 / 项目记忆：能力关闭时签名置空 ──
	var memSigs, projSigs []string
	if capOn(capability.Memory) {
		memSigs = memorySignatures(ctx, h.fsys)
		projSigs = projectSignatures(ctx, h.fsys)
	}
	if hasPrev {
		var lines []string
		lines = append(lines, bulletize(diffMemorySignatures(prev.Memory, memSigs))...)
		lines = append(lines, bulletize(diffProjectSignatures(prev.Projects, projSigs))...)
		add(TagMemoryChange, lines)
	}

	// ── 快应用：能力关闭时签名置空 ──
	var appSigs []string
	var apps []StatusApp
	if capOn(capability.Apps) {
		for _, a := range quickapp.Scan(ctx, h.fsys) {
			apps = append(apps, StatusApp{Name: a.Name, Title: a.Title, Version: a.Version,
				Description: a.Description, Callable: a.Callable})
			appSigs = append(appSigs, appSignature(a))
		}
	}
	if hasPrev {
		items := diffAppSignatures(prev.Apps, appSigs)
		if len(items) > 0 {
			lines := bulletize(items)
			appNames := make([]string, 0, len(apps))
			for _, a := range apps {
				appNames = append(appNames, a.Name)
			}
			lines = append(lines, "available_apps: "+joinOrNone(appNames))
			add(TagAppChange, lines)
		}
	}

	// ── 定时回调（运行态不进签名；已完成的一次性任务不进清单） ──
	var callbacks []callback.Task
	var callbackSigs []string
	if capOn(capability.Callbacks) {
		for _, t := range callback.LoadTasks(ctx, h.fsys) {
			if t.Finished() {
				continue
			}
			callbacks = append(callbacks, t)
			callbackSigs = append(callbackSigs, t.Signature())
		}
	}
	if hasPrev {
		items := diffCallbackSignatures(prev.Callbacks, callbackSigs)
		if len(items) > 0 {
			lines := bulletize(items)
			if len(callbacks) == 0 {
				lines = append(lines, "available_callbacks: （无）")
			} else {
				var cs []string
				for _, t := range callbacks {
					c := "[" + t.ID + "] " + oneLine(t.Title, 80) + " - " + t.Schedule.Summary()
					if !t.Enabled {
						c += "（停用）"
					}
					cs = append(cs, c)
				}
				lines = append(lines, "available_callbacks: "+strings.Join(cs, "；"))
			}
			add(TagCallbackChange, lines)
		}
	}

	// 推进基线（如实记录当前状态，不做冻结）
	h.store.SetResSnap(&ResSnapshot{V: resSnapV, Skills: onNames, SkillsOff: offNames, Tools: tools,
		Mcps: names(mcps), McpsOff: mcpsOff, Models: names(models), ModelsOff: modelsOff,
		Media: mediaSigs, Model: curModel, Memory: memSigs, Projects: projSigs, Apps: appSigs, Callbacks: callbackSigs, Caps: enabledCaps})
	return sections
}

/* enableNames 把能力 id 映射为中文名。 */
func enableNames(ids []string) []string {
	var out []string
	for _, id := range ids {
		if d := capability.Find(id); d != nil {
			out = append(out, d.Name)
		} else {
			out = append(out, id)
		}
	}
	return out
}

/* joinOrNone 名字列表顿号连接（空给"（无）"）。 */
func joinOrNone(names []string) string {
	if len(names) == 0 {
		return "（无）"
	}
	return strings.Join(names, "、")
}

/* bulletize 给每条变更前加 "- " 前缀（便于阅读，也兼容前端按行解析）。 */
func bulletize(items []string) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it == "" {
			continue
		}
		out = append(out, "- "+it)
	}
	return out
}

/* flattenResChange 把标签段展平为条目数组（兼容旧调用方；事件现在发段对象）。 */
func flattenResChange(sections []ResChangeSection) []string {
	var out []string
	for _, s := range sections {
		out = append(out, s.Lines...)
	}
	return out
}

/*
diffMediaSignatures 对比多媒体能力签名（"能力|生效模型"）：未配置→配置
= 启用能力；配置→未配置 = 停用能力；模型变化 = 切换模型。
*/
func diffMediaSignatures(oldS, newS []string) []string {
	parts := func(s string) []string { return strings.SplitN(s, "|", 2) }
	modelOf := func(p []string) string {
		if len(p) > 1 {
			return p[1]
		}
		return ""
	}
	active := func(m string) bool { return m != "" && m != "（未配置）" && m != "（未启用）" }
	var out []string
	for _, s := range newS {
		p := parts(s)
		if i := slices.IndexFunc(oldS, func(o string) bool { return parts(o)[0] == p[0] }); i >= 0 {
			old := parts(oldS[i])
			om, nm := modelOf(old), modelOf(p)
			switch {
			case om == nm:
			case !active(om) && active(nm):
				out = append(out, "启用"+p[0]+"能力（"+nm+"）")
			case active(om) && !active(nm):
				out = append(out, "停用"+p[0]+"能力（原 "+om+"）")
			case active(om) && active(nm):
				out = append(out, "切换"+p[0]+"模型到 "+nm+"（原 "+om+"）")
			}
		} else if active(modelOf(p)) {
			out = append(out, "启用"+p[0]+"能力（"+modelOf(p)+"）")
		}
	}
	for _, s := range oldS {
		p := parts(s)
		if slices.ContainsFunc(newS, func(n string) bool { return parts(n)[0] == p[0] }) {
			continue
		}
		if active(modelOf(p)) {
			out = append(out, "停用"+p[0]+"能力（原 "+modelOf(p)+"）")
		}
	}
	return out
}

/* appSignature 生成应用基线签名（描述放最后，允许含分隔符）。 */
func appSignature(a quickapp.Info) string {
	callable := "0"
	if a.Callable {
		callable = "1"
	}
	callbacks := make([]string, 0, len(a.Callbacks))
	for _, c := range a.Callbacks {
		callbacks = append(callbacks, c.Name+"="+c.Method+" "+strings.ReplaceAll(c.URL, "|", " "))
	}
	title := strings.ReplaceAll(a.Title, "|", " ")
	return strings.Join([]string{a.Name, title, a.Version, callable, strings.Join(callbacks, ","), a.Description}, "|")
}

/*
diffAppSignatures 对比应用签名：新增/移除按 id，标题/版本/描述/可调用性
变化记为更新。渲染 "新增快应用 id（标题）" 等完整短语。
*/
func diffAppSignatures(oldS, newS []string) []string {
	parts := func(s string) []string { return strings.SplitN(s, "|", 6) }
	label := func(p []string) string {
		if len(p) > 1 && p[1] != "" && p[1] != p[0] {
			return p[0] + "（" + p[1] + "）"
		}
		return p[0]
	}
	var out []string
	for _, s := range newS {
		p := parts(s)
		if i := slices.IndexFunc(oldS, func(o string) bool { return parts(o)[0] == p[0] }); i >= 0 {
			if oldS[i] != s {
				out = append(out, "更新快应用 "+label(p))
			}
			continue
		}
		out = append(out, "新增快应用 "+label(p))
	}
	for _, s := range oldS {
		p := parts(s)
		if !slices.ContainsFunc(newS, func(n string) bool { return parts(n)[0] == p[0] }) {
			out = append(out, "移除快应用 "+label(p))
		}
	}
	return out
}

/*
diffCallbackSignatures 对比定时回调签名：新增/移除按 ID，标题/计划/目标/
内容变化记为更新；仅启停位变化时渲染「启用/停用定时回调」。
*/
func diffCallbackSignatures(oldS, newS []string) []string {
	parts := func(s string) []string { return strings.SplitN(s, "|", 7) }
	label := func(p []string) string {
		if len(p) > 1 && p[1] != "" {
			return p[1]
		}
		return p[0]
	}
	enabledOnly := func(a, b []string) bool {
		if len(a) != 7 || len(b) != 7 {
			return false
		}
		for i := range a {
			if i == 3 {
				continue
			}
			if a[i] != b[i] {
				return false
			}
		}
		return a[3] != b[3]
	}
	var out []string
	for _, s := range newS {
		p := parts(s)
		i := slices.IndexFunc(oldS, func(o string) bool { return parts(o)[0] == p[0] })
		if i < 0 {
			out = append(out, "新增定时回调 "+label(p))
			continue
		}
		old := parts(oldS[i])
		if oldS[i] == s {
			continue
		}
		if enabledOnly(old, p) {
			if p[3] == "1" {
				out = append(out, "启用定时回调 "+label(p))
			} else {
				out = append(out, "停用定时回调 "+label(p))
			}
			continue
		}
		out = append(out, "更新定时回调 "+label(p))
	}
	for _, s := range oldS {
		p := parts(s)
		if !slices.ContainsFunc(newS, func(n string) bool { return parts(n)[0] == p[0] }) {
			out = append(out, "移除定时回调 "+label(p))
		}
	}
	return out
}

/* memorySignatures 收集 user/soul 条目签名（"目标 id|text"，text 压平单行）。 */
func memorySignatures(ctx context.Context, fsys fs.FileSystem) []string {
	var out []string
	for _, t := range []struct {
		name string
		path string
	}{
		{"user", UserJson},
		{"soul", SoulJson},
	} {
		items, err := LoadItems(ctx, fsys, t.path)
		if err != nil {
			continue // 读失败不挡变更检测
		}
		for _, it := range items {
			out = append(out, t.name+" "+it.ID+"|"+strings.ReplaceAll(strings.ReplaceAll(it.Text, "\r", ""), "\n", " "))
		}
	}
	return out
}

/*
	projectSignatures 收集项目签名（"id|name|description|内容字节数"）——

名称、描述与记忆全文变化都能 diff 出（记忆页手动编辑同样触发）。
*/
func projectSignatures(ctx context.Context, fsys fs.FileSystem) []string {
	projects, err := LoadProjects(ctx, fsys)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(projects))
	for _, p := range projects {
		n := -1
		if data, rerr := fsys.Read(ctx, ProjectContentPath(p.ID)); rerr == nil {
			n = len(data)
		}
		out = append(out, fmt.Sprintf("%s|%s|%s|%d", p.ID, p.Name, p.Description, n))
	}
	return out
}

/*
diffMemorySignatures 对比记忆条目签名：签名键 = 目标+id，文本不同 =
更新；新增/移除按键。渲染 "新增记忆 user u8：…"（前端通知按"记忆"前缀识别）。
*/
func diffMemorySignatures(oldS, newS []string) []string {
	key := func(s string) string { return s[:strings.Index(s, "|")] }
	text := func(s string) string { return s[strings.Index(s, "|")+1:] }
	var out []string
	for _, s := range newS {
		k := key(s)
		if i := slices.IndexFunc(oldS, func(o string) bool { return key(o) == k }); i >= 0 {
			if text(oldS[i]) != text(s) {
				out = append(out, "更新记忆 "+k+"："+oneLine(text(s), 80))
			}
			continue
		}
		out = append(out, "新增记忆 "+k+"："+oneLine(text(s), 80))
	}
	for _, s := range oldS {
		k := key(s)
		if !slices.ContainsFunc(newS, func(n string) bool { return key(n) == k }) {
			out = append(out, "移除记忆 "+k)
		}
	}
	return out
}

/* diffProjectSignatures 对比项目签名（条目带名称与描述）。 */
func diffProjectSignatures(oldS, newS []string) []string {
	parts := func(s string) []string { return strings.SplitN(s, "|", 4) }
	var out []string
	for _, s := range newS {
		p := parts(s)
		if i := slices.IndexFunc(oldS, func(o string) bool { return parts(o)[0] == p[0] }); i >= 0 {
			if oldS[i] != s {
				out = append(out, "更新项目记忆 "+p[1]+"（"+p[2]+"）")
			}
			continue
		}
		out = append(out, "新增项目记忆 "+p[1]+"（"+p[2]+"）")
	}
	for _, s := range oldS {
		p := parts(s)
		if !slices.ContainsFunc(newS, func(n string) bool { return parts(n)[0] == p[0] }) {
			out = append(out, "移除项目记忆 "+p[0])
		}
	}
	return out
}

/*
diffCapabilities 对比能力开关：关闭/开启能力产出完整告知条目
（关闭/恢复：工具、技能、指南）。
*/
func diffCapabilities(oldOn, newOn []string) []string {
	var out []string
	for _, d := range capability.Defs() {
		if d.Locked {
			continue // 基础能力不可切换，旧基线没有这项也不当作变更
		}
		was, now := slices.Contains(oldOn, d.ID), slices.Contains(newOn, d.ID)
		if was == now {
			continue
		}
		var parts []string
		if len(d.Tools) > 0 {
			if now {
				parts = append(parts, "工具 "+strings.Join(d.Tools, "、")+" 已恢复")
			} else {
				parts = append(parts, "工具 "+strings.Join(d.Tools, "、")+" 已移除")
			}
		}
		if len(d.Skills) > 0 {
			if now {
				parts = append(parts, "技能 "+strings.Join(d.Skills, "、")+" 已恢复")
			} else {
				parts = append(parts, "技能 "+strings.Join(d.Skills, "、")+" 已关闭")
			}
		}
		if len(d.Prompts) > 0 {
			if now {
				parts = append(parts, "指南 "+strings.Join(d.Prompts, "、")+" 已恢复")
			} else {
				parts = append(parts, "指南 "+strings.Join(d.Prompts, "、")+" 已停用")
			}
		}
		verb := "开启能力 "
		if !now {
			verb = "关闭能力 "
		}
		out = append(out, "- "+verb+d.Name+"（"+strings.Join(parts, "；")+"）")
	}
	return out
}

/* names 取摘要清单的名字序列（基线 diff 用）。 */
func names(list []StatusMcp) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = s.Name
	}
	return out
}

/* notIn 返回 src 中不在 exclude 里的名字（同一模型可能多槽出现：任一可用即算启用）。 */
func notIn(src, exclude []string) []string {
	var out []string
	for _, s := range src {
		if !slices.Contains(exclude, s) {
			out = append(out, s)
		}
	}
	return out
}

/*
toggleDiff 是启用清单 + 停用名单的一次对比结果：新增（启用/已停用）、
启用、停用、移除。
*/
type toggleDiff struct {
	addedOn, addedOff, enabled, disabled, removed []string
}

/*
diffToggleSet 对比启用清单 + 停用名单：两个旧名单都没有 = 新增；启用→停用 =
停用；停用→启用 = 启用；旧名单有而新名单全无 = 移除。
*/
func diffToggleSet(oldOn, oldOff, newOn, newOff []string) *toggleDiff {
	known := append(slices.Clone(oldOn), oldOff...)
	all := append(slices.Clone(newOn), newOff...)
	d := &toggleDiff{}
	for _, n := range all {
		switch {
		case !slices.Contains(known, n):
			if slices.Contains(newOff, n) {
				d.addedOff = append(d.addedOff, n)
			} else {
				d.addedOn = append(d.addedOn, n)
			}
		case slices.Contains(oldOn, n) && slices.Contains(newOff, n):
			d.disabled = append(d.disabled, n)
		case slices.Contains(oldOff, n) && slices.Contains(newOn, n):
			d.enabled = append(d.enabled, n)
		}
	}
	for _, n := range known {
		if !slices.Contains(all, n) {
			d.removed = append(d.removed, n)
		}
	}
	return d
}

/*
lines 渲染为带 "- " 前缀的变更条目：新增/移除/启用/停用 + 类别；启用与新增
启用时附一句简短描述（descOf 可为 nil）；停用的新增项标「（已停用）」。
*/
func (d *toggleDiff) lines(label string, descOf func(name string) string) []string {
	var out []string
	withDesc := func(name string) string {
		if descOf != nil {
			if desc := oneLine(descOf(name), 80); desc != "" {
				return name + "：" + desc
			}
		}
		return name
	}
	for _, n := range d.addedOn {
		out = append(out, "- 新增"+label+" "+withDesc(n))
	}
	for _, n := range d.addedOff {
		out = append(out, "- 新增"+label+" "+n+"（已停用）")
	}
	for _, n := range d.enabled {
		out = append(out, "- 启用"+label+" "+withDesc(n))
	}
	for _, n := range d.disabled {
		out = append(out, "- 停用"+label+" "+n)
	}
	for _, n := range d.removed {
		out = append(out, "- 移除"+label+" "+n)
	}
	return out
}

/* diffToggleNames 产出纯条目列表（兼容旧测试用）。 */
func diffToggleNames(oldOn, oldOff, newOn, newOff []string, label string) []string {
	d := diffToggleSet(oldOn, oldOff, newOn, newOff)
	var out []string
	for _, n := range d.addedOn {
		out = append(out, "新增"+label+" "+n)
	}
	for _, n := range d.addedOff {
		out = append(out, "新增"+label+" "+n+"（已停用）")
	}
	for _, n := range d.enabled {
		out = append(out, "启用"+label+" "+n)
	}
	for _, n := range d.disabled {
		out = append(out, "停用"+label+" "+n)
	}
	for _, n := range d.removed {
		out = append(out, "移除"+label+" "+n)
	}
	return out
}
