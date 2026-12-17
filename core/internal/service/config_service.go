/* 配置记录（models/settings/toolRules）的加载与落盘用例。 */
package service

import (
	"context"
	"encoding/json"
	"log"

	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/osfs"
)

/* BootstrapHub 装配领域根：加载配置与索引并恢复活动会话。 */
func BootstrapHub(h *domain.Hub) {
	ctx := context.Background()
	if _, err := h.Fsys.Read(ctx, "models.json"); err != nil {
		h.Models = domain.DefaultModelsConfig()
		_ = SaveModelsConfig(ctx, h.Fsys, h.Models)
	} else {
		h.Models = LoadModelsConfig(ctx, h.Fsys)
	}
	h.Media = LoadMediaConfig(ctx, h.Fsys)
	h.Settings = LoadSettings(ctx, h.Fsys)
	h.ToolRules = LoadToolRules(ctx, h.Fsys)
	h.Stats = domain.NewStats(h.Fsys)
	h.Topics = hooks.NewTopics(h.Fsys)
	h.SetActive(h.BootstrapActive())
}

/* recordUsage 累计该会话所用模型的用量并落盘（失败记日志不中断轮）。 */
func recordUsage(h *domain.Hub, model string, u *types.Usage) {
	if h.ApplyUsage(model, u) {
		if err := SaveModelsConfig(context.Background(), h.Fsys, h.ModelsSnapshot()); err != nil {
			log.Printf("模型用量落盘失败: %v", err)
		}
	}
}

/*
LoadModelsConfig 读 models.json，缺失或损坏回落默认值。
只认 main；旧版残留的 image/audio/video 字段直接忽略（生成模型只从
media.json 读取，不做迁移）。
*/
func LoadModelsConfig(ctx context.Context, fsys osfs.OS) domain.ModelsConfig {
	data, err := fsys.Read(ctx, "models.json")
	if err != nil {
		return domain.DefaultModelsConfig()
	}
	fsys.Restrict("models.json") // 含 apiKey：存量文件启动时收敛为仅属主可读写
	var mc domain.ModelsConfig
	if json.Unmarshal(data, &mc) == nil && len(mc.Main) > 0 {
		return mc
	}
	return domain.DefaultModelsConfig()
}

/* SaveModelsConfig 落盘语言模型槽。 */
func SaveModelsConfig(ctx context.Context, fsys osfs.OS, m domain.ModelsConfig) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fsys.WritePrivate(ctx, "models.json", data)
}

const mediaConfigFile = "media.json"

/*
	LoadMediaConfig 读 media.json（多媒体生成模型：image/audio/video 三类），

缺失给空配置（三类都未配置是正常态）。
*/
func LoadMediaConfig(ctx context.Context, fsys osfs.OS) domain.MediaConfig {
	var mc domain.MediaConfig
	if data, err := fsys.Read(ctx, mediaConfigFile); err == nil {
		fsys.Restrict(mediaConfigFile)
		_ = json.Unmarshal(data, &mc)
	}
	return mc
}

/* SaveMediaConfig 落盘多媒体生成模型（含 apiKey，属主权限）。 */
func SaveMediaConfig(ctx context.Context, fsys osfs.OS, m domain.MediaConfig) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fsys.WritePrivate(ctx, mediaConfigFile, data)
}

/*
LoadSettings 读 settings.json：代码里的默认值 ← 文件里的值。

与安全配置同一个原则——设置项的定义在代码里（Settings 结构 + DefaultSettings），
文件里只存与默认不同的字段。缺的字段就是默认，不需要逐个判空；用户手动删掉
某个字段等于把它恢复默认。读出来后整体过一遍范围校验（手改文件可能写出界）。
*/
func LoadSettings(ctx context.Context, fsys osfs.OS) domain.Settings {
	out := domain.DefaultSettings()
	data, err := fsys.Read(ctx, "settings.json")
	if err != nil {
		return out
	}
	// 解成 map 再逐字段覆盖：直接 Unmarshal 到 Settings 的话，文件里的 0/false
	// 会盖掉非零默认（如 TrimPercent=75），分不清"设成了 0"和"没设"。
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return out
	}
	var (
		i    int
		str  string
		b    bool
		list []string
	)
	if v, ok := raw["systemExtra"]; ok && json.Unmarshal(v, &str) == nil {
		out.SystemExtra = str
	}
	if v, ok := raw["trimPercent"]; ok && json.Unmarshal(v, &i) == nil {
		out.TrimPercent = clamp(i, 0, 100)
	}
	if v, ok := raw["workDir"]; ok && json.Unmarshal(v, &str) == nil {
		out.WorkDir = str
	}
	if v, ok := raw["closeToTray"]; ok && json.Unmarshal(v, &b) == nil {
		out.CloseToTray = b
	}
	if v, ok := raw["petEnabled"]; ok && json.Unmarshal(v, &b) == nil {
		out.PetEnabled = b
	}
	if v, ok := raw["desktopNotify"]; ok && json.Unmarshal(v, &b) == nil {
		out.DesktopNotify = b
	}
	if v, ok := raw["notifySound"]; ok && json.Unmarshal(v, &b) == nil {
		out.NotifySound = b
	}
	if v, ok := raw["disabledSkills"]; ok && json.Unmarshal(v, &list) == nil {
		out.DisabledSkills = list
	}
	if v, ok := raw["disabledCapabilities"]; ok && json.Unmarshal(v, &list) == nil {
		out.DisabledCapabilities = list
	}
	if v, ok := raw["maxIterations"]; ok && json.Unmarshal(v, &i) == nil {
		out.MaxIterations = clamp(i, 0, 512)
	}
	if v, ok := raw["debugMode"]; ok && json.Unmarshal(v, &b) == nil {
		out.DebugMode = b
	}
	if v, ok := raw["pinnedApps"]; ok && json.Unmarshal(v, &list) == nil {
		out.PinnedApps = list
	}
	if v, ok := raw["offloadThreshold"]; ok && json.Unmarshal(v, &i) == nil {
		out.OffloadThreshold = clamp(i, 0, 1048576)
	}
	if v, ok := raw["genQuotaImage"]; ok && json.Unmarshal(v, &i) == nil {
		out.GenQuotaImage = clamp(i, 0, 1000)
	}
	if v, ok := raw["genQuotaAudio"]; ok && json.Unmarshal(v, &i) == nil {
		out.GenQuotaAudio = clamp(i, 0, 1000)
	}
	if v, ok := raw["genQuotaVideo"]; ok && json.Unmarshal(v, &i) == nil {
		out.GenQuotaVideo = clamp(i, 0, 1000)
	}
	return out
}

