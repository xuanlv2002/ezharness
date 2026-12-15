/*
reschange 是 remind hook 的变更段：轮首对比 session 资源基线
（skills/mcps/models/media/apps/memory/projects/callbacks/caps），有变化才产出
按类别分组的变更条目（由 remind.OnStart 汇总为 <resource_change> 消息与
resource.change 事件，并只附「本轮有变化的类别」的变更后清单）。

基线（ResSnapshot）持久化随 session：sessionstore 落盘、restoreFrom
还原，重启不重复报。首轮只建基线不 diff（迁移/新建会话不算变更）。

能力开关基线规则（防误报）：
  - 能力关闭时，它辖下的资源（长期记忆/项目记忆/快应用/回调/多媒体）基线
    保持冻结（沿用上一版），不重新采集不 diff；重新开启能力的那一轮同样不
    diff（只报能力开启本身），并按当前状态刷新基线。关闭再开启不会把既有
    条目整批误报成「新增」。
  - 内建技能按全量（含能力已关闭的）记基线，保证启停连续；本轮启停能力所辖
    的技能不进技能 diff（能力条目已经说明了工具/技能/指南的恢复与下线）。
  - 技能/MCP/可选模型按启用清单 + 停用名单分列（区分新增/移除与启用/停用）；
    多媒体按 "能力|生效模型" 签名对比；旧格式基线（V 不等）视为未建，静默重建。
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

/* 变更组 kind（前端按条目前缀着色，kind 供调试与语义识别）。 */
const (
	resKindCapability = "capability"
	resKindSkill      = "skill"
	resKindMcp        = "mcp"
	resKindModel      = "model"
	resKindModelList  = "models"
	resKindMedia      = "media"
	resKindMemory     = "memory"
	resKindProject    = "project"
	resKindApp        = "app"
	resKindCallback   = "callback"
)

/*
ResChangeGroup 是一类资源的变更集合：<resource_change> 消息按组渲染（## 标题），
事件侧展平为条目数组下发给前端。
*/
type ResChangeGroup struct {
	Kind  string   `json:"kind"`
	Title string   `json:"title"`
	Items []string `json:"items"`
}

/* resChanged 标记本轮哪些类别的清单有变化（只有变化的类别才进「变更后清单」）。 */
type resChanged struct {
	skills, mcps, models, media, apps, callbacks bool
}

/* resChangeLists 是 resource_change 附带的变更后清单（启用项带信息；停用项只列名）。 */
type resChangeLists struct {
	skills, mcps, models, media   []StatusMcp
	skillsOff, mcpsOff, modelsOff []string
	apps                          []StatusApp
	callbacks                     []callback.Task
	changed                       resChanged
}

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

