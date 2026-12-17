/*
魔法看板·共享终端:多终端全局公共池(跨会话共享,个人助手语义:任何
会话都能操作全部终端)。每个终端是一个 ConPTY + shell 进程,用户
(WS 输入)与 AI(term_* 工具)共写同一终端。同一串字节有两个去向:原始字节
进环形缓冲(WS 重连 hello 回放,前端 xterm.js 自己渲染),同时进 termLog
(见 termlog.go——把原始字节流还原成带绝对行号的纯文本逻辑行,行号与窗口
宽度无关)。AI 侧两条读法都不靠持久游标:send 把命令原样写进去、等输出
安静后把这次新增的行带回;read 按绝对行号取一段,读多少次都是同一份、
天然幂等。终端清单供 agent_status 基线对比(每会话的 ResSnapshot 独立——
A 会话首轮见到 B 会话开的终端同样报"新增",模型各自知悉全局终端水位)。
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
	/* AI 占用与用户接管（与浏览器标签同款语义）：AI 调用即占用，占用保持到
	   本轮 loop 结束或用户接管；用户接管后 AI 的写操作一律被拒，直到用户点「释放」。 */
	AIbusy    bool   `json:"aiBusy"`          // AI 持有：某会话锁定中（看板标签显示「AI 操作中」）
	TakenOver bool   `json:"takenOver"`       // 用户已接管：AI 的 send/run 被拒
	Owner     string `json:"owner,omitempty"` // 占用的会话**展示名**（"会话 xxxx"）；互斥用内部会话 ID
	Exited    bool   `json:"exited"`          // shell 已退出（标签保留，历史仍可读，下一次 send 会自动重启）
}

/* termResult 是 term_* 工具的操作返回:身份/状态 + 输出 + 注记。 */
type termResult struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Desc   string `json:"desc,omitempty"`
	Exited bool   `json:"exited"`
	/* AtPrompt=true：静默期间最后一行像 shell 提示符——shell 已空闲，
	   上一条命令已结束。模型靠它判断「不用再等/不用 sleep」 */
	AtPrompt bool   `json:"atPrompt,omitempty"`
	Output   string `json:"output,omitempty"`
	Note     string `json:"note,omitempty"`
	/* 分页视图：行号一律是日志的**绝对行号**，可直接拿来喂 read 的 from */
	TotalLines int    `json:"totalLines,omitempty"` // 日志总行数
	Range      string `json:"range,omitempty"`      // 本页行区间，如 "1201-1300/2000"（1 基、含两端）
	NextOffset int    `json:"nextOffset,omitempty"` // 继续往前翻时该传的 offset（已到顶部则不输出）
	/* 问题行（绝对行号）与警告条数——分级：error 进 problems，warn 只计数 */
	Problems []string `json:"problems,omitempty"`
	Warnings int      `json:"warnings,omitempty"`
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

	termReadMax   = 300   // read 单页行数上限（更多靠 from/offset 翻）
	termPageChars = 16000 // 单页字符上限，超过保留尾部并提示分页

	/* send = 打字：写完就等「安静下来」，不等任何协议回调。
	   quiet：这么久没新字节就算这轮反馈结束了（人不看时也是这个感觉）；
	   waitMs：单次最多驻留多久（默认 1000，上限 10s）。 */
	termSendQuiet   = 150 * time.Millisecond
	termSendWaitMs  = 1000
	termSendWaitMax = 10000
	termPollStep    = 25 * time.Millisecond

	/* termPromptMax：提示符行的最大长度（太长的不当成提示符，宁漏不错） */
	termPromptMax = 160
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
	log          *termLog      // 纯文本逻辑行(AI 的 send/read 用，行号与窗口宽度无关)
	lastOut      time.Time     // 最近一次输出的时刻（send 的静默判定）
	gotOutput    bool          // 是否收到过 shell 输出（Launch 等提示符用）
	condCh       chan struct{} // 有输出即 close 广播(等待者唤醒)
	exited       bool
	sending      bool // 有一条 send 在采集期内（同终端同时只允许一条，避免输出交织）
	workDir      string
	lastDir      string // 最近一次 cd 过去的目录（shell 重启后回到这里）
	takenOver    bool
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

	s.mu.Lock()
	s.seq++
	id := fmt.Sprintf("t%d", s.seq)
	if name == "" {
		name = id
	}
	sess := &TermSession{
		ID: id, Name: name, Desc: desc, Origin: origin,
		ring: newRing(termRingSize), log: newTermLog(termLogLines),
		lastOut: time.Now(), condCh: make(chan struct{}), workDir: dir,
	}
	s.sessions[id] = sess
	s.mu.Unlock()

	if err := sess.spawn(s, cols, rows); err != nil {
		s.mu.Lock()
		delete(s.sessions, id)
		s.mu.Unlock()
		return nil, err
	}
	s.broadcast(TermFrame{Type: "terminals", Sessions: s.List()})
	info := *sess.info()
	return &info, nil
}

