package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var extKind = map[string]string{}

func init() {
	for k, v := range map[string]string{
		"work":  "max aep aet psd psb ai prproj c4d blend ma mb stp step igs iges stl obj fbx 3ds 3dm skp dwg dxf sldprt sldasm x_t x_b catpart catproduct jt indd",
		"image": "png jpg jpeg tif tiff tga exr hdr bmp webp",
		"video": "mp4 mov avi mkv mxf wmv webm",
	} {
		for _, e := range strings.Fields(v) {
			extKind["."+e] = k
		}
	}
}

var (
	seqRe    = regexp.MustCompile(`^(.*?)(\d{3,})$`)
	cacheDir = regexp.MustCompile(`(?i)^(autoback|autobak|auto-save|adobe after effects auto-save|자동백업)$`)
	texDir   = regexp.MustCompile(`(?i)(^|[ _-])(maps?|textures?|tex|source|src|footage|assets?|hdri?|소스|텍스처|맵|자료|참고)($|[ _-])`)
)

const minSeq = 8

const pcFolder = "_SID압축"

// seqKey: 같은 시퀀스면 같은 key. "scene_0012.png" → "dir/scene_|4|.png"
func seqKey(rel string) (key string, num int, ok bool) {
	ext := filepath.Ext(rel)
	m := seqRe.FindStringSubmatch(strings.TrimSuffix(rel[strings.LastIndexByte(rel, '/')+1:], ext))
	if m == nil || len(m[2]) > 9 {
		return "", 0, false
	}
	fmt.Sscanf(m[2], "%d", &num)
	return relDir(rel) + "/" + m[1] + "|" + fmt.Sprint(len(m[2])) + "|" + strings.ToLower(ext), num, true
}

// listFiles 는 rel 아래의 일반 파일을 모두 찾아 종류를 매긴다. 링크와 정션은 따라가지 않는다.
func listFiles(root, rel string) (out []*Entry, warn []string, err error) {
	base := filepath.Join(root, filepath.FromSlash(rel))
	if st, e := os.Stat(base); e != nil || !st.IsDir() {
		return nil, nil, fmt.Errorf("폴더를 열 수 없습니다: %s", base)
	}
	// 폴더 자체가 바로가기(정션)면 실제 위치를 훑고, 이름은 원래 위치로 기록한다
	real := base
	if st, e := os.Lstat(base); e == nil && !st.IsDir() {
		if r, e := filepath.EvalSymlinks(base); e == nil {
			real = r
		} else if r, e := os.Readlink(base); e == nil {
			real = r
		}
	}
	if _, e := os.ReadDir(real); e != nil {
		return nil, nil, fmt.Errorf("폴더를 읽을 수 없습니다: %s", base)
	}
	err = filepath.WalkDir(real, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			warn = append(warn, p+": "+e.Error())
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() && d.Name() == pcFolder {
			return fs.SkipDir
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "_SID보관_") || isListName(name) || strings.HasSuffix(name, ".sidtmp") || strings.EqualFold(name, "Thumbs.db") || strings.EqualFold(name, "desktop.ini") {
			return nil
		}
		st, e := d.Info()
		if e != nil {
			warn = append(warn, p+": "+e.Error())
			return nil
		}
		r, e := filepath.Rel(real, p)
		r = filepath.Join(filepath.FromSlash(rel), r)
		if e != nil {
			return e
		}
		out = append(out, &Entry{Rel: filepath.ToSlash(r), Size: st.Size(), MTime: st.ModTime().UnixNano()})
		return nil
	})
	classify(out, rel)
	return
}

