/*
魔法看板·共享终端:多终端全局公共池(跨会话共享,个人助手语义:任何
会话都能操作全部终端)。每个终端是一个 ConPTY + shell 进程,用户
(WS 输入)与 AI(term_* 工具)共写同一终端。同一串字节有两个去向:原始字节
进环形缓冲(WS 重连 hello 回放,前端 xterm.js 自己渲染),同时重放进
termScreen(见 termscreen.go——ConPTY 发的是屏幕 diff,不按终端语义重放
就会把提示符、命令、输出糊成一行)。AI 侧两条读法都不靠持久游标:send 等
输出静默后把这次命令改动的那几行带回;read 取屏幕末尾 N 行,读多少次都是
同一份、天然幂等。终端清单供 agent_status 基线对比(每会话的 ResSnapshot
独立——A 会话首轮见到 B 会话开的终端同样报"新增",模型各自知悉全局终端
水位)。
*/
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	pty "github.com/aymanbagabas/go-pty"

	"ezharness/core/internal/warp/sessionctx"
)

/* TermInfo 是终端清单条目(WS/REST/AI 清单共用)。 */
type TermInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Desc   string `json:"desc,omitempty"` // 用途描述(创建时给出,看板提示展示)
	Origin string `json:"origin"`         // 创建来源:"AI" / "用户" / "快应用·<应用名>"
	Exited bool   `json:"exited"`         // shell 已退出(连接保留可看残留输出)
	/* AI 占用与用户接管（与浏览器标签同款语义）：AI 调用即占用，占用保持到
	   本轮 loop 结束或用户接管；用户接管后 AI 的写操作一律被拒，直到用户点「释放」。 */
	AIbusy    bool   `json:"aiBusy"`          // AI 持有：某会话锁定中（看板标签显示「AI 操作中」）
	TakenOver bool   `json:"takenOver"`       // 用户已接管：AI 的 send/run 被拒
	Owner     string `json:"owner,omitempty"` // 占用的会话**展示名**（"会话 xxxx"）；互斥用内部会话 ID
}

/* termResult 是 term_* 工具的操作返回:身份/状态 + 输出 + 注记。 */
type termResult struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Desc     string `json:"desc,omitempty"`
	Exited   bool   `json:"exited"`
	Output   string `json:"output,omitempty"`
	Note     string `json:"note,omitempty"`
	Job      string `json:"job,omitempty"`      // run/result：任务 id
	State    string `json:"state,omitempty"`    // run/result：running | done
	ExitCode *int   `json:"exitCode,omitempty"` // result：完成后的退出码
	/* 分页视图：read/result 一次给一页，模型据此往回翻 */
	TotalLines int    `json:"totalLines,omitempty"` // 可读总行数（回滚 + 可视屏 / 任务输出）
	Range      string `json:"range,omitempty"`      // 本页行区间，如 "1201-1300/2000"（1 基、含两端）
	NextOffset int    `json:"nextOffset,omitempty"` // 继续往前翻时该传的 offset（已到顶部则不输出）
	/* 把 error/fail/warn/panic 这类行拎出来，带页内行号——“错在哪”不必模型自己通读 */
	Problems []string `json:"problems,omitempty"`
}

/* TermFrame 是 service → WS 订阅者的广播帧(controller 负责编码)。 */
type TermFrame struct {
	Type     string     `json:"type"` // data | terminals
	ID       string     `json:"id,omitempty"`
	Data     []byte     `json:"-"` // data 帧原始 PTY 字节
	Sessions []TermInfo `json:"sessions,omitempty"`
}

const (
	termRingSize = 2 * 1024 * 1024 // 每终端输出环形缓冲（run 任务重放与 read 都从它取，留足长任务余量）
	termReadBuf  = 4096
	termSubsBuf  = 64  // 每订阅者帧队列,满丢帧(重连 hello 兜底)
	termReadLine = 100 // read 默认返回的末尾行数

	termReadMax   = 300   // read/result 单页行数上限（更多靠 offset 往前翻）
	termPageChars = 16000 // 单页字符上限，超过保留尾部并提示分页
	termJobLines  = 200   // result 完成时默认给的尾部行数

	termSendQuiet = 800 * time.Millisecond // send 的静默判定窗:这么久没新输出就算命令做完了
	termSendWait  = 10 * time.Second       // send 单次等待上限(长驻命令到点先返回,后续靠 read)
	termPollStep  = 50 * time.Millisecond  // 等待轮询间隔
)

/* ── 环形缓冲 ── */

type ringBuffer struct {
	buf     []byte
	head    int // 起始下标
	size    int
	written int64 // 累计写入(取"从某点起的新增"用)
}

func newRing(n int) *ringBuffer { return &ringBuffer{buf: make([]byte, n)} }

func (r *ringBuffer) append(p []byte) {
	for len(p) > 0 {
		if r.size == len(r.buf) { // 满:按本次写入量丢最旧(腾出的空间才可写)
			advance := min(len(p), len(r.buf))
			r.head = (r.head + advance) % len(r.buf)
			r.size -= advance
		}
		tail := (r.head + r.size) % len(r.buf)
		n := min(len(r.buf)-tail, len(r.buf)-r.size, len(p))
		copy(r.buf[tail:tail+n], p[:n])
		r.size += n
		r.written += int64(n)
		p = p[n:]
	}
}

/*
since 返回累计写入偏移 after 之后的字节，以及这些字节的实际起始偏移。

环形缓冲只保留最近 size 字节：after 落在已丢弃区间时只能从现存最旧处给，
第二个返回值如实告知实际起点——调用方比较它和传入的 after 就知道有没有丢头。
*/
func (r *ringBuffer) since(after int64) ([]byte, int64) {
	oldest := r.written - int64(r.size)
	if after < oldest {
		after = oldest
	}
	n := int(r.written - after)
	out := make([]byte, 0, n)
	start := (r.head + int(after-oldest)) % len(r.buf)
	for n > 0 {
		chunk := min(n, len(r.buf)-start)
		out = append(out, r.buf[start:start+chunk]...)
		start = (start + chunk) % len(r.buf)
		n -= chunk
	}
	return out, after
}

/* snapshot 有序全量副本。 */
func (r *ringBuffer) snapshot() []byte {
	out := make([]byte, 0, r.size)
	start := r.head
	for i := 0; i < r.size; {
		end := min(start+r.size-i, len(r.buf))
		out = append(out, r.buf[start:end]...)
		i += end - start
		start = 0
	}
	return out
}

/* ── 终端会话 ── */