/*
spawn 在会话里起一个 shell（首次创建与退出后重启共用）。

持有 sess.mu 调用（caller 已把会话放进表）。失败时不动旧字段。
*/
func (sess *TermSession) spawn(s *TerminalService, cols, rows int) error {
	p, err := pty.New()
	if err != nil {
		return fmt.Errorf("pty: %w", err)
	}
	if err := p.Resize(cols, rows); err != nil {
		_ = p.Close()
		return fmt.Errorf("pty resize: %w", err)
	}
	shPath, shArgs := shellCommand()
	cmd := p.Command(shPath, shArgs...)
	cmd.Dir = sess.workDir
	// 覆盖而非追加 TERM：桌面启动的环境里可能是 dumb/空，追加会保留旧值
	env := make([]string, 0, len(os.Environ())+3)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TERM=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(ensureUTF8Locale(env), "TERM=xterm-256color")
	if err := cmd.Start(); err != nil {
		_ = p.Close()
		return fmt.Errorf("start shell: %w", err)
	}

	sess.mu.Lock()
	sess.pty, sess.cmd = p, cmd
	sess.exited = false
	sess.lastOut = time.Now()
	sess.mu.Unlock()

	go sess.readPump(s, p)
	go sess.waitPump(s, cmd)
	return nil
}

