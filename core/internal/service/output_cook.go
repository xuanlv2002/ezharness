/*
outputCook 是「给模型读」的输出整理层：把终端缓存区里的原始行列压成
一段有结构、少噪声、便于理解的文本。

屏幕还原（termscreen.go）只保证「与人眼所见一致」；但人眼会自动过滤掉
提示符、命令回显、几百行重复警告，模型不会。它会把这些当成有效信息，
于是要么误判、要么整页读进来找一行错误。这一层补的就是这种人眼本能的
过滤：

  - stripEcho：去掉 run 包装与命令回显（回显会折行，不止一行）
  - stripPrompt：去掉结尾那条提示符（它长得像输出，但没有任何信息）
  - foldRepeats：连续相同行折叠成「⋯ 同上 N 行」
  - findProblems：把 error/fail/warn/panic 这类行拎出来，带行号

排序就是处理顺序：先剥壳，再折叠，最后在干净的行上找问题——找问题必须
在折叠之后，否则同一个错误被折叠掉行号就对不上了。
*/
package service

import (
	"fmt"
	"strings"
)

/*
	problemKeywords 是「这行值得模型注意」的判定词（小写匹配）。

warning 不在这里：「WARN」在构建/安装日志里动辄几十行，混进 problems 会把
真正的错误淡出（实测一条 ls 报错被 warning 挡住了）。warning 走 countWarnLines
单独计数，只报条数。
*/
var problemKeywords = []string{
	"error", "err!", "errno", "failed", "failure", "fatal", "panic",
	"traceback", "exception", "cannot", "can't", "unable to", "not found",
	"no such file", "denied", "undefined", "segmentation fault",
	"exited with", "exit code",
	"npm err", "go: error", "compilation failed", "build failed",
	"enoent", "eacces", "✖", "✗", "❌",
}

/* warnKeywords 只用于计数（不计入 problems）。 */
var warnKeywords = []string{"warning", "warn:", "warn "}

/*
problemKeywordsSkip 是反例：这些行含关键词但其实是正常输出。

「0 errors」这类成功汇总最容易误报——构建成功时满屏都是 "0 errors"，
若不加排除，问题摘要会变成一串假警报，反而误导模型。
*/
var problemKeywordsSkip = []string{
	"0 error", "0 warn", "no error", "no warnings", "errors: 0",
	"no issues", "0 problems", "without error",
}

/* problemHit 是一条被拎出来的问题行（行号 1 基，与 range 口径一致）。 */
type problemHit struct {
	Line int
	Text string
}

/*
cookOutput 整理一段命令输出，返回清洗后的行与被拎出的问题行。

total 是清洗后的行数（折叠后的计数已体现在行内容里）。problems 最多 20 条，
足够定位病因又不至于把上下文又灌满。
*/
func cookOutput(lines []string) (out []string, problems []problemHit) {
	return cookOutputWithEcho(lines, "")
}

/*
cookSent 是 send 专用的整理：先剥掉命令回显（回显里常含 error/warning
字样，不剥就会误报成问题行），其余步骤同 cookOutput。
*/
func cookSent(lines []string, cmd string) (out []string, problems []problemHit) {
	return cookOutputWithEcho(lines, cmd)
}

/* cookOutputWithEcho echoCmd 非空时先剥 send 的命令回显（run 的回显由包装标志定位）。 */
func cookOutputWithEcho(lines []string, echoCmd string) (out []string, problems []problemHit) {
	if echoCmd != "" {
		lines = stripSentEcho(lines, echoCmd)
	}
	lines = stripEcho(lines)
	/* 哨兵那一行被终端宽度折开后，最后一截（如 `ez"`）会脱离标志单独成行，
	   上面的 stripEcho 定位不到它——再扫一遍开头的残片 */
	lines = stripEchoResidue(lines)
	lines = trimBlankEdges(lines)
	lines = stripPrompt(lines)
	lines = trimBlankEdges(lines) // 剥掉提示符后可能又露出尾部空行
	lines = foldRepeats(lines)
	lines = trimBlankEdges(lines) // 折叠说明行前的尾部空行收一下
	for i, l := range lines {
		if isProblemLine(l) {
			problems = append(problems, problemHit{Line: i + 1, Text: strings.TrimSpace(l)})
			if len(problems) >= 20 {
				break
			}
		}
	}
	return lines, problems
}