// classify: 사용자가 직접 고른 폴더 base 의 이름은 종류를 정할 때 보지 않는다.
func classify(files []*Entry, base string) {
	count := map[string]int{}
	for _, f := range files {
		f.Kind = extKind[strings.ToLower(filepath.Ext(f.Rel))]
		if f.Kind == "" {
			f.Kind = "other"
		}
		if f.Kind == "image" {
			if k, _, ok := seqKey(f.Rel); ok {
				count[k]++
			}
		}
	}
	for _, f := range files {
		tex, cache := false, strings.EqualFold(filepath.Ext(f.Rel), ".bak")
		if d := strings.TrimPrefix(relDir(f.Rel), base); d != "" {
			for _, p := range strings.Split(d, "/") {
				tex = tex || texDir.MatchString(p)
				cache = cache || cacheDir.MatchString(p)
			}
		}
		if cache {
			f.Kind = "cache"
		} else if f.Kind == "image" && tex {
			f.Kind = "texture"
		} else if f.Kind == "image" {
			// 렌더 시퀀스만 'render'. 단일 이미지는 텍스처일 수 있어 함부로 정리 대상으로 보지 않는다.
			if k, _, ok := seqKey(f.Rel); ok && count[k] >= minSeq {
				f.Kind = "render"
			}
		}
	}
}

type Project struct {
	Rel     string `json:"rel"`
	Bytes   int64  `json:"bytes"`
	Free    int64  `json:"free"` // 작업파일을 남기고 정리하면 되찾는 용량
	Files   int    `json:"files"`
	Renders int    `json:"renders"`
	Seq     int64  `json:"seq"` // 제자리에서 줄일 수 있는 PNG 시퀀스
	Days    int    `json:"days"`
	Old     bool   `json:"old"`
}
type Client struct {
	Name  string           `json:"name"`
	Bytes int64            `json:"bytes"`
	Kinds map[string]int64 `json:"kinds"`
}
type ScanResult struct {
	When     string     `json:"when"`
	Bytes    int64      `json:"bytes"`
	Files    int        `json:"files"`
	Projects []*Project `json:"projects"`
	Clients  []*Client  `json:"clients"`
	Warn     int        `json:"warn"`
	dirs     map[string]*dirStat
	infos    []string
}
type dirStat struct {
	bytes int64
	files int
	kinds map[string]int64
	last  int64
	seq   int64 // 줄일 수 있는 PNG
	num   int
	free  int64
	ext   int // TIFF, TGA 수
}

func projectOf(rel string) string {
	p := strings.Split(relDir(rel), "/")
	if len(p) > 2 {
		p = p[:2]
	}
	return strings.Join(p, "/")
}

func buildScan(root, sub string, cfg *Config, now time.Time) (*ScanResult, error) {
	files, warn, err := listFiles(root, sub)
	if err != nil {
		return nil, err
	}
	r := &ScanResult{When: now.Format("2006-01-02 15:04"), dirs: map[string]*dirStat{}, Files: len(files), Warn: len(warn)}
	last := map[string]int64{}
	projs := map[string]*Project{}
	clients := map[string]*Client{}
	for _, f := range files {
		r.Bytes += f.Size
		use := !isInfo(filepath.Base(f.Rel)) && !cfg.effective(relDir(f.Rel)).Pinned
		for d := relDir(f.Rel); ; d = relDir(d) {
			s := r.dirs[d]
			if s == nil {
				s = &dirStat{kinds: map[string]int64{}}
				r.dirs[d] = s
			}
			s.bytes += f.Size
			s.files++
			s.kinds[f.Kind] += f.Size
			s.last = max(s.last, f.MTime)
			if use && isExt(f.Rel) {
				s.ext++
			}
			if use {
				if f.Kind != "work" && f.Kind != "texture" {
					s.free += f.Size
				}
				if (f.Kind == "render" || f.Kind == "image") && strings.EqualFold(filepath.Ext(f.Rel), ".png") {
					s.seq += f.Size
					s.num++
				}
			}
			if d == "" {
				break
			}
		}
		cn := strings.SplitN(f.Rel, "/", 2)
		name := cn[0]
		if len(cn) == 1 {
			name = "(바깥 파일)"
		}
		c := clients[name]
		if c == nil {
			c = &Client{Name: name, Kinds: map[string]int64{}}
			clients[name] = c
		}
		c.Bytes += f.Size
		c.Kinds[f.Kind] += f.Size

		pr := projectOf(f.Rel)
		if pr == "" {
			continue
		}
		g := projs[pr]
		if g == nil {
			g = &Project{Rel: pr}
			projs[pr] = g
		}
		if isInfo(filepath.Base(f.Rel)) {
			r.infos = append(r.infos, f.Rel)
			continue
		}
		last[pr] = max(last[pr], f.MTime)
		if cfg.effective(relDir(f.Rel)).Pinned {
			continue
		}
		g.Bytes += f.Size
		g.Files++
		if f.Kind == "render" {
			g.Renders++
			if strings.EqualFold(filepath.Ext(f.Rel), ".png") {
				g.Seq += f.Size
			}
		}
		if f.Kind != "work" && f.Kind != "texture" {
			g.Free += f.Size
		}
	}
	for rel, g := range projs {
		if g.Files == 0 {
			continue
		}
		g.Days = max(0, int(now.Sub(time.Unix(0, last[rel])).Hours()/24))
		g.Old = g.Days >= cfg.effective(rel).Days && g.Free > 0
		r.Projects = append(r.Projects, g)
	}
	sort.Slice(r.Projects, func(i, j int) bool {
		a, b := r.Projects[i], r.Projects[j]
		if a.Old != b.Old {
			return a.Old
		}
		return a.Free > b.Free
	})
	for _, c := range clients {
		r.Clients = append(r.Clients, c)
	}
	sort.Slice(r.Clients, func(i, j int) bool { return r.Clients[i].Bytes > r.Clients[j].Bytes })
	return r, nil
}

