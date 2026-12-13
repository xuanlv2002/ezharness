/*
OffloadHint 在 offload 把大结果卸载到文件之后，补一句"怎么查"。

卸载摘要只给了路径和"用 read_file 读"，但大结果真正的用法往往不是通读：
构建日志要找第一条 error、几万行 grep 结果要找某个文件、测试输出要找失败的
用例——这时用 grep / terminal 搜关键词拿到行号，再按 offset 只读那几段，比
从头 read_file 翻页快得多，也省上下文。

须装配在 offload 之后（看到的是改写后的摘要）。
*/
package hooks

import (
	"context"
	"strings"

	"github.com/xuanlv2002/ezloop/types"
)

const offloadHintText = "查内容不必整篇回读：先 grep 搜关键词，或终端里 grep -n 关键词 <路径> 拿行号，再按 offset/limit 只读命中段。"

/* OffloadHint 给卸载摘要追加检索提示。 */
type OffloadHint struct{}

/* NewOffloadHint 构造（无参数）。 */
func NewOffloadHint() *OffloadHint { return &OffloadHint{} }

func (h *OffloadHint) Name() string { return "offloadhint" }

func (h *OffloadHint) OnToolEnd(_ context.Context, _ *types.LoopState, result *types.ToolResult) error {
	if result.Err != nil || !strings.Contains(result.Content, "已卸载到") {
		return nil
	}
	/* 幂等：别的 hook（如 guard）已经带过检索建议时不重复追加 */
	if strings.Contains(result.Content, "grep -n") {
		return nil
	}
	result.Content = strings.TrimRight(result.Content, "\n") + "\n" + offloadHintText
	return nil
}
