package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	updRepo = "https://api.github.com/repos/min2786/sidbackup/releases"
	updPath = "https://github.com/min2786/sidbackup/releases/download/"
	updFile = "SID-Backup.exe"
)

type Release struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Date    string `json:"date"`
	url     string
	digest  string
	size    int64
}

type Update struct {
	State    string    `json:"state"` // "", latest, checking, new, busy, down, fail
	Err      string    `json:"err"`
	Done     int64     `json:"done"`
	Total    int64     `json:"total"`
	Stage    string    `json:"stage"`
	Releases []Release `json:"releases"`
	stop     bool
}

func newer(a, b string) bool {
	p := func(s string) (v [3]int) {
		for i, x := range strings.SplitN(s, ".", 3) {
			v[i], _ = strconv.Atoi(x)
		}
		return
	}
	x, y := p(a), p(b)
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func fetchReleases() ([]Release, error) {
	r, _ := http.NewRequest("GET", updRepo+"?per_page=10", nil)
	r.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(r)
	if err != nil {
		return nil, errors.New("인터넷 연결을 확인해 주세요")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("새 버전 정보를 읽지 못했습니다(%d)", resp.StatusCode)
	}
	return parseReleases(resp.Body)
}

func parseReleases(r io.Reader) ([]Release, error) {
	var l []struct {
		Tag        string `json:"tag_name"`
		Body       string `json:"body"`
		Draft, Pre bool
		Date       time.Time `json:"published_at"`
		Assets     []struct {
			Name, Digest string
			URL          string `json:"browser_download_url"`
			Size         int64
		}
	}
	if err := json.NewDecoder(io.LimitReader(r, 4<<20)).Decode(&l); err != nil {
		return nil, errors.New("새 버전 정보를 읽지 못했습니다")
	}
	out := []Release{}
	for _, x := range l {
		rel := Release{Version: strings.TrimPrefix(x.Tag, "v"), Notes: x.Body, Date: x.Date.Local().Format("2006-01-02")}
		for _, s := range x.Assets {
			// 우리 저장소의 파일이고 지문(SHA-256)이 있는 것만 설치한다
			if s.Name == updFile && strings.HasPrefix(s.URL, updPath) && strings.HasPrefix(s.Digest, "sha256:") {
				rel.url, rel.digest, rel.size = s.URL, strings.TrimPrefix(s.Digest, "sha256:"), s.Size
			}
		}
		if !x.Draft && rel.url != "" {
			out = append(out, rel)
		}
	}
	return out, nil
}

func (a *App) busy() bool { // a.mu 필요
	for _, j := range a.jobs {
		if j.active() {
			return true
		}
	}
	return false
}

func (a *App) checkUpdate() {
	a.mu.Lock()
	if s := a.upd.State; s == "checking" || s == "down" || s == "busy" {
		a.mu.Unlock()
		return
	}
	a.upd.State, a.upd.Err = "checking", ""
	a.mu.Unlock()
	l, err := fetchReleases()
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.upd.State, a.upd.Err = "fail", err.Error()
		return
	}
	a.upd.Releases, a.upd.State = l, "latest"
	if len(l) > 0 && newer(l[0].Version, version) {
		a.upd.State = "new"
		if a.cfg.AutoUpdate {
			go a.installUpdate()
		}
	}
}

// installUpdate: 하던 작업이 끝나기를 기다렸다가 받아서 바꾼다.
func (a *App) installUpdate() {
	a.mu.Lock()
	if s := a.upd.State; (s != "new" && s != "fail") || len(a.upd.Releases) == 0 || a.restart == nil {
		a.mu.Unlock()
		return
	}
	rel := a.upd.Releases[0]
	a.upd.State, a.upd.Err, a.upd.stop, a.upd.Done, a.upd.Total = "busy", "", false, 0, rel.size
	for a.busy() && !a.upd.stop {
		a.mu.Unlock()
		time.Sleep(2 * time.Second)
		a.mu.Lock()
	}
	if a.upd.stop {
		a.upd.State = "new"
		a.mu.Unlock()
		return
	}
	a.upd.State, a.upd.Stage = "down", "내려받고 있습니다"
	a.mu.Unlock()
	err := a.download(rel)
	a.mu.Lock()
	if err == nil && a.busy() {
		err = errors.New("작업이 시작되어 업데이트를 멈췄습니다")
	}
	if err != nil {
		if a.upd.State, a.upd.Err = "fail", err.Error(); a.upd.stop {
			a.upd.State, a.upd.Err = "new", ""
		}
		a.mu.Unlock()
		return
	}
	a.upd.Stage = "다시 켜고 있습니다"
	a.saveCfg()
	a.mu.Unlock()
	time.Sleep(2 * time.Second) // 화면이 마지막 상태를 보여줄 시간
	if err := a.restart(); err != nil {
		a.mu.Lock()
		a.upd.State, a.upd.Err = "fail", err.Error()
		a.mu.Unlock()
	}
}

func (a *App) download(rel Release) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 15 * time.Minute}).Get(rel.url)
	if err != nil {
		return errors.New("인터넷 연결을 확인해 주세요")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("내려받지 못했습니다(%d)", resp.StatusCode)
	}
	f, err := os.Create(exe + ".new")
	if err != nil {
		return fmt.Errorf("프로그램 폴더에 쓸 수 없습니다: %w", err)
	}
	h := sha256.New()
	buf := make([]byte, 256<<10)
	body := io.LimitReader(resp.Body, rel.size+1)
	for err == nil {
		var n int
		n, err = body.Read(buf)
		h.Write(buf[:n])
		if _, e := f.Write(buf[:n]); e != nil {
			err = e
		}
		a.mu.Lock()
		if a.upd.Done += int64(n); a.upd.stop {
			err = errors.New("취소했습니다")
		}
		a.mu.Unlock()
	}
	if err == io.EOF {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != rel.digest {
		err = errors.New("받은 파일이 손상되었습니다. 다시 시도해 주세요")
	}
	if err != nil {
		os.Remove(exe + ".new")
	}
	return err
}

// swapExe: 실행 중인 파일의 이름을 바꿔 두고 새 파일을 그 자리에 놓는다.
func swapExe() (exe string, undo func(), err error) {
	if exe, err = os.Executable(); err != nil {
		return
	}
	os.Remove(exe + ".old")
	if err = os.Rename(exe, exe+".old"); err != nil {
		return
	}
	undo = func() { os.Remove(exe); os.Rename(exe+".old", exe) }
	if err = os.Rename(exe+".new", exe); err != nil {
		undo()
	}
	return
}
