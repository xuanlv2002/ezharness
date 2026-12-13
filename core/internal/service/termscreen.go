/*
termScreen 是 AI 侧看终端用的那块"屏幕"。

ConPTY 发出来的**不是**纯文本,而是屏幕 diff——实测(120x30):

	echo hello-term\r\n\x1b[?25lhello-term\x1b[7;1HC:\core>\x1b[?25h

命令回显和输出是文本,但新提示符是靠「光标定位到第 7 行第 1 列」摆过去的,
中间没有换行;进度条靠 \r 原地覆写;擦行/清屏靠 \x1b[K / \x1b[J。把这些转义
序列直接剥掉,提示符就会粘在输出尾巴上(路径、指令、结果糊成一行,分不清)。
所以这里按终端语义重放字节流:H 行可视屏 + 回滚缓冲,渲染成一行一行。

只做"还原肉眼所见"需要的子集:CUP/A-H/G/E/F 光标、K/J 擦除、SGR 与模式序列
忽略、OSC 跳过。前端看的是原始流(xterm.js 自己渲染),这块只服务 AI 的读写。
*/
package service

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	termScreenCols = 120 // pty 初始尺寸;前端 Resize 会覆盖
	termScreenRows = 30
	termScrollMax  = 3000      // 回滚行上限（≈ 每行 120 字宽时约 1.4MB/终端；read 可分页往回翻）
	termHoldMax    = 64 * 1024 // 未完成的转义序列暂存上限（超过就丢弃，避免坏序列卡死输出）
)

type termScreen struct {
	cols, rows int
	vis        [][]rune // 可视屏,长度恒为 rows；每列一个 rune，宽字符占两列（第二列是 0 占位）
	scroll     [][]rune // 回滚(最旧在前)
	r, c       int      // 光标(0 基,列按显示宽度计)
	hold       []byte   // 被分片截断的半个 rune / 半条转义序列,留给下次 write
	/* alt 备用屏(?1049h):全屏程序(vim/less/htop)在它上面重绘。开启时内容
	   不进回滚、退出时恢复主屏——否则一次 less 就能把整屏重绘垃圾写进 AI 的
	   回滚区,读出来的全是乱码。savedVis/savedR/savedC 是进入前的现场。 */
	alt      bool
	savedVis [][]rune
	savedR   int
	savedC   int
	/* wrapNext 真实终端的“待换行”语义:写满最后一列后并不立即换行,
	   而是在下一个字符到来时才换。少了它,恰好写满一行的输出会多出一个空行。 */
	wrapNext bool
	// onSentinel 由 TerminalService 注入:send 的完成哨兵(OSC 7777)到达时回调,
	// 参数是本次 send 的 token 与退出码。屏模型本身不关心 token 的含义。
	onSentinel func(token string, exitCode int)
}

func newTermScreen(cols, rows int) *termScreen {
	s := &termScreen{}
	s.resize(cols, rows)
	return s
}

/* noteSentinel 解析哨兵载荷 "<token>;<exit>" 并回调。格式不对就忽略（不是我们的序列）。 */
func (s *termScreen) noteSentinel(body string) {
	if s.onSentinel == nil {
		return
	}
	token, code, ok := strings.Cut(body, ";")
	if !ok {
		return
	}
	n, err := strconv.Atoi(strings.TrimRight(code, " \t\r"))
	if err != nil {
		return
	}
	s.onSentinel(token, n)
}

/* resize 屏尺寸变化:高度差在回滚缓冲与可视屏之间挪,光标夹回屏内。 */
func (s *termScreen) resize(cols, rows int) {
	if cols >= 2 {
		s.cols = cols
	} else if s.cols < 2 {
		s.cols = termScreenCols
	}
	if rows < 2 {
		rows = termScreenRows
	}
	if s.vis == nil {
		s.vis = make([][]rune, rows)
	} else if rows > len(s.vis) { // 变高:底部补空行
		for i := len(s.vis); i < rows; i++ {
			s.vis = append(s.vis, nil)
		}
	} else if rows < len(s.vis) { // 变矮:顶部挪进回滚
		drop := len(s.vis) - rows
		for i := 0; i < drop; i++ {
			s.pushScroll(s.vis[i])
		}
		s.vis = append([][]rune(nil), s.vis[drop:]...)
	}
	s.rows = len(s.vis)
	s.clamp()
}

func (s *termScreen) pushScroll(row []rune) {
	s.scroll = append(s.scroll, row)
	if len(s.scroll) > termScrollMax {
		s.scroll = s.scroll[len(s.scroll)-termScrollMax:]
	}
}

