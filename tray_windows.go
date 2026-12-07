package main

import (
	"encoding/binary"
	"runtime"
	"syscall"
	"unsafe"
)

// 트레이 아이콘. 한 번 클릭은 아무 일도 하지 않고, 두 번 클릭하면 창을 연다. 오른쪽 클릭은 메뉴.

const (
	wmTray   = 0x8000 + 1
	wmLDbl   = 0x0203
	wmRUp    = 0x0205
	wmCmd    = 0x0111
	wmClose  = 0x0010
	menuOpen = 1
	menuQuit = 2
)

var (
	sh32     = syscall.NewLazyDLL("shell32.dll")
	pNotify  = sh32.NewProc("Shell_NotifyIconW")
	pRegCls  = u32.NewProc("RegisterClassExW")
	pCreate  = u32.NewProc("CreateWindowExW")
	pDef     = u32.NewProc("DefWindowProcW")
	pGetMsg  = u32.NewProc("GetMessageW")
	pTrans   = u32.NewProc("TranslateMessage")
	pDisp    = u32.NewProc("DispatchMessageW")
	pIcon    = u32.NewProc("CreateIconFromResourceEx")
	pMenu    = u32.NewProc("CreatePopupMenu")
	pAppend  = u32.NewProc("AppendMenuW")
	pTrack   = u32.NewProc("TrackPopupMenu")
	pDestroy = u32.NewProc("DestroyMenu")
	pCursor  = u32.NewProc("GetCursorPos")
	pFore    = u32.NewProc("SetForegroundWindow")
	pPost    = u32.NewProc("PostMessageW")
	pRegMsg  = u32.NewProc("RegisterWindowMessageW")
	pModule  = k32.NewProc("GetModuleHandleW")
)

type notifyData struct {
	size     uint32
	hwnd     uintptr
	id       uint32
	flags    uint32
	callback uint32
	icon     uintptr
	tip      [128]uint16
	state    uint32
	mask     uint32
	info     [256]uint16
	version  uint32
	title    [64]uint16
	infoFlag uint32
	guid     [16]byte
	balloon  uintptr
}

type wndClass struct {
	size, style                    uint32
	proc                           uintptr
	clsExtra, wndExtra             int32
	inst, icon, cursor, background uintptr
	menuName, className            *uint16
	iconSm                         uintptr
}

type point struct{ x, y int32 }
type winMsg struct {
	hwnd   uintptr
	msg    uint32
	wp, lp uintptr
	time   uint32
	pt     point
	_      uint32
}

var trayND notifyData

// icoImage: ICO 파일에서 32픽셀 그림의 바이트를 꺼낸다.
func icoImage(b []byte) []byte {
	if len(b) < 6 {
		return nil
	}
	for i := 0; i < int(binary.LittleEndian.Uint16(b[4:])); i++ {
		d := b[6+16*i:]
		n, off := binary.LittleEndian.Uint32(d[8:]), binary.LittleEndian.Uint32(d[12:])
		if d[0] == 32 && int(off+n) <= len(b) {
			return b[off : off+n]
		}
	}
	return nil
}

func startTray(ico []byte, open, quit func()) {
	go func() {
		runtime.LockOSThread()
		u := func(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
		inst, _, _ := pModule.Call(0)
		restarted, _, _ := pRegMsg.Call(uintptr(unsafe.Pointer(u("TaskbarCreated"))))
		add := func() { pNotify.Call(0, uintptr(unsafe.Pointer(&trayND))) }
		proc := syscall.NewCallback(func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
			switch {
			case msg == wmTray:
				switch uint32(lp) & 0xffff { // 한 번 클릭(WM_LBUTTONUP)은 일부러 처리하지 않는다
				case wmLDbl:
					go open()
				case wmRUp:
					m, _, _ := pMenu.Call()
					pAppend.Call(m, 0, menuOpen, uintptr(unsafe.Pointer(u("SID Backup 열기"))))
					pAppend.Call(m, 0, menuQuit, uintptr(unsafe.Pointer(u("끝내기"))))
					var p point
					pCursor.Call(uintptr(unsafe.Pointer(&p)))
					pFore.Call(hwnd)
					pTrack.Call(m, 0x20, uintptr(p.x), uintptr(p.y), 0, hwnd, 0)
					pPost.Call(hwnd, 0, 0, 0)
					pDestroy.Call(m)
				}
				return 0
			case msg == wmCmd:
				switch wp & 0xffff {
				case menuOpen:
					go open()
				case menuQuit:
					go quit()
				}
				return 0
			case msg == wmClose:
				go quit()
				return 0
			case restarted != 0 && uintptr(msg) == restarted: // 탐색기가 다시 켜지면 아이콘을 다시 올린다
				add()
				return 0
			}
			r, _, _ := pDef.Call(hwnd, uintptr(msg), wp, lp)
			return r
		})
		cls := u("SIDBackupTray")
		wc := wndClass{proc: proc, inst: inst, className: cls}
		wc.size = uint32(unsafe.Sizeof(wc))
		pRegCls.Call(uintptr(unsafe.Pointer(&wc)))
		hwnd, _, _ := pCreate.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)), 0, 0, 0, 0, 0, 0, 0, inst, 0)
		if hwnd == 0 {
			return
		}
		trayND = notifyData{hwnd: hwnd, id: 1, flags: 1 | 2 | 4, callback: wmTray}
		trayND.size = uint32(unsafe.Sizeof(trayND))
		if img := icoImage(ico); img != nil {
			trayND.icon, _, _ = pIcon.Call(uintptr(unsafe.Pointer(&img[0])), uintptr(len(img)), 1, 0x30000, 32, 32, 0)
		}
		copy(trayND.tip[:], syscall.StringToUTF16("SID Backup"))
		add()
		var m winMsg
		for {
			if r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			pTrans.Call(uintptr(unsafe.Pointer(&m)))
			pDisp.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
}

func stopTray() {
	if trayND.hwnd != 0 {
		pNotify.Call(2, uintptr(unsafe.Pointer(&trayND)))
	}
}

// trayTip: 마우스를 올렸을 때 보이는 글
func trayTip(s string) {
	if trayND.hwnd == 0 {
		return
	}
	var t [128]uint16
	copy(t[:127], syscall.StringToUTF16(s))
	if t != trayND.tip {
		trayND.tip = t
		pNotify.Call(1, uintptr(unsafe.Pointer(&trayND)))
	}
}
