package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Settings: nil 은 "위 폴더 설정을 따름".
type Settings struct {
	Pinned   *bool    `json:"pinned,omitempty"`
	Days     *int     `json:"days,omitempty"`
	Compress *string  `json:"compress,omitempty"` // none, fast, max
	Copies   *int     `json:"copies,omitempty"`   // 0: 자동
	BundleGB *float64 `json:"bundleGB,omitempty"`
}

type Effective struct {
	Pinned   bool    `json:"pinned"`
	Days     int     `json:"days"`
	Compress string  `json:"compress"`
	Copies   int     `json:"copies"`
	BundleGB float64 `json:"bundleGB"`
}

type Disk struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Seen  string `json:"seen"`
}

type Config struct {
	Root    string              `json:"root"`
	Extra   []string            `json:"extra,omitempty"` // 직접 추가한 폴더
	Folders map[string]Settings `json:"folders"`
	Disks   map[string]*Disk    `json:"disks"`
	// PC 안에서 줄인 묶음을 두는 곳. 디스크 하나처럼 다룬다.
	PCDisk string `json:"pcDisk,omitempty"`
	PCDir  string `json:"pcDir,omitempty"`

	AutoUpdate bool     `json:"autoUpdate,omitempty"`
	NoNotify   bool     `json:"noNotify,omitempty"`
	NoPause    bool     `json:"noPause,omitempty"` // 렌더할 때 멈추지 않기
	Boot       bool     `json:"boot,omitempty"`
	Preset     *Options `json:"preset,omitempty"` // 저장해 둔 상세 설정
}

type Entry struct {
	Rel     string `json:"rel"` // 작업 폴더 기준, '/' 구분
	Size    int64  `json:"size"`
	MTime   int64  `json:"mtime"`
	Kind    string `json:"kind"`
	SHA     string `json:"sha,omitempty"`    // 원본 파일 전체 해시
	Method  string `json:"method,omitempty"` // store, mkv, mkva, ffv1, jxl
	Member  string `json:"member,omitempty"` // ZIP 안 이름
	Frame   int    `json:"frame,omitempty"`
	PixSHA  string `json:"pix,omitempty"` // 픽셀 해시
	Meta    int    `json:"meta,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

type Bundle struct {
	Name  string    `json:"name"`
	Done  bool      `json:"done"`
	Size  int64     `json:"size"`
	Raw   int64     `json:"raw"`
	SHA   string    `json:"sha,omitempty"`
	Disks []string  `json:"disks,omitempty"`
	Files []*Entry  `json:"files"`
	Metas []PngMeta `json:"metas,omitempty"`

	// 폴더 그대로 저장한 묶음
	Folder bool   `json:"folder,omitempty"`
	Parts  []Part `json:"parts,omitempty"`
}

type Part struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	SHA  string `json:"sha"`
}

type Archive struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Root    string    `json:"root"`
	Rel     string    `json:"rel"`
	Mode    string    `json:"mode"` // render, cache, all, mkv(PC에서 줄이기)
	Created time.Time `json:"created"`
	Copies  int       `json:"copies"`
	Note    string    `json:"note"`
	Skipped []string  `json:"skipped,omitempty"`
	Bundles []*Bundle `json:"bundles"`
	Opt     *Options  `json:"opt,omitempty"`
	Dir     string    `json:"dir,omitempty"` // 디스크 안 폴더 이름. 예전 기록은 ID
	Thumb   int       `json:"thumb,omitempty"`

	cache *archView
}

func (a *Archive) dir() string {
	if a.Dir != "" {
		return a.Dir
	}
	return a.ID
}

func (a *Archive) done() bool {
	for _, b := range a.Bundles {
		if !b.Done {
			return false
		}
	}
	return true
}

type App struct {
	mu       sync.Mutex
	dir      string // 설정 저장 위치
	cfg      Config
	archives map[string]*Archive
	jobs     []*Job
	queue    chan *Job
	scan     *ScanResult
	scanning bool
	scanMore bool
	scanErr  string
	scanN    int                    // 검사할 때마다 늘어난다
	more     map[string]*ScanResult // 직접 추가한 폴더
	ffmpeg   string
	lastPoll time.Time
	token    string
	est      map[string]*Estimate
	hist     []*Hist
	upd      Update
	restart  func() error
}

func newID() string {
	var b [4]byte
	rand.Read(b[:])
	return time.Now().Format("060102-150405") + "-" + hex.EncodeToString(b[:])
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func newApp(dir string) (*App, error) {
	a := &App{dir: dir, archives: map[string]*Archive{}, queue: make(chan *Job, 1000), lastPoll: time.Now(), est: map[string]*Estimate{}, more: map[string]*ScanResult{}}
	a.ffmpeg = findFFmpeg()
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err == nil {
		// 설정이 깨졌을 때 빈 설정으로 덮어쓰지 않도록 멈춘다
		if err := json.Unmarshal(b, &a.cfg); err != nil {
			return nil, fmt.Errorf("설정 파일을 읽을 수 없습니다: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if a.cfg.Root == "" {
		if h, err := os.UserHomeDir(); err == nil {
			a.cfg.Root = filepath.Join(h, "Desktop", "work")
		}
	}
	if a.cfg.Folders == nil {
		a.cfg.Folders = map[string]Settings{}
	}
	if a.cfg.Disks == nil {
		a.cfg.Disks = map[string]*Disk{}
	}
	fs, _ := filepath.Glob(filepath.Join(dir, "catalog", "*.json"))
	for _, f := range fs {
		ar, err := loadArchive(f)
		if err != nil {
			a.logf("목록 파일을 읽지 못함 %s: %v", f, err)
			continue
		}
		a.archives[ar.ID] = ar
	}
	a.loadHist()
	go a.worker()
	return a, nil
}

func loadArchive(path string) (*Archive, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	ar := &Archive{}
	if err := json.Unmarshal(b, ar); err != nil {
		return nil, err
	}
	// 외장 디스크에서 온 목록일 수 있으므로 경로를 모두 검사한다
	if !safeName(ar.ID) || !filepath.IsAbs(ar.Root) || !(ar.Rel == "" || safeRel(ar.Rel)) || !(ar.Dir == "" || safeName(ar.Dir)) {
		return nil, errors.New("잘못된 목록 파일")
	}
	for _, bd := range ar.Bundles {
		if bd == nil || !safeName(bd.Name) {
			return nil, errors.New("잘못된 목록 파일")
		}
		for _, e := range bd.Files {
			if e != nil && bd.Folder && !safeRel(e.Member) {
				return nil, errors.New("잘못된 목록 파일")
			}
			if e == nil || !safeRel(e.Rel) || e.Meta < 0 || (e.Method != "" && e.Method != "store" && e.Meta >= len(bd.Metas)) {
				return nil, errors.New("잘못된 목록 파일")
			}
		}
		for _, p := range bd.Parts {
			if !safeRel(p.Name) {
				return nil, errors.New("잘못된 목록 파일")
			}
		}
		for i := range bd.Metas {
			m := &bd.Metas[i]
			if m.W < 1 || m.H < 1 || m.W > 65535 || m.H > 65535 || m.pixFmt() == "" || int64(m.W)*int64(m.H)*int64(m.bpp()) > maxRaw {
				return nil, errors.New("잘못된 목록 파일")
			}
		}
	}
	return ar, nil
}

func safeName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\:`)
}
func safeRel(s string) bool {
	return s != "" && filepath.IsLocal(filepath.FromSlash(s)) && !strings.ContainsAny(s, `\:`)
}

