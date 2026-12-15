package service

/* SendTerm 与 waitQuiet 的实现：send 只做「打字 + 等安静」，不挂任何协议。 */

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"ezharness/core/internal/warp/sessionctx"
)

const (
	sendKeepMax  = 260 // 超过这么多行就整形（send 的结果不给人翻页，只给模型看要点）
	sendKeepHead = 40  // 整形后保留的头部行数（命令回显/开头上下文）
	sendKeepTail = 200 // 整形后保留的尾部行数（错误通常收在末尾）

	/* shell 退出后等最后一段输出排完的上限（不是等静默，是等管道排空） */
	termExitDrainMax = 400 * time.Millisecond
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
	/* 记住 cd 过的目录：shell 意外退出后重启要回到这里（环境变量没法自动恢复） */
	if d := cdTarget(cmd); d != "" {
		sess.lastDir = d
	}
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
		/* 多行拆行、^C 的 Ctrl+C 兜底都在 writeInput 里（用户键盘走同一个入口） */
		s.writeInput(sess, []byte(payload))
	}

	quiet := waitQuiet(ctx, sess, writeAt, time.Duration(waitMs)*time.Millisecond)
	/* shell 退出时最后一段输出可能还在读管道：给它一小会儿把尾巴收完，
	   否则「call exit1.bat」这类命令的脚本输出会整段丢掉（只看到 exited + 空输出）。
	   退出了就不存在「未结束」了，当作安静处理。 */
	if exitDrained(sess, writeAt) {
		quiet = true
	}

	/* 取这次新增的行（绝对行号区间，行号与窗口宽度无关） */
	sess.mu.Lock()
	endLine := sess.log.lastNo()
	exited := sess.exited
	taken := sess.takenOver
	info := *sess.info()
	total := sess.log.lastNo()
	/* quiet 已经说明 150ms 无新字节；再看最后一行像不像提示符 */
	atPrompt := !exited && quiet && looksLikePrompt(sess.log.lastLine())
	var lines []string
	if endLine >= startLine {
		lines, _, _ = sess.log.slice(startLine, endLine-startLine+1)
	}
	sess.mu.Unlock()

	if taken && !quiet {
		return "", errTakenOver(id)
	}

	/* 命令自己把 shell 弄退了（source 带 exit、exec 之类）：这是用户的命令导致
	   的，不是工具问题，但后果要说清——env 没了，下次 send 才会重启 */
	if exited {
		hint := exitHint(cmd)
		if hint != "" {
			return termResultPagedProblems(info, strings.Join(lines, "\n"), hint, 0, 0, 0, nil, 0, false), nil
		}
	}

	text, shapeNote := shapeSendOutput(lines)
	note := sendNote(quiet, restarted, exited)
	if shapeNote != "" {
		note = joinNote(note, shapeNote)
	}
	/* 命令回显不是程序输出：从 problems 判定里排除（否则多行命令/heredoc/注释里的
	   error 字样会被误报） */
	echoLines := echoOf(decodeEscapes(cmd))
	probs, warns := classifySkipping(lines, startLine, echoLines)
	if warns > 0 {
		note = joinNote(note, fmt.Sprintf("另 %d 行 warning", warns))
	}
	return termResultPagedProblems(info, text, note, total, startLine, startLine+len(lines)-1, probs, warns, atPrompt), nil
}

