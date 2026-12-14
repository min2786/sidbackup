package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"
	"unsafe"
)

type Mount struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	FS    string `json:"fs"`
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
	Disk  string `json:"disk"`  // 등록된 디스크면 ID
	Label string `json:"label"` // SID-01 등
	Bad   string `json:"bad"`   // 쓸 수 없는 이유
	PC    bool   `json:"pc"`    // 외장이 아니라 PC 안의 보관 폴더
}

type Job struct {
	ID     string   `json:"id"`
	Type   string   `json:"type"` // backup, restore, copy
	Arch   string   `json:"arch"`
	Title  string   `json:"title"`
	State  string   `json:"state"` // queued running waiting done error canceled
	Msg    string   `json:"msg"`
	Done   int64    `json:"done"`
	Total  int64    `json:"total"`
	Paused bool     `json:"paused"`
	Auto   bool     `json:"auto"` // 렌더 때문에 자동 일시정지
	Pick   bool     `json:"pick"` // 디스크를 골라야 함
	Report []string `json:"report"`

	Disks []string `json:"disks"` // 복원에 필요한 디스크 순서
	Cur   string   `json:"cur"`   // 지금 필요한 디스크
	End   string   `json:"end"`   // 끝난 뒤 할 일
	Root  string   `json:"root"`
	Fin   string   `json:"fin"` // 복원한 뒤 열 것

	Scenes []*Scene `json:"scenes,omitempty"` // 용량 줄이기: 씬별 상태
	Frame  int      `json:"frame"`
	Frames int      `json:"frames"`
	Check  bool     `json:"check"` // 원본과 같은지 확인하는 중

	disk, prefix, target string
	what                 string
	picks                []string
	from, to             int
	keepMKV, skipDup     bool
	drop                 bool // 되돌린 뒤 줄인 파일 지우기
	files                int
	start                time.Time
	log                  []Pair
	ctx                  context.Context
	cancel               context.CancelFunc
	lastCheck            time.Time
}

func (j *Job) active() bool {
	return j.State == "queued" || j.State == "running" || j.State == "waiting"
}

func (a *App) addJob(j *Job) *Job { // a.mu 필요
	j.ID, j.State, j.Report = newID(), "queued", []string{}
	if ar := a.archives[j.Arch]; ar != nil {
		j.Root = ar.Root
	}
	j.ctx, j.cancel = context.WithCancel(context.Background())
	a.jobs = append(a.jobs, j)
	a.queue <- j
	return j
}

func (a *App) worker() {
	for j := range a.queue {
		if j.ctx.Err() != nil {
			continue
		}
		a.set(j, func() { j.State, j.start = "running", time.Now(); j.step("시작") })
		a.logf("[%s] %s 시작", j.Type, j.Title)
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					a.logf("[%s] %s 멈춤: %v\n%s", j.Type, j.Title, r, debug.Stack())
					err = fmt.Errorf("프로그램 오류로 멈췄습니다. 로그를 보내 주세요: %v", r)
				}
			}()
			switch j.Type {
			case "backup":
				err = a.runBackup(j)
			case "shrink":
				err = a.runShrink(j)
			case "restore":
				err = a.runRestore(j)
			case "copy":
				err = a.runCopy(j)
			}
		}()
		a.set(j, func() {
			j.Pick = false
			switch {
			case j.ctx.Err() != nil:
				j.State, j.Msg = "canceled", "중지했습니다"
			case err != nil:
				j.State, j.Msg = "error", err.Error()
			default:
				j.State, j.Done = "done", j.Total
				if len(j.Report) > 0 {
					j.Msg = fmt.Sprintf("끝났지만 확인할 파일이 %d개 있습니다", len(j.Report))
				} else {
					j.Msg = "모두 끝났습니다"
				}
			}
			j.step(j.Msg)
			a.jobHist(j)
			j.cancel()
		})
		if j.Type == "restore" && j.State == "done" && j.Fin != "" {
			a.openResult(j)
		}
		a.logf("[%s] %s %s: %s (%s, %s)", j.Type, j.Title, j.State, j.Msg, human(uint64(j.Total)), time.Since(j.start).Round(time.Second))
		for i, r := range j.Report {
			if i == 50 {
				a.logf("  … 확인할 파일 %d개 더", len(j.Report)-50)
				break
			}
			a.logf("  확인할 파일: %s", r)
		}
	}
}

func (j *Job) step(msg string) { // a.mu 필요
	if n := len(j.log); msg != "" && n < 300 && (n == 0 || j.log[n-1].V != msg) {
		j.log = append(j.log, Pair{time.Now().Format("15:04"), msg})
	}
}

func (a *App) set(j *Job, f func()) { a.mu.Lock(); defer a.mu.Unlock(); f() }

