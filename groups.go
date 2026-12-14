package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// 압축 대상은 사용자가 직접 고른다. 폴더 안의 파일을 시퀀스·단일 이미지 묶음으로 보여 준다.

// 형식별 처리: base 기본 코덱으로 압축, ext 확장 코덱이 필요함(다음 버전), lossy 이미 손실 압축,
// work 작업파일, none 아직 지원 안 함
var fmtCodec = map[string]string{
	".png": "base",
	".tif": "ext", ".tiff": "ext", ".tga": "ext", ".dpx": "none",
	".exr": "none", ".hdr": "none", ".bmp": "none",
	".jpg": "lossy", ".jpeg": "lossy", ".webp": "lossy",
}

type Group struct {
	Key   string `json:"key"`
	Dir   string `json:"dir"`
	Name  string `json:"name"`
	Fmt   string `json:"fmt"`
	N     int    `json:"n"`
	Bytes int64  `json:"bytes"`
	Codec string `json:"codec"`
	On    bool   `json:"on"` // 미리 체크
	Done  bool   `json:"done"`
}

// groupKeys: 파일마다 묶음 키. 번호가 같은 이름이 2장 이상이면 시퀀스, 아니면 파일 하나가 묶음이다.
func groupKeys(files []*Entry) map[*Entry]string {
	count := map[string]int{}
	for _, f := range files {
		if k, _, ok := seqKey(f.Rel); ok {
			count[k]++
		}
	}
	out := map[*Entry]string{}
	for _, f := range files {
		if k, _, ok := seqKey(f.Rel); ok && count[k] >= 2 {
			out[f] = k
		} else {
			out[f] = f.Rel
		}
	}
	return out
}

func defaultFmts(c *Config) map[string]bool {
	m := map[string]bool{}
	fs := c.Fmts
	if fs == nil {
		fs = []string{"seq", "one"}
	}
	for _, f := range fs {
		m[f] = true
	}
	return m
}

// groupsOf: rel 아래의 이미지·작업파일 묶음.
func (a *App) groupsOf(root, rel string) ([]Group, error) {
	files, _, err := listFiles(root, rel)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	cfg := a.cfg.at(root)
	pre := defaultFmts(&a.cfg)
	done := map[string]bool{}
	for _, ar := range a.archives {
		if ar.Mode == modeIn && ar.Root == root {
			for _, b := range ar.Bundles {
				if b.Done {
					for _, e := range b.Files {
						done[e.Rel] = true
					}
				}
			}
		}
	}
	pinned := func(f *Entry) bool { return cfg.effective(relDir(f.Rel)).Pinned }
	a.mu.Unlock()
	keys := groupKeys(files)
	by := map[string]*Group{}
	first, last := map[string]string{}, map[string]string{}
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		codec := fmtCodec[ext]
		if f.Kind == "work" {
			codec = "work"
		}
		if codec == "" || f.Kind == "cache" || isInfo(filepath.Base(f.Rel)) || strings.Contains(f.Rel, pcFolder) {
			continue
		}
		k := keys[f]
		g := by[k]
		if g == nil {
			g = &Group{Key: k, Dir: strings.TrimPrefix(strings.TrimPrefix(relDir(f.Rel), rel), "/"), Fmt: strings.ToUpper(strings.TrimPrefix(ext, ".")), Codec: codec, Done: true}
			by[k] = g
			first[k], last[k] = f.Rel, f.Rel
		}
		g.N++
		g.Bytes += f.Size
		g.Done = g.Done && done[f.Rel]
		if f.Rel < first[k] {
			first[k] = f.Rel
		}
		if f.Rel > last[k] {
			last[k] = f.Rel
		}
		if pinned(f) {
			g.Codec = "pinned"
		}
	}
	out := []Group{}
	for k, g := range by {
		b := filepath.Base(first[k])
		if g.N > 1 {
			b = fmt.Sprintf("%s ~ %s", b, filepath.Base(last[k]))
			g.Fmt += " 시퀀스"
		} else if g.Codec != "work" {
			g.Fmt = "단일 " + g.Fmt
		}
		if g.Codec == "work" {
			g.Fmt = "작업파일"
		}
		g.Name = b
		seq := g.N > 1
		g.On = g.Codec == "base" && !g.Done && (seq && pre["seq"] || !seq && pre["one"])
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir < out[j].Dir
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// pickable: 고른 묶음 키가 있으면 그것만, 없으면 미리 체크할 형식(기본: PNG 시퀀스와 단일 PNG)을 줄인다.
func pickable(files []*Entry, pick []string, pre map[string]bool, ext bool) map[string]bool {
	keys := groupKeys(files)
	n := map[string]int{}
	for _, f := range files {
		n[keys[f]]++
	}
	want := map[string]bool{}
	for _, k := range pick {
		want[k] = true
	}
	out := map[string]bool{}
	for _, f := range files {
		c := fmtCodec[strings.ToLower(filepath.Ext(f.Rel))]
		if !(c == "base" || c == "ext" && ext && pick != nil) || f.Kind == "cache" || f.Kind == "texture" && pick == nil {
			continue
		}
		k := keys[f]
		if pick != nil && want[k] || pick == nil && (n[k] > 1 && pre["seq"] || n[k] == 1 && pre["one"]) {
			out[f.Rel] = true
		}
	}
	return out
}
