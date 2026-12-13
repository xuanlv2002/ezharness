/*
send 的写入口：把模型的命令变成一行能安全交给交互 shell 的字节。

两条历史教训：

 1. 把命令拼成 `{ 命令; }; __ez=$?; printf 哨兵` 发下去，命令文本要过终端
    行编辑：带换行、未闭合引号、heredoc 时 shell 会把回车当提前提交，剩下
    的行继续等引号闭合，终端卡在 dquote> 续行提示，只能 ^C 逃出来。
 2. 写临时脚本再 `. 脚本`（source）解决了上面的问题，但脚本里任何一条
    `exit 1` 都会把**交互 shell 自己**结束——构建脚本末尾写 exit 1 太常见，
    实测一条命令就把终端标签弄没了。

定稿做法：命令先落临时脚本，再用 `"$SHELL" 脚本` 在**子进程**里跑——解析按
文件走，exit/exec 只结束子进程，交互 shell 毫发无损。代价是 cd/export 不再
跨命令生效，所以「只改变 shell 状态的单行命令」（cd / export / 赋值 / alias
等）仍直接在交互 shell 里执行，跨命令的 cd、export 语义保持不变。

Windows 没有这套东西，保留原来的单行包装。
*/
package service

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

const (
	sendKeepMax  = 260 // 超过这么多行就整形（send 的结果不给人翻页，只给模型看要点）
	sendKeepHead = 40  // 整形后保留的头部行数（命令回显/开头上下文）
	sendKeepTail = 200 // 整形后保留的尾部行数（错误通常收在末尾）
)

/*
sendLine 拼真正写进 PTY 的那一行（不含回车），cleanup 在命令收尾后删临时脚本。

写临时文件失败（磁盘满/无权限）时退回单行包装：宁可有可能卡引号，也不要
让一条命令根本发不出去。
*/
func sendLine(cmd, token string) (line string, cleanup func()) {
	cleanup = func() {}
	sentinel := fmt.Sprintf(`printf "\033]7777;%s;%%s\007" "$__ez"`, token)
	if runtime.GOOS != "windows" {
		/* 只改 shell 状态的单行命令留在交互 shell 里执行（cd/export 跨命令有效） */
		if isStatefulCommand(cmd) {
			return fmt.Sprintf("{ %s; }; __ez=$?; %s", strings.TrimSpace(cmd), sentinel), cleanup
		}
		if f, err := os.CreateTemp("", "ez-term-*.sh"); err == nil {
			name := f.Name()
			/* trap EXIT 里删自己：脚本提前 exit 也能清掉，且不用把路径再写一遍
			   在发送行里（行越短，终端折行产生的回显残片越少） */
			_, werr := f.WriteString("trap 'rm -f -- \"$0\"' EXIT\n" + cmd + "\n")
			cerr := f.Close()
			if werr == nil && cerr == nil {
				q := shQuote(name)
				/* "$SHELL" 跑脚本：与用户交互 shell 同款解释器（zsh 语法不失效），
				   而 exit/exec 只结束这个子进程，不会带走终端 */
				return fmt.Sprintf(`"$SHELL" %s; __ez=$?; %s`, q, sentinel),
					func() { _ = os.Remove(name) }
			}
			_ = os.Remove(name)
		}
	}
	/* 兜底：命令以 & 结尾时用空格代替分号，否则 `{ xxx &; }` 是语法错误。 */
	sep := ";"
	if strings.HasSuffix(strings.TrimSpace(cmd), "&") {
		sep = ""
	}
	return fmt.Sprintf("{ %s%s }; __ez=$?; %s", cmd, sep, sentinel), cleanup
}

