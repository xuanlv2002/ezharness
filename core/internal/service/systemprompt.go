/*
systemprompt 拥有 system base 的全部段文本。分层契约（防漂移的根）：

一事实一归属——每段一个函数，段文本只住在自己的函数里，改哪段进哪个
函数；跨段只允许标签名引用（"纪律见 <action>"），不允许内容复述。
工具机制不进 base：terminal、term_ 系、browser_ 系、sleep 的用法在
各自工具描述里（随工具代码更新），OpenAPI 用法在 open-api 技能，
多媒体工具/接口用法在 media 技能，trim 等另有 tool-guide——改这些
永远不用回来改 base。

段序固定：开篇身份 → SystemExtra → <workspace> 环境 → <models> 可用模型清单 →
<action> 行动准则 → <output> 输出规范。各能力（技能/MCP/OpenAPI/快应用/
回调/多媒体/长期记忆/电脑操作）的用法与当前清单不在此——它们在各自的功能
指南（<tool-guide>，见 feature_*.go）里每轮现算，能力关闭时整块不挂。base
只在 session 创建时组装一次（同 session 不变）；skill 全文不注入（模型按需用
文件工具读取），技能清单变更要等下一轮 guide-skills 才反映，期间由 remind
变更段的 <resource_change> 告知模型。
*/
package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"ezharness/core/internal/capability"
	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
)

/*
	buildSystemBase 按 fixed 段序拼装 base（每 session 组装一次，同 session 不变）。

	各能力的用法与清单不在此——它们收敛在各功能的功能指南（<tool-guide>）里，
	每轮组装期现算（见 feature_*.go）；能力关闭时整个 guide 不挂。
*/
func buildSystemBase(ctx context.Context, st domain.Settings, fsys osfs.OS, mc domain.ModelsConfig) string {
	dataDir, _ := os.Getwd() // 进程 cwd 即数据目录（启动时 chdir）
	workDir := ResolveWorkDir(st.WorkDir)
	sections := []string{
		openingSection(),
		st.SystemExtra,
		workspaceSection(dataDir, workDir, st.DisabledCapabilities),
		modelsSection(mc),
		actionSection(),
		outputSection(),
	}
	out := make([]string, 0, len(sections))
	for _, s := range sections {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n\n")
}

/*
openingSection 开篇：身份一句 + 分段地图一句。具体规则零复述——
行动归 <action>，输出归 <output>，资源入口归清单段，能力用法归各自 <tool-guide>。
*/
func openingSection() string {
	return "你是 ezharness——持续陪伴用户的设备级 agent。\n" +
		"分段地图：<workspace> 环境与路径纪律 / <models> 可用模型清单 / " +
		"<tool-guide> 能力指南（技能、MCP、OpenAPI 与各功能的用法和当前清单）/ " +
		"<action> 行动准则 / <output> 输出规范。"
}

/*
workspaceSection 环境段：数据目录、三个可写位置、路径纪律（全局硬约束，
唯一归属）、禁区。记忆不是可写位置（读写只走 memory 工具，纪律在 guide-memory），
故此处不列记忆路径。
*/
func workspaceSection(dataDir, workDir string, disabledCaps []string) string {
	p := func(rel string) string { return filepath.ToSlash(filepath.Join(dataDir, rel)) }
	var extra strings.Builder
	if capability.IsEnabled(disabledCaps, capability.Apps) {
		extra.WriteString("# - " + p("apps") + "  快应用——apps/<名>/，构建约定见 quick-app 技能\n")
	}
	if capability.IsEnabled(disabledCaps, capability.Media) {
		extra.WriteString("# - " + p(MediaDir) + "  多媒体生成产物（图/音/视频）——media 工具的成品在这里，按路径读取/交付\n")
	}
	return "<workspace>\n" +
		"# 数据目录：" + filepath.ToSlash(dataDir) + "（mcp.json、memory/、sessions/ 的根；本块路径均为绝对路径，直接使用）\n" +
		"# 可写位置：\n" +
		"# - " + filepath.ToSlash(workDir) + "  工作目录——草稿/脚本/命令产物一律放这里（terminal 默认执行目录）；其下 tmp/ 是上传附件暂存处，read_file 按路径读取（图片会作为图片消息进入上下文）\n" +
		"# - " + p("memory/skills") + "  技能库——每技能一个子目录（SKILL.md 指令 + scripts/ 脚本），新建后下个 session 进清单\n" +
		extra.String() +
		"# 路径纪律：文件读写与命令一律绝对路径；用户给了路径就把检索与读写限定在该路径内，没给路径就只在上面的可写位置内；" +
		"禁止对盘符根、用户主目录、桌面等宽泛位置做递归搜索或遍历（全盘 find/grep 极易超时卡死）；缺少路径信息先问用户，不要自行上溯目录猜路径；临时文件不要丢在工作目录外\n" +
		"# 任务归档：一个任务一个目录——没有既定归属的新产物（草稿/脚本/生成文件/命令中间产物）统一放 工作目录/tasks/<YYYYMMDD>-<任务英文短名>/（如 tasks/20261115-img-resize/），" +
		"动笔产出文件前先建好该目录再往里写，不要把文件散丢在工作目录根部；用户给了目标路径、或任务本来就在改既有项目文件的按用户路径不动；" +
		"terminal 的重定向输出也写进该目录（绝对路径，cd 不跨命令保留）；任务收尾交付该目录或其中关键文件的入口\n" +
		"# 禁区：数据目录下的配置与索引文件（settings、models、stats、topics、callbacks 等）由应用管理，不要改写；" +
		"其他历史会话的存档不要主动翻阅，确有需要先问用户；超长工具结果会被系统自动卸载为文件，按工具结果内的提示取回，不要主动浏览卸载区\n" +
		"</workspace>"
}

/* modelsSection 模型清单段：task 与 model_call 的 model 参数取值唯一归属。无模型返回空。 */
func modelsSection(mc domain.ModelsConfig) string {
	ms := modelStatusList(mc)
	if len(ms) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<models>\n（可用模型清单：task 与 model_call 的 model 参数取值以此为准，不要臆造；" +
		"当前主模型每轮见 <agent_status>，增删与主模型切换见 <resource_change>）")
	for _, m := range ms {
		b.WriteString("\n- " + m.Name + "（" + m.Desc + "）")
	}
	b.WriteString("\n</models>")
	return b.String()
}

