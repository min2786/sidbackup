package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
)

// 자체 창. 창은 같은 실행 파일을 하나 더 띄워 맡기므로, 창을 닫거나 창에 문제가 생겨도 백업은 계속된다.

var (
	pFind    = u32.NewProc("FindWindowW")
	pShow    = u32.NewProc("ShowWindow")
	pIconic  = u32.NewProc("IsIconic")
	pMetric  = u32.NewProc("GetSystemMetrics")
	pSysDPI  = u32.NewProc("GetDpiForSystem")
	pDPIAwre = u32.NewProc("SetProcessDpiAwarenessContext")
)

func findWindow() uintptr {
	h, _, _ := pFind.Call(uintptr(unsafe.Pointer(utf16p("webview"))), uintptr(unsafe.Pointer(utf16p("SID Backup"))))
	return h
}

// openWindow: 이미 열려 있으면 앞으로 가져오고, 없으면 새로 연다.
func openWindow(url, dir string) {
	if h := findWindow(); h != 0 {
		if r, _, _ := pIconic.Call(h); r != 0 {
			pShow.Call(h, 9)
		}
		pFore.Call(h)
		return
	}
	if exe, err := os.Executable(); err == nil {
		c := exec.Command(exe)
		c.Env = append(os.Environ(), "SIDBACKUP_WINDOW="+url)
		if c.Start() == nil {
			go c.Wait()
			return
		}
	}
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

// runWindow: 창 하나를 띄우고 닫힐 때까지 기다린다.
func runWindow(url, dir string) {
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		openEdge(url, dir)
		return
	}
	pDPIAwre.Call(^uintptr(3)) // 모니터별 DPI (글자가 흐려지지 않게)
	dpi, _, _ := pSysDPI.Call()
	if dpi == 0 {
		dpi = 96
	}
	fit := func(want, metric uintptr) uint {
		full, _, _ := pMetric.Call(metric)
		return uint(min(want*dpi/96, full*94/100))
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  filepath.Join(dir, "view"),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: "SID Backup", Width: fit(1400, 0), Height: fit(900, 1), IconId: 1, Center: true,
		},
	})
	if w == nil {
		openEdge(url, dir)
		return
	}
	w.SetSize(int(fit(760, 0)), int(fit(560, 1)), webview2.HintMin)
	w.Navigate(url)
	w.Run()
}