/*
isStatefulCommand 判断命令是否「只改变交互 shell 的状态」：单行，且首个词是
cd/export/alias 这类内建。这类命令必须留在交互 shell 里，否则 cd 不跨命令。
含 ; & | 或换行的一律不算（一条里有别的动作，交给子进程更安全）。
*/
func isStatefulCommand(cmd string) bool {
	s := strings.TrimSpace(cmd)
	if s == "" || strings.ContainsAny(s, "\n\r;&|") {
		return false
	}
	/* VAR=value 形式的赋值（含 export 前缀） */
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return false
	}
	if i := strings.IndexByte(fields[0], '='); i > 0 && isIdent(fields[0][:i]) {
		return true
	}
	if fields[0] == "export" && len(fields) > 1 {
		if i := strings.IndexByte(fields[1], '='); i > 0 && isIdent(fields[1][:i]) {
			return true
		}
		return false
	}
	switch fields[0] {
	case "cd", "pushd", "popd", "unset", "alias", "unalias", "shopt", "set":
		return true
	}
	return false
}

func isIdent(s string) bool {
	for i, r := range s {
		switch {
		case r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return s != ""
}

/* shQuote 用单引号包住路径（临时目录可能含空格）。 */
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

/*
joinWrapped 把被终端宽度的硬折行拼回逻辑行。

PTY 只有 cols 列：一条 3000 字符的 JSON 会被切成二十几行，行号与原文都对不上，
problems 指的行号也跟着偏。判定很直接——显示宽度写满 cols 的行必然是被截断
的，下一行就是它的续行。

宽度按 East Asian Wide/Fullwidth 占 2 列估算（中文、全角标点）；不追求精确的
字符宽度表，差一两列只影响极少数边界行是否拼回去。
*/
func joinWrapped(lines []string, cols int) []string {
	if cols <= 0 || len(lines) < 2 {
		return lines
	}
	out := make([]string, 0, len(lines))
	var cur strings.Builder
	for _, l := range lines {
		cur.WriteString(l)
		if dispWidth(l) < cols {
			out = append(out, cur.String())
			cur.Reset()
		}
		/* 写满一整屏宽：可能还有续行，先留着 */
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

/* dispWidth 估算一行的显示列数（CJK 宽字符按 2 列）。 */
func dispWidth(s string) int {
	w := 0
	for _, r := range s {
		switch {
		case r == '\t':
			w += 4
		case isWideRune(r):
			w += 2
		default:
			w++
		}
	}
	return w
}

/* isWideRune 粗略判定东亚宽字符（覆盖常见区间，含 emoji）。 */
func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F, // Hangul Jamo
		r >= 0x2E80 && r <= 0xA4CF, // CJK 部首、汉字、假名、注音
		r >= 0xAC00 && r <= 0xD7A3, // Hangul 音节
		r >= 0xF900 && r <= 0xFAFF, // CJK 兼容汉字
		r >= 0xFE30 && r <= 0xFE6F, // CJK 兼容形式
		r >= 0xFF00 && r <= 0xFF60, // 全角 ASCII
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x1F300 && r <= 0x1FAFF, // emoji
		r >= 0x20000 && r <= 0x3FFFD: // CJK 扩展 B 及以后
		return true
	}
	return false
}

/*
shapeSendOutput 给 send 的输出整行数：超过 sendKeepMax 行时只留头尾。

send 是一次性回传、不分页，几百行日志整段塞进上下文既占位又淹没要点；而
错误通常收在末尾、上下文在开头。整形后在中间留一条省略标记，告诉模型
用 read 分段、或在终端里 grep -n 关键词定位——比让模型先读完再发现没用更省。
返回正文与一句写进 note 的说明。
*/
func shapeSendOutput(lines []string) (string, string) {
	if len(lines) <= sendKeepMax {
		return strings.Join(lines, "\n"), ""
	}
	omitted := len(lines) - sendKeepHead - sendKeepTail
	out := make([]string, 0, sendKeepHead+sendKeepTail+1)
	out = append(out, lines[:sendKeepHead]...)
	out = append(out, fmt.Sprintf("…（中间 %d 行已省略；要定位关键行用 grep -n 关键词 或 action=read 分段看）", omitted))
	out = append(out, lines[len(lines)-sendKeepTail:]...)
	return strings.Join(out, "\n"),
		fmt.Sprintf("输出共 %d 行，已保留头 %d + 尾 %d 行", len(lines), sendKeepHead, sendKeepTail)
}
