package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 프레임마다 같은 질감. 움직이는 부분만 달라지는 렌더를 흉내 낸다
var noise = func() []byte {
	b := make([]byte, 1<<20-3)
	rand.New(rand.NewSource(9)).Read(b)
	return b
}()

func mkPNG(t *testing.T, path string, color, depth, w, h, seed int, pre []byte) {
	t.Helper()
	m := &PngMeta{W: w, H: h, Color: color, Depth: depth, Pre: pre}
	raw := make([]byte, m.rawSize())
	r := rand.New(rand.NewSource(int64(seed)))
	bpp := m.bpp()
	for i := range raw {
		x, y := (i/bpp)%w, (i/bpp)/w
		raw[i] = byte(x/3 + y/2 + (i%bpp)*40 + int(noise[i%len(noise)]&7))
		if depth == 16 {
			v := x*150 + y*90 + int(noise[(i/2)%len(noise)]&15)
			raw[i] = byte(v >> (8 * (1 - i%2)))
		}
		if x > seed && x < seed+20 && y < 30 {
			raw[i] = byte(r.Intn(256))
		}
	}
	if color == 6 { // 완전히 투명한 곳에도 색이 남아 있는 경우
		for p := 0; p < w*h/4; p++ {
			for k := 0; k < depth/8; k++ {
				raw[p*bpp+3*depth/8+k] = 0
			}
		}
	}
	var b bytes.Buffer
	if err := encodePNG(&b, m, raw); err != nil {
		t.Fatal(err)
	}
	put(t, path, b.Bytes(), seed)
}

func put(t *testing.T, path string, b []byte, seed int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-100*24*time.Hour + time.Duration(seed)*time.Second)
	os.Chtimes(path, when, when)
}

func chunk(typ string, data []byte) []byte {
	var b bytes.Buffer
	writeChunk(&b, typ, data)
	return b.Bytes()
}

type snap struct {
	pix, meta, bytes string
	mtime            int64
}

func snapshot(t *testing.T, root string) map[string]snap {
	out := map[string]snap{}
	filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
		if err != nil || st.IsDir() || strings.Contains(p, "_SID보관_") || strings.Contains(p, pcFolder) {
			return nil
		}
		r, _ := filepath.Rel(root, p)
		s := snap{mtime: st.ModTime().Unix()}
		b, _ := os.ReadFile(p)
		s.bytes = sum(b)
		if m, raw, err := readPNG(p); err == nil {
			s.pix = sum(raw)
			s.meta = fmt.Sprint(m.W, m.H, m.Color, m.Depth, sum(m.Pre), sum(m.Post))
			s.bytes = ""
		}
		out[filepath.ToSlash(r)] = s
		return nil
	})
	return out
}

func setup(t *testing.T) (*App, string, []string) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "work")
	drv := []string{filepath.Join(base, "E"), filepath.Join(base, "F")}
	for _, d := range append(drv, root) {
		os.MkdirAll(d, 0o755)
	}
	testMounts = func() (o []Mount) {
		for _, d := range drv {
			if _, err := os.Stat(d); err == nil {
				o = append(o, Mount{Path: d, FS: "NTFS", Free: 1 << 40, Total: 1 << 40})
			}
		}
		return
	}
	a, err := newApp(filepath.Join(base, "home"))
	if err != nil {
		t.Fatal(err)
	}
	a.cfg.Root = root
	if a.ffmpeg == "" {
		t.Fatal("ffmpeg 필요")
	}
	return a, root, drv
}

