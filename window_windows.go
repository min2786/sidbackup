package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"unsafe"
)

// 화면은 같은 폴더의 "SID Backup 화면.exe"(윈도우 기본 화면)가 맡는다.
// 화면을 닫거나 화면에 문제가 생겨도 백업은 계속된다.

const uiExe = "SIDBackupUI.exe"

var (
	pFind   = u32.NewProc("FindWindowW")
	pShow   = u32.NewProc("ShowWindow")
	pIconic = u32.NewProc("IsIconic")
)

func findWindow() uintptr {
	h, _, _ := pFind.Call(uintptr(unsafe.Pointer(utf16p("SIDBackupMain"))), 0)
	return h
}

// openWindow: 이미 열려 있으면 앞으로 가져오고, 없으면 새로 연다. url 은 http://주소/#토큰
func openWindow(url, dir string) {
	if h := findWindow(); h != 0 {
		if r, _, _ := pIconic.Call(h); r != 0 {
			pShow.Call(h, 9)
		}
		pFore.Call(h)
		return
	}
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), uiExe)
		if _, err := os.Stat(p); err == nil {
			c := exec.Command(p)
			c.Env = append(os.Environ(), "SIDBACKUP_URL="+url, "SIDBACKUP_HOME="+dir)
			if c.Start() == nil {
				go c.Wait()
				return
			}
		}
	}
	logf(dir, "화면 프로그램(%s)을 열지 못해 브라우저로 엽니다", uiExe)
	openEdge(url, dir)
}

// closeWindow: 열려 있던 창을 닫는다.
func closeWindow() bool {
	h := findWindow()
	if h != 0 {
		pPost.Call(h, wmClose, 0, 0)
	}
	return h != 0
}
