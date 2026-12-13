package service

/*
测试用的平台相关命令片段。

终端服务在 Windows 上起的是 cmd，Unix 上是登录 shell；这些测试原本按 Unix
写（sleep / pwd / source / yes），在 Windows 上全部失败——失败原因是命令本身
不存在，不是服务的问题。统一在这里给出等价写法，测试主体只写语义。
*/

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

/* isWin 当前是否 Windows。 */
func isWin() bool { return runtime.GOOS == "windows" }

/* sleepCmd 睡 N 秒（cmd 没有 sleep；powershell 的 Start-Sleep 最稳）。 */
func sleepCmd(sec int) string {
	if isWin() {
		return `powershell -NoProfile -c "Start-Sleep ` + itoa(sec) + `"`
	}
	return "sleep " + itoa(sec)
}

/* pwdCmd 打印当前目录（cmd 是 cd，不带参数）。 */
func pwdCmd() string {
	if isWin() {
		return "cd"
	}
	return "pwd"
}

/* setEnvCmd 设置环境变量并在后续命令里读回来（两边变量展开语法不同）。 */
func envRef(name string) string {
	if isWin() {
		return "%" + name + "%"
	}
	return "${" + name + "}"
}

/* chainCmd 用平台分隔符把多条命令连起来按顺序执行。 */
func chainCmd(parts ...string) string {
	sep := "; "
	if isWin() {
		sep = " & "
	}
	return strings.Join(parts, sep)
}

/* loopEchoCmd 持续高频输出（并发/接管类测试需要「一直在采集」）。 */
func loopEchoCmd() string {
	if isWin() {
		return `powershell -NoProfile -c "while($true){'ez'}"`
	}
	return "yes ez"
}

/* forLoopCmd 多行里的 for 循环（两份语法不同）。 */
func forLoopCmd() string {
	if isWin() {
		return "for %i in (1 2) do @echo n=%i"
	}
	return "for i in 1 2; do echo n=$i; done"
}

/*
exitScript 造一个「打印一行然后 exit 1」的脚本，返回执行它并在当前 shell 里
起作用的命令（Unix: source；cmd: call）。
*/
func exitScript(t *testing.T, dir string) string {
	t.Helper()
	if isWin() {
		script := filepath.Join(dir, "build.bat")
		if err := os.WriteFile(script, []byte("@echo building\r\n@exit 1\r\n"), 0o644); err != nil {
			t.Fatalf("写 build.bat: %v", err)
		}
		return `call "` + script + `"`
	}
	script := filepath.Join(dir, "build.sh")
	if err := os.WriteFile(script, []byte("echo building\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("写 build.sh: %v", err)
	}
	return "source " + script
}

/* itoa 小整数转字符串（避开给测试单独引 strconv 的噪音）。 */
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