func fill(t *testing.T, root string) {
	p := func(s string) string {
		return filepath.Join(root, "거래처 A", "001_제품_260101", filepath.FromSlash(s))
	}
	icc := append(chunk("iCCP", []byte("sRGB\x00\x00fake-profile")), chunk("pHYs", []byte{0, 0, 0x2e, 0x23, 0, 0, 0x2e, 0x23, 1})...)
	for i := 0; i < 30; i++ {
		if i != 15 { // 빠진 프레임
			mkPNG(t, p(fmt.Sprintf("render/씬_%04d.png", i)), 2, 8, 321, 181, i, icc)
		}
		if i < 10 {
			mkPNG(t, p(fmt.Sprintf("render/alpha_%04d.png", i)), 6, 8, 200, 150, i, icc)
			mkPNG(t, p(fmt.Sprintf("render/deep_%04d.png", i)), 2, 16, 200, 150, i, icc)
			mkPNG(t, p(fmt.Sprintf("render/deepa_%04d.png", i)), 6, 16, 200, 150, i, nil)
		}
	}
	mkPNG(t, p("asd.png"), 6, 8, 300, 300, 3, chunk("gAMA", []byte{0, 0, 0xb1, 0x8f}))
	mkPNG(t, p("gray.png"), 0, 16, 300, 300, 3, nil)
	put(t, p("render/broken_0001.png"), []byte("not a png"), 1)
	put(t, p("scene.max"), bytes.Repeat([]byte("max"), 100000), 1)
	put(t, p("maps/tex_0001.jpg"), []byte("jpg"), 1)
	put(t, p("autoback/AutoBackup01.max"), []byte("bak"), 1)
	put(t, p("empty.txt"), nil, 1)
}

func wait(t *testing.T, a *App, j *Job, states ...string) {
	t.Helper()
	for i := 0; i < 1800; i++ {
		a.mu.Lock()
		s, m, rep := j.State, j.Msg, j.Report
		a.mu.Unlock()
		for _, w := range states {
			if s == w {
				return
			}
		}
		if s == "error" || s == "canceled" || s == "done" {
			t.Fatalf("상태 %s: %s %v", s, m, rep)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("시간 초과 ", j.State, j.Msg)
}

func same(t *testing.T, want, got map[string]snap) {
	t.Helper()
	if len(want) != len(got) {
		t.Errorf("파일 수 %d != %d", len(want), len(got))
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Error("원래 없던 파일", k)
		}
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("다름 %s\n원본 %+v\n복원 %+v", k, w, got[k])
		}
	}
}

func TestFullCycle(t *testing.T) {
	a, root, drv := setup(t)
	fill(t, root)
	before := snapshot(t, root)
	e, err := a.register(drv[0])
	if err != nil {
		t.Fatal(err)
	}
	j, err := a.createBackup(a.cfg.Root, "거래처 A/001_제품_260101", "all", e, nil)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
	ar := a.arch(j.Arch)
	if len(ar.Skipped) > 0 {
		t.Fatal(ar.Skipped)
	}
	meth := map[string]int{}
	var raw, size int64
	for _, b := range ar.Bundles {
		raw += b.Raw
		size += b.Size
		for _, f := range b.Files {
			meth[f.Method]++
		}
	}
	t.Log(meth, "원본", raw, "보관", size)
	if lg, _ := os.ReadFile(filepath.Join(a.dir, "log.txt")); bytes.Contains(lg, []byte("압축 ")) {
		t.Error(string(lg))
	}
	files := map[string]map[string]bool{}
	for _, b := range ar.Bundles {
		for _, f := range b.Files {
			if strings.Contains(f.Rel, "render/") && f.Method != "store" {
				k, _, _ := seqKey(f.Rel)
				if files[k] == nil {
					files[k] = map[string]bool{}
				}
				files[k][f.Member] = true
			}
		}
	}
	for k, v := range files {
		if len(v) != 1 {
			t.Error("시퀀스가 파일 하나가 아님", k, v)
		}
	}
	if meth["mkv"] != 29 || meth["mkva"] != 10 || meth["ffv1"] != 20 || meth["jxl"] != 2 {
		t.Error("압축 방식이 예상과 다름", meth)
	}
	same(t, before, snapshot(t, root)) // 백업은 원본을 건드리지 않는다

	// 사본이 2개 필요하므로 아직은 하나도 지울 수 없다
	p, _ := a.deletePlan(ar.ID)
	if p.Files != 0 {
		t.Fatal("사본이 모자란데 삭제 대상이 있음", p)
	}
	f, _ := a.register(drv[1])
	a.mu.Lock()
	c := a.addJob(&Job{Type: "copy", Arch: ar.ID, disk: f})
	a.mu.Unlock()
	wait(t, a, c, "done")

	// 백업 뒤에 바뀐 파일은 지우지 않는다
	changed := filepath.Join(root, "거래처 A", "001_제품_260101", "render", "씬_0003.png")
	cb, _ := os.ReadFile(changed)
	os.WriteFile(changed, append(cb, 0), 0o644)
	p, _ = a.deletePlan(ar.ID)
	if p.Keep["백업한 뒤에 바뀐 파일"] != 1 {
		t.Fatal("바뀐 파일을 놓침", p.Keep)
	}
	if _, _, err := a.deleteFiles(ar.ID, "wrong"); err == nil {
		t.Fatal("승인 없이 삭제됨")
	}
	n, _, err := a.deleteFiles(ar.ID, p.Token)
	if err != nil || n != p.Files || n < 55 {
		t.Fatal(n, p.Files, err)
	}
	left := snapshot(t, root)
	for k := range left {
		if strings.Contains(k, "render/") && !strings.Contains(k, "씬_0003") && !strings.Contains(k, "broken") {
			t.Error("남아 있음", k)
		}
	}
	for _, k := range []string{"scene.max", "asd.png", "gray.png", "maps/tex_0001.jpg", "render/씬_0003.png"} {
		if _, ok := left["거래처 A/001_제품_260101/"+k]; !ok {
			t.Error("지워지면 안 되는 파일이 사라짐", k)
		}
	}
	// 복원. 바뀐 파일은 덮어쓰지 않고 옆에 놓는다
	a.mu.Lock()
	r := a.addJob(&Job{Type: "restore", Arch: ar.ID})
	a.mu.Unlock()
	wait(t, a, r, "done")
	if nb, _ := os.ReadFile(changed); !bytes.Equal(nb, append(cb, 0)) {
		t.Error("바뀐 파일을 덮어씀")
	}
	side := strings.Replace(changed, "씬_0003.png", "씬_0003 (복원 1).png", 1)
	os.Remove(changed)
	if err := os.Rename(side, changed); err != nil {
		t.Error(err)
	}
	same(t, before, snapshot(t, root))

	// 새 PC: 디스크의 목록만으로 다른 곳에 복원
	cat, _ := filepath.Glob(filepath.Join(drv[0], ".sidbackup", "catalog", "*.json"))
	a2, _ := newApp(t.TempDir())
	ar2, err := loadArchive(cat[0])
	if err != nil {
		t.Fatal(err)
	}
	a2.archives[ar2.ID] = ar2
	dst := t.TempDir()
	a2.mu.Lock()
	r2 := a2.addJob(&Job{Type: "restore", Arch: ar2.ID, target: dst})
	a2.mu.Unlock()
	wait(t, a2, r2, "done")
	same(t, before, snapshot(t, dst))
}

