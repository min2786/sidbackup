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
	"path/filepath"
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

	a, err := newApp(dir)
	if err != nil {
		alert(err.Error())
		return
	}
	var t [24]byte
	rand.Read(t[:])
	a.token = hex.EncodeToString(t[:])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		alert(err.Error())
		return
	}
	host := ln.Addr().String()
	b, _ := json.Marshal(inst{host, a.token})
	os.WriteFile(lock, b, 0o600)
	a.startScan()
	go http.Serve(ln, a.handler(host))
	openWindow("http://"+host+"/#"+a.token, dir)

	// 창을 닫고 5분이 지났고 진행 중인 작업이 없으면 끝낸다
	for {
		time.Sleep(10 * time.Second)
		a.mu.Lock()
		busy := time.Since(a.lastPoll) < 5*time.Minute
		for _, j := range a.jobs {
			busy = busy || j.State == "queued" || j.State == "running"
		}
		if !busy {
			a.saveCfg()
			os.Remove(lock)
			os.Exit(0)
		}
		a.mu.Unlock()
	}
}