type TermSession struct {
	ID     string
	Name   string
	Desc   string
	Origin string

	mu           sync.Mutex
	pty          pty.Pty
	cmd          *pty.Cmd
	ring         *ringBuffer   // 原始字节(WS 重连 hello 回放用)
	screen       *termScreen   // 按终端语义重放的屏幕(AI 的 send/read 用)
	lastOut      time.Time     // 最近一次输出的时刻(send 的静默判定)
	gotOutput    bool          // 是否收到过 shell 输出（Launch 等提示符用）
	condCh       chan struct{} // 有输出即 close 广播(读泵唤醒等待者)
	exited       bool
	jobs         map[string]*termJob // run 动作的异步任务(id → 状态)
	jobSeq       int
	takenOver    bool // 用户已接管
	needListSync bool // 占用状态变了，清单需要重新广播（锁内置位、锁外执行）
	/* owner 是占用者的**会话 ID**（唯一，互斥与释放的键）；ownerName 是它的
	   展示名（只给人看：拒绝提示与看板标注）。锁的边界是「一轮 loop」：
	   本轮结束（release-owner）或用户接管才释放，一次调用结束不清。 */
	owner     string
	ownerName string
}

/* ── 服务 ── */

/* TerminalService 管理全部终端(全局单例,随换代重建)。 */
type TerminalService struct {
	mu       sync.Mutex
	seq      int
	sessions map[string]*TermSession
	subs     map[*termSub]struct{}
	workDir  string
}

/* NewTerminalService 构造(workDir 与 agent shell 同目录)。 */
func NewTerminalService(workDir string) *TerminalService {
	return &TerminalService{
		sessions: map[string]*TermSession{},
		subs:     map[*termSub]struct{}{},
		workDir:  workDir,
	}
}

/*
ensureUTF8Locale 保证子 shell 跑在 UTF-8 locale 下。

桌面应用（从 Finder/Startup 启动）通常不带 LANG，继承到的环境里没有任何
UTF-8 设置。这时 zsh 把非 ASCII 字节当“不可打印字符”，回显中文会变成
<00ad><0096> 这种转义，用户看到的就是“乱码”。已有 UTF-8 设置就原样保留
（不覆盖用户自己的 locale），只补缺的。
*/
func ensureUTF8Locale(env []string) []string {
	has := func(prefix string) string {
		for _, e := range env {
			if strings.HasPrefix(e, prefix) {
				return e[len(prefix):]
			}
		}
		return ""
	}
	isUTF8 := func(v string) bool {
		v = strings.ToLower(v)
		return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
	}
	if isUTF8(has("LC_ALL=")) || isUTF8(has("LC_CTYPE=")) || isUTF8(has("LANG=")) {
		return env
	}
	loc := "en_US.UTF-8"
	if runtime.GOOS == "linux" {
		loc = "C.UTF-8"
	}
	return append(env, "LANG="+loc, "LC_CTYPE="+loc)
}

/* shellCommand 返回登录 shell 的路径与启动参数。 */
func shellCommand() (string, []string) {
	if runtime.GOOS == "windows" {
		// 绝对路径:相对名会被按 cmd.Dir 解析(working dir 里没有 cmd.exe)
		if root := os.Getenv("SystemRoot"); root != "" {
			return filepath.Join(root, "System32", "cmd.exe"), nil
		}
		return `C:\Windows\System32\cmd.exe`, nil
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		// 桌面会话未带 SHELL 时优先 bash（交互体验接近用户日常），再退到 sh
		if _, err := os.Stat("/bin/bash"); err == nil {
			sh = "/bin/bash"
		} else {
			sh = "/bin/sh"
		}
	}
	// zsh 的 PROMPT_SP 在首屏打一行反白 % 标记:终端按创建时的列宽打印,
	// 观看端随后缩窄就露出来(多一行 %)。关掉它,用户 rc 与提示符不受影响。
	if filepath.Base(sh) == "zsh" {
		return sh, []string{"-o", "no_promptsp", "-i"}
	}
	return sh, []string{"-i"}
}

/*
Create 启动一个新终端(id 形如 t1/t2);name 是简短标识,desc 是用途描述。

	cols/rows 是观看端实际列行数(0 用默认 120x30):PTY 一开始就按它排版,
	zsh 首屏提示符的部分行标记(%)按同宽擦除,窄窗下不会残留。
*/
func (s *TerminalService) Create(name, desc, origin string, cols, rows int) (*TermInfo, error) {
	return s.create(s.workDir, name, desc, origin, cols, rows)
}

/* CreateIn 在指定目录启动终端（资源页「在集成终端打开」）；dir 空则用工作目录。 */
func (s *TerminalService) CreateIn(dir, name, desc, origin string, cols, rows int) (*TermInfo, error) {
	return s.create(dir, name, desc, origin, cols, rows)
}

/* create 是 Create 与 Launch 的公共实现;dir 是 shell 的初始目录,空则用服务 workDir。 */
func (s *TerminalService) create(dir, name, desc, origin string, cols, rows int) (*TermInfo, error) {
	if dir == "" {
		dir = s.workDir
	}
	/* 与 Resize 同界:越界(含 0)退回默认,不接受离谱尺寸 */
	if cols < 2 || rows < 2 || cols > 500 || rows > 300 {
		cols, rows = 120, 30
	}
	p, err := pty.New()
	if err != nil {
		return nil, fmt.Errorf("pty: %w", err)
	}
	if err := p.Resize(cols, rows); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("pty resize: %w", err)
	}
	shPath, shArgs := shellCommand()
	cmd := p.Command(shPath, shArgs...)
	cmd.Dir = dir
	// 覆盖而非追加 TERM：桌面启动的环境里可能是 dumb/空，追加会保留旧值
	env := make([]string, 0, len(os.Environ())+3)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TERM=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(ensureUTF8Locale(env), "TERM=xterm-256color")

	s.mu.Lock()
	s.seq++
	id := fmt.Sprintf("t%d", s.seq)
	if name == "" {
		name = id
	}
	sess := &TermSession{
		ID: id, Name: name, Desc: desc, Origin: origin,
		pty: p, cmd: cmd, ring: newRing(termRingSize), screen: newTermScreen(cols, rows),
		lastOut: time.Now(), condCh: make(chan struct{}), jobs: map[string]*termJob{},
	}
	/* run 的完成哨兵到达：记退出码与时刻，唤住在等的 result。
	   screen.write 在 readPump 持有 sess.mu 时调用，这里**不能再加锁**。
	   任务完成不释放占用：锁的边界是轮结束（release-owner），与浏览器 holder 一致。 */
	sess.screen.onJobDone = func(jobID string, code int) {
		j := sess.jobs[jobID]
		if j == nil || j.done {
			return // 不属于我们的 job（仿造的哨兵/已完成的重复回调）
		}
		j.done, j.exitCode, j.doneAt = true, code, time.Now()
		close(sess.condCh)
		sess.condCh = make(chan struct{})
		sess.needListSync = true // 任务状态变了，由 readPump 在锁外广播
	}
	s.sessions[id] = sess
	s.mu.Unlock()

	if err := cmd.Start(); err != nil {
		_ = p.Close()
		s.mu.Lock()
		delete(s.sessions, id)
		s.mu.Unlock()
		return nil, fmt.Errorf("start shell: %w", err)
	}
	go sess.readPump(s)
	go sess.waitPump(s)
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	info := *sess.info()
	return &info, nil
}