func TestMultiDisk(t *testing.T) {
	a, root, drv := setup(t)
	gb := 0.1
	a.cfg.Folders[""] = Settings{BundleGB: &gb}
	blob := make([]byte, 60<<20)
	rand.New(rand.NewSource(1)).Read(blob)
	for i := 0; i < 3; i++ {
		put(t, filepath.Join(root, "B", "p", fmt.Sprintf("s%d", i), "a.mov"), blob, i)
	}
	before := snapshot(t, root)
	// 1번 디스크는 묶음 하나만 들어가는 크기로 흉내
	testSpace = func(p string) (uint64, bool) {
		if p == drv[0] {
			if m, _ := filepath.Glob(filepath.Join(p, "SIDBackup", "*", "*.zip")); len(m) > 0 {
				return 1 << 20, true
			}
		}
		return 0, false
	}
	defer func() { testSpace = nil }()
	e, _ := a.register(drv[0])
	j, err := a.createBackup(a.cfg.Root, "B/p", "all", e, nil)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "waiting")
	if !strings.Contains(j.Msg, "다음 디스크") {
		t.Fatal(j.Msg)
	}
	f, _ := a.register(drv[1])
	a.set(j, func() { j.disk = f })
	wait(t, a, j, "done")
	ar := a.arch(j.Arch)
	seen := map[string]bool{}
	for _, b := range ar.Bundles {
		seen[b.Disks[0]] = true
	}
	if len(seen) != 2 {
		t.Fatal("두 디스크에 나뉘지 않음")
	}
	// 2번 디스크를 뺀 채 복원 → 안내 → 다시 꽂으면 이어짐
	os.RemoveAll(filepath.Join(root, "B"))
	os.Rename(drv[1], drv[1]+"-out")
	a.mu.Lock()
	r := a.addJob(&Job{Type: "restore", Arch: ar.ID})
	a.mu.Unlock()
	wait(t, a, r, "waiting")
	if !strings.Contains(r.Msg, "SID-02 디스크를 넣어주세요") {
		t.Fatal(r.Msg)
	}
	os.Rename(drv[1]+"-out", drv[1])
	wait(t, a, r, "done")
	same(t, before, snapshot(t, root))
}

