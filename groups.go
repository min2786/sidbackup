package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// 압축 대상은 사용자가 직접 고른다. 폴더 안의 파일을 시퀀스·단일 이미지 묶음으로 보여 준다.

// 처리 방법: base 이미지 압축(기본 코덱), ext 이미지 압축(확장 코덱, 없으면 일반 압축),
// gen 일반 압축, keep 이미 압축된 형식이라 그대로 둠
var fmtCodec = map[string]string{
	".png": "base",
	".tif": "ext", ".tiff": "ext", ".tga": "ext",
}

func codecOf(rel string) string {
	if c := fmtCodec[strings.ToLower(filepath.Ext(rel))]; c != "" {
		return c
	}
	if genOK(rel) {
		return "gen"
	}
	return "keep"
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
	by, kinds := map[string]*Group{}, map[string]string{}
	first, last := map[string]string{}, map[string]string{}
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		codec := codecOf(f.Rel)
		if isInfo(filepath.Base(f.Rel)) || strings.Contains(f.Rel, pcFolder) || ext == genExt {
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
		kinds[k] = f.Kind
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
		} else if g.Codec == "base" || g.Codec == "ext" {
			g.Fmt = "단일 " + g.Fmt
		}
		if kinds[k] == "work" {
			g.Fmt = "작업파일"
		}
		g.Name = b
		g.On = g.Codec != "keep" && g.Codec != "pinned" && !g.Done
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

// pickable: 고른 묶음 키가 있으면 그것만, 없으면 폴더 안에서 줄일 수 있는 것을 모두 줄인다.
func pickable(files []*Entry, pick []string, _ map[string]bool, _ bool) map[string]bool {
	keys := groupKeys(files)
	want := map[string]bool{}
	for _, k := range pick {
		want[k] = true
	}
	out := map[string]bool{}
	for _, f := range files {
		if codecOf(f.Rel) == "keep" || f.Kind == "cache" || strings.EqualFold(filepath.Ext(f.Rel), genExt) {
			continue
		}
		if pick == nil || want[keys[f]] {
			out[f.Rel] = true
		}
	}
	return out
}