func (s *termScreen) clamp() {
	if s.r < 0 {
		s.r = 0
	}
	if s.r >= s.rows {
		s.r = s.rows - 1
	}
	if s.c < 0 {
		s.c = 0
	}
	if s.c >= s.cols {
		s.c = s.cols - 1
	}
}

/*
write 重放一段字节流。PTY 读取会从任意位置切开,所以半个 rune / 半条转义

	序列都要留到下次(丢掉就会在输出里留下乱码或把 `1H` 当正文)。
*/
func (s *termScreen) write(p []byte) {
	if len(s.hold) > 0 {
		p = append(append([]byte(nil), s.hold...), p...)
		s.hold = s.hold[:0]
	}
	for i := 0; i < len(p); {
		b := p[i]
		switch {
		case b == 0x1b:
			n, ok := s.escape(p[i:])
			if !ok {
				if len(p)-i > termHoldMax { // 坏序列不能把输出永久卡死:超限就丢字节继续
					i++
					continue
				}
				s.hold = append(s.hold, p[i:]...)
				return
			}
			i += n
		case b == '\n':
			s.lineDown()
			s.wrapNext = false
			i++
		case b == '\r':
			s.c = 0
			s.wrapNext = false
			i++
		case b == '\b':
			if s.c > 0 {
				s.c--
			}
			s.wrapNext = false
			i++
		case b == '\t':
			s.c = (s.c/8 + 1) * 8
			s.clamp()
			s.wrapNext = false
			i++
		case b < 0x20 || b == 0x7f: // 其余控制字符(响铃/垂直制表…)不影响文本
			i++
		default:
			if !utf8.FullRune(p[i:]) { // rune 被切开:等下一次
				s.hold = append(s.hold, p[i:]...)
				return
			}
			ch, size := utf8.DecodeRune(p[i:])
			if ch == utf8.RuneError && size <= 1 { // 真的非法字节
				i++
				continue
			}
			s.put(ch)
			i += size
		}
	}
}

/*
put 在光标处写一个字符。

列按**显示宽度**计：中文/全角/emoji 占两列，第二个位置放 0 占位符
（渲染与裁剪时跳过）。这是以前输出“错位/混乱”的主因：以前一个汉字只算
一列，真实终端算两列，于是超过几十个汉字后模型认定的行尾与真实行尾不再
一致，readline/pump 的光标定位就落到错行上，文本碎成几截。
*/
func (s *termScreen) put(ch rune) {
	w := runeWidth(ch)
	if w == 0 { // 组合字符/零宽符：附在上一个字符上，不改列位
		return
	}
	if s.wrapNext || s.c+w > s.cols {
		if w == 2 && s.c == s.cols-1 { // 宽字符塞不下最后一列：那一列留空，与真实终端一致
			if row := s.vis[s.r]; s.c < len(row) {
				row[s.c] = ' '
			}
		}
		s.lineDown()
	}
	s.wrapNext = false
	row := s.vis[s.r]
	for len(row) < s.c {
		row = append(row, ' ')
	}
	/* 覆写前把宽字符的另一半抹掉，否则半边汉字残留在行里 */
	if s.c < len(row) && row[s.c] == 0 && s.c > 0 {
		row[s.c-1] = ' '
	}
	if s.c+1 < len(row) && row[s.c+1] == 0 {
		row[s.c+1] = ' '
	}
	for len(row) < s.c+1 {
		row = append(row, ' ')
	}
	row[s.c] = ch
	if w == 2 { // 第二列占位：渲染时跳过，但保留列位
		if len(row) <= s.c+1 {
			row = append(row, 0)
		} else {
			row[s.c+1] = 0
		}
	}
	s.vis[s.r] = row
	s.c += w
	if s.c >= s.cols { // 刚好写满：下个字符到来时才换行
		s.c = s.cols - 1
		s.wrapNext = true
	}
}

/* lineDown 下移一行(已在末行则滚屏),回到行首——ConPTY 的换行都是 CRLF。 */
func (s *termScreen) lineDown() {
	s.c = 0
	s.wrapNext = false
	if s.r < s.rows-1 {
		s.r++
		return
	}
	if !s.alt { // 备用屏滚出的内容不该污染回滚区
		s.pushScroll(s.vis[0])
	}
	copy(s.vis, s.vis[1:])
	s.vis[s.rows-1] = nil
}