// 손상된 묶음은 잘못된 파일을 만들지 않고, 나머지는 살린다.
func TestCorruption(t *testing.T) {
	a, root, drv := setup(t)
	fill(t, root)
	before := snapshot(t, root)
	e, _ := a.register(drv[0])
	j, err := a.createBackup(a.cfg.Root, "거래처 A/001_제품_260101", "all", e, nil)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
	zs, _ := filepath.Glob(filepath.Join(drv[0], "SIDBackup", "*", "*.zip"))
	for _, z := range zs {
		b, _ := os.ReadFile(z)
		for i := len(b) / 3; i < len(b)/3+64; i++ {
			b[i] ^= 0xff
		}
		os.WriteFile(z, b, 0o644)
	}
	dst := t.TempDir()
	a.mu.Lock()
	r := a.addJob(&Job{Type: "restore", Arch: j.Arch, target: dst})
	a.mu.Unlock()
	wait(t, a, r, "done", "error")
	if len(r.Report) == 0 {
		t.Error("손상을 알리지 않음")
	}
	got := snapshot(t, dst)
	for k, v := range got {
		if before[k] != v {
			t.Error("잘못된 파일이 복원됨", k)
		}
	}
	t.Logf("원본 %d개 중 %d개 복원, 알림 %d개", len(before), len(got), len(r.Report))
}

func TestCancelAndContinue(t *testing.T) {
	a, root, drv := setup(t)
	fill(t, root)
	before := snapshot(t, root)
	e, _ := a.register(drv[0])
	j, _ := a.createBackup(a.cfg.Root, "거래처 A/001_제품_260101", "all", e, nil)
	time.Sleep(700 * time.Millisecond)
	j.cancel()
	wait(t, a, j, "canceled", "done")
	a.mu.Lock()
	k := a.addJob(&Job{Type: "backup", Arch: j.Arch, disk: e})
	a.mu.Unlock()
	wait(t, a, k, "done")
	dst := t.TempDir()
	a.mu.Lock()
	r := a.addJob(&Job{Type: "restore", Arch: j.Arch, target: dst})
	a.mu.Unlock()
	wait(t, a, r, "done")
	same(t, before, snapshot(t, dst))
}

func TestSettingsAndSafety(t *testing.T) {
	yes, no, d := true, false, 10
	c := Config{Folders: map[string]Settings{"": {Days: &d}, "A": {Pinned: &yes}, "A/p/x": {Pinned: &no}}}
	if !c.effective("A/p").Pinned || c.effective("A/p/x/y").Pinned || c.effective("AB").Pinned || c.effective("A").Days != 10 {
		t.Error("설정 이어받기 오류")
	}
	for _, s := range []string{"../x", "/etc", "a/../../b", `a\b`, "C:/x", ""} {
		if safeRel(s) {
			t.Error("위험한 경로 통과", s)
		}
	}
	bad, _ := json.Marshal(Archive{ID: "x", Root: t.TempDir(), Rel: "a", Bundles: []*Bundle{{Name: "b", Files: []*Entry{{Rel: "../../evil"}}}}})
	p := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(p, bad, 0o644)
	if _, err := loadArchive(p); err == nil {
		t.Error("위험한 목록 통과")
	}
}

