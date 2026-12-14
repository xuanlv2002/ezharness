/*
termLog 是 AI 侧「看终端」的那份日志。

它只做一件事：把 PTY 吐出的原始字节还原成**纯文本逻辑行**，并给每行一个
绝对行号。行号与终端窗口宽度无关——1500 字符的长 JSON 就是一行，折行只发生
在前端 xterm.js 的渲染里。这样 read 的分页、problems 的行号、模型复制粘贴
看到的是同一份东西，不会因为窗口宽窄而漂移。

字节处理规则（都是人在终端里会看到的效果）：
  - ESC 序列（CSI / OSC / 其他两字节）全部丢弃，不留控制字符
  - `\b` 退一格；`\r` 回车重写当前行（进度条原地刷新）；`\n` 提交一行
  - alt-screen（ESC[?1049h … l）期间不收集：vim/less 的画面不进日志，
    否则整份日志会被全屏程序的重绘刷满
  - 当前还没换行的行（提示符、"Password: "）也算最后一行，read 能看到

保留最近 N 行，绝对行号单调不减；被挤掉的旧行只影响 from 的最早可取范围。
*/
package service

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	termLogLines   = 4000       // 保留的日志行数（超出丢最旧）
	termLogLineCap = 256 * 1024 // 单行字符上限，防一个没有换行的巨流吃光内存
)

type termLog struct {
	max   int
	lines []string // 保留的已提交行
	// committed 是历史提交过的总行数（含已被挤掉的），绝对行号靠它保稳
	committed int
	cur       []rune
	col       int // 光标在当前行内的列（\r 回 0、覆写进度条靠它）

	/* ANSI 解析状态 */
	st   termLogState
	csi  []byte
	pend []byte // UTF-8 残字节
	alt  int    // alt-screen 嵌套层数
}

type termLogState int

const (
	logNormal termLogState = iota
	logEsc
	logCSI
	logOSC
	logOSCEsc // OSC 里见到了 ESC，等 '\'
)

func newTermLog(max int) *termLog {
	if max <= 0 {
		max = termLogLines
	}
	return &termLog{max: max}
}

/* write 吃进一段 PTY 输出。调用方持有会话锁。 */
func (l *termLog) write(p []byte) {
	l.pend = append(l.pend, p...)
	for len(l.pend) > 0 {
		r, size := utf8.DecodeRune(l.pend)
		if r == utf8.RuneError && size == 1 {
			if !utf8.FullRune(l.pend) {
				return // 等后续字节补完这个字符
			}
			l.pend = l.pend[1:] // 非法字节：丢
			continue
		}
		l.emit(r)
		l.pend = l.pend[size:]
	}
}

func (l *termLog) emit(r rune) {
	switch l.st {
	case logEsc:
		switch r {
		case '[':
			l.st, l.csi = logCSI, l.csi[:0]
		case ']':
			l.st = logOSC
		default:
			l.st = logNormal
		}
		return
	case logCSI:
		if r >= 0x40 && r <= 0x7e { // final byte
			l.finishCSI(r)
			l.st = logNormal
			return
		}
		if len(l.csi) < 64 {
			l.csi = append(l.csi, byte(r))
		}
		return
	case logOSC:
		if r == 0x07 {
			l.st = logNormal
		} else if r == 0x1b {
			l.st = logOSCEsc
		}
		return
	case logOSCEsc:
		/* OSC 以 ESC \ 结束；不是反斜杠就当 OSC 还在继续 */
		if r == '\\' {
			l.st = logNormal
		} else {
			l.st = logOSC
		}
		return
	}

	/* 正常状态 */
	if r == 0x1b {
		l.st = logEsc
		return
	}
	if l.alt > 0 {
		return // 全屏程序期间不留任何文本
	}
	switch r {
	case '\n':
		l.commit()
	case '\r':
		l.col = 0 // 回车回行首：不删内容，之后写入会覆盖
	case '\b':
		if l.col > 0 {
			l.col--
		}
	case '\t':
		l.appendRune(r)
	default:
		if r < 0x20 || r == 0x7f {
			return // 其他控制字符不上日志
		}
		l.appendRune(r)
	}
}

