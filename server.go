package main

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed ui
var uiFS embed.FS

const version = "0.7.2"

type archView struct {
	ID      string           `json:"id"`
	Title   string           `json:"title"`
	Mode    string           `json:"mode"`
	Created string           `json:"created"`
	Note    string           `json:"note"`
	Root    string           `json:"root"`
	Files   int              `json:"files"`
	Raw     int64            `json:"raw"`
	Size    int64            `json:"size"`
	Done    bool             `json:"done"`
	Deleted int              `json:"deleted"`
	Copies  int              `json:"copies"`
	Have    int              `json:"have"`
	Disks   []string         `json:"disks"`
	Skipped int              `json:"skipped"`
	Match   []string         `json:"match,omitempty"`
	Rel     string           `json:"rel"`
	Thumb   int              `json:"thumb"`
	Folder  bool             `json:"folder"`
	Set     string           `json:"set"`
	Per     map[string]int64 `json:"per"`   // 디스크마다 담긴 용량
	Order   []string         `json:"order"` // 담은 디스크 순서
}

func (a *App) view(ar *Archive) archView { // a.mu 필요
	if ar.cache != nil {
		return *ar.cache
	}
	v := archView{ID: ar.ID, Title: ar.Title, Mode: ar.Mode, Created: ar.Created.Format("2006-01-02 15:04"), Note: ar.Note, Root: ar.Root, Done: ar.done(), Copies: ar.Copies, Have: 99, Disks: []string{}, Skipped: len(ar.Skipped), Rel: ar.Rel, Thumb: ar.Thumb, Per: map[string]int64{}, Order: []string{}}
	if ar.Opt != nil {
		v.Set, v.Folder = ar.Opt.summary(), ar.Opt.Form == "f"
	}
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
				v.Order = append(v.Order, l)
			}
			v.Per[l] += b.Size
		}
		for _, e := range b.Files {
			if e.Deleted {
				v.Deleted++
			}
		}
	}
	if ar.Mode == modeIn {
		v.Disks = []string{"이 PC"}
	}
	sort.Strings(v.Disks)
	ar.cache = &v
	return v
}

