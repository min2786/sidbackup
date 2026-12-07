package main

import (
	"bytes"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

//go:embed ui/index.html
var indexHTML []byte

const version = "0.1.2"

// makeThumb: 디스크 없이도 알아볼 수 있게 대표 이미지 한 장을 남긴다.
func (a *App) makeThumb(ar *Archive) {
	var pick *Entry
	for _, want := range []string{"render", "image"} {
		var l []*Entry
		for _, b := range ar.Bundles {
			for _, e := range b.Files {
				x := strings.ToLower(filepath.Ext(e.Rel))
				if e.Kind == want && (x == ".png" || x == ".jpg" || x == ".jpeg") && e.Size < 200<<20 {
					l = append(l, e)
				}
			}
		}
		if len(l) > 0 {
			pick = l[len(l)/2]
			break
		}
	}
	if pick == nil {
		return
	}
	f, err := os.Open(srcPath(ar, pick))
	if err != nil {
		return
	}
	defer f.Close()
	if c, _, err := image.DecodeConfig(f); err != nil || c.Width*c.Height > 100e6 {
		return
	}
	f.Seek(0, 0)
	img, _, err := image.Decode(f)
	if err != nil {
		return
	}
	b := img.Bounds()
	w := 320
	h := max(1, b.Dy()*w/b.Dx())
	if h > 320 {
		h = 320
		w = max(1, b.Dx()*h/b.Dy())
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, al := img.At(b.Min.X+x*b.Dx()/w, b.Min.Y+y*b.Dy()/h).RGBA()
			n := 0xffff - al // 투명한 곳은 흰색
			out.Set(x, y, color.RGBA64{uint16(r + n), uint16(g + n), uint16(bl + n), 0xffff})
		}
	}
	var buf bytes.Buffer
	if jpeg.Encode(&buf, out, &jpeg.Options{Quality: 82}) == nil {
		d := filepath.Join(a.dir, "catalog", "thumbs")
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, ar.ID+".jpg"), buf.Bytes(), 0o644)
	}
}

type archView struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Mode    string   `json:"mode"`
	Created string   `json:"created"`
	Note    string   `json:"note"`
	Root    string   `json:"root"`
	Files   int      `json:"files"`
	Raw     int64    `json:"raw"`
	Size    int64    `json:"size"`
	Done    bool     `json:"done"`
	Deleted int      `json:"deleted"`
	Copies  int      `json:"copies"`
	Have    int      `json:"have"`
	Disks   []string `json:"disks"`
	Skipped int      `json:"skipped"`
	Match   []string `json:"match,omitempty"`
}

func (a *App) view(ar *Archive) archView { // a.mu 필요
	v := archView{ID: ar.ID, Title: ar.Title, Mode: ar.Mode, Created: ar.Created.Format("2006-01-02 15:04"), Note: ar.Note, Root: ar.Root, Done: ar.done(), Copies: ar.Copies, Have: 99, Disks: []string{}, Skipped: len(ar.Skipped)}
	for _, b := range ar.Bundles {
		v.Files += len(b.Files)
		v.Raw += b.Raw
		v.Size += b.Size
		v.Have = min(v.Have, len(b.Disks))
		for _, d := range b.Disks {
			l := "모르는 디스크"
			if k := a.cfg.Disks[d]; k != nil {
				l = k.Label
			}
			if !contains(v.Disks, l) {
				v.Disks = append(v.Disks, l)
			}
		}
		for _, e := range b.Files {
			if e.Deleted {
				v.Deleted++
			}
		}
	}
	sort.Strings(v.Disks)
	return v
}

type req struct {
	ID, Rel, Mode, Drive, Path, Action, Token, Prefix, Target, Note, Q string
	Items                                                              []struct{ Rel, Mode string }
	Settings                                                           Settings
}