/* restart 给已退出的会话重启 shell（保留标签与日志）。 */
func (sess *TermSession) restart(svc *TerminalService) error {
	sess.mu.Lock()
	if !sess.exited {
		sess.mu.Unlock() // 别人已经重启过了
		return nil
	}
	sess.log.write([]byte("\n── shell 已重启 ──\n"))
	/* 重启后 cwd/env 回到初始值：把这个图出来，模型才不会在错误的目录里干活 */
	from := sess.lastDir
	sess.mu.Unlock()
	if err := sess.spawn(svc, 120, 30); err != nil {
		return err
	}
	if from != "" {
		/* 等提示符就绪再补 cd：紧跟着写会留在提示符上一行 */
		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) {
			sess.mu.Lock()
			got, last := sess.gotOutput, sess.lastOut
			sess.mu.Unlock()
			if got && time.Since(last) > 50*time.Millisecond {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		sess.mu.Lock()
		p := sess.pty
		sess.mu.Unlock()
		if p != nil {
			_, _ = p.Write([]byte(cdCommand(from) + "\r"))
		}
		sess.mu.Lock()
		sess.log.write([]byte("（已回到 " + from + "；环境变量需重新 export）\n"))
		sess.mu.Unlock()
	}
	return nil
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

/*
exitDrained 在 shell 刚退出时等一下最后那段输出。

waitPump 一看到进程退出就把 send 族醒（不等静默），而 readPump 可能还在把
管道里剩的字节写进日志。子进程退出的最后一屏（脚本输出、报错尾巴）就这样被
丢掉，对“call 一个带 exit 的 .bat”这种命令尤其明显：拿到 exited=true 却一个字
没输出。这里最多等 400ms，直到输出真正安静下来。
返回 true 表示确实发生了等待（当前未退出则立即返回 false）。
*/
func exitDrained(sess *TermSession, start time.Time) bool {
	deadline := time.Now().Add(termExitDrainMax)
	waited := false
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		exited, last := sess.exited, sess.lastOut
		sess.mu.Unlock()
		if !exited {
			return waited
		}
		waited = true
		if last.After(start) && time.Since(last) >= termSendQuiet {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return waited
}

/* sendNote 拼一句简短注记：只在有值得说的状态时出现。 */
func sendNote(quiet, restarted, exited bool) string {
	var parts []string
	if restarted {
		parts = append(parts, "shell 之前已退出，已重启：cwd 已回到原目录，但**环境变量、别名、函数全部丢失**（需要就重新 export）")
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

/*
cdTarget 从命令里取出 cd 的目标目录（没有 cd 就返回空）。

只认「单行、段首是 cd」这种最常见形态：`cd /tmp`、`cd ~`、`cd ..`、
`cd /d D:\x`（Windows 跨盘）、`export A=1 && cd /x` 里的最后一段。
带引号的路径（含空格）保留原样——重启后补的那条 cd 由 shell 自己解析，
和用户手敲一致。

存在的意义：shell 被 source 掉的 exit 弄死、重启后 cwd 回到初始目录，模型
若没察觉就会在错的目录里继续干活（实测踩过：从 /tmp 被打回 workspace）。
*/
func cdTarget(cmd string) string {
	for _, seg := range strings.FieldsFunc(cmd, func(r rune) bool {
		return r == '\n' || r == ';' || r == '&' || r == '|'
	}) {
		seg = strings.TrimSpace(seg)
		if !strings.HasPrefix(seg, "cd ") && !strings.HasPrefix(seg, "cd\t") {
			continue
		}
		arg := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(seg, "cd"), "\t"))
		/* Windows 的 `cd /d 路径`：/d 是开关，不是目录 */
		for _, flag := range []string{"/d ", "/D ", "/d\t", "/D\t"} {
			if strings.HasPrefix(arg, flag) {
				arg = strings.TrimSpace(arg[len(flag):])
				break
			}
		}
		if len(arg) >= 2 && (arg[0] == '"' || arg[0] == '\'') && arg[len(arg)-1] == arg[0] {
			if inner := arg[1 : len(arg)-1]; inner != "" {
				return inner
			}
			continue
		}
		if arg != "" && !strings.ContainsAny(arg, " \t") {
			return arg
		}
	}
	return ""
}

/* shQuote 用单引号包住路径（可能含空格）。 */
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

/*
echoOf 返回这条命令在屏幕上会回显成哪几行（去掉首尾空白）。

zsh 的续行提示符会把多行命令显示成 `cmdand subsh`、`heredoc>`、`dquote>` 这类
前缀，所以匹配时要**把行首的续行提示符剥掉**再比——只比整行的话，
`heredoc> # 这里只是注释` 对不上 `# 这里只是注释`，注释里的 error 字样就被
当成了问题行（实测踩过）。

匹配不上就不排除：宁可多报一条问题行，也不要漏掉真错误。
*/
func echoOf(cmd string) []string {
	raw := strings.Split(strings.TrimRight(cmd, "\n"), "\n")
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

/*
continuationPrefix 是 zsh 续行提示符的形态（PS2 默认 `> `，开 promptsubst 等

	选项后会带上前一个词：`heredoc>`、`dquote>`、`cmdand>`）。
*/
var continuationPrefixes = []string{"heredoc> ", "dquote> ", "cmdand> ", "cmdsub> ", "quote> ", "backquote> ", "> "}

/* stripContinuation 剥掉行首的续行提示符（有则剥，没有原样返回）。 */
func stripContinuation(l string) string {
	for _, p := range continuationPrefixes {
		if strings.HasPrefix(l, p) {
			return strings.TrimSpace(l[len(p):])
		}
	}
	return l
}

/*
exitHint 命中「这条命令会让 shell 自己退出」时返回一句提醒，否则空。

source/sh/. 一个带 exit 的脚本是典型：exit 作用在当前 shell 上（不像 bash x.sh
开子进程），标签不会消失但会话状态全丢。实测这是最常见的"终端怎么突然变了"
的来源，所以当场说清，而不是等模型下次 send 才发现环境不对。

Windows 的 cmd 没有 source，但 `call 脚本.bat` 与直接跑 `x.bat` 同样在当前
shell 里执行，脚本里的 exit 会把 cmd 一起退掉（实测 call build.bat → shell 退出），
所以两边都认，只是给的替代写法不同。
*/
func exitHint(cmd string) string {
	c := strings.TrimSpace(cmd)
	if c == "" {
		return ""
	}
	first := strings.FieldsFunc(c, func(r rune) bool { return r == ' ' || r == '\t' })[0]
	sourced := first == "source" || first == "."
	if runtime.GOOS == "windows" {
		lower := strings.ToLower(first)
		sourced = sourced || lower == "call" || strings.HasSuffix(lower, ".bat") || strings.HasSuffix(lower, ".cmd")
	}
	if !sourced {
		return ""
	}
	if runtime.GOOS == "windows" {
		return "⚠ 这条命令让 shell 自己退出了：cmd 里的 call/直接执行 .bat 与 source 一样作用于**当前 shell**，脚本里的 exit 把 cmd 一起退掉。标签和历史都还在，但环境变量、别名、函数全丢了；下次 send 会自动重启。要在子进程里跑带 exit 的脚本，用 `cmd /c 脚本.bat`。"
	}
	return "⚠ 这条 source 让 shell 自己退出了：exit 在 source 里作用于**当前 shell**（不像 `bash 脚本名` 开子进程）。标签和历史都还在，但环境变量、别名、函数全丢了；下次 send 会自动重启。要跑带 exit 的脚本请用 `bash 脚本名`。"
}
