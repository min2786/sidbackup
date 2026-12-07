package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShrinkInPlace(t *testing.T) {
	a, root, _ := setup(t)
	fill(t, root)
	const rel = "거래처 A/001_제품_260101"
	at := func(s string) string { return filepath.Join(root, filepath.FromSlash(rel), filepath.FromSlash(s)) }
	put(t, at("render/씬_0000-0029.mkv"), []byte("사용자가 만든 영상"), 1) // 이름이 겹쳐도 건드리면 안 된다
	before := snapshot(t, root)
	o := opt(func(o *Options) { o.Place = "c" })
	start := func() *Archive {
		t.Helper()
		j, ar, err := a.createShrink(rel, o)
		if err != nil {
			t.Fatal(err)
		}
		if j != nil {
			wait(t, a, j, "done")
		}
		return ar
	}
	remove := func(ar *Archive) *DeletePlan {
		t.Helper()
		p, err := a.deletePlan(ar.ID)
		if err != nil || p.Files == 0 {
			t.Fatal(p, err)
		}
		if _, _, err := a.deleteFiles(ar.ID, p.Token); err != nil {
			t.Fatal(err)
		}
		return p
	}
	back := func(ar *Archive, drop bool, keys ...string) {
		t.Helper()
		j := &Job{Type: "restore", Arch: ar.ID, drop: drop, picks: keys}
		if len(keys) > 0 {
			j.what = "m"
		}
		a.mu.Lock()
		a.addJob(j)
		a.mu.Unlock()
		wait(t, a, j, "done")
		if len(j.Report) > 0 {
			t.Fatal(j.Report)
		}
	}
	scenes := func(ar *Archive) (out []*sceneView) { a.mu.Lock(); defer a.mu.Unlock(); return sceneList(ar) }
	find := func(ar *Archive, name string) *sceneView {
		for _, s := range scenes(ar) {
			if s.Name == name {
				return s
			}
		}
		t.Fatal("씬 없음 ", name)
		return nil
	}

	ar := start()
	mid := snapshot(t, root)
	for f, w := range before { // 승인 전에는 아무것도 사라지거나 바뀌지 않는다
		if mid[f] != w {
			t.Fatal("원본이 바뀜", f)
		}
	}
	if exists(filepath.Join(root, pcFolder)) {
		t.Error("임시 폴더가 남음")
	}
	s := find(ar, "render/씬")
	if len(scenes(ar)) != 4 || s.Files != 29 || s.Out != 0 || !strings.HasSuffix(s.Key, "render/씬_0000-0029 (1).mkv") {
		t.Error("씬", len(scenes(ar)), *s)
	}
	if p := remove(ar); p.Files != 59 || p.Work != 0 {
		t.Error("삭제 목록", p.Files, p.Work)
	}
	if exists(at("render/씬_0000.png")) || !exists(at("scene.max")) || !exists(at("asd.png")) || !exists(at("maps/tex_0001.jpg")) || !exists(at(listName)) {
		t.Error("지울 것과 남길 것이 다름")
	}

	// 한 씬만 되돌리고 줄인 파일은 지우기
	back(ar, true, s.Key)
	if len(scenes(ar)) != 3 || exists(filepath.Join(root, filepath.FromSlash(s.Key))) || !exists(at("render/씬_0029.png")) || exists(at("render/alpha_0001.png")) {
		t.Error("한 씬 되돌리기가 다름", len(scenes(ar)))
	}
	// 다시 줄이면 같은 기록에 이어 붙는다
	if x := start(); x != ar || len(scenes(ar)) != 4 {
		t.Error("기록이 따로 생김")
	}
	remove(ar)

	// 줄인 파일을 남기고 되돌리면, 안 고친 씬은 다시 압축할 것이 없다
	s = find(ar, "render/alpha")
	back(ar, false, s.Key)
	if j, x, err := a.createShrink(rel, o); err != nil || j != nil || x != ar {
		t.Fatal("다시 압축하려고 함", err)
	}
	// 한 장을 다시 렌더하면 그 장만 새것으로
	mkPNG(t, at("render/alpha_0003.png"), 6, 8, 200, 150, 77, nil)
	_, fresh, err := readPNG(at("render/alpha_0003.png"))
	if err != nil {
		t.Fatal(err)
	}
	start()
	remove(ar)
	if exists(at("render/alpha_0001.png")) {
		t.Error("남겨둔 줄인 파일로 바로 지워져야 함")
	}

	// 프로젝트 폴더 이름을 바꿔도 되돌릴 수 있다
	moved := "거래처 A/001_제품_이름바꿈"
	if err := os.Rename(at(""), filepath.Join(root, filepath.FromSlash(moved))); err != nil {
		t.Fatal(err)
	}
	r, err := buildScan(root, &a.cfg, time.Now())
	if err != nil || len(r.infos) != 1 {
		t.Fatal(err, r.infos)
	}
	a.adopt(root, r.infos[0])
	ar = a.arch(ar.ID)
	if ar.Rel != moved {
		t.Fatal("옮긴 위치를 모름", ar.Rel)
	}
	back(ar, true)
	if a.arch(ar.ID) != nil {
		t.Error("다 되돌렸으면 기록이 없어야 함")
	}
	if err := os.Rename(filepath.Join(root, filepath.FromSlash(moved)), at("")); err != nil {
		t.Fatal(err)
	}
	m, raw, err := readPNG(at("render/alpha_0003.png"))
	if err != nil || sum(raw) != sum(fresh) || m.W != 200 {
		t.Error("다시 렌더한 장이 다름", err)
	}
	got := snapshot(t, root)
	for f := range got {
		if strings.Contains(f, "alpha_0003") || strings.HasSuffix(f, "alpha_0000-0009.mkv") { // 다시 렌더한 장과, 그 예전 파일
			delete(got, f)
		}
	}
	for f := range before {
		if strings.Contains(f, "alpha_0003") {
			delete(before, f)
		}
	}
	same(t, before, got)
}

// 공간이 모자라면 기다리고, 다 줄인 씬을 지우면 이어진다. 중지해도 원본은 그대로다.
func TestShrinkSpace(t *testing.T) {
	a, root, _ := setup(t)
	fill(t, root)
	before := snapshot(t, root)
	var space uint64
	testSpace = func(string) (uint64, bool) { return space, true }
	defer func() { testSpace = nil }()
	j, ar, err := a.createShrink("거래처 A/001_제품_260101", opt(func(o *Options) { o.Place = "c" }))
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "waiting")
	a.mu.Lock()
	j.cancel()
	a.mu.Unlock()
	for i := 0; i < 100 && j.active(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	got := snapshot(t, root)
	for f := range got {
		if strings.Contains(f, infoHead) {
			delete(got, f)
		}
	}
	same(t, before, got)
	space = 1 << 40
	j, x, err := a.createShrink("거래처 A/001_제품_260101", opt(func(o *Options) { o.Place = "c" }))
	if err != nil || x != ar {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
}
