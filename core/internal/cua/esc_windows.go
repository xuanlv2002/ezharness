//go:build windows

/*
Esc 退出接管：AI 接管电脑期间（ArmEsc(true)）用低级键盘钩子（WH_KEYBOARD_LL）截获 Esc，
不让它落到被控应用（避免关掉对方的对话框等副作用），并回调→退出接管态（等同
computer action=cancel，本轮继续不取消）。
接管结束即 ArmEsc(false)，Esc 原样放行。
*/
package cua

import (
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32Esc   = windows.NewLazySystemDLL("user32.dll")
	kernel32Esc = windows.NewLazySystemDLL("kernel32.dll")

	procSetWindowsHookExW  = user32Esc.NewProc("SetWindowsHookExW")
	procCallNextHookEx     = user32Esc.NewProc("CallNextHookEx")
	procGetMessageW        = user32Esc.NewProc("GetMessageW")
	procTranslateMessage   = user32Esc.NewProc("TranslateMessage")
	procDispatchMessageW   = user32Esc.NewProc("DispatchMessageW")
	procGetModuleHandleW   = kernel32Esc.NewProc("GetModuleHandleW")

	escHookMu    sync.Mutex
	escHookFn    func()
	escArmed     atomic.Bool
	escHookReady = make(chan struct{})
	escHookOnce  sync.Once
	escProc      = windows.NewCallback(escHookCallback)
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmSysKeyDown = 0x0104
)

/* kbdLLHookStruct 是 Win32 KBDLLHOOKSTRUCT。 */
type kbdLLHookStruct struct {
	vkCode      uint32
	scanCode    uint32
	flags       uint32
	time        uint32
	dwExtraInfo uintptr
}

/* escHookCallback 低级键盘钩子回调：接管态（Armed）下吞掉 Esc 并异步触发退出接管。 */
func escHookCallback(nCode int, wParam, lParam uintptr) uintptr {
	if nCode >= 0 && (wParam == wmKeyDown || wParam == wmSysKeyDown) && escArmed.Load() {
		up := *(*unsafe.Pointer)(unsafe.Pointer(&lParam))
		k := (*kbdLLHookStruct)(up)
		// 模型自己发的 key esc（带注入标记）：不算用户退出接管，放行给被控应用
		if k != nil && k.vkCode == vkEscape && k.dwExtraInfo != cuaInjectTag {
			escArmed.Store(false) // 一次按下只触发一次（长按重复不计）
			escHookMu.Lock()
			fn := escHookFn
			escHookMu.Unlock()
			if fn != nil {
				go fn()
			}
			return 1 // 吞掉 Esc，不传给被控应用
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return r
}

/* StartEscHook 安装低级键盘钩子（只装一次）：仅接管态才截获 Esc 并回调 fn。 */
func StartEscHook(fn func()) {
	escHookMu.Lock()
	escHookFn = fn
	escHookMu.Unlock()
	escHookOnce.Do(func() {
		go func() {
			runtime.LockOSThread()
			hmod, _, _ := procGetModuleHandleW.Call(0)
			procSetWindowsHookExW.Call(whKeyboardLL, escProc, hmod, 0)
			close(escHookReady)
			var msg [8]uintptr // MSG 缓冲（够大即可：x64 下 MSG 48 字节）
			for {
				r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
				if int32(r) <= 0 {
					return
				}
				procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg[0])))
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg[0])))
			}
		}()
		<-escHookReady
	})
}

/* ArmEsc 开启/关闭 Esc 截获（接管态开、结束关）。 */
func ArmEsc(on bool) { escArmed.Store(on) }
