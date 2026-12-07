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
		if strings.HasPrefix(name, "_SID보관_") || strings.HasSuffix(name, ".sidtmp") || strings.EqualFold(name, "Thumbs.db") || strings.EqualFold(name, "desktop.ini") {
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
		} else if f.Kind == "image" && !tex {
			// 렌더 시퀀스만 'render'. 단일 이미지는 텍스처일 수 있어 함부로 정리 대상으로 보지 않는다.
			if k, _, ok := seqKey(f.Rel); ok && count[k] >= minSeq {
				f.Kind = "render"
			}
		}
	}
}

type Suggest struct {
	Rel    string `json:"rel"`
	Mode   string `json:"mode"`
	Rank   int    `json:"rank"`
	Bytes  int64  `json:"bytes"`
	Files  int    `json:"files"`
	Days   int    `json:"days"`
	Reason string `json:"reason"`
}
type Client struct {
	Name  string           `json:"name"`
	Bytes int64            `json:"bytes"`
	Kinds map[string]int64 `json:"kinds"`
}
type ScanResult struct {
	When    string    `json:"when"`
	Bytes   int64     `json:"bytes"`
	Files   int       `json:"files"`
	Suggest []Suggest `json:"suggest"`
	Clients []*Client `json:"clients"`
	Warn    int       `json:"warn"`
	dirs    map[string]*dirStat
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
	type agg struct {
		render, cache, all       int64
		nRender, nCache, nAll    int
		lastRender, last, lastCa int64
		video                    bool
		days                     int
	}
	projs := map[string]*agg{}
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
		eff := cfg.effective(relDir(f.Rel))
		g := projs[pr]
		if g == nil {
			g = &agg{days: cfg.effective(pr).Days}
			projs[pr] = g
		}
		g.last = max(g.last, f.MTime)
		if f.Kind == "video" {
			g.video = true
		}
		if eff.Pinned {
			continue
		}
		g.all += f.Size
		g.nAll++
		switch f.Kind {
		case "render":
			g.render += f.Size
			g.nRender++
			g.lastRender = max(g.lastRender, f.MTime)
		case "cache":
			g.cache += f.Size
			g.nCache++
			g.lastCa = max(g.lastCa, f.MTime)
		}
	}
	age := func(t int64) int { return int(now.Sub(time.Unix(0, t)).Hours() / 24) }
	for rel, g := range projs {
		if g.nAll == 0 {
			continue
		}
		if g.nCache > 0 && age(g.lastCa) >= 30 {
			r.Suggest = append(r.Suggest, Suggest{rel, "cache", 1, g.cache, g.nCache, age(g.lastCa), "자동백업 파일이 30일 넘게 그대로입니다"})
		}
		if g.nRender > 0 && age(g.lastRender) >= g.days {
			s := Suggest{rel, "render", 3, g.render, g.nRender, age(g.lastRender), "렌더 시퀀스가 " + fmt.Sprint(age(g.lastRender)) + "일째 그대로입니다"}
			if g.video {
				s.Rank = 2
				s.Reason += ". 영상 파일이 함께 있습니다"
			}
			r.Suggest = append(r.Suggest, s)
		}
		if age(g.last) >= max(180, g.days) {
			r.Suggest = append(r.Suggest, Suggest{rel, "all", 4, g.all, g.nAll, age(g.last), fmt.Sprintf("프로젝트 전체가 %d일째 그대로입니다", age(g.last))})
		}
	}
	sort.Slice(r.Suggest, func(i, j int) bool {
		a, b := r.Suggest[i], r.Suggest[j]
		if a.Rank != b.Rank {
			return a.Rank < b.Rank
		}
		return a.Bytes > b.Bytes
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