// gate: 중지와 일시정지 처리. 긴 작업 중간중간 부른다.
func (a *App) gate(j *Job) error {
	for {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		if time.Since(j.lastCheck) > 10*time.Second {
			a.mu.Lock()
			off := a.cfg.NoPause
			a.mu.Unlock()
			r := !off && renderRunning()
			j.lastCheck = time.Now()
			a.set(j, func() { j.Auto = r })
		}
		a.mu.Lock()
		p := j.Paused || j.Auto
		a.mu.Unlock()
		if !p {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (a *App) add(j *Job, n int64) { a.set(j, func() { j.Done += n }) }

type ctlReader struct {
	a *App
	j *Job
	r io.Reader
	n bool // 진행률에 더할지
}

func (c ctlReader) Read(p []byte) (int, error) {
	if err := c.a.gate(c.j); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	if c.n {
		c.a.add(c.j, int64(n))
	}
	return n, err
}

func (a *App) hashFile(j *Job, path string, count bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(struct{ io.Writer }{h}, ctlReader{a, j, f, count}, make([]byte, 1<<20)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hashDisk: 캐시를 거치지 않고 디스크에서 다시 읽어 해시를 구한다.
func (a *App) hashDisk(j *Job, path string) (string, error) {
	f, err := openUncached(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	const sz = 1 << 20
	b := make([]byte, sz+4096)
	off := int(-uintptr(unsafe.Pointer(&b[0])) & 4095)
	b = b[off : off+sz]
	h := sha256.New()
	for {
		if err := a.gate(j); err != nil {
			return "", err
		}
		n, err := f.Read(b)
		h.Write(b[:n])
		if err == io.EOF || (err == nil && n < sz) {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
}

// ── 디스크 ─────────────────────────────

// 시험에서 외장 디스크를 흉내 낼 때만 쓴다
var (
	testMounts func() []Mount
	testSpace  func(string) (uint64, bool)
)

func freeOf(p string) uint64 {
	if testSpace != nil {
		if f, ok := testSpace(p); ok {
			return f
		}
	}
	f, _ := spaceOf(p)
	return f
}

func diskFile(m string) string { return filepath.Join(m, ".sidbackup", "disk.json") }

func (a *App) mounts() []Mount {
	ms := listMounts()
	if testMounts != nil {
		ms = testMounts()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range ms {
		m := &ms[i]
		if b, err := os.ReadFile(diskFile(m.Path)); err == nil {
			var d Disk
			if json.Unmarshal(b, &d) == nil && safeName(d.ID) {
				m.Disk, m.Label = d.ID, d.Label
				k := a.cfg.Disks[d.ID]
				if k == nil {
					k = &Disk{ID: d.ID, Label: d.Label}
					a.cfg.Disks[d.ID] = k
				}
				m.Label = k.Label
				k.Free, k.Total, k.Seen = m.Free, m.Total, time.Now().Format("2006-01-02")
			}
		}
		if testMounts == nil && sameVolume(m.Path, a.cfg.Root) {
			m.Bad = "작업 폴더가 있는 디스크입니다"
		} else if strings.HasPrefix(strings.ToUpper(m.FS), "FAT") {
			m.Bad = "FAT32라서 4GB 넘는 파일을 담지 못합니다. NTFS로 포맷해 주세요"
		}
	}
	if d := a.cfg.Disks[a.cfg.PCDisk]; d != nil {
		d.Free, d.Total = spaceOf(a.cfg.PCDir)
		d.Seen = time.Now().Format("2006-01-02")
		ms = append(ms, Mount{Path: a.cfg.PCDir, Name: "이 PC", Disk: d.ID, Label: d.Label, Free: d.Free, Total: d.Total, PC: true})
	}
	return ms
}

// pcDisk: 처음 쓸 때 작업 폴더 안에 보관 폴더를 만든다. a.mu 필요
func (a *App) pcDisk() (string, error) {
	if a.cfg.PCDisk == "" {
		dir := filepath.Join(a.cfg.Root, pcFolder)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		d := &Disk{ID: newID(), Label: "이 PC"}
		a.cfg.PCDisk, a.cfg.PCDir, a.cfg.Disks[d.ID] = d.ID, dir, d
	}
	return a.cfg.PCDisk, a.saveCfg()
}

func (a *App) mountOf(ids ...string) (string, string) {
	for _, m := range a.mounts() {
		for _, id := range ids {
			if m.Disk != "" && m.Disk == id {
				return m.Path, id
			}
		}
	}
	return "", ""
}

func (a *App) register(path string) (string, error) {
	for _, m := range a.mounts() {
		if m.Path != path {
			continue
		}
		if m.Bad != "" {
			return "", errors.New(m.Bad)
		}
		if m.Disk != "" {
			return m.Disk, nil
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		n := 1
		for used := true; used; n++ {
			used = false
			for _, d := range a.cfg.Disks {
				used = used || d.Label == fmt.Sprintf("SID-%02d", n)
			}
			if !used {
				break
			}
		}
		d := &Disk{ID: newID(), Label: fmt.Sprintf("SID-%02d", n), Total: m.Total, Free: m.Free, Seen: time.Now().Format("2006-01-02")}
		if err := writeJSON(diskFile(path), d); err != nil {
			return "", fmt.Errorf("디스크에 쓸 수 없습니다: %w", err)
		}
		a.cfg.Disks[d.ID] = d
		return d.ID, a.saveCfg()
	}
	return "", errors.New("디스크를 찾을 수 없습니다")
}

func (a *App) label(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d := a.cfg.Disks[id]; d != nil {
		return d.Label
	}
	return "모르는 디스크"
}

func (a *App) wait(j *Job, msg string, pick bool) error {
	a.set(j, func() { j.State, j.Msg, j.Pick = "waiting", msg, pick; j.step(msg) })
	select {
	case <-j.ctx.Done():
		return j.ctx.Err()
	case <-time.After(time.Second):
		return nil
	}
}
func (a *App) running(j *Job, msg string) {
	a.set(j, func() { j.State, j.Msg, j.Pick = "running", msg, false; j.step(msg) })
}

// ── 백업 ─────────────────────────────

func planBundles(cfg *Config, files []*Entry, opt *Options) []*Bundle {
	rank := func(e *Entry) int {
		if e.Kind == "work" && (opt == nil || opt.Unit != "p") {
			return 0
		}
		return 1
	}
	sort.SliceStable(files, func(i, j int) bool {
		x, y := files[i], files[j]
		if rank(x) != rank(y) {
			return rank(x) < rank(y)
		}
		if dx, dy := relDir(x.Rel), relDir(y.Rel); dx != dy {
			return dx < dy
		}
		return x.Rel < y.Rel
	})
	var out []*Bundle
	var cur *Bundle
	push := func() {
		if cur != nil && len(cur.Files) > 0 {
			cur.Name = fmt.Sprintf("bundle-%04d.zip", len(out)+1)
			if opt != nil && opt.Form == "f" {
				cur.Name, cur.Folder = "files", true
			}
			out = append(out, cur)
		}
		cur = &Bundle{}
	}
	push()
	for i := 0; i < len(files); {
		k, total := i, int64(0)
		for k < len(files) && relDir(files[k].Rel) == relDir(files[i].Rel) && rank(files[k]) == rank(files[i]) {
			total += files[k].Size
			k++
		}
		limit := int64(max(0.1, cfg.effective(relDir(files[i].Rel)).BundleGB) * 1e9)
		seqMax, whole := int64(200e9), false
		if opt != nil && opt.Form == "z" {
			whole = opt.Unit == "p"
			switch {
			case opt.Split == "s":
				limit = int64(opt.SplitGB * 1e9)
				seqMax = limit
			case opt.Split == "n":
				limit = 1 << 60
			case whole:
				limit = 50e9
			}
		}
		if !whole && cur.Raw > 0 && (cur.Raw+total > limit || cur.Raw >= 1e9 || rank(cur.Files[0]) != rank(files[i])) {
			push()
		}
		unit := func(e *Entry) string {
			if key, _, ok := seqKey(e.Rel); ok && e.Kind == "render" {
				return key
			}
			return e.Rel
		}
		for i < k { // 시퀀스는 한 묶음에 통째로(200GB 까지)
			n, sz := i, int64(0)
			for n < k && unit(files[n]) == unit(files[i]) && (n == i || sz+files[n].Size <= max(limit, seqMax)) {
				sz += files[n].Size
				n++
			}
			if cur.Raw > 0 && cur.Raw+sz > limit {
				push()
			}
			cur.Files = append(cur.Files, files[i:n]...)
			cur.Raw += sz
			i = n
		}
	}
	push()
	return out
}

func (a *App) createBackup(root, rel, mode, diskID string, opt *Options) (*Job, error) {
	if !safeRel(rel) || (mode != "render" && mode != "cache" && mode != "all" && mode != "mkv") || (opt != nil && !opt.valid()) {
		return nil, errors.New("잘못된 요청입니다")
	}
	if opt != nil && opt.Place == "c" {
		j, _, err := a.createShrink(root, rel, opt)
		return j, err
	}
	files, warn, err := listFiles(root, rel)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if mode == "mkv" {
		if diskID, err = a.pcDisk(); err != nil {
			return nil, err
		}
	}
	var sel []*Entry
	var total int64
	copies := 1
	for _, f := range files {
		eff := a.cfg.at(root).effective(relDir(f.Rel))
		if mode == "mkv" {
			if eff.Pinned || f.Kind != "render" || !strings.EqualFold(filepath.Ext(f.Rel), ".png") {
				continue
			}
			sel = append(sel, f)
			total += f.Size
			continue // 사본은 줄인 것 하나. 원본도 PC에 하나뿐이었다
		}
		if eff.Pinned || (mode != "all" && f.Kind != mode) {
			continue
		}
		if opt != nil {
			if !opt.keeps(f.Kind) {
				sel = append(sel, f)
				total += f.Size
			}
			continue
		}
		sel = append(sel, f)
		total += f.Size
		copies = max(copies, eff.Copies)
		if eff.Copies == 0 && f.Kind != "render" && f.Kind != "cache" {
			copies = max(copies, 2)
		}
	}
	if len(sel) == 0 {
		return nil, errors.New(rel + ": 백업할 파일이 없습니다(고정된 폴더는 건너뜁니다)")
	}
	ar := &Archive{ID: newID(), Title: rel, Root: root, Rel: rel, Mode: mode, Created: time.Now(), Copies: copies, Skipped: warn, Bundles: planBundles(a.cfg.at(root), sel, opt), Opt: opt}
	ar.Dir = niceDir(rel, ar.ID)
	if err := a.saveArchive(ar); err != nil {
		return nil, err
	}
	a.archives[ar.ID] = ar
	return a.addJob(&Job{Type: "backup", Arch: ar.ID, Title: rel, disk: diskID, Total: total * 2, End: func() string {
		if opt != nil {
			return opt.End
		}
		return ""
	}()}), nil
}

func (a *App) arch(id string) *Archive { a.mu.Lock(); defer a.mu.Unlock(); return a.archives[id] }

func (a *App) runBackup(j *Job) error {
	ar := a.arch(j.Arch)
	var base int64
	for i := range ar.Bundles {
		b := ar.Bundles[i]
		if b.Done {
			base += b.Raw * 2
			a.set(j, func() { j.Done = base })
			continue
		}
		need := uint64(float64(b.Raw)*1.02) + 100<<20
		if a.ffmpeg != "" {
			need = uint64(float64(b.Raw)*1.5) + 100<<20
		}
		lastErr, tries := "", 0
		for {
			a.mu.Lock()
			disk := j.disk
			a.mu.Unlock()
			mount, _ := a.mountOf(disk)
			switch {
			case mount == "" && disk == "":
				if err := a.wait(j, lastErr+"다음 디스크를 넣고 선택해 주세요", true); err != nil {
					return err
				}
				continue
			case mount == "":
				if err := a.wait(j, lastErr+a.label(disk)+" 디스크를 넣어주세요. 다른 디스크를 쓰려면 아래에서 고르세요", true); err != nil {
					return err
				}
				continue
			}
			if testMounts == nil && sameVolume(mount, ar.Root) {
				if err := a.wait(j, "백업할 폴더가 있는 디스크입니다. 다른 디스크를 선택해 주세요", true); err != nil {
					return err
				}
				continue
			}
			if free := freeOf(mount); free < need {
				if err := a.wait(j, fmt.Sprintf("%s 디스크에 빈 공간이 부족합니다(약 %s 필요). 다음 디스크를 넣고 선택해 주세요", a.label(disk), human(need)), true); err != nil {
					return err
				}
				continue
			}
			a.running(j, fmt.Sprintf("%s 디스크에 묶음 %d/%d 저장 중", a.label(disk), i+1, len(ar.Bundles)))
			a.set(j, func() { j.Done = base })
			err := a.writeBundle(j, ar, i, mount, disk)
			if err == nil {
				break
			}
			if j.ctx.Err() != nil {
				return err
			}
			a.logf("묶음 저장 실패 %s %s: %v", ar.Title, b.Name, err)
			if tries++; tries >= 3 {
				return fmt.Errorf("저장을 이어갈 수 없습니다. 보관함에서 이어하기를 눌러 주세요: %w", err)
			}
			lastErr = "저장하지 못했습니다(" + err.Error() + "). "
			a.set(j, func() {
				if j.disk == disk {
					j.disk = ""
				}
			})
		}
		base += b.Raw * 2
		a.set(j, func() { j.Done = base })
	}
	a.mu.Lock()
	j.Report = append(j.Report, ar.Skipped...)
	a.mu.Unlock()
	a.makeThumbs(ar)
	return nil
}

func human(n uint64) string {
	f := float64(n)
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if f < 1000 {
			return fmt.Sprintf("%.1f%s", f, u)
		}
		f /= 1000
	}
	return fmt.Sprintf("%.2fTB", f)
}

func srcPath(ar *Archive, e *Entry) string { return filepath.Join(ar.Root, filepath.FromSlash(e.Rel)) }
func bundlePath(mount string, ar *Archive, b *Bundle) string {
	if ar.Mode == modeIn {
		return ar.Root
	}
	return filepath.Join(mount, "SIDBackup", ar.dir(), b.Name)
}

func (a *App) writeBundle(j *Job, ar *Archive, idx int, mount, disk string) (err error) {
	old := ar.Bundles[idx]
	nb := &Bundle{Name: old.Name, Raw: old.Raw, Folder: old.Folder}
	var skipped []string
	skip := func(e *Entry, why any) { skipped = append(skipped, fmt.Sprintf("%s: %v", e.Rel, why)) }

	tmp := filepath.Join(mount, ".sidbackup", "tmp", ar.ID)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dst := bundlePath(mount, ar, old)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	// 1. 원본 해시
	var files []*Entry
	for _, o := range old.Files {
		e := &Entry{Rel: o.Rel, Kind: o.Kind, Method: "store", Member: "files/" + o.Rel}
		if nb.Folder {
			e.Member = o.Rel
		}
		st, err := os.Lstat(srcPath(ar, e))
		if err != nil || !st.Mode().IsRegular() {
			skip(e, "원본을 읽을 수 없습니다")
			continue
		}
		e.Size, e.MTime = st.Size(), st.ModTime().UnixNano()
		if e.SHA, err = a.hashFile(j, srcPath(ar, e), true); err != nil {
			if j.ctx.Err() != nil {
				return err
			}
			skip(e, err)
			continue
		}
		files = append(files, e)
	}

	// 2. 이미지 무손실 압축. 풀어서 픽셀이 같은 것만 채택하고 나머지는 원본 그대로 담는다.
	if ar.Mode == "mkv" && a.ffmpeg == "" {
		return errors.New("ffmpeg 파일이 없어 줄일 수 없습니다")
	}
	members, err := a.compress(j, ar, nb, files, tmp)
	if err != nil {
		return err
	}

	// 3. 저장. ZIP 하나로 묶거나(기본), 폴더 그대로 둔다.
	part, ok := dst+".part", nb.Folder
	var f *os.File
	var zw *zip.Writer
	h := sha256.New()
	if !nb.Folder {
		if f, err = os.Create(part); err != nil {
			return err
		}
		defer func() {
			if !ok {
				f.Close()
				os.Remove(part)
			}
		}()
		zw = zip.NewWriter(io.MultiWriter(f, h))
	}
	put := func(name string, mod time.Time, src io.Reader) (string, error) {
		if nb.Folder {
			p, err := a.putFile(j, dst, name, mod, src)
			if err == nil {
				nb.Parts = append(nb.Parts, p)
				nb.Size += p.Size
			}
			return p.SHA, err
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: mod})
		if err != nil {
			return "", err
		}
		eh := sha256.New()
		_, err = io.CopyBuffer(io.MultiWriter(w, eh), src, make([]byte, 1<<20))
		return hex.EncodeToString(eh.Sum(nil)), err
	}
	if ar.Mode == "mkv" { // 줄지 않은 파일은 건드리지 않고 그대로 둔다
		kept := files[:0]
		for _, e := range files {
			if e.Method != "store" {
				kept = append(kept, e)
			}
		}
		files = kept
	}
	for _, e := range files {
		if e.Method != "store" {
			continue
		}
		s, err := os.Open(srcPath(ar, e))
		if err != nil {
			skip(e, err)
			e.Method = ""
			continue
		}
		got, err := put(e.Member, time.Unix(0, e.MTime), ctlReader{a, j, s, true})
		s.Close()
		if err != nil {
			return err
		}
		if got != e.SHA {
			skip(e, "백업하는 동안 파일이 바뀌었습니다")
			e.Method = ""
		}
	}
	for _, m := range members {
		s, err := os.Open(filepath.Join(tmp, m.tmp))
		if err != nil {
			return err
		}
		got, err := put(m.name, time.Now(), ctlReader{a, j, s, false})
		s.Close()
		if err != nil {
			return err
		}
		want, err := a.hashFile(j, filepath.Join(tmp, m.tmp), false)
		if err != nil || want != got {
			return errors.New("임시 파일이 손상되었습니다")
		}
	}
	for _, e := range files {
		if e.Method == "" {
			continue
		}
		st, err := os.Lstat(srcPath(ar, e))
		if err != nil || st.Size() != e.Size || st.ModTime().UnixNano() != e.MTime {
			skip(e, "백업하는 동안 파일이 바뀌었습니다")
			continue
		}
		nb.Files = append(nb.Files, e)
	}
	if ar.Mode == "mkv" {
		nb.Raw = 0
		for _, e := range nb.Files {
			nb.Raw += e.Size
		}
	}
	if !nb.Folder {
		mb, err := json.Marshal(nb)
		if err != nil {
			return err
		}
		if _, err := put("_sid/manifest.json", time.Now(), strings.NewReader(string(mb))); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		if err := f.Sync(); err != nil {
			return err
		}
		st, err := f.Stat()
		if err != nil {
			return err
		}
		nb.Size = st.Size()
		if err := f.Close(); err != nil {
			return err
		}

		// 4. 디스크에서 다시 읽어 대조
		nb.SHA = hex.EncodeToString(h.Sum(nil))
		a.running(j, fmt.Sprintf("%s 디스크에서 다시 읽어 확인 중 (묶음 %d/%d)", a.label(disk), idx+1, len(ar.Bundles)))
		got, err := a.hashDisk(j, part)
		if err != nil {
			return err
		}
		if got != nb.SHA {
			return errors.New("저장한 내용이 원본과 다릅니다. 디스크 상태를 확인해 주세요")
		}
		if z, err := zip.OpenReader(part); err != nil {
			return err
		} else {
			z.Close()
		}
		os.Remove(dst)
		if err := os.Rename(part, dst); err != nil {
			return err
		}
		ok = true
	}
	nb.Done, nb.Disks = true, []string{disk}

	a.mu.Lock()
	defer a.mu.Unlock()
	ar.Bundles[idx] = nb
	ar.Skipped = append(ar.Skipped, skipped...)
	if err := a.saveArchive(ar); err != nil {
		ar.Bundles[idx] = old
		return err
	}
	// 디스크마다 목록을 남겨 PC가 고장 나도 복원할 수 있게 한다
	return writeJSON(filepath.Join(mount, ".sidbackup", "catalog", ar.ID+".json"), ar)
}

// putFile: 폴더 그대로 저장. 쓰고 나서 디스크에서 다시 읽어 확인한다.
func (a *App) putFile(j *Job, dir, name string, mod time.Time, src io.Reader) (p Part, err error) {
	dst := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return p, err
	}
	tmp := dst + ".part"
	w, err := os.Create(tmp)
	if err != nil {
		return p, err
	}
	h := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(w, h), src, make([]byte, 1<<20))
	if err == nil {
		err = w.Sync()
	}
	if e := w.Close(); err == nil {
		err = e
	}
	p = Part{Name: name, Size: n, SHA: hex.EncodeToString(h.Sum(nil))}
	if err == nil {
		var got string
		if got, err = a.hashDisk(j, tmp); err == nil && got != p.SHA {
			err = errors.New("저장한 내용이 원본과 다릅니다. 디스크 상태를 확인해 주세요")
		}
	}
	if err == nil {
		os.Chtimes(tmp, mod, mod)
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return p, err
}

type member struct{ tmp, name string } // 임시 파일 이름, 묶음 안 이름

func (a *App) compress(j *Job, ar *Archive, nb *Bundle, files []*Entry, tmp string) (members []member, err error) {
	if a.ffmpeg == "" {
		return nil, nil
	}
	used := map[string]bool{}
	for _, e := range files {
		used[strings.ToLower(e.Member)] = true
	}
	// 폴더 그대로 저장할 때는 알아보기 쉬운 이름으로 원래 폴더에 둔다
	nameOf := func(tmpName, dir, nice string) string {
		if !nb.Folder {
			return "_sid/" + tmpName
		}
		for ext, n := filepath.Ext(tmpName), 0; ; n++ {
			c := nice + ext
			if n > 0 {
				c = fmt.Sprintf("%s (%d)%s", nice, n, ext)
			}
			if dir != "" {
				c = dir + "/" + c
			}
			if k := strings.ToLower(c); !used[k] && !(ar.Mode == modeIn && exists(filepath.Join(ar.Root, filepath.FromSlash(c)))) {
				used[k] = true
				return c
			}
		}
	}
	metaIdx := map[string]int{}
	metaOf := func(m *PngMeta) int {
		k := fmt.Sprint(m.W, m.H, m.Depth, m.Color, sum(append(append([]byte{}, m.Pre...), m.Post...)), len(m.Pre))
		i, ok := metaIdx[k]
		if !ok {
			i = len(nb.Metas)
			metaIdx[k] = i
			nb.Metas = append(nb.Metas, *m)
		}
		return i
	}
	type cand struct {
		e   *Entry
		m   *PngMeta
		key string
		num int
		md  string
	}
	var seqs, singles []cand
	for _, e := range files {
		if !strings.EqualFold(filepath.Ext(e.Rel), ".png") && !(isExt(e.Rel) && a.ffx != "") {
			continue
		}
		a.mu.Lock()
		md := a.cfg.at(ar.Root).effective(relDir(e.Rel)).Compress
		a.mu.Unlock()
		if md == "none" && ar.Mode == "mkv" {
			md = "fast"
		}
		if md == "none" {
			continue
		}
		m, err := a.readImgHeader(srcPath(ar, e))
		if err != nil {
			continue
		}
		k, n, isSeq := seqKey(e.Rel)
		isSeq = isSeq && e.Kind == "render"
		how := "m"
		if o := ar.Opt; o != nil {
			if how = o.One; isSeq {
				how = o.pick(m)
			}
			if md = "fast"; o.Eff == "m" {
				md = "max"
			}
			if ar.Mode == "mkv" && how == "o" {
				how = "x"
			}
			if how == "o" {
				continue
			}
		}
		c := cand{e, m, fmt.Sprint(k, "|", m.W, "x", m.H, "|", m.Color, "|", m.Depth), n, md}
		if isSeq && how == "m" && seqMethod(m) != "" {
			seqs = append(seqs, c)
		} else {
			singles = append(singles, c)
		}
	}
	sort.SliceStable(seqs, func(i, k int) bool {
		if seqs[i].key != seqs[k].key {
			return seqs[i].key < seqs[k].key
		}
		return seqs[i].num < seqs[k].num
	})
	for i := 0; i < len(seqs); {
		k := i + 1
		// 시퀀스 하나를 파일 하나로. 빠진 프레임이 있어도 파일 이름을 따로 기억하므로 그대로 되살아난다.
		for k < len(seqs) && seqs[k].key == seqs[i].key {
			k++
		}
		run := seqs[i:k]
		i = k
		if len(run) < minSeq {
			singles = append(singles, run...)
			continue
		}
		if err := a.gate(j); err != nil {
			return nil, err
		}
		name := fmt.Sprintf("seq-%04d.mkv", len(members)+1)
		path := filepath.Join(tmp, name)
		pix, metas := make([]string, len(run)), make([]*PngMeta, len(run))
		var orig int64
		method := seqMethod(run[0].m)
		e := a.encodeSeq(j.ctx, path, method, run[0].m, run[0].md, len(run), func(n int) ([]byte, error) {
			if err := a.gate(j); err != nil {
				return nil, err
			}
			m, raw, err := a.readImg(srcPath(ar, run[n].e))
			if err != nil {
				return nil, err
			}
			if m.W != run[0].m.W || m.H != run[0].m.H || m.Color != run[0].m.Color || m.Depth != run[0].m.Depth || m.Ext != run[0].m.Ext || m.Src != run[0].m.Src {
				return nil, errPNGUnsupported
			}
			a.set(j, func() { j.Frame, j.Frames, j.Check = n+1, len(run), false })
			pix[n], metas[n] = sum(raw), m
			orig += run[n].e.Size
			return raw, nil
		})
		if e == nil {
			e = a.decodeRaw(j.ctx, path, coded(method, run[0].m), len(run), func(n int, raw []byte) error {
				if err := a.gate(j); err != nil {
					return err
				}
				a.set(j, func() { j.Frame, j.Frames, j.Check = n+1, len(run), true })
				if sum(unpackFrame(method, run[0].m, raw)) != pix[n] {
					return errors.New("픽셀이 원본과 다릅니다")
				}
				return nil
			})
		}
		if j.ctx.Err() != nil {
			return nil, j.ctx.Err()
		}
		st, se := os.Stat(path)
		if e != nil || se != nil || float64(st.Size()) > float64(orig)*0.9 {
			if e != nil {
				a.logf("시퀀스를 한 장씩 압축 %s: %v", run[0].e.Rel, e)
			}
			os.Remove(path)
			singles = append(singles, run...)
			continue
		}
		mem := nameOf(name, relDir(run[0].e.Rel), seqName(run[0].e.Rel, run[len(run)-1].e.Rel))
		members = append(members, member{name, mem})
		for n, c := range run {
			c.e.Method, c.e.Member, c.e.Frame, c.e.PixSHA, c.e.Meta = method, mem, n, pix[n], metaOf(metas[n])
			a.add(j, c.e.Size)
		}
	}
	for n, c := range singles {
		a.set(j, func() { j.Frame, j.Frames, j.Check = n+1, len(singles), false })
		if c.e.Size < 16<<10 {
			continue
		}
		if err := a.gate(j); err != nil {
			return nil, err
		}
		m, raw, err := a.readImg(srcPath(ar, c.e))
		if err != nil {
			continue
		}
		name := fmt.Sprintf("img-%05d.jxl", len(members)+1)
		path := filepath.Join(tmp, name)
		want := sum(raw)
		e := a.encodeJXL(j.ctx, path, m, c.md, raw)
		if e == nil {
			e = a.decodeRaw(j.ctx, path, m, 1, func(_ int, r []byte) error {
				if sum(r) != want {
					return errors.New("픽셀이 원본과 다릅니다")
				}
				return nil
			})
		}
		if j.ctx.Err() != nil {
			return nil, j.ctx.Err()
		}
		st, se := os.Stat(path)
		if e != nil || se != nil || float64(st.Size()) > float64(c.e.Size)*0.95 {
			if e != nil {
				a.logf("이미지를 원본 그대로 보관 %s: %v", c.e.Rel, e)
			}
			os.Remove(path)
			continue
		}
		b := c.e.Rel[strings.LastIndexByte(c.e.Rel, '/')+1:]
		mem := nameOf(name, relDir(c.e.Rel), strings.TrimSuffix(b, filepath.Ext(b)))
		members = append(members, member{name, mem})
		c.e.Method, c.e.Member, c.e.PixSHA, c.e.Meta = "jxl", mem, want, metaOf(m)
		a.add(j, c.e.Size)
	}
	return members, nil
}

// ── 복원 ─────────────────────────────

// wants: 복원 설정에서 고른 파일인지
func (j *Job) wants(e *Entry) bool {
	if !inPrefix(e.Rel, j.prefix) {
		return false
	}
	switch j.what {
	case "s":
		_, n, _ := seqKey(e.Rel)
		return e.Kind == "render" && (j.to == 0 || (n >= j.from && n <= j.to))
	case "w":
		return e.Kind == "work"
	case "m":
		return contains(j.picks, sceneKey(e))
	case "p":
		for _, p := range j.picks {
			if relDir(e.Rel) == p {
				return true
			}
		}
		return false
	}
	return true
}

func inPrefix(rel, p string) bool { return p == "" || rel == p || strings.HasPrefix(rel, p+"/") }

func already(dst string, e *Entry) bool {
	st, err := os.Lstat(dst)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	d := st.ModTime().UnixNano() - e.MTime
	// PNG 는 다시 만든 것이라 파일 크기가 다를 수 있다
	return d > -2e9 && d < 2e9 && (st.Size() == e.Size || e.Method != "store")
}

func (a *App) runRestore(j *Job) error {
	ar := a.arch(j.Arch)
	root := ar.Root
	if j.target != "" {
		root = j.target
	}
	type work struct {
		b  *Bundle
		es []*Entry
	}
	var ws []work
	var total int64
	for _, b := range ar.Bundles {
		w := work{b: b}
		for _, e := range b.Files {
			if j.skipDup {
				if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(e.Rel))); err == nil {
					continue
				}
			}
			if b.Done && j.wants(e) && !already(filepath.Join(root, filepath.FromSlash(e.Rel)), e) {
				w.es = append(w.es, e)
				total += e.Size
			}
		}
		if len(w.es) > 0 {
			ws = append(ws, w)
			j.files += len(w.es)
		}
	}
	a.set(j, func() {
		j.Total = total
		for _, w := range ws {
			if len(w.b.Disks) > 0 {
				l := "모르는 디스크"
				if d := a.cfg.Disks[w.b.Disks[0]]; d != nil {
					l = d.Label
				}
				if !contains(j.Disks, l) {
					j.Disks = append(j.Disks, l)
				}
			}
		}
	})
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("복원할 폴더를 만들 수 없습니다: %w", err)
	}
	if free := freeOf(root); uint64(float64(total)*1.1)+500<<20 > free && total > 0 {
		return fmt.Errorf("PC 공간이 부족합니다. 약 %s가 필요한데 %s 남았습니다", human(uint64(float64(total)*1.1)+500<<20), human(free))
	}
	fails, failed := 0, map[string]bool{}
	fail := func(e *Entry, err error) {
		fails++
		failed[e.Rel] = true
		a.set(j, func() { j.Report = append(j.Report, e.Rel+": "+err.Error()) })
	}
	var base int64
	for n, w := range ws {
		// 디스크 안내
		var mount, disk string
		if len(w.b.Disks) > 0 {
			l := a.label(w.b.Disks[0])
			a.set(j, func() { j.Cur = l })
		}
		for {
			if ar.Mode == modeIn {
				mount = ar.Root
				break
			}
			if mount, disk = a.mountOf(w.b.Disks...); mount != "" {
				break
			}
			var ls []string
			for _, d := range w.b.Disks {
				ls = append(ls, a.label(d))
			}
			here := ""
			for _, m := range a.mounts() {
				if m.Disk != "" {
					here = "지금 꽂힌 디스크는 " + m.Label + "입니다. "
				}
			}
			if err := a.wait(j, here+strings.Join(ls, " 또는 ")+" 디스크를 넣어주세요", false); err != nil {
				return err
			}
		}
		if ar.Mode == modeIn {
			a.running(j, fmt.Sprintf("%s 되돌리는 중 (%d/%d)", sceneName(ar, w.es[0]), n+1, len(ws)))
		} else {
			a.running(j, fmt.Sprintf("%s 디스크에서 복원 중 (%d/%d)", a.label(disk), n+1, len(ws)))
		}
		if err := a.restoreBundle(j, w.b, w.es, bundlePath(mount, ar, w.b), root, fail); err != nil {
			if j.ctx.Err() != nil {
				return err
			}
			for _, e := range w.es {
				if !already(filepath.Join(root, filepath.FromSlash(e.Rel)), e) {
					fail(e, err)
				}
			}
		}
		for _, e := range w.es {
			base += e.Size
		}
		a.set(j, func() { j.Done = base })
	}
	a.mu.Lock()
	for _, b := range ar.Bundles {
		for _, e := range b.Files {
			if e.Deleted && root == ar.Root && j.wants(e) && already(srcPath(ar, e), e) {
				e.Deleted = false
			}
		}
	}
	if ar.Mode == modeIn && root == ar.Root {
		a.afterBack(j, ar, failed)
	}
	var err error
	if a.archives[ar.ID] != nil {
		err = a.saveArchive(ar)
	}
	if root == ar.Root {
		a.writeList(ar)
	}
	a.mu.Unlock()
	if fails == 0 && j.prefix == "" && root == ar.Root {
		os.Remove(notePath(ar))
	}
	if fails > 0 && fails >= countFiles(ws, func(w work) int { return len(w.es) }) {
		return errors.New("복원하지 못했습니다. 아래 목록을 확인해 주세요")
	}
	return err
}

func countFiles[T any](ws []T, f func(T) int) (n int) {
	for _, w := range ws {
		n += f(w)
	}
	return
}

func (a *App) restoreBundle(j *Job, b *Bundle, es []*Entry, path, root string, fail func(*Entry, error)) error {
	open := func(name string) (io.ReadCloser, error) {
		r, err := os.Open(filepath.Join(path, filepath.FromSlash(name)))
		if err != nil {
			return nil, errors.New("묶음 안에 없습니다")
		}
		return r, nil
	}
	if !b.Folder {
		z, err := zip.OpenReader(path)
		if err != nil {
			return fmt.Errorf("묶음 파일을 열 수 없습니다: %w", err)
		}
		defer z.Close()
		idx := map[string]*zip.File{}
		for _, f := range z.File {
			idx[f.Name] = f
		}
		open = func(name string) (io.ReadCloser, error) {
			if idx[name] == nil {
				return nil, errors.New("묶음 안에 없습니다")
			}
			return idx[name].Open()
		}
	}
	groups := map[string][]*Entry{}
	var order []string
	for _, e := range es {
		if e.Method == "z" {
			err := placeFile(root, e, func(w io.Writer, _ string) error {
				r, err := open(e.Member)
				if err != nil {
					return err
				}
				defer r.Close()
				return restoreGen(ctlReader{a, j, r, true}, w, e.SHA)
			}, nil)
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			if err != nil {
				fail(e, err)
			}
			continue
		}
		if e.Method == "store" {
			err := placeFile(root, e, func(w io.Writer, _ string) error {
				r, err := open(e.Member)
				if err != nil {
					return err
				}
				defer r.Close()
				h := sha256.New()
				if _, err := io.CopyBuffer(io.MultiWriter(w, h), ctlReader{a, j, r, true}, make([]byte, 1<<20)); err != nil {
					return err
				}
				if hex.EncodeToString(h.Sum(nil)) != e.SHA {
					return errors.New("내용이 손상되었습니다")
				}
				return nil
			}, nil)
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			if err != nil {
				fail(e, err)
			}
			continue
		}
		if groups[e.Member] == nil {
			order = append(order, e.Member)
		}
		groups[e.Member] = append(groups[e.Member], e)
	}
	if len(order) == 0 {
		return nil
	}
	if a.ffmpeg == "" {
		return errors.New("ffmpeg 파일이 없어 압축을 풀 수 없습니다")
	}
	if j.keepMKV { // 시퀀스를 풀지 않고 영상째 꺼낸다
		rest := order[:0]
		for _, mem := range order {
			g := groups[mem]
			if g[0].Method == "jxl" {
				rest = append(rest, mem)
				continue
			}
			out := &Entry{Rel: seqName(g[0].Rel, g[len(g)-1].Rel) + ".mkv", MTime: g[0].MTime}
			if d := relDir(g[0].Rel); d != "" {
				out.Rel = d + "/" + out.Rel
			}
			err := placeFile(root, out, func(w io.Writer, _ string) error {
				r, err := open(mem)
				if err != nil {
					return err
				}
				defer r.Close()
				_, err = io.CopyBuffer(struct{ io.Writer }{w}, ctlReader{a, j, r, true}, make([]byte, 1<<20))
				return err
			}, nil)
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			if err != nil {
				fail(out, err)
			}
		}
		if order = rest; len(order) == 0 {
			return nil
		}
	}
	tmp, err := os.MkdirTemp("", "sidbackup")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, mem := range order {
		if err := a.gate(j); err != nil {
			return err
		}
		g := groups[mem]
		// 영상 일부가 손상돼 프레임이 빠져도 나머지를 살리도록, 순서가 아니라 픽셀 해시로 찾는다
		want, frames := map[string][]*Entry{}, 0
		for _, e := range g {
			want[e.PixSHA] = append(want[e.PixSHA], e)
		}
		for _, e := range b.Files { // 전체 프레임 수
			if e.Member == mem {
				frames = max(frames, e.Frame+1)
			}
		}
		m0 := &b.Metas[g[0].Meta]
		file := filepath.Join(tmp, "x"+filepath.Ext(mem))
		finished := map[*Entry]bool{}
		err := func() error {
			if b.Folder { // 이미 파일로 있으면 복사하지 않는다
				if file = filepath.Join(path, filepath.FromSlash(mem)); !exists(file) {
					return errors.New("줄인 파일이 없습니다. 외장으로 백업했다면 먼저 그 작업을 복원해 주세요")
				}
			} else if err := extract(open, mem, file); err != nil {
				return err
			}
			return a.decodeRaw(j.ctx, file, coded(g[0].Method, m0), frames, func(_ int, buf []byte) error {
				if err := a.gate(j); err != nil {
					return err
				}
				raw := unpackFrame(g[0].Method, m0, buf)
				sha := sum(raw)
				for _, e := range want[sha] {
					if finished[e] {
						continue
					}
					finished[e] = true
					m := &b.Metas[e.Meta]
					err := placeFile(root, e, func(w io.Writer, _ string) error { return a.encodeImg(w, m, raw) }, func(p string) error {
						gm, gr, err := readPNG(p)
						if m.Ext != "" {
							gm, gr, err = a.readExt(p, m.Ext)
						}
						if err != nil || sum(gr) != sha || m.Ext == "" && (string(gm.Pre) != string(m.Pre) || string(gm.Post) != string(m.Post)) {
							return errors.New("되살린 이미지가 원본과 다릅니다")
						}
						return nil
					})
					if err != nil {
						fail(e, err)
					}
					a.add(j, e.Size)
				}
				return nil
			})
		}()
		if !b.Folder {
			os.Remove(file)
		}
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		for _, e := range g {
			if !finished[e] {
				if err == nil {
					err = errors.New("내용이 손상되었습니다")
				}
				fail(e, err)
			}
		}
	}
	return nil
}

func extract(open func(string) (io.ReadCloser, error), name, dst string) error {
	r, err := open(name)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if errors.Is(err, zip.ErrChecksum) {
		err = nil // 일부 손상. 프레임마다 해시를 확인하므로 살릴 수 있는 것은 살린다
	}
	if e := w.Close(); err == nil {
		err = e
	}
	return err
}

// placeFile: 임시 이름으로 쓰고 확인한 뒤 제자리에 놓는다. 이미 있는 파일은 절대 덮어쓰지 않는다.
func placeFile(root string, e *Entry, write func(io.Writer, string) error, check func(string) error) error {
	dst := filepath.Join(root, filepath.FromSlash(e.Rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".sidtmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = write(f, tmp)
	if err == nil {
		err = f.Sync()
	}
	if ce := f.Close(); err == nil {
		err = ce
	}
	if err == nil && check != nil {
		err = check(tmp)
	}
	if err == nil {
		t := time.Unix(0, e.MTime)
		err = os.Chtimes(tmp, t, t)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	out, ext := dst, filepath.Ext(dst)
	for n := 1; ; n++ {
		if _, err := os.Lstat(out); errors.Is(err, os.ErrNotExist) {
			break
		}
		out = fmt.Sprintf("%s (복원 %d)%s", strings.TrimSuffix(dst, ext), n, ext)
	}
	if err := os.Rename(tmp, out); err != nil {
		os.Remove(tmp)
		return err
	}
	if out != dst {
		return fmt.Errorf("같은 이름의 다른 파일이 있어 \"%s\"로 저장했습니다", filepath.Base(out))
	}
	return nil
}

// ── 두 번째 사본 ─────────────────────────────

func (a *App) runCopy(j *Job) error {
	ar := a.arch(j.Arch)
	var total int64
	for _, b := range ar.Bundles {
		total += b.Size
	}
	a.set(j, func() { j.Total = total })
	for _, b := range ar.Bundles {
		if b.Folder {
			return errors.New("폴더 그대로 저장한 백업은 사본을 만들 수 없습니다")
		}
		if !b.Done || contains(b.Disks, j.disk) {
			a.add(j, b.Size)
			continue
		}
		var src, dst string
		for {
			src, _ = a.mountOf(b.Disks...)
			dst, _ = a.mountOf(j.disk)
			if src != "" && dst != "" {
				break
			}
			if err := a.wait(j, fmt.Sprintf("%s 디스크와 %s 디스크를 함께 꽂아주세요", a.label(b.Disks[0]), a.label(j.disk)), false); err != nil {
				return err
			}
		}
		a.running(j, a.label(j.disk)+" 디스크에 두 번째 사본 저장 중")
		if free := freeOf(dst); free < uint64(b.Size)+50<<20 {
			return fmt.Errorf("%s 디스크에 공간이 부족합니다", a.label(j.disk))
		}
		if err := a.copyBundle(j, bundlePath(src, ar, b), bundlePath(dst, ar, b), b.SHA); err != nil {
			return err
		}
		a.mu.Lock()
		b.Disks = append(b.Disks, j.disk)
		err := a.saveArchive(ar)
		if err == nil {
			err = writeJSON(filepath.Join(dst, ".sidbackup", "catalog", ar.ID+".json"), ar)
		}
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *App) copyBundle(j *Job, src, dst, sha string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	s, err := os.Open(src)
	if err != nil {
		return err
	}
	defer s.Close()
	part := dst + ".part"
	w, err := os.Create(part)
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(struct{ io.Writer }{w}, ctlReader{a, j, s, true}, make([]byte, 1<<20))
	if err == nil {
		err = w.Sync()
	}
	if e := w.Close(); err == nil {
		err = e
	}
	if err == nil {
		var got string
		if got, err = a.hashDisk(j, part); err == nil && got != sha {
			err = errors.New("사본이 원본 묶음과 다릅니다")
		}
	}
	if err != nil {
		os.Remove(part)
		return err
	}
	return os.Rename(part, dst)
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// ── 승인 후 삭제 ─────────────────────────────

type DeletePlan struct {
	Files  int            `json:"files"`
	Bytes  int64          `json:"bytes"`
	Work   int            `json:"work"` // 그중 작업파일과 텍스처
	Keep   map[string]int `json:"keep"` // 남기는 이유별 개수
	Sample []string       `json:"sample"`
	Token  string         `json:"token"`
	list   []*Entry
}

// deletePlan: 검증된 사본이 있고, 백업 뒤로 바뀌지 않았고, 다른 작업이 참조할 위험이 낮은 파일만 고른다.
func (a *App) deletePlan(id string) (*DeletePlan, error) {
	ms := a.mounts()
	a.mu.Lock()
	defer a.mu.Unlock()
	ar := a.archives[id]
	if ar == nil {
		return nil, errors.New("보관 기록이 없습니다")
	}
	for _, j := range a.jobs {
		if j.Arch == id && j.active() && j.Type != "shrink" { // 줄이는 중에도 다 줄인 씬은 지울 수 있다
			return nil, errors.New("이 보관의 작업이 진행 중입니다")
		}
	}
	p := &DeletePlan{Keep: map[string]int{}, Sample: []string{}}
	h := sha256.New()
	for _, b := range ar.Bundles {
		why := ""
		if !b.Done {
			why = "아직 백업이 끝나지 않음"
		} else if ar.Mode == modeIn {
			if !stored(ar.Root, b) {
				why = "줄인 파일을 찾을 수 없음"
			}
		} else if len(b.Disks) < ar.Copies {
			why = fmt.Sprintf("사본이 %d개 필요함(지금 %d개)", ar.Copies, len(b.Disks))
		} else {
			why = "백업 디스크가 꽂혀 있지 않음"
			for _, m := range ms {
				if m.Disk != "" && contains(b.Disks, m.Disk) {
					if stored(bundlePath(m.Path, ar, b), b) {
						why = ""
					} else {
						why = "디스크에서 묶음 파일을 찾을 수 없음"
					}
					if why == "" {
						break
					}
				}
			}
		}
		for _, e := range b.Files {
			st, err := os.Lstat(srcPath(ar, e))
			if err != nil {
				continue // 이미 없음
			}
			w := why
			switch {
			case w != "":
			case a.cfg.at(ar.Root).effective(relDir(e.Rel)).Pinned:
				w = "고정한 폴더"
			case ar.Opt == nil && e.Kind != "render" && e.Kind != "cache":
				w = "작업파일, 텍스처 등은 안전을 위해 PC에 남김"
			case !st.Mode().IsRegular() || st.Size() != e.Size || st.ModTime().UnixNano() != e.MTime:
				w = "백업한 뒤에 바뀐 파일"
			}
			if w != "" {
				p.Keep[w]++
				continue
			}
			p.Files++
			p.Bytes += e.Size
			if e.Kind == "work" || e.Kind == "texture" {
				p.Work++
			}
			p.list = append(p.list, e)
			if len(p.Sample) < 200 {
				p.Sample = append(p.Sample, e.Rel)
			}
			fmt.Fprintf(h, "%s|%d|%d\n", e.Rel, e.Size, e.MTime)
		}
	}
	p.Token = hex.EncodeToString(h.Sum(nil))
	return p, nil
}

// stored: 묶음이 디스크에 온전히 있는지
func stored(path string, b *Bundle) bool {
	if !b.Folder {
		st, err := os.Stat(path)
		return err == nil && st.Size() == b.Size
	}
	for _, p := range b.Parts {
		if st, err := os.Stat(filepath.Join(path, filepath.FromSlash(p.Name))); err != nil || st.Size() != p.Size {
			return false
		}
	}
	return true
}

func notePath(ar *Archive) string {
	return filepath.Join(ar.Root, filepath.FromSlash(ar.Rel), "_SID보관_"+ar.ID+".txt")
}

func (a *App) deleteFiles(id, token string) (int, int64, error) {
	p, err := a.deletePlan(id)
	if err != nil {
		return 0, 0, err
	}
	if p.Files == 0 || p.Token != token {
		return 0, 0, errors.New("승인한 목록과 지금 상태가 다릅니다. 목록을 다시 확인해 주세요")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ar := a.archives[id]
	n, bytes := 0, int64(0)
	for _, e := range p.list {
		path := srcPath(ar, e)
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() != e.Size || st.ModTime().UnixNano() != e.MTime {
			continue
		}
		if err := os.Remove(path); err != nil {
			a.logf("삭제 실패 %s: %v", path, err)
			continue
		}
		e.Deleted = true
		n++
		bytes += e.Size
		a.logf("삭제 %s", path)
	}
	a.writeList(ar)
	got := bytes
	if v := a.view(ar); ar.Mode == modeIn && v.Raw > 0 { // 줄인 파일만큼은 PC에 남는다
		got -= int64(float64(bytes) * float64(v.Size) / float64(v.Raw))
	}
	a.addHist(&Hist{Kind: "delete", Arch: id, Title: ar.Title, Bytes: got, At: time.Now(), State: "done", Sum: "PC에서 " + human(uint64(bytes)) + "를 확보했습니다",
		Rows: []Pair{{"삭제한 파일", fmt.Sprintf("%d개, %s", n, human(uint64(bytes)))}, {"백업 위치", strings.Join(a.view(ar).Disks, ", ")}, {"보관 목록", listName}},
		Log:  []Pair{{time.Now().Format("15:04"), "사용자가 목록을 확인하고 승인함"}}})
	return n, bytes, a.saveArchive(ar)
}
