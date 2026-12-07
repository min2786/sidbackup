package main

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Pair struct {
	K string `json:"k"`
	V string `json:"v"`
}

// Hist: 작업 이력 한 건. history.jsonl 에 한 줄씩 덧붙인다.
type Hist struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"` // backup, restore, copy, delete
	Arch  string    `json:"arch"`
	Title string    `json:"title"`
	At    time.Time `json:"at"`
	State string    `json:"state"` // done, warn, error, canceled
	Sum   string    `json:"sum"`
	Rows  []Pair    `json:"rows"`
	Log   []Pair    `json:"log"`
	Bad   []string  `json:"bad"`
	Bytes int64     `json:"bytes,omitempty"` // PC에서 되찾은 용량. 다시 쓰게 되면 음수
}

func (a *App) loadHist() {
	f, err := os.Open(filepath.Join(a.dir, "history.jsonl"))
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		l, err := r.ReadBytes('\n')
		var h Hist
		if json.Unmarshal(l, &h) == nil && h.ID != "" {
			a.hist = append(a.hist, &h)
		}
		if err != nil {
			break
		}
	}
	if n := len(a.hist); n > 1000 {
		a.hist = a.hist[n-1000:]
	}
}

func (a *App) addHist(h *Hist) { // a.mu 필요
	h.ID = newID()
	if len(h.Bad) > 300 {
		h.Bad = append(h.Bad[:300:300], fmt.Sprintf("외 %d개", len(h.Bad)-300))
	}
	a.hist = append(a.hist, h)
	b, _ := json.Marshal(h)
	f, err := os.OpenFile(filepath.Join(a.dir, "history.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		a.logf("이력을 쓰지 못함: %v", err)
		return
	}
	defer f.Close()
	f.Write(append(b, '\n'))
}

func dur(d time.Duration) string {
	m := int(d.Minutes())
	switch {
	case m < 1:
		return fmt.Sprintf("%d초", int(d.Seconds()))
	case m < 60:
		return fmt.Sprintf("%d분", m)
	}
	return fmt.Sprintf("%d시간 %d분", m/60, m%60)
}

// jobHist: 끝난 작업을 이력으로 남긴다. a.mu 필요
func (a *App) jobHist(j *Job) {
	h := &Hist{Kind: j.Type, Arch: j.Arch, Title: j.Title, At: j.start, State: j.State, Log: j.log, Bad: append([]string{}, j.Report...)}
	if h.State == "done" && len(h.Bad) > 0 {
		h.State = "warn"
	}
	if j.Type == "restore" && h.State != "error" && j.target == "" {
		h.Bytes = -j.Done
	}
	end := time.Now()
	h.Rows = []Pair{{"걸린 시간", fmt.Sprintf("%s (%s ~ %s)", dur(end.Sub(j.start)), j.start.Format("15:04"), end.Format("15:04"))}}
	if ar := a.archives[j.Arch]; ar != nil {
		v := a.view(ar)
		if j.Type == "restore" {
			h.Sum = human(uint64(j.Done)) + "를 되돌렸습니다"
			where := "원래 위치"
			if j.target != "" {
				where = j.target
			}
			h.Rows = append(h.Rows, Pair{"파일", fmt.Sprintf("%d개, %s", j.files, human(uint64(j.Total)))}, Pair{"디스크", strings.Join(v.Disks, ", ")},
				Pair{"복원한 것", map[string]string{"": "전부 다", "a": "전부 다", "s": "시퀀스만", "w": "작업파일만", "p": "직접 고른 폴더"}[j.what]}, Pair{"복원한 곳", where})
		} else {
			h.Sum = fmt.Sprintf("%s를 %s로 저장했습니다", human(uint64(v.Raw)), human(uint64(v.Size)))
			if j.Type == "shrink" {
				h.Sum = fmt.Sprintf("%s를 %s로 줄였습니다", human(uint64(v.Raw)), human(uint64(v.Size)))
			}
			h.Rows = append(h.Rows, Pair{"파일", fmt.Sprintf("%d개, 묶음 %d개", v.Files, len(ar.Bundles))}, Pair{"저장한 곳", strings.Join(v.Disks, ", ")})
			if ar.Opt != nil {
				h.Rows = append(h.Rows, Pair{"설정", ar.Opt.summary()})
			}
		}
	}
	if j.Type == "restore" && h.Sum == "" {
		h.Sum = human(uint64(j.Done)) + "를 되돌렸습니다"
	}
	switch h.State {
	case "done":
		h.Rows = append(h.Rows, Pair{"확인 결과", "모든 파일이 원본과 같음"})
	case "warn":
		h.Rows = append(h.Rows, Pair{"확인 결과", fmt.Sprintf("%d개 확인 필요", len(h.Bad))})
	default:
		h.Sum = j.Msg
	}
	a.addHist(h)
}

func (a *App) histCSV(w io.Writer) { // a.mu 필요
	w.Write([]byte("\xEF\xBB\xBF"))
	c := csv.NewWriter(w)
	c.Write([]string{"날짜", "시각", "종류", "프로젝트", "결과", "내용", "자세히", "확인할 파일"})
	// 엑셀이 수식으로 읽지 않게 한다
	safe := func(s string) string {
		if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
			return "'" + s
		}
		return s
	}
	for i := len(a.hist) - 1; i >= 0; i-- {
		h := a.hist[i]
		var d []string
		for _, r := range h.Rows {
			d = append(d, r.K+": "+r.V)
		}
		c.Write([]string{h.At.Format("2006-01-02"), h.At.Format("15:04"), map[string]string{"backup": "백업", "shrink": "압축", "restore": "복원", "copy": "사본", "delete": "삭제"}[h.Kind], safe(h.Title),
			map[string]string{"done": "완료", "warn": "확인 필요", "error": "실패", "canceled": "중지됨"}[h.State], safe(h.Sum), strings.Join(d, " / "), safe(strings.Join(h.Bad, " / "))})
	}
	c.Flush()
}