/*
termJob 是 term_action run 的一条异步命令：发出即返回，完成后取结果。

完成靠哨兵：命令后追加 OSC 7777;<job>;<退出码>，屏模型见到就回调 onJobDone。
用 OSC 而不是 echo 一行标记——标记会混进 read 的输出被模型当正文。
mark 是发出时输出环形缓冲的字节偏移，result 取这之后的**原始字节**重放成文本
作为该命令的输出——不走主屏模型（屏幕是覆写语义，区分不出哪些行是这条命令写的）。
*/
type termJob struct {
	id       string
	command  string
	owner    string    // 发起该任务的会话 ID（完成时只解除它的占用）
	info     *TermInfo // 发出时的终端身份（返回里带上，模型不必再查）
	mark     int64     // 发出时环形缓冲的字节偏移：result 取这之后的原始输出
	started  time.Time
	done     bool
	exitCode int
	doneAt   time.Time
	failed   string // 未拿到哨兵就结束的原因（如 shell 退出），非空即视为失败
}

const termJobKeep = 30 // 每终端保留的已完成任务数(旧的丢弃)

/*
pageOutput 把一段多行输出切成“从末尾往回”的一页。

lines<=0 时：已完成的任务默认尾巴 termJobLines 行、运行中的只给尾巴 30 行
（进度尾部，不把几千行中间输出灌进上下文）。offset 从末尾往回跳过多少行；
返回本页文本与页区间（1 基、含两端），供模型用 offset 继续往前翻。
*/
func pageOutput(output string, lines, offset int, done bool) (string, int, int, int) {
	all := strings.Split(output, "\n")
	for len(all) > 0 && strings.TrimSpace(all[0]) == "" {
		all = all[1:]
	}
	for len(all) > 0 && strings.TrimSpace(all[len(all)-1]) == "" {
		all = all[:len(all)-1]
	}
	total := len(all)
	if lines <= 0 {
		lines = termJobLines
		if !done {
			lines = 30
		}
	}
	if lines > termReadMax {
		lines = termReadMax
	}
	if offset < 0 {
		offset = 0
	}
	end := total - offset
	if end < 0 {
		end = 0
	}
	start := end - lines
	if start < 0 {
		start = 0
	}
	return strings.Join(all[start:end], "\n"), total, start + 1, end
}

/* state 返回 result 给模型的任务状态 JSON：跑完给输出 + 退出码，没跑完给用时与查法。 */
func (j *termJob) state(output string) string {
	return j.statePaged(output, 0, 0, 0)
}

/* statePaged 同 state，额外带分页视图：共多少行、本页区间、往前翻该传的 offset。 */
func (j *termJob) statePaged(output string, total, from, to int) string {
	return j.stateWithProblems(output, total, from, to, nil)
}

/*
stateWithProblems 是 result 的完整返回：分页视图 + 本页内拎出的问题行。

problems 的 Line 已经是**页内行号**（从 1 开始），与 output 的排版一致，
模型看到 “3: npm ERR! ...” 能直接在本页第三行找到。
*/
func (j *termJob) stateWithProblems(output string, total, from, to int, problems []problemHit) string {
	res := termResult{Output: output, Job: j.id, State: "running"}
	if j.info != nil {
		res.ID, res.Name, res.Desc, res.Exited = j.info.ID, j.info.Name, j.info.Desc, j.info.Exited
	}
	if j.done {
		code := j.exitCode
		res.State, res.ExitCode = "done", &code
		res.Note = fmt.Sprintf("任务 %s 已完成，退出码 %d，用时 %ds", j.id, j.exitCode, int(j.doneAt.Sub(j.started).Seconds()))
		if j.failed != "" {
			res.State = "failed"
			res.Note = fmt.Sprintf("任务 %s 未正常结束：%s（用时 %ds）", j.id, j.failed, int(j.doneAt.Sub(j.started).Seconds()))
		}
	} else {
		res.Note = fmt.Sprintf("任务 %s 仍在运行（已 %ds）。不要空转等待：先做别的或告知用户，稍后用 action=result 查；进度可用 action=read 看", j.id, int(time.Since(j.started).Seconds()))
	}
	/* 输出已经过整理：去掉了命令回显与提示符，连续相同行已折叠——
	   告知一句，避免模型发现行数与原始日志对不上时误判丢失 */
	if j.done && total > 0 {
		res.Note += "（输出已整理：已去除命令回显/提示符，连续重复行已折叠）"
	}
	if total > 0 && from > 0 && to >= from {
		res.TotalLines = total
		res.Range = fmt.Sprintf("%d-%d/%d", from, to, total)
		if from > 1 { // 上面还有，按这个 offset 继续往前翻（offset 从末尾往回数行）
			res.NextOffset = total - from + 1
			res.Note += fmt.Sprintf("；上面还有 %d 行，用 offset=%d 往前翻", from-1, res.NextOffset)
		}
	}
	for _, p := range problems {
		res.Problems = append(res.Problems, fmt.Sprintf("%d: %s", p.Line, truncRunes(p.Text, 200)))
	}
	b, err := json.Marshal(res)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (sess *TermSession) info() *TermInfo {
	return &TermInfo{ID: sess.ID, Name: sess.Name, Desc: sess.Desc, Origin: sess.Origin,
		/* 持有 = 某个会话这一轮锁着（owner 非空）。后台 run 任务还在跑**不算**锁：
		   用户释放后就应该真的能操作，不能因为一条 sleep 没跑完又把状态翻回
		   「AI 操作中」（曾让释放按钮看起来无效）。 */
		Exited: sess.exited, AIbusy: !sess.takenOver && sess.owner != "",
		TakenOver: sess.takenOver, Owner: sess.ownerName}
}

/* errTakenOver 是 AI 侧统一的「用户接管了」错误：任何 term_* 调用都立刻返回它。 */
func errTakenOver(id string) error {
	return fmt.Errorf("用户已接管终端 %s——暂停对它的操作，告知用户并等待（用户点「释放」后可继续）", id)
}

/*
	claim 是 AI 写操作（send/run）的准入：用户已接管则拒绝；被别的会话占用也拒绝。

持有保持到本轮结束（ReleaseOwner）或用户接管：同一轮内 AI 的第二次调用拿的
还是同一把锁，别的会话始终进不来。owner 是调用方的**会话 ID**（为空 = 不区分
会话，只看接管），name 是展示名只用于拒绝文案。必须在持有 sess.mu 时调用。
*/
func (sess *TermSession) claim(owner, name string) error {
	if sess.takenOver {
		return fmt.Errorf("用户已接管终端 %s——暂停对它的操作，告知用户并等待（用户点「释放」后可继续）", sess.ID)
	}
	if sess.owner != "" && owner != "" && sess.owner != owner {
		shown := sess.ownerName
		if shown == "" {
			shown = "另一个会话"
		}
		return fmt.Errorf("终端 %s 正由「%s」操作，不能同时操作同一个终端", sess.ID, shown)
	}
	sess.owner = owner
	sess.ownerName = name
	return nil
}

/*
readPump 持续读 PTY 输出:入 ring(WS 回放)+ 重放进屏幕(AI 读写)、刷新静默

	时钟、广播给 WS 订阅者。
*/
func (sess *TermSession) readPump(s *TerminalService) {
	buf := make([]byte, termReadBuf)
	for {
		n, err := sess.pty.Read(buf)
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			sess.mu.Lock()
			sess.ring.append(data)
			sess.screen.write(data)
			sess.lastOut = time.Now()
			sess.gotOutput = true
			close(sess.condCh) // 唤醒 send 的静默等待
			sess.condCh = make(chan struct{})
			syncList := sess.needListSync
			sess.needListSync = false
			sess.mu.Unlock()
			s.broadcast(TermFrame{Type: "data", ID: sess.ID, Data: data})
			if syncList {
				/* 占用状态变化不能在锁内广播（List 会逐个加锁 → 死锁） */
				s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
			}
		}
		if err != nil {
			return
		}
	}
}