/* escape 解析一个转义序列,返回(消费字节数, 是否完整);不完整的交给调用方暂存。 */
func (s *termScreen) escape(p []byte) (int, bool) {
	if len(p) < 2 {
		return 0, false
	}
	switch p[1] {
	case '[': // CSI:ESC [ 参数 中间字节 终止字节
		i := 2
		var params []byte
		for i < len(p) && isCSIParam(p[i]) {
			params = append(params, p[i])
			i++
		}
		for i < len(p) && p[i] >= 0x20 && p[i] <= 0x2f {
			i++ // 中间字节(空格 ! " 等)
		}
		if i >= len(p) {
			return 0, false
		}
		s.csi(string(params), p[i])
		return i + 1, true
	case ']': // OSC(窗口标题、ConPTY 通知):跳到 BEL 或 ST
		/* 自定义 OSC 7777;<job>;<exit> 是 run 动作的完成哨兵：不上屏，只记完成状态。
		   用 OSC 而不是 echo 一行标记——标记会混进 read 的输出被模型当正文。 */
		for i := 2; i < len(p); i++ {
			if p[i] == 0x07 || (p[i] == 0x1b && i+1 < len(p) && p[i+1] == '\\') {
				if body := p[2:i]; len(body) > 5 && string(body[:5]) == "7777;" {
					s.noteSentinel(string(body[5:]))
				}
				if p[i] == 0x07 {
					return i + 1, true
				}
				return i + 2, true
			}
		}
		return 0, false
	case '(', ')', '*', '+', '#': // 字符集/行属性选择:多带一个字节
		if len(p) >= 3 {
			return 3, true
		}
		return 0, false
	default:
		return 2, true // 单字符转义
	}
}

func isCSIParam(b byte) bool {
	return (b >= '0' && b <= '9') || b == ';' || b == '?' || b == '>' || b == '<' || b == '=' || b == ':'
}

/* csi 处理会影响文本布局的 CSI;颜色/查询一律忽略。 */
func (s *termScreen) csi(params string, final byte) {
	/* 私有模式（?开头）：只关心备用屏切换。全屏程序（vim/less/htop）
	   在备用屏上重绘，不隔离的话整屏刷新的转义会当作正文写进回滚区。 */
	if strings.HasPrefix(params, "?") {
		modes := parseCSIParams(params[1:])
		switch final {
		case 'h':
			for _, m := range modes {
				if m == 47 || m == 1047 || m == 1049 {
					s.enterAlt()
				}
			}
		case 'l':
			for _, m := range modes {
				if m == 47 || m == 1047 || m == 1049 {
					s.leaveAlt()
				}
			}
		}
		return
	}
	if params != "" && (params[0] == '>' || params[0] == '<' || params[0] == '=') {
		return // 设备属性/查询
	}
	n := parseCSIParams(params)
	arg := func(i, def int) int {
		if i < len(n) && n[i] > 0 {
			return n[i]
		}
		return def
	}
	s.wrapNext = false
	switch final {
	case 'H', 'f': // 绝对定位(行;列,1 基)
		s.r, s.c = arg(0, 1)-1, arg(1, 1)-1
		s.clamp()
	case 'd': // 只定行(VPA)
		s.r = arg(0, 1) - 1
		s.clamp()
	case 'A':
		s.r -= arg(0, 1)
		s.clamp()
	case 'B':
		s.r += arg(0, 1)
		s.clamp()
	case 'C':
		s.c += arg(0, 1)
		s.clamp()
	case 'D':
		s.c -= arg(0, 1)
		s.clamp()
	case 'E':
		s.r += arg(0, 1)
		s.c = 0
		s.clamp()
	case 'F':
		s.r -= arg(0, 1)
		s.c = 0
		s.clamp()
	case 'G': // 只移动列
		s.c = arg(0, 1) - 1
		s.clamp()
	case 'K':
		s.eraseLine(arg(0, 0))
	case 'J':
		s.eraseScreen(arg(0, 0))
	case 'X': // 擦除光标处 n 个字符(不挪光标)
		s.eraseChars(arg(0, 1))
	case 'P': // 删除光标处 n 个字符(后面左移)
		s.deleteChars(arg(0, 1))
	case '@': // 光标处插入 n 个空白(与尾部右移)
		s.insertChars(arg(0, 1))
	case 'L': // 光标行插入 n 空行
		s.insertLines(arg(0, 1))
	case 'M': // 删除光标起 n 行
		s.deleteLines(arg(0, 1))
	case 'S': // 上滚 n 行(不挪光标)
		s.scrollUp(arg(0, 1))
	case 'T': // 下滚 n 行
		s.scrollDown(arg(0, 1))
	}
}

