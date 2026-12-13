/*
send 的写入口：把模型的命令变成一行能安全交给交互 shell 的字节。

原来的做法是把命令拼进 `{ 命令; }; __ez=$?; printf 哨兵` 一行发下去。花括号
组本身不改变语义，但**命令文本要经过终端行编辑**——命令里带换行、未闭合的
引号、heredoc 时，shell 会把回车当成提前提交，剩下的行继续等引号闭合，终端
就卡在 dquote> 续行提示上，只能 ^C 逃出来（后面排队的命令全废）。

改成先写临时脚本、再用 `. 脚本` 执行：解析交给 shell 按文件处理，引号、多行、
注释都是文件语法；`.` 不是子 shell，cd/export 照常跨命令生效。整行只剩
`. 路径` 与哨兵，回显一行。

Windows 没有 source 语义，保留原来的单行包装。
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
		if f, err := os.CreateTemp("", "ez-term-*.sh"); err == nil {
			name := f.Name()
			_, werr := f.WriteString(cmd + "\n")
			cerr := f.Close()
			if werr == nil && cerr == nil {
				q := shQuote(name)
				return fmt.Sprintf(". %s; __ez=$?; rm -f %s; %s", q, q, sentinel),
					func() { _ = os.Remove(name) }
			}
			_ = os.Remove(name)
		}
	}
	/* 命令以 & 结尾时用空格代替分号，否则 `{ xxx &; }` 是语法错误。 */
	sep := ";"
	if strings.HasSuffix(strings.TrimSpace(cmd), "&") {
		sep = ""
	}
	return fmt.Sprintf("{ %s%s }; __ez=$?; %s", cmd, sep, sentinel), cleanup
}

/* shQuote 用单引号包住路径（临时目录可能含空格）。 */
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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

/*
shellExitsShell 判断命令里是否有会终结交互 shell 的语句，返回命中的关键词。

终端是登录 shell 的 PTY：一条 `exit` 会把 shell 连同会话一起结束，用户面前
的标签直接消失——命令"成功"了，终端却没了，本轮后续操作也全断。这类命令在
写入前就拒掉，让模型改用子 shell 测退出码（bash -c 'exit 3'）。

判定按 `;` `&&` `||` `|` 换行切段、看段首词：引号内的分号会多切几段，但那些
段的段首不是 exit，不会误判；反过来 `echo 'a; exit'` 也切不出段首 exit。
*/
func shellExitsShell(cmd string) string {
	segs := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == '\n' || r == ';' || r == '&' || r == '|'
	})
	for _, seg := range segs {
		seg = strings.TrimLeft(seg, " \t\r({")
		for _, kw := range []string{"exit", "logout"} {
			if seg == kw || strings.HasPrefix(seg, kw+" ") || strings.HasPrefix(seg, kw+"\t") {
				return kw
			}
		}
	}
	return ""
}