func (a *App) startScan() {
	a.mu.Lock()
	if a.scanning {
		a.scanMore = true // 검사하는 동안 폴더가 바뀌었으면 끝나고 다시 한다
		a.mu.Unlock()
		return
	}
	a.scanning, a.scanErr = true, ""
	cfg := a.cfg
	cfg.Folders = map[string]Settings{}
	for k, v := range a.cfg.Folders {
		cfg.Folders[k] = v
	}
	ls := a.locs()
	a.mu.Unlock()
	go func() {
		out, errs := map[string]*ScanResult{}, map[string]error{}
		for _, l := range ls {
			r, err := buildScan(l.Root, l.Rel, cfg.at(l.Root), time.Now())
			if err != nil {
				errs[l.Path] = err
				continue
			}
			for _, p := range r.infos {
				a.adopt(l.Root, p)
			}
			out[l.Path] = r
		}
		a.mu.Lock()
		again := a.scanMore
		defer func() {
			a.mu.Unlock()
			if again {
				a.startScan()
			}
		}()
		a.scanning, a.scanMore = false, false
		a.scanN++
		if err := errs[cfg.Root]; err != nil {
			a.scanErr, a.scan = err.Error(), nil
		} else {
			a.scan = out[cfg.Root]
		}
		a.more = map[string]*ScanResult{}
		for _, l := range ls[1:] {
			a.more[l.Path] = out[l.Path]
		}
	}()
}

// loc: 압축할 폴더를 찾는 위치. 기본 작업 폴더는 안쪽 폴더부터, 직접 추가한 폴더는 그 폴더부터 고른다.
type loc struct{ Path, Root, Rel string }

func (a *App) locs() []loc { // a.mu 필요
	out := []loc{{a.cfg.Root, a.cfg.Root, ""}}
	for _, p := range a.cfg.Extra {
		out = append(out, loc{p, filepath.Dir(p), filepath.Base(p)})
	}
	return out
}

// where: 요청한 폴더가 목록 안에 있는지 확인하고 기준 위치를 돌려준다.
func (a *App) where(root, rel string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if root == "" {
		root = a.cfg.Root
	}
	for _, l := range a.locs() {
		if safeRel(rel) && l.Root == root && (l.Rel == "" || inDir(rel, l.Rel)) {
			return root, nil
		}
	}
	return "", errors.New("목록에 없는 폴더입니다")
}