/* enterAlt 进备用屏：存现场、清屏。重复进入不再覆盖现场。 */
func (s *termScreen) enterAlt() {
	if s.alt {
		return
	}
	s.alt = true
	s.savedVis = append([][]rune(nil), s.vis...)
	s.savedR, s.savedC = s.r, s.c
	for i := range s.vis {
		s.vis[i] = nil
	}
	s.r, s.c = 0, 0
	s.wrapNext = false
}

/* leaveAlt 退出备用屏：还原进入前的屏幕与光标。 */
func (s *termScreen) leaveAlt() {
	if !s.alt {
		return
	}
	s.alt = false
	if s.savedVis != nil {
		s.vis = s.savedVis
		if len(s.vis) < s.rows {
			s.vis = append(s.vis, make([][]rune, s.rows-len(s.vis))...)
		} else if len(s.vis) > s.rows {
			s.vis = s.vis[len(s.vis)-s.rows:]
		}
	}
	s.r, s.c = s.savedR, s.savedC
	s.savedVis = nil
	s.clamp()
	s.wrapNext = false
}

/* eraseChars 把光标起 n 列清成空白(ECH)。 */
func (s *termScreen) eraseChars(n int) {
	row := s.vis[s.r]
	for i := s.c; i < s.c+n && i < len(row); i++ {
		row[i] = ' '
	}
	s.vis[s.r] = row
}

/* deleteChars 删光标起 n 个字符，后面的内容左移，尾部补空(DCH)。 */
func (s *termScreen) deleteChars(n int) {
	row := s.vis[s.r]
	if s.c >= len(row) {
		return
	}
	n = min(n, len(row)-s.c)
	row = append(row[:s.c], row[s.c+n:]...)
	s.vis[s.r] = row
}

/* insertChars 光标处插 n 空白，向右挤出尾部(ICH)。 */
func (s *termScreen) insertChars(n int) {
	row := s.vis[s.r]
	for len(row) < s.c {
		row = append(row, ' ')
	}
	blank := make([]rune, n)
	for i := range blank {
		blank[i] = ' '
	}
	row = append(row[:s.c], append(blank, row[s.c:]...)...)
	if len(row) > s.cols {
		row = row[:s.cols]
	}
	s.vis[s.r] = row
}

/* insertLines 在当前行插入 n 个空行，下部行下移（超出屏底丢弃）(IL)。 */
func (s *termScreen) insertLines(n int) {
	n = min(n, s.rows-s.r)
	copy(s.vis[s.r+n:], s.vis[s.r:]) // 尾部重叠要先拷
	for i := s.r; i < s.r+n; i++ {
		s.vis[i] = nil
	}
}

/* deleteLines 删当前行起 n 行，下部上补空(DL)。 */
func (s *termScreen) deleteLines(n int) {
	n = min(n, s.rows-s.r)
	copy(s.vis[s.r:], s.vis[s.r+n:])
	for i := s.rows - n; i < s.rows; i++ {
		s.vis[i] = nil
	}
}

/* scrollUp 整屏上滚 n 行（停在底部栏的程序会用它刷新区）。 */
func (s *termScreen) scrollUp(n int) {
	n = min(n, s.rows)
	for i := 0; i < n; i++ {
		if !s.alt {
			s.pushScroll(s.vis[0])
		}
		copy(s.vis, s.vis[1:])
		s.vis[s.rows-1] = nil
	}
}

/* scrollDown 整屏下滚 n 行，顶部补空。 */
func (s *termScreen) scrollDown(n int) {
	n = min(n, s.rows)
	copy(s.vis[n:], s.vis[:s.rows-n])
	for i := 0; i < n; i++ {
		s.vis[i] = nil
	}
}

func parseCSIParams(s string) []int {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ";")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		v := 0
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				v = 0
				break
			}
			v = v*10 + int(p[i]-'0')
		}
		out = append(out, v)
	}
	return out
}

/* eraseLine 擦除当前行:0=光标到行尾,1=行首到光标,2=整行。 */
func (s *termScreen) eraseLine(mode int) {
	row := s.vis[s.r]
	switch mode {
	case 1:
		for i := 0; i < s.c && i < len(row); i++ {
			row[i] = ' '
		}
	case 2:
		row = nil
	default:
		if s.c < len(row) {
			row = row[:s.c]
		}
	}
	s.vis[s.r] = row
}

/* eraseScreen 擦除:int 0=光标后,1=光标前,2=整屏(不挪光标)。 */
func (s *termScreen) eraseScreen(mode int) {
	switch mode {
	case 2:
		for i := range s.vis {
			s.vis[i] = nil
		}
	case 1:
		for i := 0; i < s.r; i++ {
			s.vis[i] = nil
		}
		s.eraseLine(1)
	default:
		s.eraseLine(0)
		for i := s.r + 1; i < s.rows; i++ {
			s.vis[i] = nil
		}
	}
}