/*
	waitPump 等 shell 退出:标记 exited，把在途任务判失败，并广播清单。

没有这段兜底的话，shell 一崩（被 kill、PTY 断开）完成哨兵永远不会来，
在途 job 会永远停在 running——模型不停地 result 轮询一个已经死掉的任务。
*/
func (sess *TermSession) waitPump(s *TerminalService) {
	_ = sess.cmd.Wait()
	sess.mu.Lock()
	sess.exited = true
	for _, j := range sess.jobs {
		if !j.done {
			j.done = true
			j.exitCode = -1
			j.doneAt = time.Now()
			j.failed = "终端 shell 已退出，无法获取命令结果"
		}
	}
	close(sess.condCh)
	sess.condCh = make(chan struct{})
	sess.owner, sess.ownerName = "", ""
	sess.mu.Unlock()
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
}

func (s *TerminalService) get(id string) (*TermSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	return sess, ok
}

/*
Get 按 id 返回终端,id 必填。

**没有"最近使用"兜底**:隐式状态只会让模型读错终端(新建之后省略 id 会打到
上一个用过的终端),要哪个终端就写哪个,`term_tab action=list` 查得到。
*/
func (s *TerminalService) Get(id string) (*TermSession, error) {
	if id == "" {
		return nil, fmt.Errorf("需要指定终端 id(term_tab action=list 可查)")
	}
	s.mu.Lock()
	sess, ok := s.sessions[id]
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("终端 %q 不存在(可用 term_tab 查看)", id)
	}
	return sess, nil
}

/* firstRunningJob 返回任一在途任务的 id（无则空串；调用方需持有 sess.mu）。 */
func (sess *TermSession) firstRunningJob() string {
	for id, j := range sess.jobs {
		if !j.done {
			return id
		}
	}
	return ""
}

/* randHex 返回 n 字节随机数的十六进制串（job id 用，降低被输出伪造的可能）。 */
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b)
}

/*
TakeOverTerm 用户接管终端：AI 的输入与后续 send/run 立即被拒，直到用户释放。

接管不新开会话、不打断正在跑的命令（那是用户的终端，命令继续跑、输出继续
出）——只收回"谁能往里写"。AI 正在等的 send 调用会因 ctx 取消或静默正常返回，
之后的调用拿到「用户已接管」如实告知模型。
*/
func (s *TerminalService) TakeOverTerm(id string) error {
	sess, err := s.Get(id)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	sess.takenOver = true
	sess.owner, sess.ownerName = "", ""
	sess.mu.Unlock()
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	return nil
}

/* ReleaseTerm 用户释放锁：接管解除，回到无主（下次 AI 调用可再锁）。 */
func (s *TerminalService) ReleaseTerm(id string) error {
	sess, err := s.Get(id)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	sess.takenOver = false
	sess.owner, sess.ownerName = "", ""
	sess.mu.Unlock()
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	return nil
}

/*
ReleaseOwner 一轮结束：该会话占用的终端全部释放（谁先调用谁锁定，不记旧账）。

用户已接管的终端不动——接管是用户的决定，轮结束不能替他释放。
在途的 run 任务照常跑完（那是用户终端里在跑的命令），只是不再算"AI 在操作"。
*/
func (s *TerminalService) ReleaseOwner(ctx context.Context, owner string) {
	if owner == "" {
		return
	}
	changed := false
	s.mu.Lock()
	sessions := make([]*TermSession, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.mu.Unlock()
	for _, sess := range sessions {
		sess.mu.Lock()
		if !sess.takenOver && sess.owner == owner {
			sess.owner, sess.ownerName = "", ""
			changed = true
		}
		sess.mu.Unlock()
	}
	if changed {
		s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	}
}

/* List 返回全部终端清单(创建顺序;WS/REST 全局视角)。 */
func (s *TerminalService) List() []TermInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TermInfo, 0, len(s.sessions))
	for i := 1; i <= s.seq; i++ {
		id := fmt.Sprintf("t%d", i)
		if sess, ok := s.sessions[id]; ok {
			sess.mu.Lock()
			out = append(out, *sess.info())
			sess.mu.Unlock()
		}
	}
	return out
}

/*
	ListTermsJSON 终端清单的 JSON 文本(term_tab 工具直接返回;

tools 侧不能引用 service 类型,走字符串解耦)。
*/
func (s *TerminalService) ListTermsJSON() string {
	b, err := json.Marshal(s.List())
	if err != nil {
		return "[]"
	}
	return string(b)
}

