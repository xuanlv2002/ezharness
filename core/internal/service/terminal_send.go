package service

/* SendTerm 与 waitQuiet 的实现：send 只做「打字 + 等安静」，不挂任何协议。 */

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ezharness/core/internal/warp/sessionctx"
)

const (
	sendKeepMax  = 260 // 超过这么多行就整形（send 的结果不给人翻页，只给模型看要点）
	sendKeepHead = 40  // 整形后保留的头部行数（命令回显/开头上下文）
	sendKeepTail = 200 // 整形后保留的尾部行数（错误通常收在末尾）
)

/*
SendTerm 把调用方给的字节原样写进终端，然后最多等到「安静下来」就返回。

语义就是人打字：写入 = 调用方给的字节 + "\r"（纯控制输入如 \u0003 原样写、
不补回车），一个字节都不多加——没有哨兵、没有包装、没有临时脚本。因此
python REPL / ssh / vim / 密码提示这些交互程序都能正常工作。

采集期：
  - waitMs（默认 1000ms，夹在 0..10000）是这次最多驻留多久
  - 其中 150ms 没有新字节就认为这轮反馈结束了，立刻返回（不耗满 waitMs）
  - 持续输出（tail -f）到点返回已产出的部分；密码提示这类无输出则立刻返回空
  - 不返回「还在跑」，没反馈就是没反馈，要看进度用 ReadTerm

退出码不返回：要拿到 $? 必须再往 stdin 多打一条命令，那就不止「人敲的字」了。
需要就自己 send("echo $?")。shell 已退出时先重启再写，标签与历史都还在。
*/
func (s *TerminalService) SendTerm(ctx context.Context, id, cmd string, waitMs int) (string, error) {
	sess, err := s.Get(id)
	if err != nil {
		return "", err
	}
	if waitMs < 0 {
		waitMs = 0
	}
	if waitMs == 0 {
		waitMs = termSendWaitMs
	}
	if waitMs > termSendWaitMax {
		waitMs = termSendWaitMax
	}

	sess.mu.Lock()
	if err := sess.claim(sessionctx.ID(ctx), sessionctx.Label(ctx)); err != nil {
		sess.mu.Unlock()
		return "", err
	}
	/* 同一终端同时只能有一条 send：两条输入会在同一个屏上交织，读出来分不清 */
	if sess.sending {
		sess.mu.Unlock()
		return "", fmt.Errorf("终端 %s 上还有一条 send 在采集输出，等它返回再发下一条", id)
	}
	sess.sending = true
	restarted := false
	if sess.exited || sess.pty == nil {
		sess.mu.Unlock()
		if err := sess.restart(s); err != nil {
			return "", err
		}
		restarted = true
	} else {
		sess.mu.Unlock()
	}
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})

	defer func() {
		sess.mu.Lock()
		sess.sending = false
		sess.mu.Unlock()
		s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	}()

	/* 记录起点：这次 send 新增的日志行就从这个绝对行号开始 */
	writeAt := time.Now()
	sess.mu.Lock()
	startLine := sess.log.lastNo() + 1
	sess.lastOut = writeAt
	sess.mu.Unlock()

	// 写入：原样，只补回车
	payload := decodeEscapes(cmd)
	if !isRawControl(payload) {
		payload += "\r"
	}
	sess.mu.Lock()
	p := sess.pty
	sess.mu.Unlock()
	if p != nil {
		_, _ = p.Write([]byte(payload))
	}

	quiet := waitQuiet(ctx, sess, writeAt, time.Duration(waitMs)*time.Millisecond)

	/* 取这次新增的行（绝对行号区间，行号与窗口宽度无关） */
	sess.mu.Lock()
	endLine := sess.log.lastNo()
	exited := sess.exited
	taken := sess.takenOver
	info := *sess.info()
	total := sess.log.lastNo()
	var lines []string
	if endLine >= startLine {
		lines, _, _ = sess.log.slice(startLine, endLine-startLine+1)
	}
	sess.mu.Unlock()

	if taken && !quiet {
		return "", errTakenOver(id)
	}

	text, shapeNote := shapeSendOutput(lines)
	note := sendNote(quiet, restarted, exited)
	if shapeNote != "" {
		note = joinNote(note, shapeNote)
	}
	probs, warns := classify(lines, startLine)
	if warns > 0 {
		note = joinNote(note, fmt.Sprintf("另 %d 行 warning", warns))
	}
	return termResultPagedProblems(info, text, note, total, startLine, startLine+len(lines)-1, probs, warns), nil
}