/*
stripSentEcho 剥掉 send 动作的命令回显。

send 发的是裸命令（不包子 shell、不挂哨兵，为了保留交互输入的能力），
所以 stripEcho 里那套“按包装标志定位”的办法用不了——回显会完整留在输出
里。回显里很可能含 error/warning 字样（如 grep 一个错误日志、或命令本身就
叫 `./check-errors.sh`），不清掉就会被当问题行误报。

做法：把行去空白后拼接，第一处包含“命令去空白后的文本”就说明回显到那里
结束，之后的才是真输出。折行不影响（去空白拼接后自然接上），提示符在
前面也不影响（Contains）。找不到时原样返回（命令没回显 / 是交互输入）。
*/
func stripSentEcho(lines []string, cmd string) []string {
	lines = stripEchoResidue(lines)
	needle := squash(decodeEscapes(cmd))
	if needle == "" {
		return lines
	}
	var acc strings.Builder
	for i, line := range lines {
		acc.WriteString(squash(line))
		if strings.Contains(acc.String(), needle) {
			return lines[i+1:]
		}
	}
	return lines
}

/*
stripEchoResidue 剥掉 send 回显被硬折行后留在开头的碎片。

回车那行含哨兵 printf，窗口一窄就被折成多行，最后一截常常只剩 `ez"`
这种字符——stripSentEcho 按完整命令文本匹配不到它，就留在了输出第一行
（实测表现为新建终端首行有个莫名其妙的 fragment）。只看开头几行，
且要求片段极短，宁可漏剥不要误删真输出。
*/
func stripEchoResidue(lines []string) []string {
	i := 0
	for i < len(lines) && i < 3 {
		s := strings.TrimSpace(lines[i])
		if s == "" {
			i++
			continue
		}
		if !isEchoResidue(s) {
			break
		}
		i++
	}
	if i == 0 || i >= len(lines) {
		return lines
	}
	return lines[i:]
}

/* isEchoResidue 判断一行是不是哨兵回显的残片。 */
func isEchoResidue(s string) bool {
	if len([]rune(s)) > 40 {
		return false
	}
	if s == `ez"` || s == "ez" {
		return true
	}
	return strings.Contains(s, "__ez") || strings.Contains(s, "7777;") ||
		strings.Contains(s, `%s\007`) || strings.Contains(s, "printf")
}

/* squash 去掉所有空白字符（比较回显与命令文本用）。 */
func squash(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

/*
stripEcho 剥掉 run 动作的包装与命令回显。

run 真正发进 PTY 的是：

	( <命令> ); __ez=$?; printf "\033]7777;<job>;%s\007" "$__ez"

终端会把这行原样回显，长命令还会折成好几行（屏宽 100 列时，一条带引号的
命令能折成三四行，前面的行里看不到 "( " 开头）。这些字节对模型毫无价值，
还会让模型以为「命令自己输出了这堆东西」。

所以不以“首行是 ( ”定位，而找**最后一个带包装标志的行**（__ez / 7777; /
%s\007），回显一定到那里结束——前面的全剥掉。没有这种标志时（send 的
命令、或已经剥过）原样返回。
*/
func stripEcho(lines []string) []string {
	last := -1
	for i, l := range lines {
		if isEchoMarker(l) {
			last = i
		}
	}
	if last < 0 {
		return lines
	}
	return lines[last+1:]
}

/* isEchoMarker 判断一行是否含 run 包装的标志片段（只在回显里出现）。 */
func isEchoMarker(s string) bool {
	return strings.Contains(s, "__ez") ||
		strings.Contains(s, "7777;") ||
		strings.Contains(s, `%s\007`) ||
		strings.Contains(s, `"$__ez"`)
}

/*
stripPrompt 去掉结尾那条提示符。

shell 命令跑完一定会打一个新提示符（`user@host ~/dir %`），它是屏上最后
一个有内容的行。对模型来说这行是纯噪声——但风险是「输出的最后一行恰好
以 % / $ / # 结尾」，所以只剥最后一行，而且要求形态像提示符：不长、没有
连续空格撑开的列式内容。
*/
func stripPrompt(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	last := strings.TrimRight(lines[len(lines)-1], " \t")
	if !looksLikePrompt(last) {
		return lines
	}
	return lines[:len(lines)-1]
}

/* looksLikePrompt 保守判断一行是不是 shell 提示符（宁可漏剥，不要误剥）。 */
func looksLikePrompt(s string) bool {
	if s == "" {
		return false
	}
	r := []rune(s)
	if len(r) > 120 || strings.Contains(s, "  ") {
		return false // 提示符不会很长，也不会用多空格排版
	}
	sw := r[len(r)-1]
	if sw != '%' && sw != '$' && sw != '#' && sw != '>' {
		return false
	}
	body := strings.TrimSpace(string(r[:len(r)-1]))
	if body == "" {
		return true // 裸提示符
	}
	// 提示符主体通常是 user@host、路径、或短标识，不含 "=" ":" "!" 之类结果性符号
	if strings.ContainsAny(body, "=:\"") {
		return false
	}
	return strings.Contains(body, "@") ||
		strings.HasPrefix(body, "/") || strings.HasPrefix(body, "~") ||
		strings.HasPrefix(body, ".") ||
		!strings.Contains(body, " ")
}

/*
foldRepeats 把连续相同行折叠。构建/安装的输出里同一句警告刷几百行是常态，
原样给模型既占上下文又淹没真正的错误。

折叠后保留首次出现与原行号（如 `⋯ 同上 234 行`），模型知道「这里被省略了
多少」，需要原文可以按行号用 offset 回翻原始快照。
*/
func foldRepeats(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && lines[j] == lines[i] {
			j++
		}
		n := j - i
		out = append(out, lines[i])
		if n >= 3 { // 只折叠真正成片重复的；2 行重复很常见，折叠反而干扰
			out = append(out, fmt.Sprintf("⋯ 上一行重复 %d 次（已折叠，共 %d 行）", n-1, n))
		} else {
			for k := 1; k < n; k++ {
				out = append(out, lines[i])
			}
		}
		i = j
	}
	return out
}