// 아래 save* 는 a.mu 를 잡은 상태에서 부른다.
func (a *App) saveCfg() error { return writeJSON(filepath.Join(a.dir, "config.json"), &a.cfg) }
func (a *App) saveArchive(ar *Archive) error {
	ar.cache = nil
	if ar.Mode == modeIn && exists(filepath.Dir(infoPath(ar))) {
		if err := writeJSON(infoPath(ar), ar); err != nil {
			return err
		}
	}
	return writeJSON(filepath.Join(a.dir, "catalog", ar.ID+".json"), ar)
}

func (a *App) logf(f string, v ...any) {
	os.MkdirAll(a.dir, 0o755)
	w, err := os.OpenFile(filepath.Join(a.dir, "log.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer w.Close()
	fmt.Fprintf(w, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(f, v...))
}

// effective: 전체 기본값 → 거래처 → 프로젝트 → 폴더 순으로 덮어쓴다.
func (c *Config) effective(rel string) Effective {
	e := Effective{Days: 60, Compress: "fast", BundleGB: 10}
	apply := func(k string) {
		s, ok := c.Folders[k]
		if !ok {
			return
		}
		if s.Pinned != nil {
			e.Pinned = *s.Pinned
		}
		if s.Days != nil {
			e.Days = *s.Days
		}
		if s.Compress != nil {
			e.Compress = *s.Compress
		}
		if s.Copies != nil {
			e.Copies = *s.Copies
		}
		if s.BundleGB != nil {
			e.BundleGB = *s.BundleGB
		}
	}
	apply("")
	if rel != "" {
		parts := strings.Split(rel, "/")
		for i := range parts {
			apply(strings.Join(parts[:i+1], "/"))
		}
	}
	return e
}

func relDir(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}