/*
SaveSettings 落盘行为设置：只写与默认不同的字段。

文件表达的是"用户改了什么"，不是"配置长什么样"——新增设置项时所有人的文件
里自动没有它（= 用默认），删掉的设置项下次保存自然消失。
*/
func SaveSettings(ctx context.Context, fsys osfs.OS, s domain.Settings) error {
	d := domain.DefaultSettings()
	m := map[string]any{}
	if s.SystemExtra != d.SystemExtra {
		m["systemExtra"] = s.SystemExtra
	}
	if s.TrimPercent != d.TrimPercent {
		m["trimPercent"] = s.TrimPercent
	}
	if s.WorkDir != d.WorkDir {
		m["workDir"] = s.WorkDir
	}
	if s.CloseToTray != d.CloseToTray {
		m["closeToTray"] = s.CloseToTray
	}
	if s.PetEnabled != d.PetEnabled {
		m["petEnabled"] = s.PetEnabled
	}
	if s.DesktopNotify != d.DesktopNotify {
		m["desktopNotify"] = s.DesktopNotify
	}
	if s.NotifySound != d.NotifySound {
		m["notifySound"] = s.NotifySound
	}
	if len(s.DisabledSkills) > 0 {
		m["disabledSkills"] = s.DisabledSkills
	}
	if len(s.DisabledCapabilities) > 0 {
		m["disabledCapabilities"] = s.DisabledCapabilities
	}
	if s.MaxIterations != d.MaxIterations {
		m["maxIterations"] = s.MaxIterations
	}
	if s.DebugMode != d.DebugMode {
		m["debugMode"] = s.DebugMode
	}
	if len(s.PinnedApps) > 0 {
		m["pinnedApps"] = s.PinnedApps
	}
	if s.OffloadThreshold != d.OffloadThreshold {
		m["offloadThreshold"] = s.OffloadThreshold
	}
	if s.GenQuotaImage != d.GenQuotaImage {
		m["genQuotaImage"] = s.GenQuotaImage
	}
	if s.GenQuotaAudio != d.GenQuotaAudio {
		m["genQuotaAudio"] = s.GenQuotaAudio
	}
	if s.GenQuotaVideo != d.GenQuotaVideo {
		m["genQuotaVideo"] = s.GenQuotaVideo
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fsys.Write(ctx, "settings.json", data)
}

/*
LoadToolRules 返回运行时用的完整审批策略：代码里的默认 ← toolRules.json 里的值。

toolRules.json 是**纯值表**：{"工具名[:动作]": {"level": "...", "list": [...]}}，
只含用户改过的项。配置项的全集与默认值在代码里（domain.DefaultToolRuleDefs），
所以新增工具/动作所有人升级后自动出现，删掉的其旧值在合并时被忽略——
见 domain.MergeToolRules。
*/
func LoadToolRules(ctx context.Context, fsys osfs.OS) []domain.ToolRule {
	var values map[string]domain.ToolRuleValue
	if data, err := fsys.Read(ctx, "toolRules.json"); err == nil {
		values = domain.LoadToolRuleValues(data)
	}
	return domain.MergeToolRules(values)
}

/*
SaveToolRuleValues 落盘**值表**：只写与默认不同的项。传入完整策略表，这里算差异。
全默认时写空对象（文件存在、含义是"没有改过任何项"）。
*/
func SaveToolRules(ctx context.Context, fsys osfs.OS, rules []domain.ToolRule) error {
	values := domain.DiffToolRules(rules)
	if values == nil {
		values = map[string]domain.ToolRuleValue{}
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	return fsys.Write(ctx, "toolRules.json", data)
}

/* clamp 限值到 [lo, hi]。 */
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
