package service

import (
	"strings"
	"testing"
)

/*
中文按两列排版：以前一个汉字只算一列，超过半屏宽后模型的行尾与真实终端
不再一致，readline 的绝对定位、进度条的 \r 回写全落到错行，读出来是碎行
与重叠。这里锁住「一行 60 列能放下 30 个汉字」这一基本事实。
*/
func TestScreenWideRuneWidth(t *testing.T) {
	if got := runeWidth('中'); got != 2 {
		t.Fatalf("汉字应占两列，得 %d", got)
	}
	if got := runeWidth('a'); got != 1 {
		t.Fatalf("ASCII 应占一列，得 %d", got)
	}
	if got := runeWidth(0x0301); got != 0 { // 组合重音
		t.Fatalf("组合符应占零列，得 %d", got)
	}

	sc := newTermScreen(20, 5)
	// 写 12 个汉字 = 24 列 > 20 列，必须折到第二行
	sc.write([]byte(strings.Repeat("字", 12)))
	lines := sc.allLines()
	if len(lines) != 2 {
		t.Fatalf("24 列宽的文本在 20 列屏幕上应折成两行，得 %d 行: %q", len(lines), lines)
	}
	if lines[0] != strings.Repeat("字", 10) || lines[1] != strings.Repeat("字", 2) {
		t.Fatalf("折行位置不对: %q", lines)
	}
	if sc.c != 4 {
		t.Fatalf("光标应在第二行第 4 列，得 %d", sc.c)
	}

	// 占位符不能漏成 NUL 字节（那在 JSON 里就是乱码）
	if strings.ContainsRune(strings.Join(lines, ""), 0) {
		t.Fatal("渲染结果里出现了 NUL 占位符")
	}
	// 汉字行不应被多余空格撑开
	if strings.TrimSpace(lines[0]) != lines[0] {
		t.Fatalf("行尾残留空白: %q", lines[0])
	}
}

/*
备用屏：less/vim 这类全屏程序在 ?1049h 上重绘，退出后主屏必须原样回来。
以前不隔离，一次 less 就能把整屏刷新写进回滚区，AI 读到的全是垃圾。
*/
func TestScreenAltBuffer(t *testing.T) {
	sc := newTermScreen(40, 4)
	sc.write([]byte("prompt$ cat notes.txt\r\n"))
	sc.write([]byte("主屏正文 A\r\n主屏正文 B\r\n"))
	before := strings.Join(sc.allLines(), "|")

	// 进备用屏并整屏重绘（less 的样子）
	sc.write([]byte("\x1b[?1049h\x1b[2J\x1b[H"))
	sc.write([]byte("ALTERNATE LINE 1\r\nALTERNATE LINE 2\r\n"))
	if !strings.Contains(strings.Join(sc.allLines(), "|"), "ALTERNATE") {
		t.Fatal("备用屏内容应可见")
	}
	// 备用屏滚动不进回滚区
	for i := 0; i < 10; i++ {
		sc.write([]byte("alt filler\r\n"))
	}
	for _, line := range sc.scroll {
		if strings.Contains(trimRow(line), "ALTERNATE") || strings.Contains(trimRow(line), "alt filler") {
			t.Fatalf("备用屏内容漏进了回滚区: %q", trimRow(line))
		}
	}

	// 退出备用屏：主屏恢复，且备用屏内容不残留
	sc.write([]byte("\x1b[?1049l"))
	after := strings.Join(sc.allLines(), "|")
	if strings.Contains(after, "ALTERNATE") || strings.Contains(after, "alt filler") {
		t.Fatalf("退出备用屏后仍是垃圾: %q", after)
	}
	if !strings.Contains(after, "主屏正文 A") || !strings.Contains(after, "主屏正文 B") {
		t.Fatalf("主屏内容未恢复: before=%q after=%q", before, after)
	}
}

/*
进度条/覆盖式重绘：\r + 擦行 + 删字符是 npm/pip/docker 输出的家常便饭。
缺 DCH(ESC[nP)/ECH(ESC[nX) 时旧字符会粘在新内容后面，读出来就是
"Downloading 100%ng 45%" 这种重叠。
*/
func TestScreenOverwriteOps(t *testing.T) {
	sc := newTermScreen(40, 4)
	sc.write([]byte("Downloading 10%\r"))
	sc.write([]byte("Downloading 100%\r"))
	/* 进度行普遍以 \r + ESC[K 收尾；只靠 \r 不擦行时残留旧字符是真实终端
	   行为（"Doneloading 100%"），这里测的是擦行生效后的干净结果 */
	sc.write([]byte("Done\x1b[K\r\n"))
	lines := sc.allLines()
	if len(lines) == 0 || lines[0] != "Done" {
		t.Fatalf("进度覆盖后应只剩最后一行有效内容: %q", lines)
	}

	// DCH：删掉中间一段，尾部左移
	sc2 := newTermScreen(40, 4)
	sc2.write([]byte("abcdef\r\x1b[2C\x1b[2P")) // 光标移到 c 处删 2 个
	if got := sc2.allLines()[0]; got != "abef" {
		t.Fatalf("DCH 后应为 abef，得 %q", got)
	}

	// ECH：光标处清 n 列，不挪光标
	sc3 := newTermScreen(40, 4)
	sc3.write([]byte("abcdef\r\x1b[2C\x1b[2X"))
	if got := sc3.allLines()[0]; got != "ab  ef" {
		t.Fatalf("ECH 后应为 \"ab  ef\"，得 %q", got)
	}

	// ICH：光标处插空，右侧右移
	sc4 := newTermScreen(40, 4)
	sc4.write([]byte("abcd\r\x1b[2C\x1b[2@"))
	if got := sc4.allLines()[0]; got != "ab  cd" {
		t.Fatalf("ICH 后应为 \"ab  cd\"，得 %q", got)
	}
}

/* 写满整行不该多出空行（真实终端是"待换行"，下一字符才换）。 */
func TestScreenWrapNext(t *testing.T) {
	sc := newTermScreen(10, 4)
	sc.write([]byte("0123456789")) // 恰好 10 列
	if got := sc.allLines(); len(got) != 1 || got[0] != "0123456789" {
		t.Fatalf("写满一行不应立即换行: %q", got)
	}
	sc.write([]byte("A"))
	lines := sc.allLines()
	if len(lines) != 2 || lines[1] != "A" {
		t.Fatalf("下一个字符才换行: %q", lines)
	}
}

/* 坏转义序列不能把输出永久卡住：超过暂存上限就丢字节继续。 */
func TestScreenBrokenEscapeDoesNotStall(t *testing.T) {
	sc := newTermScreen(40, 5)
	big := append([]byte("\x1b]"), make([]byte, termHoldMax+64)...)
	for i := range big[2:] {
		big[2+i] = 'x'
	}
	sc.write(big)
	if len(sc.hold) > termHoldMax {
		t.Fatalf("暂存不应无限增长，得 %d", len(sc.hold))
	}
	sc.write([]byte("after\r\n"))
	if !strings.Contains(strings.Join(sc.allLines(), "|"), "after") {
		t.Fatalf("后续输出应继续被处理: %q", sc.allLines())
	}
}
