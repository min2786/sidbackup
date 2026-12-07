package main

import (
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
	err = filepath.WalkDir(base, func(p string, d fs.DirEntry, e error) error {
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
		r, e := filepath.Rel(root, p)
		if e != nil {
			return e
		}
		out = append(out, &Entry{Rel: filepath.ToSlash(r), Size: st.Size(), MTime: st.ModTime().UnixNano()})
		return nil
	})
	classify(out)
	return
}

func classify(files []*Entry) {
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
		if d := relDir(f.Rel); d != "" {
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
}

func projectOf(rel string) string {
	p := strings.Split(relDir(rel), "/")
	if len(p) > 2 {
		p = p[:2]
	}
	return strings.Join(p, "/")
}

func buildScan(root string, cfg *Config, now time.Time) (*ScanResult, error) {
	files, warn, err := listFiles(root, "")
	if err != nil {
		return nil, err
	}
	r := &ScanResult{When: now.Format("2006-01-02 15:04"), dirs: map[string]*dirStat{}, Files: len(files), Warn: len(warn)}
	last := map[string]int64{}
	projs := map[string]*Project{}
	clients := map[string]*Client{}
	for _, f := range files {
		r.Bytes += f.Size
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
		a.mu.Unlock()
		return
	}
	a.scanning, a.scanErr = true, ""
	cfg := a.cfg
	cfg.Folders = map[string]Settings{}
	for k, v := range a.cfg.Folders {
		cfg.Folders[k] = v
	}
	a.mu.Unlock()
	go func() {
		r, err := buildScan(cfg.Root, &cfg, time.Now())
		if err == nil {
			for _, p := range r.infos {
				a.adopt(cfg.Root, p)
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.scanning = false
		if err != nil {
			a.scanErr = err.Error()
			return
		}
		a.scan = r
	}()
}
