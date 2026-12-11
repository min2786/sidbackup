package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// 로그: %APPDATA%\SIDBackup\logs\YYYY-MM-DD.txt
// 하루 파일이 20MB 를 넘으면 더 쓰지 않고, 60일이 지난 파일은 지운다.

var logMu sync.Mutex

func logDir(dir string) string { return filepath.Join(dir, "logs") }

func startLog(dir string) {
	d := logDir(dir)
	os.MkdirAll(d, 0o755)
	os.Rename(filepath.Join(dir, "log.txt"), filepath.Join(d, "이전-log.txt")) // 0.5 까지의 로그
	es, _ := os.ReadDir(d)
	old := time.Now().AddDate(0, 0, -60).Format("2006-01-02")
	for _, e := range es {
		if n := e.Name(); len(n) == 14 && strings.HasSuffix(n, ".txt") && n[:10] < old {
			os.Remove(filepath.Join(d, n))
		}
	}
}

func logf(dir, f string, v ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	now := time.Now()
	p := filepath.Join(logDir(dir), now.Format("2006-01-02")+".txt")
	if st, err := os.Stat(p); err == nil && st.Size() > 20<<20 {
		return
	}
	os.MkdirAll(logDir(dir), 0o755)
	w, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer w.Close()
	fmt.Fprintf(w, "%s %s\n", now.Format("15:04:05"), fmt.Sprintf(f, v...))
}

// writeReport: 최근 로그 14일치, 설정, 작업 목록을 zip 하나로 바탕 화면에 저장한다.
func (a *App) writeReport() (string, error) {
	home, _ := os.UserHomeDir()
	out := filepath.Join(home, "Desktop")
	if _, err := os.Stat(out); err != nil {
		out = home
	}
	p := filepath.Join(out, "SID Backup 오류 보고 "+time.Now().Format("0102-1504")+".zip")
	f, err := os.Create(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	put := func(name string, r io.Reader) {
		if w, err := z.Create(name); err == nil {
			io.Copy(w, r)
		}
	}
	logMu.Lock()
	es, _ := os.ReadDir(logDir(a.dir))
	names := []string{}
	for _, e := range es {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) > 15 {
		names = names[len(names)-15:]
	}
	for _, n := range names {
		if r, err := os.Open(filepath.Join(logDir(a.dir), n)); err == nil {
			put("logs/"+n, r)
			r.Close()
		}
	}
	logMu.Unlock()
	a.mu.Lock()
	info := map[string]any{"version": version, "os": runtime.GOOS + "/" + runtime.GOARCH, "time": time.Now().Format(time.RFC3339),
		"ffmpeg": a.ffmpeg, "config": a.cfg, "jobs": a.jobs, "archives": len(a.archives), "scanErr": a.scanErr}
	b, _ := json.MarshalIndent(info, "", "  ")
	a.mu.Unlock()
	put("상태.json", strings.NewReader(string(b)))
	if err := z.Close(); err != nil {
		return "", err
	}
	a.logf("오류 보고 파일을 만들었습니다: %s", p)
	return p, nil
}