func (h *Remind) buildChanges(ctx context.Context) (groups []ResChangeGroup, lists resChangeLists) {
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

	// ── 能力开关 ──
	var toggled map[string]bool
	if hasPrev {
		var items []string
		items, toggled = diffCapabilities(prev.Caps, enabledCaps)
		if len(items) > 0 {
			groups = append(groups, ResChangeGroup{Kind: resKindCapability, Title: "能力", Items: items})
		}
	}
	if toggled == nil {
		toggled = map[string]bool{}
	}

	// ── 技能：全量（含能力关闭的内建技能）记基线，保证启停连续 ──
	type skillRow struct {
		name, desc, capID string
		off, capOff       bool
	}
	var rows []skillRow
	for _, s := range builtinskill.AllSkills() {
		dir := skill.DirOf(s.Path)
		capID := capability.SkillCapability(dir)
		capOff := capID != "" && !capOn(capID)
		rows = append(rows, skillRow{name: s.Name, desc: s.Description, capID: capID, off: capOff || isOff(s.Path), capOff: capOff})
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
	byName := make(map[string]skillRow, len(rows))
	var onNames, offNames []string
	for _, s := range rows {
		byName[s.name] = s
		if s.off {
			offNames = append(offNames, s.name)
			if !s.capOff {
				lists.skillsOff = append(lists.skillsOff, s.name)
			}
			continue
		}
		onNames = append(onNames, s.name)
		lists.skills = append(lists.skills, StatusMcp{Name: s.name, Desc: s.desc})
	}
	if hasPrev {
		d := diffToggleSet(prev.Skills, prev.SkillsOff, onNames, offNames)
		d.exclude(func(name string) bool {
			s := byName[name]
			return s.capOff || (s.capID != "" && toggled[s.capID])
		})
		if items := d.items("技能", func(name string) string { return byName[name].desc }); len(items) > 0 {
			groups = append(groups, ResChangeGroup{Kind: resKindSkill, Title: "技能", Items: items})
			lists.changed.skills = true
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
		descOf := map[string]string{}
		for _, m := range mcps {
			descOf[m.Name] = m.Desc
		}
		if items := d.items("MCP 服务", func(name string) string { return descOf[name] }); len(items) > 0 {
			groups = append(groups, ResChangeGroup{Kind: resKindMcp, Title: "MCP 服务", Items: items})
			lists.changed.mcps = true
		}
	}
	lists.mcps, lists.mcpsOff = mcps, mcpsOff

	// ── 可选模型 ──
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
	if hasPrev {
		d := diffToggleSet(prev.Models, prev.ModelsOff, names(models), modelsOff)
		descOf := map[string]string{}
		for _, m := range models {
			descOf[m.Name] = m.Desc
		}
		if items := d.items("可选模型", func(name string) string { return descOf[name] }); len(items) > 0 {
			groups = append(groups, ResChangeGroup{Kind: resKindModelList, Title: "可选模型", Items: items})
			lists.changed.models = true
		}
	}
	lists.models, lists.modelsOff = models, modelsOff

	// ── 主模型切换 ──
	curModel := ""
	if h.model != nil {
		curModel = h.model()
	}
	if hasPrev && prev.Model != "" && curModel != "" && curModel != prev.Model {
		groups = append(groups, ResChangeGroup{Kind: resKindModel, Title: "主模型", Items: []string{"切换模型到 " + curModel}})
	}

	// ── 多媒体：能力开启才采集；能力启停轮不 diff，关闭时基线冻结 ──
	mediaSigs := prevMedia(prev, hasPrev)
	if capOn(capability.Media) {
		lists.media = nil
		if h.media != nil {
			lists.media = h.media()
		}
		cur := make([]string, 0, len(lists.media))
		for _, m := range lists.media {
			cur = append(cur, m.Name+"|"+m.Desc)
		}
		if hasPrev && !toggled[capability.Media] {
			if items := diffMediaSignatures(prev.Media, cur); len(items) > 0 {
				groups = append(groups, ResChangeGroup{Kind: resKindMedia, Title: "多媒体", Items: items})
				lists.changed.media = true
			}
		}
		mediaSigs = cur
	}

	// ── 长期记忆 / 项目记忆 ──
	memSigs, projSigs := prevMemory(prev, hasPrev)
	if capOn(capability.Memory) {
		memSigs = memorySignatures(ctx, h.fsys)
		projSigs = projectSignatures(ctx, h.fsys)
		if hasPrev && !toggled[capability.Memory] {
			if items := diffMemorySignatures(prev.Memory, memSigs); len(items) > 0 {
				groups = append(groups, ResChangeGroup{Kind: resKindMemory, Title: "记忆", Items: items})
			}
			if items := diffProjectSignatures(prev.Projects, projSigs); len(items) > 0 {
				groups = append(groups, ResChangeGroup{Kind: resKindProject, Title: "项目记忆", Items: items})
			}
		}
	}

	// ── 快应用 ──
	appSigs := prevApps(prev, hasPrev)
	if capOn(capability.Apps) {
		scan := quickapp.Scan(ctx, h.fsys)
		lists.apps = lists.apps[:0]
		appSigs = make([]string, 0, len(scan))
		for _, a := range scan {
			lists.apps = append(lists.apps, StatusApp{Name: a.Name, Title: a.Title, Version: a.Version,
				Description: a.Description, Callable: a.Callable})
			appSigs = append(appSigs, appSignature(a))
		}
		if hasPrev && !toggled[capability.Apps] {
			if items := diffAppSignatures(prev.Apps, appSigs); len(items) > 0 {
				groups = append(groups, ResChangeGroup{Kind: resKindApp, Title: "快应用", Items: items})
				lists.changed.apps = true
			}
		}
	}

	// ── 定时回调（运行态不进签名；已完成的一次性任务不进清单） ──
	callbackSigs := prevCallbacks(prev, hasPrev)
	if capOn(capability.Callbacks) {
		lists.callbacks = lists.callbacks[:0]
		callbackSigs = make([]string, 0)
		for _, t := range callback.LoadTasks(ctx, h.fsys) {
			if t.Finished() {
				continue
			}
			lists.callbacks = append(lists.callbacks, t)
			callbackSigs = append(callbackSigs, t.Signature())
		}
		if hasPrev && !toggled[capability.Callbacks] {
			if items := diffCallbackSignatures(prev.Callbacks, callbackSigs); len(items) > 0 {
				groups = append(groups, ResChangeGroup{Kind: resKindCallback, Title: "定时回调", Items: items})
				lists.changed.callbacks = true
			}
		}
	}

	// 推进基线（冻结语义由上面的分支保证）
	h.store.SetResSnap(&ResSnapshot{V: resSnapV, Skills: onNames, SkillsOff: offNames,
		Mcps: names(mcps), McpsOff: mcpsOff, Models: names(models), ModelsOff: modelsOff,
		Media: mediaSigs, Model: curModel, Memory: memSigs, Projects: projSigs, Apps: appSigs, Callbacks: callbackSigs, Caps: enabledCaps})
	return groups, lists
}

/* prevMedia/prevMemory/prevApps/prevCallbacks 取上一版基线（无基线时为空），供能力关闭/启停轮冻结沿用。 */
func prevMedia(p *ResSnapshot, ok bool) []string {
	if ok {
		return p.Media
	}
	return nil
}
func prevMemory(p *ResSnapshot, ok bool) ([]string, []string) {
	if ok {
		return p.Memory, p.Projects
	}
	return nil, nil
}
func prevApps(p *ResSnapshot, ok bool) []string {
	if ok {
		return p.Apps
	}
	return nil
}
func prevCallbacks(p *ResSnapshot, ok bool) []string {
	if ok {
		return p.Callbacks
	}
	return nil
}

/* flattenResChange 把分组变更展平为条目数组（resource.change 事件与前端同源）。 */
func flattenResChange(groups []ResChangeGroup) []string {
	var out []string
	for _, g := range groups {
		out = append(out, g.Items...)
	}
	return out
}

/*
diffMediaSignatures 对比多媒体能力签名（"能力|生效模型"）：未配置→配置
= 启用能力；配置→未配置 = 关闭能力；模型变化 = 切换模型。三种能力固定
存在，首轮基线不报。
*/
func diffMediaSignatures(oldS, newS []string) []string {
	parts := func(s string) []string { return strings.SplitN(s, "|", 2) }
	modelOf := func(p []string) string {
		if len(p) > 1 {
			return p[1]
		}
		return ""
	}
	var out []string
	for _, s := range newS {
		p := parts(s)
		if i := slices.IndexFunc(oldS, func(o string) bool { return parts(o)[0] == p[0] }); i >= 0 {
			old := parts(oldS[i])
			om, nm := modelOf(old), modelOf(p)
			switch {
			case om == nm:
			case om == "" || om == "（未配置）" || om == "（未启用）":
				out = append(out, "启用"+p[0]+"能力（"+nm+"）")
			case nm == "" || nm == "（未配置）" || nm == "（未启用）":
				out = append(out, "关闭"+p[0]+"能力")
			default:
				out = append(out, "切换"+p[0]+"模型到 "+nm+"（原 "+om+"）")
			}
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
更新；新增/移除按键。渲染 "新增记忆 user u8：…"（与 skill/mcp 条目
同格式，前端变更卡与通知按"记忆"前缀识别）。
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
diffCapabilities 对比能力开关：关闭/开启能力产出追加告知条目，并返回本轮
发生开关的能力 id 集合（供各类资源过滤/冻结用）。已存在会话的 system
不会重建，经 resource_change 告知工具、技能、提示段已移除或恢复。
*/
func diffCapabilities(oldOn, newOn []string) ([]string, map[string]bool) {
	toggled := map[string]bool{}
	var out []string
	for _, d := range capability.Defs() {
		if d.Locked {
			continue // 基础能力不可切换，旧基线没有这项也不当作变更
		}
		was, now := slices.Contains(oldOn, d.ID), slices.Contains(newOn, d.ID)
		if was == now {
			continue
		}
		toggled[d.ID] = true
		var all []string
		for _, n := range append(append(slices.Clone(d.Tools), d.Skills...), d.Prompts...) {
			if !slices.Contains(all, n) {
				all = append(all, n)
			}
		}
		if now {
			out = append(out, "开启能力 "+d.Name+"（恢复 "+strings.Join(all, "、")+"）")
		} else {
			out = append(out, "关闭能力 "+d.Name+"（移除 "+strings.Join(all, "、")+"）")
		}
	}
	return out, toggled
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

/* exclude 从结果里剔除满足条件的名字（如：本轮能力开关顺带启停的技能）。 */
func (d *toggleDiff) exclude(drop func(name string) bool) {
	filter := func(in []string) []string {
		var out []string
		for _, n := range in {
			if !drop(n) {
				out = append(out, n)
			}
		}
		return out
	}
	d.addedOn, d.addedOff = filter(d.addedOn), filter(d.addedOff)
	d.enabled, d.disabled, d.removed = filter(d.enabled), filter(d.disabled), filter(d.removed)
}

/*
items 渲染为完整短语：新增/移除/启用/停用 + 类别。新增且启用时附一句简短
描述（descOf 可为 nil）；停用的新增项标「（已停用）」。
*/
func (d *toggleDiff) items(label string, descOf func(name string) string) []string {
	var out []string
	withDesc := func(name string) string {
		if descOf != nil {
			if desc := oneLine(descOf(name), 80); desc != "" {
				return name + "（" + desc + "）"
			}
		}
		return name
	}
	for _, n := range d.addedOn {
		out = append(out, "新增"+label+" "+withDesc(n))
	}
	for _, n := range d.addedOff {
		out = append(out, "新增"+label+" "+n+"（已停用）")
	}
	for _, n := range d.enabled {
		out = append(out, "启用"+label+" "+withDesc(n))
	}
	for _, n := range d.disabled {
		out = append(out, "停用"+label+" "+n)
	}
	for _, n := range d.removed {
		out = append(out, "移除"+label+" "+n)
	}
	return out
}

/* diffToggleNames 产出纯条目列表（兼容旧测试用）。 */
func diffToggleNames(oldOn, oldOff, newOn, newOff []string, label string) []string {
	return diffToggleSet(oldOn, oldOff, newOn, newOff).items(label, nil)
}
