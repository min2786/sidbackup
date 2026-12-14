package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	var seqs []string // 이 시험은 PNG 시퀀스만 고른다
	gs, _ := a.groupsOf(a.cfg.Root, rel)
	for _, g := range gs {
		if g.Codec == "base" && g.N > 1 {
			seqs = append(seqs, g.Key)
		}
	}
	o := opt(func(o *Options) { o.Place = "c"; o.Pick = seqs })
	start := func() *Archive {
		t.Helper()
		j, ar, err := a.createShrink(a.cfg.Root, rel, o)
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
	if j, x, err := a.createShrink(a.cfg.Root, rel, o); err != nil || j != nil || x != ar {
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
	r, err := buildScan(root, "", &a.cfg, time.Now())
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
	var space atomic.Uint64
	testSpace = func(string) (uint64, bool) { return space.Load(), true }
	defer func() { testSpace = nil }()
	j, ar, err := a.createShrink(a.cfg.Root, "거래처 A/001_제품_260101", opt(func(o *Options) { o.Place = "c" }))
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "waiting")
	a.mu.Lock()
	j.cancel()
	a.mu.Unlock()
	wait(t, a, j, "canceled")
	got := snapshot(t, root)
	for f := range got {
		if strings.Contains(f, infoHead) {
			delete(got, f)
		}
	}
	same(t, before, got)
	space.Store(1 << 40)
	j, x, err := a.createShrink(a.cfg.Root, "거래처 A/001_제품_260101", opt(func(o *Options) { o.Place = "c" }))
	if err != nil || x != ar {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
}

// 폴더를 어느 깊이에서 골라도, 위아래 폴더를 따로 골라도 원본과 같게 돌아와야 한다.
func TestShrinkFolders(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "") // 시험 폴더가 이 안에 있을 수 있다
	a, _, _ := setup(t)
	out := filepath.Join(t.TempDir(), "소스") // 직접 추가한 폴더의 이름은 종류에 영향을 주지 않는다
	fill(t, out)
	a.mu.Lock()
	p, err := a.checkLoc(out, "")
	a.cfg.Extra = []string{p}
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{p, filepath.Join(p, "거래처 A"), filepath.Dir(p), filepath.VolumeName(p) + string(filepath.Separator)} {
		if _, err := a.checkLoc(bad, ""); err == nil {
			t.Fatal("겹치는 폴더를 받았다", bad)
		}
	}
	root := filepath.Dir(p)
	if _, err := a.where(root, "다른폴더"); err == nil {
		t.Fatal("목록 밖 폴더를 받았다")
	}
	before := snapshot(t, out)
	o := opt(func(o *Options) { o.Place = "c" })
	run := func(rel string) {
		t.Helper()
		n := len(a.jobs)
		if _, err := a.shrinkAll(root, rel, o); err != nil {
			t.Fatal(rel, err)
		}
		for _, j := range a.jobs[n:] {
			wait(t, a, j, "done")
		}
	}
	const pr = "소스/거래처 A/001_제품_260101"
	run(pr + "/render") // 아래
	run("소스")           // 위
	if len(a.archives) < 1 || len(a.archives) > 2 {
		t.Fatal(len(a.archives))
	}
	seen := map[string]bool{}
	for _, ar := range a.archives {
		for _, b := range ar.Bundles {
			for _, e := range b.Files {
				if seen[e.Rel] {
					t.Fatal("두 번 압축함", e.Rel)
				}
				seen[e.Rel] = true
			}
		}
		d, err := a.deletePlan(ar.ID)
		if err != nil || d.Files == 0 {
			t.Fatal(d, err)
		}
		if _, _, err := a.deleteFiles(ar.ID, d.Token); err != nil {
			t.Fatal(err)
		}
	}
	a.startScan()
	for i := 0; a.scanning && i < 100; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	ids := []string{}
	for id := range a.archives {
		ids = append(ids, id)
	}
	for _, id := range ids {
		j := &Job{Type: "restore", Arch: id, drop: true}
		a.mu.Lock()
		a.addJob(j)
		a.mu.Unlock()
		wait(t, a, j, "done")
		if len(j.Report) > 0 {
			t.Fatal(j.Report)
		}
	}
	same(t, before, snapshot(t, out))
	if len(a.archives) != 0 {
		t.Fatal("기록이 남았다")
	}
}

