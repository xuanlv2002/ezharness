/*
classify 是「给模型读」的分级层：从日志行里挑出值得注意的行。

以前这里还干剥命令回显、剥提示符、折叠重复行、拼折行这些活——那些都是
「屏幕还原」时代的补丁：因为行号来自按窗口宽度折过的屏，所以要再拼回来；
因为 send 注入了包装行，所以要再剥掉。现在行号直接来自原始字节流（termLog），
这些东西自然不需要了，这里只留纯文本判断：

  - problems：error / fatal / fail / panic / Traceback —— 真出错
  - warnings：WARN / warning / deprecated —— 只计数，不占 problems

两者都用**绝对行号**，可以直接 read from=<行号> 命中。
*/
package service

import "strings"

/* errKeywords 命中即算问题行（小写比较，词边界由括号内容与常见前缀覆盖）。 */
var errKeywords = []string{
	"error", "fatal", "fail", "panic", "traceback",
	"exception", "cannot ", "can't ", "unable to", "no such file",
	"denied", "segmentation fault", "not found",
}

/*
errKeywordsSkip 是反例：含关键词但其实是正常输出。

「0 errors」这类成功汇总最容易误报——构建成功时满屏都是 "0 errors"，
若不加排除，问题摘要会变成一串假警报。
*/
var errKeywordsSkip = []string{
	"0 error", "0 warn", "no error", "no warnings", "errors: 0",
	"no issues", "0 problems", "without error",
}

/* warnKeywords 只用来计数。 */
var warnKeywords = []string{"warning", "warn:", "warn ", "deprecated"}

/*
classify 在 lines（起始绝对行号为 start）里挑问题行并统计 warning 条数。

problems 最多 20 条：够定位病因，又不至于把上下文又灌满。
*/
func classify(lines []string, start int) (problems []problemHit, warns int) {
	return classifySkipping(lines, start, nil)
}

/*
classifySkipping 在 lines 里挑问题行，跳过 echoLines（本次 send 的命令回显）。

send 的输出天然包含命令自己那几行回显：多行命令、heredoc、注释里带 error 字样
都会被当成问题行（实测 `python3 - <<'PY'` 后跟注释就误报）。命令是调用方自己
写的，不是程序的输出，不该进 problems。
*/
func classifySkipping(lines []string, start int, echoLines []string) (problems []problemHit, warns int) {
	idx := 0
	for i, l := range lines {
		/* 命令回显在输出最前面，逐行对上就跳过。行首可能带 zsh 的续行提示符
		   （heredoc> / dquote> 等），剥掉再比。 */
		if idx < len(echoLines) {
			lhs := strings.TrimSpace(stripContinuation(strings.TrimSpace(l)))
			if lhs == strings.TrimSpace(echoLines[idx]) {
				idx++
				continue
			}
		}
		t := strings.ToLower(l)
		if strings.TrimSpace(t) == "" {
			continue
		}
		if hitSkip(t) {
			continue
		}
		if isWarn(t) {
			warns++
		}
		if isErr(t) && len(problems) < 20 {
			problems = append(problems, problemHit{Line: start + i, Text: strings.TrimSpace(l)})
		}
	}
	return problems, warns
}

func hitSkip(t string) bool {
	for _, s := range errKeywordsSkip {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

func isWarn(t string) bool {
	for _, kw := range warnKeywords {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}

func isErr(t string) bool {
	for _, kw := range errKeywords {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}

/* problemHit 是一条被拎出来的问题行（行号是日志绝对行号）。 */
type problemHit struct {
	Line int
	Text string
}

/* truncRunes 按 rune 截断（避免切坏中文）。 */
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
