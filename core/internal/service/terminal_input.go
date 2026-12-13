package service

/*
writeInput 是用户键盘与 AI send 共用的写入口：把一段字节写进终端的 PTY。

两处平台差异在这里收口（其余一律原样写，语义仍是「人打字」）：

 1. 多行：cmd 不把传入的裸 \n 当回车，一次写入多行会被拼成一条命令——
    实测「for ... 循环」那一行后面直接粘上了下一条命令，两行都不执行。
    这里按行拆开、每行补 \r，效果与人在终端里粘贴多行一致。
 2. ^C：ConPTY 不把 0x03 变成控制台 Ctrl+C 事件，cmd / powershell 起的
    命令收不到，终端卡住。写完 ^C 略等一会儿（让 python、vim 这类读输入的
    程序自己先处理），再把 shell 名下的前台子进程结束掉（Windows 实现见
    terminal_proc_windows.go；Unix 由 PTY 行规程变成 SIGINT，无需额外动作）。
*/

import (
	"bytes"
	"time"
)

const (
	/* 多行逐行写入的间隔：行编辑器逐行吃，连写会丢行 */
	termPasteGap = 12 * time.Millisecond
	/* ^C 先给程序自己一点时间，再兜底结束前台子进程 */
	termInterruptLag = 200 * time.Millisecond
)

/* writeInput 写一段输入（用户键盘 / AI send 共用）。 */
func (s *TerminalService) writeInput(sess *TermSession, b []byte) {
	sess.mu.Lock()
	p := sess.pty
	pid := 0
	if sess.cmd != nil && sess.cmd.Process != nil {
		pid = sess.cmd.Process.Pid
	}
	sess.mu.Unlock()
	if p == nil || len(b) == 0 {
		return
	}
	for i, line := range splitPaste(b) {
		if i > 0 {
			time.Sleep(termPasteGap)
		}
		_, _ = p.Write(line) //nolint:errcheck
	}
	if bytes.IndexByte(b, 0x03) >= 0 {
		go func() {
			time.Sleep(termInterruptLag)
			interruptForeground(pid)
		}()
	}
}

/*
splitPaste 把输入按行拆成「每行带 \r」的片段。

单行输入原样返回（一个字节都不改）。多行时：\r\n 归一成 \n，逐行补 \r，
末尾的空行不再产生一条空命令（粘贴一段以换行结尾的多行文本不该多敲一次回车）。
*/
func splitPaste(b []byte) [][]byte {
	if bytes.IndexByte(b, '\n') < 0 {
		return [][]byte{b}
	}
	raw := bytes.Split(b, []byte("\n"))
	out := make([][]byte, 0, len(raw))
	for i, l := range raw {
		l = bytes.TrimSuffix(l, []byte("\r"))
		if i == len(raw)-1 && len(l) == 0 {
			break
		}
		line := make([]byte, 0, len(l)+1)
		line = append(line, l...)
		out = append(out, append(line, '\r'))
	}
	return out
}
