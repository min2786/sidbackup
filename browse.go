package main

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 프로그램 안에서 여는 폴더 찾기

type place struct {
	Name string `json:"name"`
	Path string `json:"path"`
}
type browseView struct {
	Path   string  `json:"path"`
	Parent string  `json:"parent"`
	PNG    int     `json:"png"` // 바로 안에 있는 PNG 수
	Crumbs []place `json:"crumbs"`
	Dirs   []place `json:"dirs"`
	Places []place `json:"places"`
}

func browse(p string, near bool) (*browseView, error) {
	v := &browseView{Dirs: []place{}, Crumbs: []place{}, Places: []place{}}
	home, _ := os.UserHomeDir()
	for _, x := range []place{{"바탕 화면", "Desktop"}, {"바탕 화면 (OneDrive)", "OneDrive/Desktop"}, {"바탕 화면 (OneDrive)", "OneDrive/바탕 화면"}, {"다운로드", "Downloads"}, {"문서", "Documents"}, {"동영상", "Videos"}} {
		x.Path = filepath.Join(home, filepath.FromSlash(x.Path))
		if st, err := os.Stat(x.Path); err == nil && st.IsDir() {
			v.Places = append(v.Places, x)
		}
	}
	v.Places = append(v.Places, drives()...)
	p = strings.Trim(strings.TrimSpace(p), `"`)
	if len(p) == 2 && p[1] == ':' {
		p += `\`
	}
	if p == "" {
		p = v.Places[0].Path
	}
	if p = filepath.Clean(p); !filepath.IsAbs(p) {
		return nil, errors.New("폴더를 찾을 수 없습니다")
	}
	es, err := os.ReadDir(p)
	for near && err != nil && filepath.Dir(p) != p { // 없어진 폴더면 있는 데까지 올라간다
		p = filepath.Dir(p)
		es, err = os.ReadDir(p)
	}
	if near && err != nil {
		return browse("", false)
	}
	if err != nil {
		return nil, errors.New("폴더를 열 수 없습니다")
	}
	v.Path = p
	for d := p; ; d = filepath.Dir(d) {
		if filepath.Dir(d) == d {
			v.Crumbs = append([]place{{strings.TrimRight(d, `\`), d}}, v.Crumbs...)
			break
		}
		v.Crumbs = append([]place{{filepath.Base(d), d}}, v.Crumbs...)
	}
	if d := filepath.Dir(p); d != p {
		v.Parent = d
	}
	for _, e := range es {
		n := e.Name()
		if strings.EqualFold(filepath.Ext(n), ".png") {
			v.PNG++
		}
		if n[0] == '.' || n[0] == '$' {
			continue
		}
		f := filepath.Join(p, n)
		if !e.IsDir() {
			if e.Type().IsRegular() {
				continue
			}
			if st, err := os.Stat(f); err != nil || !st.IsDir() { // 폴더로 가는 바로가기
				continue
			}
		}
		if st, err := e.Info(); err != nil || hiddenDir(st) {
			continue
		}
		v.Dirs = append(v.Dirs, place{n, f})
	}
	sort.Slice(v.Dirs, func(i, j int) bool { return strings.ToLower(v.Dirs[i].Name) < strings.ToLower(v.Dirs[j].Name) })
	return v, nil
}

func makeDir(dir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if !filepath.IsAbs(dir) || !safeName(name) || strings.ContainsAny(name, `*?"<>|`) {
		return "", errors.New("쓸 수 없는 이름입니다")
	}
	p := filepath.Join(dir, name)
	if err := os.Mkdir(p, 0o755); err != nil {
		return "", errors.New("폴더를 만들지 못했습니다")
	}
	return p, nil
}