// PC에서 MKV로 줄이기: 외장 디스크 없이 줄이고, 승인 후 지우고, 되살린다.
func TestShrinkOnPC(t *testing.T) {
	a, root, _ := setup(t)
	fill(t, root)
	before := snapshot(t, root)
	j, err := a.createBackup(a.cfg.Root, "거래처 A/001_제품_260101", "mkv", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
	ar := a.arch(j.Arch)
	n := 0
	for _, b := range ar.Bundles {
		for _, e := range b.Files {
			n++
			if e.Method == "store" {
				t.Error("줄지 않은 파일이 담김", e.Rel)
			}
		}
	}
	if n != 59 {
		t.Error("줄인 파일 수", n)
	}
	p, err := a.deletePlan(ar.ID)
	if err != nil || p.Files != n {
		t.Fatal(p, err)
	}
	if _, _, err := a.deleteFiles(ar.ID, p.Token); err != nil {
		t.Fatal(err)
	}
	r, _ := buildScan(root, "", &a.cfg, time.Now())
	if r.Files != len(before)-n {
		t.Error("보관 폴더가 검사에 잡힘", r.Files)
	}
	a.mu.Lock()
	k := a.addJob(&Job{Type: "restore", Arch: ar.ID})
	a.mu.Unlock()
	wait(t, a, k, "done")
	got := snapshot(t, root)
	for f := range got {
		if strings.HasPrefix(f, pcFolder) {
			delete(got, f)
		}
	}
	same(t, before, got)
}

func opt(f func(*Options)) *Options { o := stdOptions(); f(o); return o }

// 상세 설정 조합마다 백업, 승인 삭제, 복원이 원본과 같은지 본다.
func TestOptions(t *testing.T) {
	cases := map[string]*Options{
		"표준":        stdOptions(),
		"모두 폴더 그대로": opt(func(o *Options) { o.Scope, o.Form = "a", "f" }),
		"원본 그대로 폴더": opt(func(o *Options) { o.Scope, o.Form, o.Seq, o.Alp, o.Dep, o.One = "a", "f", "o", "o", "o", "o" }),
		"JXL 하나로":   opt(func(o *Options) { o.Scope, o.Unit, o.Split, o.Seq, o.Alp, o.Dep = "a", "p", "n", "x", "x", "x" }),
		"작게 나누기":    opt(func(o *Options) { o.Split, o.SplitGB = "s", .1 }),
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			a, root, drv := setup(t)
			fill(t, root)
			before := snapshot(t, root)
			e, _ := a.register(drv[0])
			j, err := a.createBackup(a.cfg.Root, "거래처 A/001_제품_260101", "all", e, o)
			if err != nil {
				t.Fatal(err)
			}
			wait(t, a, j, "done")
			ar := a.arch(j.Arch)
			if len(ar.Skipped) > 0 {
				t.Fatal(ar.Skipped)
			}
			meth := map[string]int{}
			for _, b := range ar.Bundles {
				if b.Folder != (o.Form == "f") {
					t.Error("저장 형태가 다름")
				}
				for _, f := range b.Files {
					meth[f.Method]++
					if o.keeps(f.Kind) {
						t.Error("남길 파일이 백업됨", f.Rel)
					}
				}
			}
			if o.Seq == "o" && meth["store"] != len(before) || o.Seq == "x" && (meth["jxl"] < 50 || meth["mkv"] > 0) || o.Seq == "m" && meth["mkv"] != 29 {
				t.Error("압축 방식이 설정과 다름", meth)
			}
			same(t, before, snapshot(t, root))
			p, err := a.deletePlan(ar.ID)
			if err != nil || p.Files == 0 {
				t.Fatal(p, err)
			}
			if _, _, err := a.deleteFiles(ar.ID, p.Token); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(root, "거래처 A", "001_제품_260101")
			for _, f := range []string{"scene.max", "maps/tex_0001.jpg"} {
				if _, err := os.Stat(filepath.Join(base, f)); (err == nil) != (o.Scope == "w") {
					t.Error("작업파일 처리가 다름", f, err)
				}
			}
			if st, err := os.Stat(filepath.Join(base, "render")); err != nil || !st.IsDir() {
				t.Error("빈 폴더가 남아야 함")
			}
			list, err := os.ReadFile(filepath.Join(base, listName))
			if err != nil || !strings.Contains(string(list), "-render\r\n  |- ") || !strings.Contains(string(list), "씬_0000.png ~ 씬_0029.png (29개)") {
				t.Errorf("보관목록 %v\n%s", err, list)
			}
			a.mu.Lock()
			r := a.addJob(&Job{Type: "restore", Arch: ar.ID, what: "a"})
			a.mu.Unlock()
			wait(t, a, r, "done")
			got := snapshot(t, root)
			for f := range got {
				if strings.HasPrefix(f, pcFolder) {
					delete(got, f)
				}
			}
			same(t, before, got) // 보관목록.txt 도 사라져야 같아진다
			if len(a.hist) != 3 || a.hist[2].Kind != "restore" || a.hist[0].State != "done" {
				t.Error("이력", len(a.hist))
			}
		})
	}
}