func (sess *TermSession) info() *TermInfo {
	return &TermInfo{ID: sess.ID, Name: sess.Name, Desc: sess.Desc, Origin: sess.Origin,
		/* 持有 = 某个会话这一轮锁着（owner 非空）。后台 run 任务还在跑**不算**锁：
		   用户释放后就应该真的能操作，不能因为一条 sleep 没跑完又把状态翻回
		   「AI 操作中」（曾让释放按钮看起来无效）。 */
		AIbusy:    !sess.takenOver && sess.owner != "",
		TakenOver: sess.takenOver, Owner: sess.ownerName, Exited: sess.exited}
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
readPump 持续读 PTY 输出：入 ring（WS 回放）+ 进 termLog（AI 读写）、
刷新静默时钟、广播给 WS 订阅者。p 是启动时那个 PTY（重启后旧 pump 退出）。
*/
func (sess *TermSession) readPump(s *TerminalService, p pty.Pty) {
	buf := make([]byte, termReadBuf)
	for {
		n, err := p.Read(buf)
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			sess.mu.Lock()
			sess.ring.append(data)
			sess.log.write(data)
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
waitPump 等 shell 退出：**不删标签**。

shell 没了但标签还在——历史输出仍可 read，下一次 send 会自动重启一个 shell
（同一个 id、同一份日志）。`source exit1.sh` 这种常见事故就不会把整条会话与
历史一起弄丢，而是变成一条可见的「已退出」，接着用就行。
*/
func (sess *TermSession) waitPump(s *TerminalService, cmd *pty.Cmd) {
	_ = cmd.Wait()
	sess.mu.Lock()
	sess.exited = true
	close(sess.condCh) // 正在采集的 send 立刻醒（静默窗内会看到 exited）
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

/* randHex 返回 n 字节随机数的十六进制串（哨兵 token 用，降低被输出伪造的可能）。 */
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b)
}

/*
TakeOverTerm 用户接管终端：AI 的输入与后续 send 立即被拒，直到用户释放。

接管不新开会话、不打断正在跑的命令（那是用户的终端，命令继续跑、输出继续
出）——只收回"谁能往里写"。正在等的 send 会立刻拿到「用户已接管」返回，
之后的调用也一样。
*/
func (s *TerminalService) TakeOverTerm(id string) error {
	sess, err := s.Get(id)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	sess.takenOver = true
	sess.owner, sess.ownerName = "", ""
	/* 唤醒正在等的 send：接管后它要立刻返回「已接管」，不能等满 10 秒 */
	close(sess.condCh)
	sess.condCh = make(chan struct{})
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
	UserTaken 报告终端是否被用户接管，返回展示名（名 + id）。接管审批框用它
	判定是否需要弹「接管请求」（用户同意后调 ReleaseTerm 清掉接管）。
*/
func (s *TerminalService) UserTaken(id string) (bool, string) {
	sess, err := s.Get(id)
	if err != nil {
		return false, ""
	}
	sess.mu.Lock()
	taken := sess.takenOver
	label := sess.Name
	sess.mu.Unlock()
	if !taken {
		return false, ""
	}
	if label == "" {
		label = id
	}
	return true, label + " [" + id + "]"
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
	return termResultJSON(locked, "", "已创建并锁定（AI 接管中，轮结束或用户接管后释放）；后续用 term_action action=send 发送命令"), nil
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
	s.writeInput(sess, b)
}

/*
termResultJSON 组装 term_* 操作返回。text 已是屏幕还原好的多行文本,这里只做
长度兜底(超 8000 字符留末尾并标注)与空输出说明。
*/
func termResultJSON(info TermInfo, text, note string) string {
	return termResultPagedProblems(info, text, note, 0, 0, 0, nil, 0, false)
}

/*
	looksLikePrompt 判断一行文本是否像 shell 提示符（shell 等输入、命令已结束）。

保守的形状判断，宁漏不错：Windows cmd 的 `C:\path>`、PowerShell 的
`PS C:\path>`、Unix 的 `$` / `%` / `#` 结尾。行太长或空不算。
*/
func looksLikePrompt(s string) bool {
	t := strings.TrimRight(s, " \t")
	if t == "" || len([]rune(t)) > termPromptMax {
		return false
	}
	last := t[len(t)-1]
	if last == '>' && len(t) >= 3 && t[1] == ':' {
		c := t[0]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			return true // cmd: C:\...\dir>
		}
	}
	if strings.HasPrefix(t, "PS ") && last == '>' {
		return true // PowerShell: PS C:\...>
	}
	if last == '$' || last == '%' || last == '#' {
		return true
	}
	if last == '>' && strings.Contains(t, "@") {
		return true // 部分自定义提示符 user@host dir>
	}
	return false
}

/*
	atPromptLocked 判断 shell 是否正停在提示符上（没有命令在跑）。

依据：未退出、未在 send 采集期、距最后一次输出已静默（≥ termSendQuiet），
且日志最后一行像提示符。调用方必须持有 sess.mu。
*/
func (sess *TermSession) atPromptLocked() bool {
	if sess.exited || sess.pty == nil {
		return false
	}
	if time.Since(sess.lastOut) < termSendQuiet {
		return false
	}
	return looksLikePrompt(sess.log.lastLine())
}

/* termResultPagedProblems 组装返回：正文 + 分页（绝对行号）+ 问题行 + 是否已回提示符。 */
func termResultPagedProblems(info TermInfo, text, note string, total, from, to int, problems []problemHit, warns int, atPrompt bool) string {
	text = strings.TrimRight(text, "\n")
	if r := []rune(text); len(r) > termPageChars {
		text = "…(本页输出过长,已保留尾部；用 from 往前翻)\n" + string(r[len(r)-termPageChars:])
	}
	if strings.TrimSpace(text) == "" {
		text = "(无输出)"
	}
	if atPrompt {
		note = joinNote(note, "shell 已回到提示符（终端空闲）：上一条命令已结束，不用再等")
	}
	res := termResult{ID: info.ID, Name: info.Name, Desc: info.Desc,
		Exited: info.Exited, AtPrompt: atPrompt, Output: text, Note: note, Warnings: warns}
	if total > 0 && from > 0 && to >= from {
		res.TotalLines = total
		res.Range = fmt.Sprintf("%d-%d/%d", from, to, total)
		if from > 1 { // 上面还有：offset 从末尾往回数这么多行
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
ReadTerm 读终端日志的一段（默认末尾 100 行）。

行号是**日志的绝对行号**（与窗口宽度无关，一条长 JSON 就是一行）：
  - from：从第几行开始（1 基，含），配合 lines 往后读
  - offset：从末尾往回数多少行（offset=0 即末尾页）
  - 增量：把上次返回 range 的末行号 +1 传给 from 即可，无隐藏游标、幂等
  - truncate：单行超过 N 字符时截断并标出原长（默认 0 = 不截断）

problems 用同一套绝对行号，可直接 read from=<行号> 命中。
*/
func (s *TerminalService) ReadTerm(ctx context.Context, id string, lines, offset, from, truncate int) (string, error) {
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
	if truncate < 0 {
		truncate = 0
	}
	sess.mu.Lock()
	/* read 是**只读**的：读的是 termLog（独立于用户键盘输入的日志流），
	既不写终端也不抢输入，用户接管期间没理由被拦。
	
	以前这里一律拒绝，造成一个很糟的体验：用户接管后敲了半天，想让 AI
	「看看刚才发生了什么」，它回「用户已接管，我不能操作」——读也不行。
	写操作（send）仍然被拦，那才是真会抢输入的。 */
	info := *sess.info()
	total := sess.log.lastNo()
	atPrompt := sess.atPromptLocked()
	if from <= 0 {
		// 从末尾往回数 offset 行，取它前面的 lines 行
		end := total - offset
		from = end - lines + 1
		if from < 1 {
			from = 1
		}
	}
	page, start, dropped := sess.log.slice(from, lines)
	first := sess.log.firstNo()
	sess.mu.Unlock()

	if truncate > 0 {
		for i, l := range page {
			n := len([]rune(l))
			if n > truncate {
				page[i] = string([]rune(l)[:truncate]) + fmt.Sprintf("…(共 %d 字)", n)
			}
		}
	}
	to := start + len(page) - 1
	var noteParts []string
	if dropped {
		noteParts = append(noteParts, fmt.Sprintf("更早的行已滚出保留范围（现最早第 %d 行）", first))
	}
	probs, warns := classify(page, start)
	if warns > 0 {
		noteParts = append(noteParts, fmt.Sprintf("另 %d 行 warning", warns))
	}
	return termResultPagedProblems(info, strings.Join(page, "\n"), strings.Join(noteParts, "；"),
		total, start, to, probs, warns, atPrompt), nil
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
	exited := sess.exited
	sess.mu.Unlock()
	if locked {
		return fmt.Errorf("AI 正在操作终端 %q：输入已锁定，点「接管」后再操作", id)
	}
	/* shell 已退出：用户接着敲就是在说「继续用」，自动重启（与 send 同语义） */
	if exited {
		_ = sess.restart(s)
	}
	sess.mu.Lock()
	p := sess.pty
	sess.mu.Unlock()
	if p != nil {
		s.writeInput(sess, b)
	}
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
	sess.mu.Lock()
	p := sess.pty
	sess.mu.Unlock()
	if p != nil {
		_ = p.Resize(cols, rows)
	}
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