func (a *App) handler(host string) http.Handler {
	mux := http.NewServeMux()
	okTok := func(t string) bool { return subtle.ConstantTimeCompare([]byte(t), []byte(a.token)) == 1 }
	api := func(name string, f func(r *req) (any, error)) {
		mux.HandleFunc("POST /api/"+name, func(w http.ResponseWriter, r *http.Request) {
			if !okTok(r.Header.Get("X-Sid-Token")) {
				http.Error(w, "forbidden", 403)
				return
			}
			var q req
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q); err != nil {
				http.Error(w, "bad request", 400)
				return
			}
			v, err := f(&q)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if err != nil {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			if v == nil {
				v = map[string]bool{"ok": true}
			}
			a.mu.Lock()
			b, _ := json.Marshal(v)
			a.mu.Unlock()
			w.Write(b)
		})
	}

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Write(indexHTML)
	})
	mux.HandleFunc("GET /thumb/{id}", func(w http.ResponseWriter, r *http.Request) {
		if id := r.PathValue("id"); okTok(r.URL.Query().Get("t")) && safeName(id) {
			http.ServeFile(w, r, filepath.Join(a.dir, "catalog", "thumbs", id+".jpg"))
			return
		}
		http.NotFound(w, r)
	})
	// 다시 실행했을 때 이미 켜진 프로그램인지 확인하는 용도
	api("ping", func(*req) (any, error) { return nil, nil })

	api("state", func(*req) (any, error) {
		ms := a.mounts()
		a.mu.Lock()
		defer a.mu.Unlock()
		a.lastPoll = time.Now()
		ar := []archView{}
		for _, x := range a.archives {
			ar = append(ar, a.view(x))
		}
		sort.Slice(ar, func(i, j int) bool { return ar[i].ID > ar[j].ID })
		free, total := spaceOf(a.cfg.Root)
		disks := []*Disk{}
		for _, d := range a.cfg.Disks {
			c := *d
			disks = append(disks, &c)
		}
		sort.Slice(disks, func(i, j int) bool { return disks[i].Label < disks[j].Label })
		if ms == nil {
			ms = []Mount{}
		}
		return map[string]any{"root": a.cfg.Root, "free": free, "total": total, "mounts": ms, "disks": disks, "jobs": append([]*Job{}, a.jobs...),
			"archives": ar, "scanning": a.scanning, "scanErr": a.scanErr, "scan": a.scan, "ffmpeg": a.ffmpeg != "", "version": version}, nil
	})
	api("root", func(q *req) (any, error) {
		p := filepath.Clean(strings.Trim(strings.TrimSpace(q.Path), `"`))
		st, err := os.Stat(p)
		if err != nil || !st.IsDir() || !filepath.IsAbs(p) {
			return nil, errors.New("폴더를 찾을 수 없습니다")
		}
		if filepath.Dir(p) == p {
			return nil, errors.New("드라이브 전체는 작업 폴더로 쓸 수 없습니다. 그 안의 폴더를 정해 주세요")
		}
		a.mu.Lock()
		if a.cfg.Root != p {
			a.cfg.Root, a.scan = p, nil
			if len(a.cfg.Folders) > 0 { // 폴더 설정은 작업 폴더 기준이므로 전체 기본값만 남긴다
				d, ok := a.cfg.Folders[""]
				a.cfg.Folders = map[string]Settings{}
				if ok {
					a.cfg.Folders[""] = d
				}
			}
		}
		err = a.saveCfg()
		a.mu.Unlock()
		a.startScan()
		return nil, err
	})
	api("scan", func(*req) (any, error) { a.startScan(); return nil, nil })
	api("tree", func(q *req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		type node struct {
			Rel   string    `json:"rel"`
			Name  string    `json:"name"`
			Bytes int64     `json:"bytes"`
			Files int       `json:"files"`
			Kids  bool      `json:"kids"`
			Own   bool      `json:"own"`
			Eff   Effective `json:"eff"`
		}
		out := []node{}
		if a.scan != nil {
			for d, s := range a.scan.dirs {
				if d != "" && relDir(d) == q.Rel {
					n := node{Rel: d, Name: d[strings.LastIndexByte(d, '/')+1:], Bytes: s.bytes, Files: s.files, Eff: a.cfg.effective(d)}
					_, n.Own = a.cfg.Folders[d]
					for k := range a.scan.dirs {
						if k != "" && relDir(k) == d {
							n.Kids = true
							break
						}
					}
					out = append(out, n)
				}
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
		return map[string]any{"nodes": out, "own": a.cfg.Folders[q.Rel], "eff": a.cfg.effective(q.Rel), "parent": a.cfg.effective(relDir(q.Rel))}, nil
	})
	api("settings", func(q *req) (any, error) {
		s := q.Settings
		if q.Rel != "" && !safeRel(q.Rel) || s.Compress != nil && *s.Compress != "none" && *s.Compress != "fast" && *s.Compress != "max" ||
			s.Copies != nil && (*s.Copies < 0 || *s.Copies > 2) || s.Days != nil && (*s.Days < 1 || *s.Days > 3650) || s.BundleGB != nil && (*s.BundleGB < 0.1 || *s.BundleGB > 500) {
			return nil, errors.New("설정 값이 올바르지 않습니다")
		}
		a.mu.Lock()
		if s == (Settings{}) {
			delete(a.cfg.Folders, q.Rel)
		} else {
			a.cfg.Folders[q.Rel] = s
		}
		err := a.saveCfg()
		a.mu.Unlock()
		a.startScan()
		return nil, err
	})
	api("register", func(q *req) (any, error) { _, err := a.register(q.Drive); return nil, err })
	api("backup", func(q *req) (any, error) {
		if len(q.Items) == 0 {
			return nil, errors.New("백업할 항목을 골라 주세요")
		}
		id := ""
		for _, it := range q.Items {
			if it.Mode != "mkv" {
				var err error
				if id, err = a.register(q.Drive); err != nil {
					return nil, err
				}
				break
			}
		}
		var errs []string
		for _, it := range q.Items {
			if _, err := a.createBackup(it.Rel, it.Mode, id); err != nil {
				errs = append(errs, err.Error())
			}
		}
		if len(errs) > 0 {
			return nil, errors.New(strings.Join(errs, "\n"))
		}
		return nil, nil
	})
	withArch := func(q *req, f func(*Archive) error) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		ar := a.archives[q.ID]
		if ar == nil {
			return nil, errors.New("보관 기록이 없습니다")
		}
		for _, j := range a.jobs {
			if j.Arch == q.ID && j.active() && q.Action != "any" {
				return nil, errors.New("이 보관의 작업이 이미 진행 중입니다")
			}
		}
		return nil, f(ar)
	}
	api("continue", func(q *req) (any, error) {
		return withArch(q, func(ar *Archive) error {
			j := &Job{Type: "backup", Arch: ar.ID, Title: ar.Title}
			for _, b := range ar.Bundles {
				j.Total += b.Raw * 2
				if len(b.Disks) > 0 {
					j.disk = b.Disks[0]
				}
			}
			a.addJob(j)
			return nil
		})
	})
	api("restore", func(q *req) (any, error) {
		if q.Prefix != "" && !safeRel(q.Prefix) {
			return nil, errors.New("잘못된 요청입니다")
		}
		if q.Target != "" {
			q.Target = filepath.Clean(strings.Trim(q.Target, `"`))
			if !filepath.IsAbs(q.Target) {
				return nil, errors.New("복원할 폴더를 전체 경로로 적어 주세요")
			}
		}
		return withArch(q, func(ar *Archive) error {
			a.addJob(&Job{Type: "restore", Arch: ar.ID, Title: ar.Title, prefix: q.Prefix, target: q.Target})
			return nil
		})
	})
	api("copy", func(q *req) (any, error) {
		id, err := a.register(q.Drive)
		if err != nil {
			return nil, err
		}
		return withArch(q, func(ar *Archive) error {
			if !ar.done() {
				return errors.New("먼저 백업을 끝내 주세요")
			}
			if len(ar.Bundles) > 0 {
				all := true
				for _, b := range ar.Bundles {
					all = all && contains(b.Disks, id)
				}
				if all {
					return errors.New("이미 이 디스크에 있습니다. 다른 디스크를 골라 주세요")
				}
			}
			a.addJob(&Job{Type: "copy", Arch: ar.ID, Title: ar.Title, disk: id})
			return nil
		})
	})
	api("note", func(q *req) (any, error) {
		q.Action = "any"
		return withArch(q, func(ar *Archive) error { ar.Note = q.Note; return a.saveArchive(ar) })
	})
	api("folders", func(q *req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		ar := a.archives[q.ID]
		if ar == nil {
			return nil, errors.New("보관 기록이 없습니다")
		}
		type fd struct {
			Rel   string `json:"rel"`
			Files int    `json:"files"`
			Bytes int64  `json:"bytes"`
		}
		m := map[string]*fd{}
		for _, b := range ar.Bundles {
			for _, e := range b.Files {
				d := relDir(e.Rel)
				if m[d] == nil {
					m[d] = &fd{Rel: d}
				}
				m[d].Files++
				m[d].Bytes += e.Size
			}
		}
		out := []*fd{}
		for _, x := range m {
			out = append(out, x)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
		return map[string]any{"folders": out, "skipped": ar.Skipped}, nil
	})
	api("deletable", func(q *req) (any, error) { return a.deletePlan(q.ID) })
	api("delete", func(q *req) (any, error) {
		n, b, err := a.deleteFiles(q.ID, q.Token)
		if n > 0 {
			a.startScan()
		}
		return map[string]any{"files": n, "bytes": b}, err
	})
	api("search", func(q *req) (any, error) {
		words := strings.Fields(strings.ToLower(q.Q))
		a.mu.Lock()
		defer a.mu.Unlock()
		out := []archView{}
		for _, ar := range a.archives {
			var match []string
			hit := func(s string) bool {
				s = strings.ToLower(s)
				for _, w := range words {
					if !strings.Contains(s, w) {
						return false
					}
				}
				return true
			}
			head := hit(ar.Title + " " + ar.Note + " " + ar.Created.Format("2006-01-02"))
			for _, b := range ar.Bundles {
				for _, e := range b.Files {
					if len(match) < 5 && hit(e.Rel) {
						match = append(match, e.Rel)
					}
				}
			}
			if head || len(match) > 0 {
				v := a.view(ar)
				if !head {
					v.Match = match
				}
				out = append(out, v)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
		return out, nil
	})
	api("job", func(q *req) (any, error) {
		id := ""
		if q.Action == "disk" {
			var err error
			if id, err = a.register(q.Drive); err != nil {
				return nil, err
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		for i, j := range a.jobs {
			if j.ID != q.ID {
				continue
			}
			switch q.Action {
			case "pause":
				j.Paused = true
			case "resume":
				j.Paused = false
			case "cancel":
				j.cancel()
				if j.State == "queued" {
					j.State, j.Msg = "canceled", "중지했습니다"
				}
			case "disk":
				j.disk = id
			case "clear":
				if !j.active() {
					a.jobs = append(a.jobs[:i:i], a.jobs[i+1:]...)
				}
			}
			return nil, nil
		}
		return nil, errors.New("작업을 찾을 수 없습니다")
	})
	api("import", func(q *req) (any, error) {
		for _, m := range a.mounts() {
			if m.Path != q.Drive || m.Disk == "" {
				continue
			}
			fs, _ := filepath.Glob(filepath.Join(m.Path, ".sidbackup", "catalog", "*.json"))
			n := 0
			for _, f := range fs {
				ar, err := loadArchive(f)
				if err != nil {
					continue
				}
				a.mu.Lock()
				if a.archives[ar.ID] == nil && a.saveArchive(ar) == nil {
					a.archives[ar.ID] = ar
					n++
				}
				a.mu.Unlock()
			}
			a.mu.Lock()
			err := a.saveCfg()
			a.mu.Unlock()
			return map[string]int{"added": n}, err
		}
		return nil, errors.New("SID 디스크가 아닙니다")
	})
	api("open", func(q *req) (any, error) {
		ar := a.arch(q.ID)
		if ar == nil {
			return nil, errors.New("보관 기록이 없습니다")
		}
		dir := filepath.Join(ar.Root, filepath.FromSlash(ar.Rel))
		if q.Mode == "work" {
			files, _, err := listFiles(ar.Root, ar.Rel)
			if err != nil {
				return nil, err
			}
			var best *Entry
			for _, f := range files {
				x := strings.ToLower(filepath.Ext(f.Rel))
				if f.Kind == "work" && (x == ".max" || x == ".aep") && (best == nil || f.MTime > best.MTime) {
					best = f
				}
			}
			if best == nil {
				return nil, errors.New("max 또는 AE 파일이 없습니다")
			}
			openPath(srcPath(ar, best))
			return nil, nil
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("폴더가 없습니다: %s", dir)
		}
		openPath(dir)
		return nil, nil
	})

	// 다른 웹사이트가 이 프로그램에 접근하지 못하게 주소를 확인한다
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if host != "" && r.Host != host {
			http.Error(w, "forbidden", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