type req struct {
	ID, Root, Rel, Mode, Drive, Path, Action, Token, Prefix, Target, Note, Q string
	What, Fmt, Dup, Fin                                                      string
	Picks                                                                    []string
	From, To, N                                                              int
	Items                                                                    []struct {
		Root, Rel, Mode string
		Opt             *Options
	}
	Opt      *Options
	Drop     bool
	Settings Settings
	Prefs    map[string]bool
	Fmts     []string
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
				if name != "browse" && name != "estimate" {
					a.logf("요청 %s 실패: %v", name, err)
				}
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
		b, _ := uiFS.ReadFile("ui/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	mux.HandleFunc("GET /a/{f}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=86400")
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Content-Type", "font/woff2")
		}
		http.ServeFileFS(w, r, uiFS, "ui/a/"+r.PathValue("f"))
	})
	// 그림과 내려받기는 주소에 확인값을 붙인다
	get := func(pat string, f http.HandlerFunc) {
		mux.HandleFunc("GET "+pat, func(w http.ResponseWriter, r *http.Request) {
			if !okTok(r.URL.Query().Get("t")) {
				http.Error(w, "forbidden", 403)
				return
			}
			f(w, r)
		})
	}
	get("/thumb/{id}/{n}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 0 || n > 9 || !safeName(id) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, a.thumbPath(id, n))
	})
	get("/pthumb", func(w http.ResponseWriter, r *http.Request) {
		rel := r.URL.Query().Get("rel")
		if !safeRel(rel) {
			http.NotFound(w, r)
			return
		}
		root := r.URL.Query().Get("root")
		if root == "" { // 이력처럼 위치를 모르면 있는 곳을 찾는다
			a.mu.Lock()
			for _, l := range a.locs() {
				if root == "" && exists(filepath.Join(l.Root, filepath.FromSlash(rel))) {
					root = l.Root
				}
			}
			a.mu.Unlock()
		}
		root, err := a.where(root, rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		p := a.projThumb(root, rel)
		if st, err := os.Stat(p); p == "" || err != nil || st.Size() == 0 {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, p)
	})
	get("/history.csv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="SID-Backup-history.csv"`)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.histCSV(w)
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
			"archives": ar, "scanning": a.scanning, "scanErr": a.scanErr, "scan": a.scan, "scanN": a.scanN, "codec": a.codecView(), "ratio": a.ratios(), "ffmpeg": a.ffmpeg != "", "version": version,
			"upd": a.upd, "hist": len(a.hist), "cfg": map[string]any{"auto": a.cfg.AutoUpdate, "notify": !a.cfg.NoNotify, "pause": !a.cfg.NoPause, "boot": a.cfg.Boot, "preset": a.cfg.Preset, "pcdir": a.cfg.PCDir, "fmts": defaultFmts(&a.cfg)}}, nil
	})
	api("root", func(q *req) (any, error) {
		a.mu.Lock()
		p, err := a.checkLoc(q.Path, a.cfg.Root)
		if err != nil {
			a.mu.Unlock()
			return nil, err
		}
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
	api("addloc", func(q *req) (any, error) {
		a.mu.Lock()
		p, err := a.checkLoc(q.Path, "")
		if err == nil {
			a.cfg.Extra = append(a.cfg.Extra, p)
			err = a.saveCfg()
		}
		a.mu.Unlock()
		if err != nil {
			return nil, err
		}
		a.startScan()
		return map[string]string{"path": p}, nil
	})
	// 목록에서만 뺀다. 폴더와 압축한 기록은 그대로 둔다.
	api("droploc", func(q *req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		keep := []string{}
		for _, p := range a.cfg.Extra {
			if p != q.Path {
				keep = append(keep, p)
			}
		}
		a.cfg.Extra = keep
		delete(a.more, q.Path)
		a.scanN++
		return nil, a.saveCfg()
	})
	// 화면 프로그램이 남기는 기록
	api("log", func(q *req) (any, error) {
		if len(q.Note) > 4000 {
			q.Note = q.Note[:4000]
		}
		a.logf("[화면] %s", q.Note)
		return nil, nil
	})
	api("quit", func(*req) (any, error) {
		if a.quit != nil {
			a.logf("화면에서 끝내기")
			a.quit()
		}
		return nil, nil
	})
	api("openlogs", func(*req) (any, error) { openPath(logDir(a.dir)); return nil, nil })
	// 오류 보고 파일: 로그와 설정을 묶어 바탕 화면에 저장한다
	api("report", func(*req) (any, error) {
		p, err := a.writeReport()
		return map[string]string{"path": p}, err
	})
	// 아직 새 화면에 없는 기능(이력, 라벨, 상세 설정, 외장 복원)은 브라우저로 연다
	api("web", func(q *req) (any, error) {
		openPath("http://" + host + "/#" + a.token)
		return nil, nil
	})
	api("plan", func(q *req) (any, error) {
		var l []planItem
		for _, it := range q.Items {
			p := planItem{Root: it.Root, Rel: it.Rel}
			if it.Opt != nil {
				p.Pick = it.Opt.Pick
			}
			l = append(l, p)
		}
		return a.plan(l)
	})
	api("groups", func(q *req) (any, error) {
		r, err := a.where(q.Root, q.Rel)
		if err != nil {
			return nil, err
		}
		return a.groupsOf(r, q.Rel)
	})
	api("fmts", func(q *req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		keep := []string{}
		for _, f := range q.Fmts {
			if f == "seq" || f == "one" {
				keep = append(keep, f)
			}
		}
		a.cfg.Fmts = keep
		return nil, a.saveCfg()
	})
	api("codecget", func(*req) (any, error) { return nil, a.getCodec() })
	api("codecdel", func(*req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, j := range a.jobs {
			if j.active() {
				return nil, errors.New("진행 중인 작업이 끝난 뒤에 지워 주세요")
			}
		}
		if err := os.Remove(a.codecPath()); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		a.ffx = a.findExt()
		a.logf("확장 코덱을 지웠습니다")
		return nil, nil
	})
	api("codecask", func(q *req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if q.Q != "ask" && q.Q != "auto" && q.Q != "never" {
			return nil, errors.New("잘못된 요청입니다")
		}
		a.cfg.CodecAsk = q.Q
		return nil, a.saveCfg()
	})
	api("dirs", func(*req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return map[string]any{"n": a.scanN, "locs": a.dirList(time.Now())}, nil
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
		for i := range q.Items {
			it := &q.Items[i]
			r, err := a.where(it.Root, it.Rel)
			if err != nil {
				return nil, err
			}
			it.Root = r
			if it.Opt != nil {
				it.Mode = "all"
			}
			if id == "" && it.Mode != "mkv" && (it.Opt == nil || it.Opt.Place != "c") {
				var err error
				if id, err = a.register(q.Drive); err != nil {
					return nil, err
				}
			}
		}
		var errs []string
		ready := []string{} // 이미 줄여 두어 원본만 지우면 되는 것
		for _, it := range q.Items {
			if it.Opt != nil && it.Opt.Place == "c" {
				x, err := a.shrinkAll(it.Root, it.Rel, it.Opt)
				if err != nil {
					errs = append(errs, err.Error())
				}
				ready = append(ready, x...)
				continue
			}
			if _, err := a.createBackup(it.Root, it.Rel, it.Mode, id, it.Opt); err != nil {
				errs = append(errs, err.Error())
			}
		}
		if len(errs) > 0 {
			return nil, errors.New(strings.Join(errs, "\n"))
		}
		return map[string]any{"ready": ready}, nil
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
			if ar.Mode == modeIn {
				a.addJob(&Job{Type: "shrink", Arch: ar.ID, Title: ar.Title, End: "a"})
				return nil
			}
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
			for _, p := range q.Picks {
				if p != "" && !safeRel(p) {
					return errors.New("잘못된 요청입니다")
				}
			}
			a.addJob(&Job{Type: "restore", Arch: ar.ID, Title: ar.Title, prefix: q.Prefix, target: q.Target, what: q.What, picks: q.Picks, from: q.From, to: q.To, keepMKV: q.Fmt == "m", skipDup: q.Dup == "s", Fin: q.Fin, drop: q.Drop})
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
	api("kinds", func(q *req) (any, error) { // 복원 화면: 종류별 용량과 필요한 디스크
		a.mu.Lock()
		defer a.mu.Unlock()
		ar := a.archives[q.ID]
		if ar == nil {
			return nil, errors.New("보관 기록이 없습니다")
		}
		type sum struct {
			Files int      `json:"files"`
			Bytes int64    `json:"bytes"`
			Disks []string `json:"disks"`
		}
		out := map[string]*sum{"a": {}, "s": {}, "w": {}}
		for _, b := range ar.Bundles {
			for _, e := range b.Files {
				for _, k := range []string{"a", "s", "w"} {
					if (&Job{what: k}).wants(e) {
						x := out[k]
						x.Files++
						x.Bytes += e.Size
						for _, d := range b.Disks[:min(1, len(b.Disks))] {
							if l := a.cfg.Disks[d]; l != nil && !contains(x.Disks, l.Label) {
								x.Disks = append(x.Disks, l.Label)
							}
						}
					}
				}
			}
		}
		return out, nil
	})
	api("scenes", func(q *req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		ar := a.archives[q.ID]
		if ar == nil {
			return nil, errors.New("압축한 기록이 없습니다")
		}
		l := sceneList(ar)
		for _, v := range l {
			if p := a.sceneThumb(ar.ID, v.Key); exists(p) {
				v.Thumb = p
			}
		}
		return l, nil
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
	api("estimate", func(q *req) (any, error) {
		r, err := a.where(q.Root, q.Rel)
		if err != nil {
			return nil, err
		}
		return a.estimate(r, q.Rel)
	})
	api("preset", func(q *req) (any, error) {
		if q.Opt == nil || !q.Opt.valid() {
			return nil, errors.New("잘못된 설정입니다")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cfg.Preset = q.Opt
		return nil, a.saveCfg()
	})
	api("thumb", func(q *req) (any, error) {
		if q.N < 0 || q.N > 9 {
			return nil, errors.New("잘못된 요청입니다")
		}
		q.Action = "any"
		return withArch(q, func(ar *Archive) error { ar.Thumb = q.N; return a.saveArchive(ar) })
	})
	api("history", func(*req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		out := []*Hist{}
		for i := len(a.hist) - 1; i >= 0 && len(out) < 300; i-- {
			out = append(out, a.hist[i])
		}
		return out, nil
	})
	api("browse", func(q *req) (any, error) { return browse(q.Path, q.Action == "near") })
	api("mkdir", func(q *req) (any, error) {
		p, err := makeDir(q.Path, q.Note)
		return map[string]string{"path": p}, err
	})
	api("prefs", func(q *req) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		for k, v := range q.Prefs {
			switch k {
			case "auto":
				a.cfg.AutoUpdate = v
			case "notify":
				a.cfg.NoNotify = !v
			case "pause":
				a.cfg.NoPause = !v
			case "boot":
				if err := setBoot(v); err != nil {
					return nil, fmt.Errorf("설정하지 못했습니다: %w", err)
				}
				a.cfg.Boot = v
			}
		}
		return nil, a.saveCfg()
	})
	api("update", func(q *req) (any, error) {
		switch q.Action {
		case "check":
			go a.checkUpdate()
		case "install":
			go a.installUpdate()
		case "stop":
			a.mu.Lock()
			a.upd.stop = true
			if a.upd.State == "new" || a.upd.State == "fail" {
				a.upd.State = "latest"
			}
			a.mu.Unlock()
		}
		return nil, nil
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
	api("openroot", func(*req) (any, error) {
		a.mu.Lock()
		p := a.cfg.Root
		a.mu.Unlock()
		openPath(p)
		return nil, nil
	})
	api("open", func(q *req) (any, error) {
		ar := a.arch(q.ID)
		if ar == nil {
			return nil, errors.New("보관 기록이 없습니다")
		}
		return nil, openArchive(ar, q.Mode == "work")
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

func openArchive(ar *Archive, work bool) error {
	dir := filepath.Join(ar.Root, filepath.FromSlash(ar.Rel))
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("폴더가 없습니다: %s", dir)
	}
	if work {
		files, _, err := listFiles(ar.Root, ar.Rel)
		if err != nil {
			return err
		}
		var best *Entry
		for _, f := range files {
			x := strings.ToLower(filepath.Ext(f.Rel))
			if f.Kind == "work" && (x == ".max" || x == ".aep") && (best == nil || f.MTime > best.MTime) {
				best = f
			}
		}
		if best == nil {
			return errors.New("max 또는 AE 파일이 없습니다")
		}
		openPath(srcPath(ar, best))
		return nil
	}
	openPath(dir)
	return nil
}

// openResult: 복원이 끝난 뒤 고른 동작
func (a *App) openResult(j *Job) {
	ar := a.arch(j.Arch)
	switch {
	case ar == nil:
	case j.target != "":
		openPath(j.target)
	case j.Fin == "o" && openArchive(ar, true) == nil:
	default:
		openArchive(ar, false)
	}
}