/*
	NewTerm 新建终端(name 简短标识,desc 用途描述)并立即返回终端状态。

建即锁：AI 要在这个终端里干活，从创建那一刻就归它持有（轮结束释放），
否则用户看到终端后随手敲字，AI 下一条命令就会和人的输入挖在一起。
*/
func (s *TerminalService) NewTerm(ctx context.Context, name, desc string) (string, error) {
	info, err := s.Create(name, desc, "AI", 0, 0)
	if err != nil {
		return "", err
	}
	sess, ok := s.get(info.ID)
	if !ok {
		return "", fmt.Errorf("终端 %q 创建后即失效", info.ID)
	}
	sess.mu.Lock()
	if err := sess.claim(sessionctx.ID(ctx), sessionctx.Label(ctx)); err != nil {
		sess.mu.Unlock()
		return "", err
	}
	locked := *sess.info()
	sess.mu.Unlock()
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	return termResultJSON(locked, "", "已创建并锁定(轮结束或用户接管后释放),后续用 term_action action=send 发送命令"), nil
}

/*
Launch 在 dir 目录新建终端并写入 command，不等输出返回——给"起了就一直
跑"的服务进程用（快应用后端）。起的动作只负责写进去，日志留在终端里供
用户与模型按需读（read 取末尾 N 行，启动日志会被后来的输出挤出窗口，
要看就趁早）。
*/
func (s *TerminalService) Launch(dir, name, desc, origin, command string) (*TermInfo, error) {
	info, err := s.create(dir, name, desc, origin, 0, 0)
	if err != nil {
		return nil, err
	}
	sess, ok := s.get(info.ID)
	if !ok {
		return nil, fmt.Errorf("终端 %q 创建后即失效", info.ID)
	}
	// 等提示符画完再写命令（首屏输出静默一小段即视为就绪），紧跟着写才不会
	// 留在提示符上一行。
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
	s.writeAI(sess, termPayload(command))
	return info, nil
}

/*
	termPayload 把待写入 PTY 的文本转成字节：先还原 \uXXXX 转义，纯控制

输入不补回车。模型按工具说明写 \u0003 表示 Ctrl+C——那是六个字符的文本
转义，不还原就会被 shell 当成命令执行（报"不是内部或外部命令"），中断
长任务失效。
*/
func termPayload(cmd string) []byte {
	payload := decodeEscapes(cmd)
	if !isRawControl(payload) {
		payload += "\r"
	}
	return []byte(payload)
}