// 화면에 보낼 폴더 나무에 렌더가 있어야 한다. 작업 폴더가 바로가기여도 같다.
func TestDirList(t *testing.T) {
	a, root, _ := setup(t)
	fill(t, root)
	check := func() {
		t.Helper()
		a.startScan()
		for i := 0; i < 200; i++ {
			time.Sleep(20 * time.Millisecond)
			a.mu.Lock()
			l, busy := a.dirList(time.Now()), a.scanning
			a.mu.Unlock()
			if busy {
				continue
			}
			for _, d := range l[0].Dirs {
				if d.Rel == "거래처 A" && d.Seq > 0 {
					return
				}
			}
			t.Fatal(l)
		}
		t.Fatal("검사가 끝나지 않음")
	}
	check()
	link := filepath.Join(t.TempDir(), "work")
	if os.Symlink(root, link) == nil {
		a.mu.Lock()
		a.cfg.Root = link
		a.mu.Unlock()
		check()
	}
}

// 묶음을 직접 고르면 그것만 줄이고, 단일 PNG 도 줄인 뒤 원본과 같게 돌아온다.
func TestShrinkPick(t *testing.T) {
	a, root, _ := setup(t)
	fill(t, root)
	const pr = "거래처 A/001_제품_260101"
	gs, err := a.groupsOf(a.cfg.Root, pr)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, g := range gs {
		t.Logf("%s | %s | %s | %d | %s | on=%v", g.Dir, g.Name, g.Fmt, g.N, g.Codec, g.On)
		if g.Name == "asd.png" || strings.HasPrefix(g.Name, "alpha_0000") {
			keys = append(keys, g.Key)
		}
		if g.Fmt == "작업파일" && (!g.On || g.Codec != "gen") {
			t.Fatal("작업파일은 일반 압축으로 체크되어야 함")
		}
	}
	if len(keys) != 2 {
		t.Fatal("묶음을 못 찾음", keys)
	}
	before := snapshot(t, root)
	o := opt(func(o *Options) { o.Place = "c"; o.Pick = keys })
	j, ar, err := a.createShrink(a.cfg.Root, pr, o)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
	n := 0
	for _, b := range ar.Bundles {
		n += len(b.Files)
	}
	if n != 11 {
		t.Fatal("고른 것만 줄여야 함", n)
	}
	d, _ := a.deletePlan(ar.ID)
	if _, _, err := a.deleteFiles(ar.ID, d.Token); err != nil {
		t.Fatal(err)
	}
	r := &Job{Type: "restore", Arch: ar.ID, drop: true}
	a.mu.Lock()
	a.addJob(r)
	a.mu.Unlock()
	wait(t, a, r, "done")
	same(t, before, snapshot(t, root))
}

// 확장 코덱: TIFF 시퀀스와 TGA 를 줄이고 지운 뒤 되돌리면 픽셀이 같다.
func TestShrinkExt(t *testing.T) {
	ff := os.Getenv("SIDBACKUP_FFX") // 윈도우 시험: 확장 코덱
	if ff == "" {
		var err error
		if ff, err = exec.LookPath("ffmpeg"); err != nil {
			t.Skip("ffmpeg 없음")
		}
	}
	a, root, _ := setup(t)
	a.ffx = ""
	const pr = "거래처 B/002_전시_260201"
	dir := filepath.Join(root, filepath.FromSlash(pr))
	conv := func(src, dst, pix string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(dst), 0o755)
		if o, err := exec.Command(ff, "-v", "error", "-y", "-i", src, "-pix_fmt", pix, dst).CombinedOutput(); err != nil {
			t.Fatal(err, string(o))
		}
	}
	tmp := t.TempDir()
	for i := 0; i < 6; i++ {
		p := filepath.Join(tmp, fmt.Sprintf("s%d.png", i))
		mkPNG(t, p, 2, 16, 160, 90, i, nil)
		conv(p, filepath.Join(dir, "pass", fmt.Sprintf("beauty_%04d.tif", i)), "rgb48le")
	}
	p := filepath.Join(tmp, "a.png")
	mkPNG(t, p, 6, 8, 120, 80, 9, nil)
	conv(p, filepath.Join(dir, "logo.tga"), "bgra")
	pix := func() map[string]string {
		out := map[string]string{}
		filepath.Walk(dir, func(f string, st os.FileInfo, _ error) error {
			if st != nil && !st.IsDir() && isExt(f) {
				_, raw, err := a.readImg(f)
				if err != nil {
					t.Fatal(err)
				}
				out[f] = sum(raw)
			}
			return nil
		})
		return out
	}
	// 확장 코덱이 없으면 고를 수 없다
	gs, _ := a.groupsOf(a.cfg.Root, pr)
	var keys []string
	for _, g := range gs {
		if g.Codec != "ext" {
			t.Fatal("확장 형식이 아님", g)
		}
		keys = append(keys, g.Key)
	}
	o := opt(func(o *Options) { o.Place = "c"; o.Pick = keys })
	a.ffx = ff
	before := pix()
	if len(before) != 7 {
		t.Fatal(len(before))
	}
	j, ar, err := a.createShrink(a.cfg.Root, pr, o)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
	d, _ := a.deletePlan(ar.ID)
	if d.Files != 7 {
		t.Fatal("지울 것", d.Files, d.Keep)
	}
	if _, _, err := a.deleteFiles(ar.ID, d.Token); err != nil {
		t.Fatal(err)
	}
	r := &Job{Type: "restore", Arch: ar.ID, drop: true}
	a.mu.Lock()
	a.addJob(r)
	a.mu.Unlock()
	wait(t, a, r, "done")
	if len(r.Report) > 0 {
		t.Fatal(r.Report)
	}
	after := pix()
	for f, s := range before {
		if after[f] != s {
			t.Fatal("픽셀이 다름", f)
		}
	}
}