/* visible 当前可视屏各行(去行尾空白),send 用它比对"这次命令从哪行起有变化"。 */
func (s *termScreen) visible() []string {
	out := make([]string, len(s.vis))
	for i, row := range s.vis {
		out[i] = trimRow(row)
	}
	return out
}

/*
looksIdle 末行像不像"回到提示符"了(cmd 的 >、bash 的 $、zsh 的 %、root 的 #)。

send 的静默窗只有几百毫秒,而 ping 这类命令每隔 1 秒才吐一行——只看静默会把
"暂时没输出"误判成"命令做完了"。提示符是命令收尾最可靠的信号,用它兜底。
*/
func (s *termScreen) looksIdle() bool {
	for i := len(s.vis) - 1; i >= 0; i-- {
		line := strings.TrimSpace(trimRow(s.vis[i]))
		if line == "" {
			continue
		}
		last := line[len(line)-1]
		return last == '>' || last == '$' || last == '%' || last == '#'
	}
	return false
}

/* text 回滚 + 可视 渲染成文本;n>0 只要一段,offset 从末尾往回跳过多少行。 */
func (s *termScreen) text(n, offset int) string {
	lines := s.allLines()
	end := len(lines) - offset
	if end < 0 {
		end = 0
	}
	start := 0
	if n > 0 && end > n {
		start = end - n
	}
	if start > end {
		start = end
	}
	return strings.Join(lines[start:end], "\n")
}

/* lineCount 是可读总行数(去掉首尾空行后的回滚 + 可视屏)。 */
func (s *termScreen) lineCount() int { return len(s.allLines()) }

/* allLines 把回滚与可视屏拼成行文本,去掉首尾空行。 */
func (s *termScreen) allLines() []string {
	lines := make([]string, 0, len(s.scroll)+len(s.vis))
	for _, row := range s.scroll {
		lines = append(lines, trimRow(row))
	}
	for _, row := range s.vis {
		lines = append(lines, trimRow(row))
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func trimRow(row []rune) string {
	end := len(row)
	for end > 0 && (row[end-1] == ' ' || row[end-1] == 0) {
		end--
	}
	var b strings.Builder
	b.Grow(end)
	for _, r := range row[:end] {
		if r == 0 { // 宽字符第二列的占位符，不输出（否则就是 NUL 乱码）
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

/*
runeWidth 返回字符占的列数：中文/全角/emoji 占 2 列，组合符占 0 列。

这是输出“错位”的根：真实终端按显示宽度排版，以前按 rune 个数算列，
输出里一出现中文，模型算的行尾就比真实的短一半，readline 的绝对定位、
进度条的 \r 回写全都落到错的位置上，读出来就是碎行与重叠。
*/
func runeWidth(r rune) int {
	if r == 0 {
		return 0
	}
	if r < 0x20 || r == 0x7f {
		return 0
	}
	/* 零宽：组合符、变体选择符、ZWJ 等 */
	switch {
	case r >= 0x0300 && r <= 0x036f, r >= 0x1ab0 && r <= 0x1aff,
		r >= 0x1dc0 && r <= 0x1dff, r >= 0x20d0 && r <= 0x20ff,
		r >= 0xfe00 && r <= 0xfe0f, r >= 0xfe20 && r <= 0xfe2f,
		r == 0x200b, r == 0x200c, r == 0x200d, r == 0xfeff:
		return 0
	}
	/* 宽：CJK、假名、韩文、全角、常见 emoji */
	switch {
	case r >= 0x1100 && r <= 0x115f, // 韩文字母
		r >= 0x2e80 && r <= 0x303e, // CJK 部首/符号
		r >= 0x3041 && r <= 0x33ff, // 假名、CJK 兼容
		r >= 0x3400 && r <= 0x4dbf, // CJK 扩展 A
		r >= 0x4e00 && r <= 0x9fff, // CJK 基本区
		r >= 0xa000 && r <= 0xa4cf, // 彝文
		r >= 0xa960 && r <= 0xa97f,
		r >= 0xac00 && r <= 0xd7a3, // 韩文音节
		r >= 0xf900 && r <= 0xfaff, // CJK 兼容表意
		r >= 0xfe10 && r <= 0xfe19,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff00 && r <= 0xff60, // 全角
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f64f, // emoji
		r >= 0x1f680 && r <= 0x1f6ff,
		r >= 0x1f900 && r <= 0x1f9ff,
		r >= 0x20000 && r <= 0x3fffd: // CJK 扩展 B+
		return 2
	}
	return 1
}
