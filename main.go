// SID Backup: 3D·영상 작업 파일을 무손실로 줄여 외장 디스크에 보관하고 되돌리는 프로그램
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"time"
)

type inst struct{ Host, Token string }

func main() {
	base, err := os.UserConfigDir()
	if err != nil {
		alert(err.Error())
		return
	}
	dir := filepath.Join(base, "SIDBackup")
	if d := os.Getenv("SIDBACKUP_HOME"); d != "" {
		dir = d
	}
	os.MkdirAll(dir, 0o700)
	lock := filepath.Join(dir, "running.json")

	// 이미 켜져 있으면 그 창을 다시 연다
	if b, err := os.ReadFile(lock); err == nil {
		var i inst
		if json.Unmarshal(b, &i) == nil && i.Host != "" {
			r, _ := http.NewRequest("POST", "http://"+i.Host+"/api/ping", bytes.NewReader([]byte("{}")))
			r.Header.Set("X-Sid-Token", i.Token)
			if resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(r); err == nil {
				resp.Body.Close()
				if resp.StatusCode == 200 {
					openWindow("http://"+i.Host+"/#"+i.Token, dir)
					return
				}
			}
		}
	}

	startLog(dir)
	defer func() {
		if r := recover(); r != nil {
			logf(dir, "멈춤: %v\n%s", r, debug.Stack())
			panic(r)
		}
	}()
	a, err := newApp(dir)
	if err != nil {
		alert(err.Error())
		return
	}
	var t [24]byte
	rand.Read(t[:])
	a.token = hex.EncodeToString(t[:])
	addr, again := "127.0.0.1:0", false
	if p, k := os.Getenv("SIDBACKUP_ADDR"), os.Getenv("SIDBACKUP_TOKEN"); p != "" && k != "" {
		addr, a.token, again = p, k, true // 업데이트 뒤 다시 켜짐: 열려 있던 창이 그대로 이어진다
	}
	if exe, err := os.Executable(); err == nil {
		os.Remove(exe + ".old")
	}
	ln, err := net.Listen("tcp", addr)
	for i := 0; err != nil && again && i < 40; i++ {
		time.Sleep(250 * time.Millisecond)
		ln, err = net.Listen("tcp", addr)
	}
	if err != nil {
		alert(err.Error())
		return
	}
	host := ln.Addr().String()
	b, _ := json.Marshal(inst{host, a.token})
	os.WriteFile(lock, b, 0o600)
	syncUI(dir)
	logf(dir, "시작: 버전 %s, 작업 폴더 %s, ffmpeg %q, 추가 폴더 %d개", version, a.cfg.Root, a.ffmpeg, len(a.cfg.Extra))
	a.startScan()
	go http.Serve(ln, a.handler(host))
	show := func() { openWindow("http://"+host+"/#"+a.token, dir) }
	quit := func() {
		a.mu.Lock()
		a.saveCfg()
		os.Remove(lock)
		stopTray()
		os.Exit(0)
	}
	a.quit = func() { go quit() }
	a.restart = func() error {
		exe, undo, err := swapExe()
		if err != nil {
			return err
		}
		ln.Close()
		os.Remove(lock)
		stopTray()
		c := exec.Command(exe)
		c.Env = append(os.Environ(), "SIDBACKUP_ADDR="+host, "SIDBACKUP_TOKEN="+a.token)
		if closeWindow() { // 창도 새 버전으로 다시 연다
			c.Env = append(c.Env, "SIDBACKUP_SHOW=1")
		}
		if err := c.Start(); err != nil {
			undo()
			exec.Command(exe).Start()
		}
		os.Exit(0)
		return nil
	}
	ico, _ := uiFS.ReadFile("ui/a/sid.ico")
	startTray(ico, show, quit)
	if os.Getenv("SIDBACKUP_SHOW") != "" {
		os.Unsetenv("SIDBACKUP_SHOW")
		time.Sleep(time.Second) // 예전 창이 닫힐 시간
		show()
	} else if !again && !slices.Contains(os.Args[1:], "--tray") && os.Getenv("SIDBACKUP_NOWINDOW") == "" {
		show()
	}
	os.Unsetenv("SIDBACKUP_ADDR")
	os.Unsetenv("SIDBACKUP_TOKEN")

	// 새 버전은 켤 때와 6시간마다 확인한다
	for n := 0; ; n++ {
		a.mu.Lock()
		ask, tip := !a.cfg.NoNotify || a.cfg.AutoUpdate, "SID Backup"
		for _, j := range a.jobs {
			if j.State == "running" || j.State == "waiting" {
				tip = "SID Backup: " + j.Msg
			}
		}
		a.mu.Unlock()
		trayTip(tip)
		if ask && n%2160 == 1 {
			go a.checkUpdate()
		}
		time.Sleep(10 * time.Second)
	}
}
