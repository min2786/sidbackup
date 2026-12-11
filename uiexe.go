package main

import (
	"bytes"
	"embed"
	"os"
	"path/filepath"
	"time"
)

// 화면 프로그램(SIDBackupUI.exe)을 엔진 안에 담아 둔다.
// 프로그램 안 업데이트는 엔진 파일 하나만 바꾸므로, 켤 때 화면 프로그램을 같은 버전으로 맞춘다.
//
//go:embed bin
var binFS embed.FS

func syncUI(dir string) {
	b, err := binFS.ReadFile("bin/" + uiExe)
	if err != nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	p := filepath.Join(filepath.Dir(exe), uiExe)
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, b) {
		return
	}
	closeWindow()
	tmp := p + ".new"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		logf(dir, "화면 프로그램을 쓰지 못했습니다: %v", err)
		return
	}
	for i := 0; i < 20; i++ {
		if err = os.Rename(tmp, p); err == nil {
			logf(dir, "화면 프로그램을 이 버전으로 맞췄습니다")
			return
		}
		sleep(250)
	}
	os.Remove(tmp)
	logf(dir, "화면 프로그램을 바꾸지 못했습니다: %v", err)
}

func sleep(ms int) { time.Sleep(time.Duration(ms) * time.Millisecond) }