/*
decodeEscapes 只还原 \u + 4 位十六进制这一种转义（大小写不限）。

其余反斜杠一律原样保留：Windows 路径与 UNC（\\server\share）不能被改写。
*/
func decodeEscapes(s string) string {
	if !strings.Contains(s, `\u`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+6 <= len(s) && s[i+1] == 'u' {
			if v, err := strconv.ParseUint(s[i+2:i+6], 16, 32); err == nil {
				b.WriteRune(rune(v))
				i += 6
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

/*
	isRawControl 判断是否为原始控制输入(如 ^C):含 C0 控制字符且无

可打印内容时原样写入、不补回车。
*/
func isRawControl(cmd string) bool {
	hasCtrl, hasPrint := false, false
	for _, c := range cmd {
		switch {
		case c == '\t':
		case c < 0x20 || c == 0x7f:
			hasCtrl = true
		default:
			hasPrint = true
		}
	}
	return hasCtrl && !hasPrint
}

/*
writeAI 是 AI 侧写入（锁外写 PTY，避免与 readPump 互等）。
*/
func (s *TerminalService) writeAI(sess *TermSession, b []byte) {
	sess.pty.Write(b) //nolint:errcheck
}

/*
SendTerm 写入命令,**等输出静默后把这次命令改动的那几行返回**。

静默判定从写入时刻起算(命令还没开始输出时不会被误判成"已结束"),静默
termSendQuiet 或 shell 退出即返回;长驻命令最多等 termSendWait,到点先返回
已产出的部分,其余留给 ReadTerm。取哪几行:写入前后比对可视屏,从第一处
不同的行截到屏底——输出是追加、进度条是原地改写,两种都能落进这一段。
*/
func (s *TerminalService) SendTerm(ctx context.Context, id, cmd string) (string, error) {
	sess, err := s.Get(id)
	if err != nil {
		return "", err
	}
	sess.mu.Lock()
	if err := sess.claim(sessionctx.ID(ctx), sessionctx.Label(ctx)); err != nil {
		sess.mu.Unlock()
		return "", err
	}
	/* 有 run 任务在跑时不能 send：命令会排进 stdin，和长任务抢输入，
	   输出交错、退出码也乱。长任务期间要拿结果就 result，要中止就发
	   \u0003（但那是用户的事，AI 不该盲插）。 */
	if running := sess.firstRunningJob(); running != "" {
		sess.mu.Unlock()
		return "", fmt.Errorf("终端 %s 上有任务 %s 在跑，send 会排进它的输入流、造成输出交错。先 action=result job=%s 等它结束", id, running, running)
	}
	sess.lastOut = time.Now() // 静默计时从写入起算
	before := sess.screen.visible()
	sess.mu.Unlock()
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})

	s.writeAI(sess, termPayload(cmd))
	exited, timedOut, err := waitQuiet(ctx, sess, termSendQuiet, termSendWait)
	if err != nil {
		return "", err
	}

	sess.mu.Lock()
	text := changedSince(before, sess.screen.visible())
	idle := sess.screen.looksIdle()
	info := *sess.info()
	sess.mu.Unlock()
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	/* send 的输出同样过整理层：先剥命令回显（回显里可能含 error/warning
	   字样，不剥会被当问题行误报），再去回显/提示符、折叠重复 */
	cooked, problems := cookSent(strings.Split(text, "\n"), cmd)
	return termResultPagedProblems(info, strings.Join(cooked, "\n"), sendNote(exited, timedOut, idle), 0, 0, 0, problems), nil
}

/* changedSince 取"从第一处不同到屏底"的那几行(首尾空白行去掉)。 */
func changedSince(before, after []string) string {
	k := 0
	for k < len(before) && k < len(after) && before[k] == after[k] {
		k++
	}
	lines := append([]string(nil), after[k:]...)
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

/*
waitQuiet 等输出静默 / shell 退出 / 到上限；中途被用户接管则返回 errTakenOver。

	所有「等命令跑完」的路径都走它，长等待只有这一处。
*/
func waitQuiet(ctx context.Context, sess *TermSession, quiet, wait time.Duration) (exited, timedOut bool, err error) {
	deadline := time.Now().Add(wait)
	for {
		sess.mu.Lock()
		ch := sess.condCh
		quieted := time.Since(sess.lastOut) >= quiet
		exited = sess.exited
		taken := sess.takenOver
		sess.mu.Unlock()
		if taken {
			return exited, false, errTakenOver(sess.ID)
		}
		if exited || quieted {
			return exited, false, nil
		}
		if time.Now().After(deadline) {
			return exited, true, nil
		}
		select {
		case <-ctx.Done():
			return exited, false, nil
		case <-ch:
		case <-time.After(termPollStep):
		}
	}
}

/* sendNote 拼 send 的等待结果注记:正常收尾(静默且回到提示符)不啰嗦,其余提示。 */
func sendNote(exited, timedOut, idle bool) string {
	var parts []string
	if timedOut {
		parts = append(parts, "等待超时(命令可能仍在运行);后续输出用 action=read 取")
	} else if !idle {
		parts = append(parts, "输出已静默但没见到提示符,命令可能仍在运行;后续输出用 action=read 取")
	}
	if exited {
		parts = append(parts, "shell 已退出(连接保留可看残留输出)")
	}
	return strings.Join(parts, "; ")
}

/*
termResultJSON 组装 term_* 操作返回。text 已是屏幕还原好的多行文本,这里只做
长度兜底(超 8000 字符留末尾并标注)与空输出说明。
*/
func termResultJSON(info TermInfo, text, note string) string {
	return termResultPaged(info, text, note, 0, 0, 0)
}

/*
termResultPaged 在 JSON 里带上分页视图：共多少行、本页区间、继续往前翻该传的
offset。total<=0 时不输出分页字段（send 等不分页的场景）。
*/
func termResultPaged(info TermInfo, text, note string, total, from, to int) string {
	return termResultPagedProblems(info, text, note, total, from, to, nil)
}

/* termResultPagedProblems 分页视图 + 问题行摘要（行号为本页行号）。 */
func termResultPagedProblems(info TermInfo, text, note string, total, from, to int, problems []problemHit) string {
	text = strings.TrimRight(text, "\n")
	if r := []rune(text); len(r) > termPageChars {
		text = "…(本页输出过长,已保留尾部；用 offset 往前翻)\n" + string(r[len(r)-termPageChars:])
	}
	if strings.TrimSpace(text) == "" {
		text = "(无输出)"
	}
	res := termResult{ID: info.ID, Name: info.Name, Desc: info.Desc,
		Exited: info.Exited, Output: text, Note: note}
	if total > 0 && from > 0 && to >= from {
		res.TotalLines = total
		res.Range = fmt.Sprintf("%d-%d/%d", from, to, total)
		if from > 1 { // 上面还有，按这个 offset 继续往前翻（offset 从末尾往回数行）
			res.NextOffset = total - from + 1
		}
	}
	for _, p := range problems {
		res.Problems = append(res.Problems, fmt.Sprintf("%d: %s", p.Line, truncRunes(p.Text, 200)))
	}
	b, err := json.Marshal(res)
	if err != nil {
		return "{}"
	}
	return string(b)
}

/*
RunTerm 发出一条命令并**立即返回**任务 id——不等它跑完。

这是长任务（下载、构建、测试套件、dev server）该走的路：同步的 terminal
会干等、看不见进度、被终止只剩尾部输出；这里发完就走，用户在看板里实时
看得到进度，模型随后用 TermJobResult 取最终结果（输出 + 退出码）。

完成检测靠哨兵：命令后追加 `; printf '\033]7777;<job>;$?\007'`，把 job id
与退出码包进 OSC 私有序列。屏模型解析到它就标记任务完成，且**不上屏**——
用 echo 一行标记的话会混进 read 的输出被模型当成正文。
*/
func (s *TerminalService) RunTerm(ctx context.Context, id, cmd string) (string, error) {
	sess, err := s.Get(id)
	if err != nil {
		return "", err
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", fmt.Errorf("command 不能为空")
	}
	sess.mu.Lock()
	if sess.exited {
		sess.mu.Unlock()
		return "", fmt.Errorf("终端 %q 的 shell 已退出", id)
	}
	if err := sess.claim(sessionctx.ID(ctx), sessionctx.Label(ctx)); err != nil {
		sess.mu.Unlock()
		return "", err
	}
	/* 同一终端同时在跑的只能有一条：两条命令的输出交织在同一个屏上，
	   result 的 mark 分段就不可靠了（后一条会把前一条的尾巴算成自己的）。 */
	if running := sess.firstRunningJob(); running != "" {
		sess.mu.Unlock()
		return "", fmt.Errorf("终端 %s 上已有任务 %s 在跑，等它结束（action=result job=%s）再发下一条", id, running, running)
	}
	sess.jobSeq++
	/* job id 带随机后缀：不能用可预测的 j1/j2——命令输出里恰好打出
	   "7777;j1;0"（比如 cat 一份含哨兵的日志）会被当成本任务的完成哨兵，
	   任务被提前判成功、退出码也是错的。 */
	jobID := fmt.Sprintf("j%d-%s", sess.jobSeq, randHex(4))
	j := &termJob{id: jobID, command: cmd, owner: sessionctx.ID(ctx), info: sess.info(), mark: sess.ring.written, started: time.Now()}
	sess.jobs[jobID] = j
	// 只保留最近若干条已完成任务，旧的丢掉（输出可能已滚出屏幕，留着也取不到）
	done := make([]string, 0, len(sess.jobs))
	for k, other := range sess.jobs {
		if other.done && k != jobID {
			done = append(done, k)
		}
	}
	sess.lastOut = time.Now()
	sess.mu.Unlock()
	/* 必须先广播一次清单：claim 已把该终端标成「AI 操作中」，
	   不广播的话看板标签要等到任务结束（那时占用已释放）才收到更新，
	   表现就是「AI 在跑长任务，但标签上看不出有人在控制」。 */
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	for i, k := range done {
		if len(done)-i <= termJobKeep {
			break
		}
		sess.mu.Lock()
		delete(sess.jobs, k)
		sess.mu.Unlock()
	}

	/* 哨兵取的是紧跟命令之后的 $?；命令本身以 & 结尾时 $? 是 0 且任务立即"完成"，
	   这是对的——后台起的服务本来就不用等 */
	/* 先把命令的退出码存进变量再输出哨兵：中间插别的命令会把 $? 冲掉。
	   用子 shell 包一层，命令里的 cd/变量赋值不影响用户之后在这个终端里的会话；
	   exit 只退子 shell，终端不会被命令带走。 */
	payload := "( " + cmd + " ); __ez=$?; printf \"\\033]7777;" + jobID + ";%s\\007\" \"$__ez\"\r"
	s.writeAI(sess, []byte(payload))
	return j.state(""), nil
}

/*
replayLines 把环形缓冲里 mark 之后的原始字节重放进一块临时屏幕，还原成行。

不用主屏模型：它是覆写语义（进度条原地改写、旧内容被覆盖），没法回答"哪些
内容是这条命令写的"。从头重放这段字节则天然只有这条命令的输出；完成哨兵
（OSC 7777）在重放时被屏模型吞掉，不会出现在文本里。

返回行与"头部丢了多少字节"（0 = 完整）。存留 Echo 与提示符的剥除交给
outputCook——那是"给模型读"的语义，与屏幕还原分开。
*/
func replayLines(r *ringBuffer, mark int64, cols, rows int) ([]string, int64) {
	raw, from := r.since(mark)
	sc := newTermScreen(cols, rows)
	sc.write(raw)
	lines := make([]string, 0, len(sc.scroll)+len(sc.vis))
	for _, row := range sc.scroll {
		lines = append(lines, trimRow(row))
	}
	lines = append(lines, sc.visible()...)
	return lines, from - mark
}

/* replayOutput 是 replayLines + 整理层的组合（旧接口，保留给单测）。 */
func replayOutput(r *ringBuffer, mark int64, cols, rows int) string {
	lines, lost := replayLines(r, mark, cols, rows)
	cooked, _ := cookOutput(lines)
	if lost > 0 {
		cooked = append([]string{fmt.Sprintf("…（输出过长，前面 %d 字节已丢弃）", lost)}, cooked...)
	}
	return strings.Join(cooked, "\n")
}

/*
TermJobResult 取 run 任务的状态：跑完给「该命令的输出 + 退出码」，没跑完给
已用时与当前进度尾部。最多等 wait 这么久（没指定就立即返回）——给模型一个
"顺手等一下"的选项，短任务一次调用就能拿到结果，不必轮询。
*/
func (s *TerminalService) TermJobResult(ctx context.Context, id, jobID string, wait time.Duration, lines, offset int) (string, error) {
	sess, err := s.Get(id)
	if err != nil {
		return "", err
	}
	sess.mu.Lock()
	j := sess.jobs[jobID]
	if j == nil {
		sess.mu.Unlock()
		return "", fmt.Errorf("终端 %s 上没有任务 %q（run 的返回里有 job id）", id, jobID)
	}
	taken := sess.takenOver
	done := j.done
	sess.mu.Unlock()
	if taken {
		return "", errTakenOver(id)
	}

	/* 等它变 done：上限 wait，上下文取消或用户接管立刻返回（任务照旧在终端里
	   跑，结果下次 result 再来取） */
	deadline := time.Now().Add(wait)
	for !done && wait > 0 {
		if time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
		sess.mu.Lock()
		done, taken, ch := j.done, sess.takenOver, sess.condCh
		sess.mu.Unlock()
		if taken {
			return "", errTakenOver(id)
		}
		if done {
			break
		}
		select {
		case <-ch:
		case <-ctx.Done():
		case <-time.After(termPollStep):
		}
	}
	sess.mu.Lock()
	rawLines, lost := replayLines(sess.ring, j.mark, sess.screen.cols, sess.screen.rows)
	cooked, problems := cookOutput(rawLines)
	if lost > 0 {
		cooked = append([]string{fmt.Sprintf("…（输出过长，前面 %d 字节已丢弃）", lost)}, cooked...)
	}
	output := strings.Join(cooked, "\n")
	page, total, from, to := pageOutput(output, lines, offset, j.done)
	var res string
	if j.done {
		res = j.stateWithProblems(page, total, from, to, problemsInPage(problems, from, to))
	} else {
		res = j.state(page)
	}
	sess.mu.Unlock()
	return res, nil
}

/*
ReadTerm 读终端末尾一段（默认 100 行）——现在给的是**整理后**的视图：
已剥命令回显与提示符、连续重复行已折叠，并带本页的问题行摘要。

offset 从末尾往回跳过多少行（按整理后的行数算）；返回的 nextOffset
就是继续往前翻该传的值。没有增量游标，读多少次都是同一份快照。
*/
/*
ReadTerm 读终端的一段（默认末尾 100 行）。

定位有两种参数，二选一（同时给时 from 优先）：
  - from: 绝对行号（1 基，含），符合直觉的“从第几行开始”；到 from+lines 为止
  - offset: 从末尾往回跳多少行（offset=0 = 末尾页；nextOffset 就是这个值）

输出已经过整理层：剥掉命令回显与提示符、折叠连续重复行，并附带本页的问题行。
*/
func (s *TerminalService) ReadTerm(ctx context.Context, id string, lines, offset, from int) (string, error) {
	sess, err := s.Get(id)
	if err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = termReadLine
	}
	if lines > termReadMax {
		lines = termReadMax
	}
	if offset < 0 {
		offset = 0
	}
	sess.mu.Lock()
	if sess.takenOver {
		sess.mu.Unlock()
		return "", errTakenOver(id)
	}
	raw := sess.screen.allLines()
	info := *sess.info()
	sess.mu.Unlock()

	cooked, problems := cookOutput(raw)
	total := len(cooked)
	var start, end int
	if from > 0 {
		/* 绝对行号：从 from 开始往后读（符合直觉） */
		start = from - 1
		if start > total {
			start = total
		}
		end = start + lines
		if end > total {
			end = total
		}
	} else {
		/* 从末尾往回跳 */
		end = total - offset
		if end < 0 {
			end = 0
		}
		start = end - lines
		if start < 0 {
			start = 0
		}
	}
	page := strings.Join(cooked[start:end], "\n")
	note := "输出已整理：已去除命令回显/提示符，连续重复行已折叠"
	return termResultPagedProblems(info, page, note, total, start+1, end, problemsInPage(problems, start+1, end)), nil
}

/* CloseTerm 关闭终端(杀进程树防子进程残留);幂等,返回 closed JSON。 */
func (s *TerminalService) CloseTerm(id string) (string, error) {
	sess, err := s.Get(id)
	if err != nil {
		return "", err
	}
	s.remove(sess)
	b, merr := json.Marshal(struct {
		ID     string `json:"id"`
		Closed bool   `json:"closed"`
	}{ID: sess.ID, Closed: true})
	if merr != nil {
		return "{}", nil
	}
	return string(b), nil
}

/*
	remove 杀进程树并摘除会话,广播清单。

Unix 上 shell 开启作业控制后,前台/后台作业各自成组,单杀 shell 所在组收
不到它们——关闭 PTY 主端,内核会向前台作业组发 SIGHUP,读泵随之退出。
*/
func (s *TerminalService) remove(sess *TermSession) {
	killTree(sess.cmd)
	if sess.pty != nil {
		_ = sess.pty.Close()
	}
	s.mu.Lock()
	delete(s.sessions, sess.ID)
	s.mu.Unlock()
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
}

/*
	UserInput 是用户手敲输入(WS 路径,按 id 精确查找)。

AI 持有期间拒绝：终端锁与浏览器页面同款——AI 操作时用户只能点「接管」拿回
控制权，不能人机同时写同一个 PTY。

锁只看「是否有会话持有」，与后台 run 任务无关：用户接管/轮结束后就真能敲，
不会因为一条长命令还在跑又被判成「AI 操作中」。

无主时用户直接写，不转成用户持有（谁碰一下就锁住会让 AI 频繁吃拒绝）。
*/
func (s *TerminalService) UserInput(id string, b []byte) error {
	sess, ok := s.get(id)
	if !ok {
		return fmt.Errorf("终端 %q 不存在", id)
	}
	sess.mu.Lock()
	locked := !sess.takenOver && sess.owner != ""
	sess.mu.Unlock()
	if locked {
		return fmt.Errorf("AI 正在操作终端 %q：输入已锁定，点「接管」后再操作", id)
	}
	sess.pty.Write(b) //nolint:errcheck
	return nil
}

/* Resize 调整终端尺寸;参数越界/会话不存在时静默丢弃(前端 fit 后会再上报)。 */
func (s *TerminalService) Resize(id string, cols, rows int) error {
	sess, ok := s.get(id)
	if !ok {
		return nil
	}
	if cols < 2 || rows < 2 || cols > 500 || rows > 300 {
		return nil
	}
	sess.pty.Resize(cols, rows) //nolint:errcheck
	sess.mu.Lock()
	sess.screen.resize(cols, rows) // 屏模型跟着改尺寸,否则 CUP 行号对不上
	sess.mu.Unlock()
	return nil
}

/* Snapshot 返回终端输出全量(WS hello 恢复屏幕用)。 */
func (s *TerminalService) Snapshot(id string) []byte {
	sess, ok := s.get(id)
	if !ok {
		return nil
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return sess.ring.snapshot()
}

/* Subscribe 订阅广播帧(WS 连接用);返回退订函数。 */
func (s *TerminalService) Subscribe() (<-chan TermFrame, func()) {
	sub := newTermSub()
	s.mu.Lock()
	s.subs[sub] = struct{}{}
	s.mu.Unlock()
	return sub.ch, func() {
		s.mu.Lock()
		_, still := s.subs[sub]
		delete(s.subs, sub)
		s.mu.Unlock()
		if still { // Shutdown 已经关过就不再重复
			sub.close()
		}
	}
}

/*
termSub 是一个订阅者：channel + 一份"最近的清单快照"。

广播不能阻塞 PTY 读泵（否则一个卡顿的浏览器标签会拖死终端），所以队列满了
就丢帧。但 data 帧丢了可以靠重连 hello 补快照，**清单帧丢了看板会永久显示错
的占用状态**——长任务刷屏时 data 帧很快占满队列，terminals 帧正好在中间就
丢了。所以清单帧可覆盖暂存，并由后台冲刷器在下一次空位出现时补上。
*/
type termSub struct {
	ch      chan TermFrame
	mu      sync.Mutex
	pending *TermFrame // 待补发的清单帧（只保留最新一份）
	done    chan struct{}
	once    sync.Once // 关闭幂等：Shutdown 与订阅方 cancel 可能都调
}

func newTermSub() *termSub {
	sub := &termSub{ch: make(chan TermFrame, termSubsBuf), done: make(chan struct{})}
	go sub.flushLoop()
	return sub
}

/* close 停掉冲刷 goroutine（幂等）。 */
func (sub *termSub) close() { sub.once.Do(func() { close(sub.done) }) }

/*
flushLoop 定期把暂存的清单帧送出去。

不能只靠"下一次广播时捎带"：消费者把队列读空后，如果终端不再产生输出，
就没有下一次广播，暂存的清单会永久卡在那里——看板一直显示过期的占用状态。
150ms 对界面而言已经是"立即"，又不会给 CPU 添负担。
*/
func (sub *termSub) flushLoop() {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-sub.done:
			return
		case <-ticker.C:
			sub.mu.Lock()
			sub.flushLocked()
			sub.mu.Unlock()
		}
	}
}

/* flushLocked 尝试把暂存清单投出去；(调用方需持有 sub.mu)。 */
func (sub *termSub) flushLocked() {
	if sub.pending == nil {
		return
	}
	select {
	case sub.ch <- *sub.pending:
		sub.pending = nil
	default:
		/* 队列仍满：等下一轮 */
	}
}

/* push 非阻塞投递一帧；清单帧满了就暂存，由冲刷器补上。 */
func (sub *termSub) push(f TermFrame) {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	/* 先尝试把之前没送出去的清单补上——它比本次的帧更有价值（滞后最小） */
	sub.flushLocked()
	if sub.pending != nil {
		/* 还没补上：若是本次也是清单帧，把暂存换成更新的一份 */
		if f.Type == "terminals" {
			cp := f
			sub.pending = &cp
		}
		return
	}
	select {
	case sub.ch <- f:
	default:
		if f.Type == "terminals" {
			cp := f
			sub.pending = &cp // 覆盖旧快照，保证落后时不会永久过期
		}
		/* data 帧丢弃可接受：重连 hello 会回放快照 */
	}
}

func (s *TerminalService) broadcast(f TermFrame) {
	s.mu.Lock()
	subs := make([]*termSub, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.mu.Unlock()
	/* 锁外投递：订阅者的缓冲满与否不应影响服务状态的读——待发清单由
	   termSub 自己暂存，下次投递时补上 */
	for _, sub := range subs {
		sub.push(f)
	}
}

/* Close 关闭一个终端(REST 路径,用户可关任意终端);幂等。 */
func (s *TerminalService) Close(id string) {
	sess, ok := s.get(id)
	if !ok {
		return
	}
	s.remove(sess)
}

/* Shutdown 换代/停机收尾:关闭全部终端。 */
func (s *TerminalService) Shutdown(_ time.Duration) {
	s.mu.Lock()
	sessions := make([]*TermSession, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.sessions = map[string]*TermSession{}
	/* 订阅者也要收掉：每次换代都会新建一个 service（以及新的 WS 订阅者），
	   旧的 flush goroutine 不收就是泄漏。 */
	subs := make([]*termSub, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.subs = map[*termSub]struct{}{}
	s.mu.Unlock()
	for _, sub := range subs {
		sub.close()
	}
	for _, sess := range sessions {
		killTree(sess.cmd)
		if sess.pty != nil {
			_ = sess.pty.Close() // 换代不停进程:必须显式收掉 PTY,前台作业组靠 SIGHUP 退出
		}
	}
}
