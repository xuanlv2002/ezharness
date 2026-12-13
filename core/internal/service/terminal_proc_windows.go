//go:build windows

package service

/*
Windows 侧的两处平台差异：Ctrl+C 的真实语义、切换目录的命令形态。
*/

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

/*
	interruptForeground 结束 shell 名下的前台子进程——Windows 上 Ctrl+C 的等价物。

ConPTY 不会把写进输入管道的 0x03 变成控制台 Ctrl+C 事件：cmd 起的 ping、
powershell -c "Start-Sleep 30" 收不到这个字符，命令照跑，提示符也不回来
（用户键盘敲 Ctrl+C 和 AI 发 \u0003 都一样卡住，实测只能靠外部 taskkill）。
cmd 没有作业控制，所以「中断」在 Windows 上的实际含义就是：把 shell 的子孙
进程结束掉，让它回到提示符。

只从 shell 的 PID 往下走，shell 自己不在其中；conhost/OpenConsole 是 ConPTY
自己的宿主进程（core 的子进程，不在 shell 名下），另外再按名字挡一次。
*/
func interruptForeground(shellPID int) int {
	if shellPID <= 0 {
		return 0
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)

	children := map[uint32][]uint32{}
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err := windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		name := strings.ToLower(windows.UTF16ToString(pe.ExeFile[:]))
		if name == "conhost.exe" || name == "openconsole.exe" || name == "windowsterminal.exe" {
			continue // 终端宿主：结束它等于把整条终端弄死
		}
		children[pe.ParentProcessID] = append(children[pe.ParentProcessID], pe.ProcessID)
	}

	// 广度优先收集子孙：order 先浅后深，结束的时候倒着走（孙子先死）
	order := make([]uint32, 0, 8)
	queue := []uint32{uint32(shellPID)}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, c := range children[cur] {
			order = append(order, c)
			queue = append(queue, c)
		}
	}
	killed := 0
	for i := len(order) - 1; i >= 0; i-- {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, order[i])
		if err != nil {
			continue
		}
		if err := windows.TerminateProcess(h, 1); err == nil {
			killed++
		}
		_ = windows.CloseHandle(h)
	}
	return killed
}

/* cdCommand 是在 shell 里切目录的一条命令：Windows 跨盘要 /d，路径用双引号。 */
func cdCommand(dir string) string {
	return `cd /d "` + dir + `"`
}