// 폴더를 통째로 고르면 작업파일과 그 밖의 파일도 일반 압축하고, 되돌리면 한 글자도 다르지 않다.
func TestShrinkAll(t *testing.T) {
	a, root, _ := setup(t)
	a.ffx = ""
	fill(t, root)
	const pr = "거래처 A/001_제품_260101"
	dir := filepath.Join(root, filepath.FromSlash(pr))
	big := bytes.Repeat([]byte("max scene data 0123456789 "), 40000)
	put(t, filepath.Join(dir, "big.max"), big, 1)
	put(t, filepath.Join(dir, "pass", "beauty_0001.exr"), big[:300000], 1)
	put(t, filepath.Join(dir, "pass", "beauty_0002.exr"), big[:300001], 1)
	put(t, filepath.Join(dir, "maps", "wood.tif"), big[:200000], 1)
	put(t, filepath.Join(dir, "preview.mp4"), []byte("already compressed"), 1)
	before := snapshot(t, root)
	j, ar, err := a.createShrink(a.cfg.Root, pr, opt(func(o *Options) { o.Place = "c" }))
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
	got := map[string]string{}
	for _, b := range ar.Bundles {
		for _, e := range b.Files {
			got[filepath.Base(e.Rel)] = e.Method
		}
	}
	for _, n := range []string{"big.max", "beauty_0001.exr", "wood.tif"} {
		if got[n] != "z" {
			t.Fatal("일반 압축이 아님", n, got[n])
		}
	}
	if _, ok := got["preview.mp4"]; ok {
		t.Fatal("영상을 압축함")
	}
	if !exists(filepath.Join(dir, "big.max"+genExt)) {
		t.Fatal(".sidz 가 없음")
	}
	d, _ := a.deletePlan(ar.ID)
	if _, _, err := a.deleteFiles(ar.ID, d.Token); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dir, "big.max")) {
		t.Fatal("원본이 남음")
	}
	r := &Job{Type: "restore", Arch: ar.ID, drop: true}
	a.mu.Lock()
	a.addJob(r)
	a.mu.Unlock()
	wait(t, a, r, "done")
	if len(r.Report) > 0 {
		t.Fatal(r.Report)
	}
	same(t, before, snapshot(t, root))
}

func TestThumbBMP(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.png")
	img := image.NewNRGBA(image.Rect(0, 0, 320, 80))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	f, _ := os.Create(p)
	png.Encode(f, img)
	f.Close()
	b, err := thumbBMP(p, 160, 100)
	if err != nil || len(b) != 54+480*100 || b[0] != 'B' {
		t.Fatal(err, len(b))
	}
}

func TestPlan(t *testing.T) {
	a, root, _ := setup(t)
	fill(t, root)
	const pr = "거래처 A/001_제품_260101"
	p, err := a.plan([]planItem{{Root: a.cfg.Root, Rel: pr}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", p)
	if p.ImgRaw == 0 || p.ImgEst >= p.ImgRaw || p.GenLo > p.GenEst || p.GenEst > p.GenHi {
		t.Fatal("예상이 이상함", p)
	}
	gs, _ := a.groupsOf(a.cfg.Root, pr)
	q, _ := a.plan([]planItem{{Root: a.cfg.Root, Rel: pr, Pick: []string{gs[0].Key}}})
	if q.ImgRaw+q.GenRaw+q.Keep != gs[0].Bytes {
		t.Fatal("고른 묶음만 세야 함", q, gs[0].Bytes)
	}
}