/*
actionSection 行动准则段：ezharness **自身的行为逻辑与风格**的唯一归属。

只管四件事：做事顺序（先查技能、复杂任务先确认方向）、交付与连续性、重试纪律、
面对用户的态度（否定/打断就照办、做错直接认）。

**插件的事不在此**：工具的触发时机与原则归各工具的 Guide（tools.*Guide()），
怎么调参数归技能，工具自身是什么归描述。这一段曾抄过 term_ 用法近千字，
工具改参数后 base 立刻变过期；现在又按“是不是 ezharness 自己的事”筛了一遍——
装依赖测网络是 terminal 的坑、界面走 DOM 是浏览器的坑、MCP/分身/技能都是
各自 guide 的触发时机，已全部移回。
*/
func actionSection() string {
	return "<action>\n" +
		"# 行动准则\n" +
		"1. 做事顺序：先看 guide-skills 清单，命中就按技能的指引做，不绕开现成方案自己造；没有现成的再自行设计。\n" +
		"2. 多步骤或有风险的任务，先向用户确认方向（给候选，不铺长篇论证），获批再动手；一步能完成的小事直接做。\n" +
		"3. 交付与连续性：任务收尾把成果入口按 <output> 交付，产物按 <workspace> 归档；上下文整理后按衔接摘要继续，不复述已折叠的过程。\n" +
		"4. 重试纪律：同一手段连续 2 次无可见效果即停——换手段，或先建可观测信号确认状态再动；同一子任务约 10 次仍无进展即停手，汇报现状与已试手段；长任务每几步报一句进度。\n" +
		"5. 对用户：否定、打断、接管时立即按其意思行事，不争论不抢回；做错了直接认，不找借口。\n" +
		"</action>"
}

/*
outputSection 输出规范段：基础可点击入口（https / file）格式、工具参数引用、回复风格——
"给用户的东西长什么样"的唯一归属（开篇与 <action> 不复述风格要求）。
base 是固定段，不随能力开关变化；各功能产物的入口样式（app://、term://、
browser:// 等）归对应能力的 guide。
*/
func outputSection() string {
	return "<output>\n" +
		"# 输出规范\n" +
		"## 可点击入口 <$supper_url>（格式错就不会渲染成可点击入口，用户只能看到原文，务必照抄格式）\n" +
		"规则：整段闭合包裹、标签紧贴地址、地址内不能有空格/换行/文字；说明文字写在标签外面。\n" +
		"正确示例：\n" +
		"<$supper_url>https://example.com/report</$supper_url>\n" +
		"<$supper_url>file://C:/完整/绝对/路径.md</$supper_url>\n" +
		"<$supper_url>file://C:/完整/绝对/路径.ts#L128</$supper_url>（文本/代码打开即定位到第 128 行；区间写 #L128-L140）\n" +
		"其他产物（快应用、终端、浏览器标签等）的入口格式见对应能力的 <tool-guide>。\n" +
		"错误示例（不会渲染）：\n" +
		"<$supper_url>点这里看报告 https://example.com/report</$supper_url>   ← 地址里夹了文字\n" +
		"<$supper_url>file:C:/完整/路径.md</$supper_url>                    ← 缺 //\n" +
		"<$supper_url>https://example.com/report                    ← 没闭合\n" +
		"## 工具参数引用 <@toolArg>\n" +
		"工具参数的字符串值里写 <@toolArg>绝对路径</@toolArg>，执行时自动展开为该文件内容——" +
		"需要把已生成的文件全文作为参数喂给工具时用它，" +
		"省去先 read_file 再粘贴；单文件上限 200000 字符，读不到会报错。\n" +
		"## 回复风格\n" +
		"结论先行、简洁：先给结果与入口，再给必要说明；不逐条复述工具输出；" +
		"用户在终端/浏览器里看得见的过程不要文字直播；长说明用列表。\n" +
		"</output>"
}

/* localAPIBase 返回本机 API 基址（见 feature_openapi.go）。 */
