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
	b.WriteString("- 什么时候用：用户要图、要配音、要短视频时；**别用文字代替本该生成的东西**（封面/海报/logo 先想图像生成；「念一下这段」用语音合成）。\n" +
		"- 动手前把关键参数问清或替用户定好并说明（尺寸/风格/时长/水印）；一次不成先问用户想改哪里，别连生三版。\n" +
		"- 动手前 load_skill media（参数、成本、OpenAPI 用法）。当前能力（未启用的如实回复“当前无某能力”，不要试探）：")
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