/* restart 给已退出的会话重启 shell（保留标签与日志）。 */
func (sess *TermSession) restart(svc *TerminalService) error {
	sess.mu.Lock()
	if !sess.exited {
		sess.mu.Unlock() // 别人已经重启过了
		return nil
	}
	sess.log.write([]byte("\n── shell 已重启 ──\n"))
	sess.mu.Unlock()
	return sess.spawn(svc, 120, 30)
}

/*
	waitQuiet 等到「安静」或 waitMs 到点；返回 true 表示真的安静下来了。

安静 = 距最后一次输出（还没输出过则距写入时刻）超过 150ms。这样：
  - 命令秒回 → 输出完 150ms 就返回，不等满 waitMs
  - tail -f 这种持续输出 → 到点返回已产出的部分（false）
  - 没有任何反馈（python3 -q 启动、密码提示）→ 150ms 后返回空
*/
func waitQuiet(ctx context.Context, sess *TermSession, start time.Time, wait time.Duration) bool {
	deadline := start.Add(wait)
	for {
		sess.mu.Lock()
		last := sess.lastOut
		ch := sess.condCh
		taken, exited := sess.takenOver, sess.exited
		sess.mu.Unlock()
		if taken || exited {
			return false
		}
		if last.Before(start) {
			last = start
		}
		idle := time.Since(last)
		if idle >= termSendQuiet {
			return true
		}
		now := time.Now()
		if !now.Before(deadline) {
			return false
		}
		d := termSendQuiet - idle
		if rem := deadline.Sub(now); rem < d {
			d = rem
		}
		if d < time.Millisecond {
			d = time.Millisecond
		}
		select {
		case <-ctx.Done():
			return false
		case <-ch:
		case <-time.After(d):
		}
	}
}

/* sendNote 拼一句简短注记：只在有值得说的状态时出现。 */
func sendNote(quiet, restarted, exited bool) string {
	var parts []string
	if restarted {
		parts = append(parts, "shell 之前已退出，已重启")
	}
	if exited {
		parts = append(parts, "shell 已退出（标签保留，历史仍可读；下一次 send 会自动重启）")
	} else if !quiet {
		parts = append(parts, "仍在输出，可能未结束：用 action=read 看进度；要中止发 \\u0003")
	}
	return strings.Join(parts, "；")
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "；" + b
}

/*
shapeSendOutput 给 send 的正文整行数：超过 260 行就只留头 40 + 尾 200。

send 是一次性回传、不分页；几百行日志整段塞进上下文既占位又淹没要点。行号
区间在中间标出来，指向用 read from= 精读（read 按绝对行号，不依赖这份截断）。
*/
func shapeSendOutput(lines []string) (string, string) {
	if len(lines) <= sendKeepMax {
		return strings.Join(lines, "\n"), ""
	}
	omitted := len(lines) - sendKeepHead - sendKeepTail
	out := make([]string, 0, sendKeepHead+sendKeepTail+1)
	out = append(out, lines[:sendKeepHead]...)
	out = append(out, fmt.Sprintf("…（中间 %d 行已省略；用 action=read from=<行号> 精读）", omitted))
	out = append(out, lines[len(lines)-sendKeepTail:]...)
	return strings.Join(out, "\n"),
		fmt.Sprintf("共 %d 行，只回了头 %d + 尾 %d", len(lines), sendKeepHead, sendKeepTail)
}
