/* 多媒体功能：media 工具 + guide-media（启用场景、成本护栏与当前生效模型）。 */
package service

import (
	"strings"

	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/tools"
)

func mediaFeatureTools(env featureEnv) []types.Tool {
	if env.a.Media == nil {
		return nil
	}
	return []types.Tool{tools.Media(env.a.Media)}
}

func mediaFeatureGuides(env featureEnv) []hook.Hook {
	a := env.a
	return []hook.Hook{hooks.NewFuncGuide("guide-media", func() string { return mediaGuide(a.Hub.MediaSnapshot()) })}
}

/*
mediaGuide 多媒体功能指南：启用场景、成本护栏与三类能力当前生效模型。
参数/成本细则唯一归属 media 技能（此处不复述）。
*/
func mediaGuide(mc domain.MediaConfig) string {
	var b strings.Builder
	b.WriteString("<tool-guide>\n# 多媒体 media（图片/语音/视频）\n")
	b.WriteString("- 什么时候用：用户要图（插画、封面、示意图、头像、壁纸）、要配音（旁白、朗读、播客片段）、要短视频（演示、宣传、动画）时。\n" +
		"- **别用文字代替本该生成的东西**：用户说「给我做个封面/海报/logo」时先想图像生成，而不是写一段 CSS 或 SVG；说「念一下这段」时用语音合成，不要让用户自己念。\n" +
		"- 动手前把关键参数问清楚或替用户定好并说明：尺寸/比例、风格、时长（视频 5-15 秒按秒计费）、要不要水印。含糊的描述会生成含糊的结果。\n" +
		"- **贵价**：每次生成都要用户审批并占当日配额，不要为了「看看效果」连续试；一次不成先问用户想改哪里，而不是自己再生成三版。\n" +
		"- 产物路径与交付入口由工具返回，原样照抄给用户；要确认效果自己 read_file 看图。\n" +
		"- 生成与任务查询统一走 media 工具，参数/成本先 load_skill media；当前能力（只有标为可用的才可调用；未启用的直接如实回复“当前无某能力”，不要试探；轮内启停/切模型见 <resource_change>）：")
	kinds := []struct {
		name    string
		entries []domain.ModelEntry
	}{
		{"图片生成", mc.Image},
		{"语音合成", mc.Audio},
		{"视频生成", mc.Video},
	}
	for _, k := range kinds {
		if e := domain.ActiveSlot(k.entries); e != nil && e.Name != "" {
			b.WriteString("\n- " + k.name + " - " + e.Name)
		} else {
			b.WriteString("\n- " + k.name + " - （未启用，当前无此能力）")
		}
	}
	b.WriteString("\n</tool-guide>")
	return b.String()
}
