//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// 윈도우가 아닌 곳은 개발과 시험용. SIDBACKUP_DRIVES 에 적은 폴더를 외장 디스크로 본다.

func hideWindow(*exec.Cmd) {}
func spaceOf(p string) (uint64, uint64) {
	var s syscall.Statfs_t
	if syscall.Statfs(p, &s) != nil {
		return 0, 0
	}
	return s.Bavail * uint64(s.Bsize), s.Blocks * uint64(s.Bsize)
}
func listMounts() (out []Mount) {
	for _, p := range filepath.SplitList(os.Getenv("SIDBACKUP_DRIVES")) {
		if _, err := os.Stat(p); err == nil {
			m := Mount{Path: p, Name: filepath.Base(p), FS: "NTFS"}
			m.Free, m.Total = spaceOf(p)
			out = append(out, m)
		}
	}
	return
}
func sameVolume(a, b string) bool                { return false }
func openUncached(path string) (*os.File, error) { return os.Open(path) }
func renderRunning() bool                        { return false }
func openWindow(url, dir string)                 { fmt.Println(url) }
func openPath(p string)                          { fmt.Println("open", p) }
func alert(msg string)                           { fmt.Println(msg) }
func setBoot(bool) error                         { return nil }
func drives() []place                            { return []place{{"디스크", "/"}} }
func hiddenDir(st os.FileInfo) bool              { return false }
func startTray([]byte, func(), func())           {}
func stopTray()                                  {}
func trayTip(string)                             {}
func closeWindow() bool                          { return false }
func runWindow(url, dir string)                  {}