/* trimBlankEdges 去掉首尾空行（中间的空行是内容分隔，保留）。 */
func trimBlankEdges(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

/* isProblemLine 判定一行是否值得拎进问题摘要。 */
func isProblemLine(s string) bool {
	t := strings.ToLower(s)
	if strings.TrimSpace(t) == "" {
		return false
	}
	for _, skip := range problemKeywordsSkip {
		if strings.Contains(t, skip) {
			return false
		}
	}
	for _, kw := range problemKeywords {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}

/* countWarnLines 数一段输出里像 warning 的行（不计入 problems，只报条数）。 */
func countWarnLines(lines []string) int {
	n := 0
	for _, l := range lines {
		t := strings.ToLower(l)
		if strings.TrimSpace(t) == "" {
			continue
		}
		skip := false
		for _, s := range problemKeywordsSkip {
			if strings.Contains(t, s) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		for _, kw := range warnKeywords {
			if strings.Contains(t, kw) {
				n++
				break
			}
		}
	}
	return n
}

/* formatProblems 把问题行排成摘要文本（放在 result 的 note 里给模型看）。 */
func formatProblems(problems []problemHit) string {
	if len(problems) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "⚠ 疑似问题 %d 行（行号按本页编号）：", len(problems))
	for _, p := range problems {
		fmt.Fprintf(&b, "\n  %d: %s", p.Line, truncRunes(p.Text, 160))
	}
	return b.String()
}

/* truncRunes 按 rune 截断（避免切坏中文）。 */
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

/*
problemsInPage 把全量问题行限定到本页，并换算成页内行号（从 1 开始）。

本页一条都没命中但全量有时（错误在别的页），给全量前 8 条并标注真实行号——
否则模型看到“退出码 1、problems 为空”会以为输出里没问题。
*/
func problemsInPage(problems []problemHit, from, to int) []problemHit {
	if len(problems) == 0 {
		return nil
	}
	out := make([]problemHit, 0, len(problems))
	for _, p := range problems {
		if p.Line >= from && p.Line <= to {
			out = append(out, problemHit{Line: p.Line - from + 1, Text: p.Text})
		}
	}
	if len(out) > 0 {
		return out
	}
	for i, p := range problems {
		if i >= 8 {
			break
		}
		out = append(out, problemHit{Line: p.Line, Text: fmt.Sprintf("%s（全日志第 %d 行，不在本页）", p.Text, p.Line)})
	}
	return out
}