// at: 폴더별 설정은 기본 작업 폴더에만 있다. 다른 위치는 전체 기본값을 쓴다.
func (c *Config) at(root string) *Config {
	if root == c.Root {
		return c
	}
	n := *c
	n.Folders = map[string]Settings{}
	if s, ok := c.Folders[""]; ok {
		s.Pinned = nil
		n.Folders[""] = s
	}
	return &n
}

// checkLoc: 새 위치로 쓸 수 있는 폴더인지 본다. skip 은 바꾸려는 예전 위치. a.mu 필요
func (a *App) checkLoc(s, skip string) (string, error) {
	p := filepath.Clean(strings.Trim(strings.TrimSpace(s), `"`))
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() || !filepath.IsAbs(p) {
		return "", errors.New("폴더를 찾을 수 없습니다")
	}
	if filepath.Dir(p) == p {
		return "", errors.New("드라이브 전체는 쓸 수 없습니다. 그 안의 폴더를 선택해 주세요")
	}
	low := func(s string) string { return strings.ToLower(filepath.Clean(s)) + string(filepath.Separator) }
	q := low(p)
	for _, k := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "APPDATA", "LOCALAPPDATA"} {
		if v := os.Getenv(k); v != "" && (strings.HasPrefix(q, low(v)) || strings.HasPrefix(low(v), q)) {
			return "", errors.New("윈도우나 프로그램이 쓰는 폴더는 선택할 수 없습니다")
		}
	}
	for _, l := range a.locs() {
		if l.Path == skip {
			continue
		}
		if strings.HasPrefix(q, low(l.Path)) {
			return "", fmt.Errorf("이미 목록에 있는 %s 안의 폴더입니다", filepath.Base(l.Path))
		}
		if strings.HasPrefix(low(l.Path), q) {
			return "", fmt.Errorf("목록에 있는 %s 폴더를 포함합니다. 그 안의 다른 폴더를 선택해 주세요", filepath.Base(l.Path))
		}
	}
	return p, nil
}

type dirView struct {
	Rel  string `json:"r"`
	Seq  int64  `json:"s"`
	Num  int    `json:"n"`
	Free int64  `json:"f"`
	Days int    `json:"d"`
	B    int64  `json:"b"`
	X    int    `json:"x"`
}
type locView struct {
	Path  string    `json:"path"`
	Root  string    `json:"root"`
	Rel   string    `json:"rel"`
	Name  string    `json:"name"`
	Bytes int64     `json:"bytes"`
	OK    bool      `json:"ok"`
	Files int       `json:"files"`
	Pin   bool      `json:"pin"` // 전체를 건드리지 않음으로 설정함
	Dirs  []dirView `json:"dirs"`
}

// dirList: 폴더 나무. 줄일 렌더가 있는 폴더는 모두, 나머지는 위쪽 세 단계까지만 보낸다. a.mu 필요
func (a *App) dirList(now time.Time) []locView {
	out := []locView{}
	for i, l := range a.locs() {
		v := locView{Path: l.Path, Root: l.Root, Rel: l.Rel, Name: filepath.Base(l.Path), Dirs: []dirView{}}
		r := a.more[l.Path]
		if i == 0 {
			r = a.scan
		}
		if r != nil {
			v.OK, v.Bytes, v.Files, v.Pin = true, r.Bytes, r.Files, i == 0 && a.cfg.effective("").Pinned
			for d, s := range r.dirs {
				if d == "" || l.Rel != "" && !inDir(d, l.Rel) || s.bytes == 0 || strings.Count(d, "/") > 5 {
					continue
				}
				v.Dirs = append(v.Dirs, dirView{d, s.seq, s.num, s.free, max(0, int(now.Sub(time.Unix(0, s.last)).Hours()/24)), s.bytes, s.ext})
			}
			sort.Slice(v.Dirs, func(i, j int) bool { return v.Dirs[i].Rel < v.Dirs[j].Rel })
		}
		out = append(out, v)
	}
	return out
}