func TestRestoreChoices(t *testing.T) {
	a, root, drv := setup(t)
	fill(t, root)
	e, _ := a.register(drv[0])
	j, err := a.createBackup(a.cfg.Root, "거래처 A/001_제품_260101", "all", e, opt(func(o *Options) { o.Scope = "a" }))
	if err != nil {
		t.Fatal(err)
	}
	wait(t, a, j, "done")
	run := func(x *Job) []string {
		dst := t.TempDir()
		x.Type, x.Arch, x.target = "restore", j.Arch, dst
		a.mu.Lock()
		a.addJob(x)
		a.mu.Unlock()
		wait(t, a, x, "done")
		var l []string
		for k := range snapshot(t, dst) {
			l = append(l, strings.TrimPrefix(k, "거래처 A/001_제품_260101/"))
		}
		return l
	}
	if l := run(&Job{what: "w"}); len(l) != 1 || l[0] != "scene.max" {
		t.Error("작업파일만", l)
	}
	if l := run(&Job{what: "s"}); len(l) != 59 {
		t.Error("시퀀스만", len(l))
	}
	if l := run(&Job{what: "s", from: 3, to: 5}); len(l) != 12 {
		t.Error("프레임 구간", l)
	}
	if l := run(&Job{what: "p", picks: []string{"거래처 A/001_제품_260101/maps"}}); len(l) != 1 {
		t.Error("직접 고르기", l)
	}
	l := run(&Job{what: "s", keepMKV: true})
	for _, f := range l {
		if !strings.HasSuffix(f, ".mkv") {
			t.Error("MKV 그대로", f)
		}
	}
	if len(l) != 4 {
		t.Error("MKV 수", l)
	}
	// 다른 폴더에 복원할 때 이미 있는 파일은 건너뛰기
	dst := t.TempDir()
	p := filepath.Join(dst, "거래처 A", "001_제품_260101", "scene.max")
	put(t, p, []byte("다른 내용"), 5)
	x := &Job{Type: "restore", Arch: j.Arch, target: dst, what: "w", skipDup: true}
	a.mu.Lock()
	a.addJob(x)
	a.mu.Unlock()
	wait(t, a, x, "done")
	if b, _ := os.ReadFile(p); string(b) != "다른 내용" {
		t.Error("건너뛰어야 할 파일을 바꿈")
	}
}

func TestEstimateAndThumb(t *testing.T) {
	a, root, _ := setup(t)
	fill(t, root)
	for i := 0; ; i++ {
		e, err := a.estimate(a.cfg.Root, "거래처 A/001_제품_260101")
		if err != nil {
			t.Fatal(err)
		}
		if e.Ready {
			if x := e.Types; x["seq"].Files != 29 || x["alp"].Files != 10 || x["dep"].Files != 20 || x["wrk"].Files != 2 || x["seq"].M <= 0 || x["seq"].M >= .9 || x["one"].X <= 0 {
				b, _ := json.Marshal(e)
				t.Error(string(b))
			}
			break
		}
		if i > 300 {
			t.Fatal("시간 초과")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st, err := os.Stat(a.projThumb(a.cfg.Root, "거래처 A/001_제품_260101")); err != nil || st.Size() < 500 {
		t.Error("썸네일", err)
	}
}

func TestUpdate(t *testing.T) {
	if !newer("0.10.0", "0.9.9") || newer("0.2.0", "0.2.0") || newer("0.1.9", "0.2.0") {
		t.Error("버전 비교")
	}
	js := `[{"tag_name":"v9.0.0","assets":[{"name":"SID-Backup.exe","digest":"sha256:ab","browser_download_url":"https://evil.example/SID-Backup.exe","size":1}]},
	{"tag_name":"v8.0.0","assets":[{"name":"SID-Backup.exe","digest":null,"browser_download_url":"` + updPath + `v8/SID-Backup.exe","size":1}]},
	{"tag_name":"v7.0.0","body":"x","assets":[{"name":"SID-Backup.exe","digest":"sha256:ab","browser_download_url":"` + updPath + `v7/SID-Backup.exe","size":1}]}]`
	l, err := parseReleases(strings.NewReader(js))
	if err != nil || len(l) != 1 || l[0].Version != "7.0.0" || l[0].digest != "ab" {
		t.Error("출처나 지문이 확인되지 않은 파일을 받음", l, err)
	}
}