func (l *termLog) appendRune(r rune) {
	if l.col < len(l.cur) {
		l.cur[l.col] = r
	} else {
		if len(l.cur) >= termLogLineCap {
			return
		}
		l.cur = append(l.cur, r)
	}
	l.col++
}

/* finishCSI 收尾一个 CSI：擦行清当前行尾部，1049/47/1047 切 alt-screen，G/H 定光标列。 */
func (l *termLog) finishCSI(final rune) {
	params := string(l.csi)
	alt := strings.Contains(params, "?1049") ||
		strings.Contains(params, "?1047") ||
		strings.Contains(params, "?47")
	switch final {
	case 'h':
		if alt {
			l.alt++
		}
	case 'l':
		if alt && l.alt > 0 {
			l.alt--
		}
	case 'K': // 擦除：0/空=光标到行尾，1=行首到光标，2=整行
		switch {
		case strings.HasPrefix(params, "2"):
			l.cur = l.cur[:0]
			l.col = 0
		case strings.HasPrefix(params, "1"):
			if l.col > len(l.cur) {
				l.col = len(l.cur)
			}
			for i := 0; i < l.col && i < len(l.cur); i++ {
				l.cur[i] = ' '
			}
		default:
			if l.col < len(l.cur) {
				l.cur = l.cur[:l.col]
			}
		}
	case 'G': // 光标移到第 n 列（1 基）
		n := 1
		if params != "" {
			if v, err := strconv.Atoi(strings.TrimSuffix(params, ";")); err == nil && v > 0 {
				n = v
			}
		}
		l.col = n - 1
		if l.col > len(l.cur) {
			l.col = len(l.cur)
		}
	}
}

func (l *termLog) commit() {
	l.lines = append(l.lines, string(l.cur))
	l.committed++
	l.cur = l.cur[:0]
	l.col = 0
	if len(l.lines) > l.max {
		drop := len(l.lines) - l.max
		rest := make([]string, l.max)
		copy(rest, l.lines[drop:])
		l.lines = rest
	}
}

/* firstNo 是当前可读的第一行的绝对行号。 */
func (l *termLog) firstNo() int {
	n := l.committed - len(l.lines) + 1
	if n < 1 {
		n = 1
	}
	return n
}

/* lastNo 是最后一行的绝对行号（含还没换行的当前行）。 */
func (l *termLog) lastNo() int {
	n := l.committed
	if len(l.cur) > 0 {
		n++
	}
	return n
}

/* all 返回可读的全部行（不含行号）。 */
func (l *termLog) all() []string {
	out := make([]string, 0, len(l.lines)+1)
	out = append(out, l.lines...)
	if len(l.cur) > 0 {
		out = append(out, string(l.cur))
	}
	return out
}

/* lastLine 返回最后一行文本（含还没换行的当前行——提示符就住在这里）。 */
func (l *termLog) lastLine() string {
	if len(l.cur) > 0 {
		return string(l.cur)
	}
	if len(l.lines) > 0 {
		return l.lines[len(l.lines)-1]
	}
	return ""
}

/*
slice 取 [from, from+n) 区间的行，返回内容、实际起始绝对行号。

from 早于保留范围时从最早可读行开始（dropped=true），调用方据此提示
「更早的行已滚出保留范围」。n<=0 表示到末尾。
*/
func (l *termLog) slice(from, n int) (lines []string, start int, dropped bool) {
	all := l.all()
	first := l.firstNo()
	start = from
	if start < first {
		start, dropped = first, start < first
	}
	idx := start - first
	if idx >= len(all) {
		return nil, start, dropped
	}
	end := len(all)
	if n > 0 && idx+n < end {
		end = idx + n
	}
	return all[idx:end], start, dropped
}

/* reset 清掉日志（shell 重启之后新会话从空开始，旧历史仍留在存档里）。 */
func (l *termLog) reset() {
	l.lines = nil
	l.cur = l.cur[:0]
	l.col = 0
	l.committed = 0
	l.st = logNormal
	l.csi = nil
	l.pend = nil
	l.alt = 0
}
