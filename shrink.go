package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 용량 줄이기: 렌더 PNG 시퀀스를 프로젝트 폴더 안에서 무손실로 줄여 두고, 필요할 때 되돌린다.
// 프로젝트마다 Mode 가 "in" 인 Archive 하나를 쓴다. 줄인 파일은 PNG 가 있던 폴더에 놓인다.

const modeIn = "in"

// 프로젝트 폴더에도 기록을 남긴다. 폴더를 옮기거나 PC를 바꿔도 되돌릴 수 있다.
const infoHead = "SID압축정보_"

func isInfo(name string) bool {
	return strings.HasPrefix(name, infoHead) && strings.HasSuffix(name, ".json")
}
func infoPath(ar *Archive) string {
	return filepath.Join(ar.Root, filepath.FromSlash(ar.Rel), infoHead+ar.ID+".json")
}

type Scene struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
	Raw   int64  `json:"raw"`
	Size  int64  `json:"size"`
	State string `json:"state"` // "", run, done, skip(줄지 않아 그대로 둠)
	How   string `json:"how"`   // 이미지 압축, 일반 압축, 둘 다
}

// howOf: 묶음을 어떤 방법으로 줄이는지 (끝난 뒤에는 실제 방법)
func howOf(files []*Entry) string {
	img, gen := false, false
	for _, e := range files {
		switch {
		case e.Method == "z":
			gen = true
		case e.Method != "store" && e.Method != "":
			img = true
		default:
			switch codecOf(e.Rel) {
			case "base", "ext":
				img = true
			case "gen":
				gen = true
			}
		}
	}
	switch {
	case img && gen:
		return "이미지 + 일반 압축"
	case img:
		return "이미지 압축"
	case gen:
		return "일반 압축"
	}
	return ""
}

// sceneName: 프로젝트 안에서 알아볼 수 있는 시퀀스 이름
func sceneName(ar *Archive, e *Entry) string {
	r := strings.TrimPrefix(strings.TrimSuffix(e.Rel, path.Ext(e.Rel)), ar.Rel+"/")
	if n := strings.TrimRight(strings.TrimRight(r, "0123456789"), " _-."); n != "" && !strings.HasSuffix(n, "/") {
		if d := relDir(n); d != "" && path.Base(d) == path.Base(n) { // SC01/SC01 은 SC01 로
			return d
		}
		return n
	}
	if d := relDir(r); d != "" {
		return d
	}
	return r
}

// sceneKey: 되돌릴 때 고르는 단위. 영상 하나, 또는 한 폴더의 JPEG XL 전부.
func sceneKey(e *Entry) string {
	if e.Method == "jxl" {
		return relDir(e.Rel) + "/jxl"
	}
	return e.Member
}

// createShrink: 줄일 것이 남아 있으면 작업을 만들고, 모두 줄여 둔 상태면 작업 없이 기록만 돌려준다.
func (a *App) createShrink(root, rel string, opt *Options) (*Job, *Archive, error) {
	if !safeRel(rel) || opt == nil || !opt.valid() {
		return nil, nil, errors.New("잘못된 요청입니다")
	}
	if a.ffmpeg == "" {
		return nil, nil, errors.New("ffmpeg 파일이 없어 줄일 수 없습니다")
	}
	files, warn, err := listFiles(root, rel)
	if err != nil {
		return nil, nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var ar *Archive
	var below []string
	for _, x := range a.archives {
		if x.Mode != modeIn || x.Root != root {
			continue
		}
		if inDir(rel, x.Rel) && (ar == nil || len(x.Rel) > len(ar.Rel)) {
			ar = x // 위 폴더를 이미 압축했으면 그 기록에 이어서 담는다
		} else if x.Rel != rel && inDir(x.Rel, rel) {
			below = append(below, x.Rel) // 아래 폴더를 따로 압축한 것은 그 기록에 맡긴다
		}
	}
	have := map[string]*Entry{}
	if ar != nil {
		for _, j := range a.jobs {
			if j.Arch == ar.ID && j.active() {
				return nil, nil, errors.New(rel + ": 이미 진행 중입니다")
			}
		}
		for _, b := range ar.Bundles {
			if b.Done && stored(root, b) {
				for _, e := range b.Files {
					have[e.Rel] = e
				}
			}
		}
	}
	groups, names, covered := map[string][]*Entry{}, []string{}, false
	todo := map[string]bool{}
	want := pickable(files, opt.Pick, defaultFmts(&a.cfg), a.ffx != "")

	keys := groupKeys(files)
	for _, f := range files {
		if !want[f.Rel] || a.cfg.at(root).effective(relDir(f.Rel)).Pinned || inAny(f.Rel, below) {
			continue
		}
		if e := have[f.Rel]; e != nil && e.Size == f.Size && e.MTime == f.MTime {
			covered = true
			continue
		}
		k := keys[f]
		if groups[k] == nil {
			names = append(names, k)
		}
		groups[k] = append(groups[k], f)
		todo[f.Rel] = true
	}
	if len(names) == 0 {
		if covered {
			return nil, ar, nil
		}
		return nil, nil, errors.New(rel + ": 줄일 파일이 없습니다")
	}
	if ar == nil {
		ar = &Archive{ID: newID(), Title: rel, Root: root, Rel: rel, Mode: modeIn, Created: time.Now()}
	}
	// 다시 렌더한 프레임은 새것만 기억한다. 예전 줄인 파일은 지우지 않는다.
	var keep []*Bundle
	n := 0
	for _, b := range ar.Bundles {
		if !b.Done {
			continue
		}
		fs := []*Entry{}
		for _, e := range b.Files {
			if !todo[e.Rel] {
				fs = append(fs, e)
			}
		}
		fmt.Sscanf(b.Name, "scene-%d", &n)
		if b.Files = fs; len(fs) > 0 {
			keep = append(keep, b)
		}
	}
	sort.Strings(names)
	for _, k := range names {
		n++
		b := &Bundle{Name: fmt.Sprintf("scene-%04d", n), Folder: true, Files: groups[k]}
		for _, e := range b.Files {
			e.Member = e.Rel
			b.Raw += e.Size
		}
		keep = append(keep, b)
	}
	ar.Bundles, ar.Opt, ar.Skipped = keep, opt, warn
	if err := a.saveArchive(ar); err != nil {
		return nil, nil, err
	}
	a.archives[ar.ID] = ar
	return a.addJob(&Job{Type: "shrink", Arch: ar.ID, Title: rel, End: opt.End}), ar, nil
}

func inDir(rel, dir string) bool { return rel == dir || strings.HasPrefix(rel, dir+"/") }
func inAny(rel string, dirs []string) bool {
	for _, d := range dirs {
		if inDir(rel, d) {
			return true
		}
	}
	return false
}

// shrinkAll: 폴더를 줄인다. 안쪽에 따로 압축해 둔 폴더가 있으면 그것도 이어서 줄인다.
// 새로 줄일 것이 없고 PNG 를 지우기만 하면 되는 기록을 돌려준다.
func (a *App) shrinkAll(root, rel string, opt *Options) (ready []string, err error) {
	a.mu.Lock()
	rels := []string{rel}
	for _, x := range a.archives {
		if x.Mode == modeIn && x.Root == root && x.Rel != rel && inDir(x.Rel, rel) {
			rels = append(rels, x.Rel)
		}
	}
	a.mu.Unlock()
	sort.Strings(rels)
	n := 0
	for _, r := range rels {
		j, ar, e := a.createShrink(root, r, opt)
		switch {
		case e != nil:
			err = errors.Join(err, e)
			continue
		case j == nil:
			ready = append(ready, ar.ID)
		}
		n++
	}
	if n > 0 {
		err = nil
	}
	return
}

func (a *App) runShrink(j *Job) error {
	ar := a.arch(j.Arch)
	a.mu.Lock()
	var list []int
	var total uint64
	for i, b := range ar.Bundles {
		if !b.Done {
			list = append(list, i)
			total += uint64(b.Raw)
		}
	}
	if freeOf(ar.Root) < total { // 공간이 빠듯하면 작은 것부터
		sort.SliceStable(list, func(x, y int) bool { return ar.Bundles[list[x]].Raw < ar.Bundles[list[y]].Raw })
	}
	j.Scenes = nil
	for _, i := range list {
		b := ar.Bundles[i]
		j.Scenes = append(j.Scenes, &Scene{Name: sceneName(ar, b.Files[0]), Files: len(b.Files), Raw: b.Raw, How: howOf(b.Files)})
	}
	j.Total = int64(total)
	ar.Skipped = nil
	a.mu.Unlock()
	for n, i := range list {
		s := j.Scenes[n]
		need := uint64(float64(ar.Bundles[i].Raw)*.96) + 200<<20 // 거의 줄지 않는 경우까지 대비
		for freeOf(ar.Root) < need {
			msg := fmt.Sprintf("PC 공간이 부족합니다. %s을 줄이는 동안 약 %s가 필요합니다", s.Name, human(need))
			if n > 0 {
				msg = "PC 공간이 부족합니다. 다 줄인 씬의 PNG를 먼저 지우면 이어집니다"
			}
			if err := a.wait(j, msg, false); err != nil {
				return err
			}
		}
		a.running(j, s.Name+" 줄이는 중")
		a.set(j, func() { s.State, j.Frame, j.Frames, j.Check = "run", 0, 0, false })
		if err := a.gate(j); err != nil {
			return err
		}
		if err := a.writeHere(j, ar, i); err != nil {
			return err
		}
		a.set(j, func() {
			b := ar.Bundles[i]
			s.State, s.Size, s.How = "done", b.Size, howOf(b.Files)
			if len(b.Files) == 0 {
				s.State = "skip"
			}
			j.Done = 0
			for _, x := range j.Scenes[:n+1] {
				j.Done += x.Raw
			}
		})
	}
	a.mu.Lock()
	var keep []*Bundle
	for _, b := range ar.Bundles {
		if len(b.Files) > 0 {
			keep = append(keep, b)
		}
	}
	ar.Bundles = keep
	j.Report = append(j.Report, ar.Skipped...)
	if len(keep) == 0 {
		a.forget(ar)
		a.mu.Unlock()
		return errors.New("더 줄일 수 있는 파일이 없습니다. 원본은 그대로 있습니다")
	}
	err := a.saveArchive(ar)
	a.mu.Unlock()
	if _, e := os.Stat(a.thumbPath(ar.ID, 0)); e != nil {
		a.makeThumbs(ar)
	}
	a.sceneThumbs(ar)
	return err
}

// forget: 되돌려서 남은 것이 없는 기록을 지운다. a.mu 필요
func (a *App) forget(ar *Archive) {
	delete(a.archives, ar.ID)
	os.Remove(filepath.Join(a.dir, "catalog", ar.ID+".json"))
	os.Remove(infoPath(ar))
}

// writeHere: 시퀀스 하나를 줄여 같은 폴더에 놓는다. 픽셀이 같은 것을 확인한 파일만 기록한다.
func (a *App) writeHere(j *Job, ar *Archive, idx int) (err error) {
	old := ar.Bundles[idx]
	nb := &Bundle{Name: old.Name, Folder: true}
	base := filepath.Join(ar.Root, filepath.FromSlash(ar.Rel), pcFolder)
	tmp := filepath.Join(base, "tmp-"+ar.ID)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	defer os.Remove(base) // 비어 있을 때만 지워진다
	defer os.RemoveAll(tmp)

	var files []*Entry
	var skipped []string
	for _, o := range old.Files {
		e := &Entry{Rel: o.Rel, Kind: o.Kind, Method: "store", Member: o.Rel}
		st, err := os.Lstat(srcPath(ar, e))
		if err != nil || !st.Mode().IsRegular() {
			skipped = append(skipped, e.Rel+": 원본을 읽을 수 없습니다")
			continue
		}
		e.Size, e.MTime = st.Size(), st.ModTime().UnixNano()
		files = append(files, e)
	}
	members, err := a.compress(j, ar, nb, files, tmp)
	if err != nil {
		return err
	}
	gm, err := a.compressGen(j, ar, files, tmp)
	if err != nil {
		return err
	}
	members = append(members, gm...)
	when := map[string]int64{}
	for _, e := range files {
		if e.Method == "store" {
			continue
		}
		st, err := os.Lstat(srcPath(ar, e))
		if err != nil || st.Size() != e.Size || st.ModTime().UnixNano() != e.MTime {
			skipped = append(skipped, e.Rel+": 줄이는 동안 파일이 바뀌어 그대로 두었습니다")
			continue
		}
		nb.Files = append(nb.Files, e)
		nb.Raw += e.Size
		when[e.Member] = max(when[e.Member], e.MTime)
	}
	var placed []string
	defer func() {
		if err != nil {
			for _, p := range placed {
				os.Remove(p)
			}
		}
	}()
	for _, m := range members {
		if when[m.name] == 0 {
			continue
		}
		p, dst := filepath.Join(tmp, m.tmp), filepath.Join(ar.Root, filepath.FromSlash(m.name))
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		err = f.Sync()
		f.Close()
		if err != nil {
			return err
		}
		want, err := a.hashFile(j, p, false)
		if err != nil {
			return err
		}
		if got, err := a.hashDisk(j, p); err != nil || got != want {
			if err == nil {
				err = errors.New("저장한 내용이 다릅니다. 하드 상태를 확인해 주세요")
			}
			return err
		}
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(dst); err == nil {
			return fmt.Errorf("같은 이름의 파일이 있습니다: %s", m.name)
		}
		t := time.Unix(0, when[m.name])
		os.Chtimes(p, t, t)
		os.Chmod(p, 0o444) // 실수로 지우거나 고치지 않게 읽기 전용으로
		if err := os.Rename(p, dst); err != nil {
			return err
		}
		placed = append(placed, dst)
		nb.Parts = append(nb.Parts, Part{Name: m.name, Size: st.Size(), SHA: want})
		nb.Size += st.Size()
	}
	nb.Done = true
	a.mu.Lock()
	defer a.mu.Unlock()
	ar.Bundles[idx] = nb
	ar.Skipped = append(ar.Skipped, skipped...)
	if err := a.saveArchive(ar); err != nil {
		ar.Bundles[idx] = old
		return err
	}
	return nil
}

// afterBack: 되돌린 뒤 기록을 맞추고, 고른 경우 줄인 파일을 지운다. a.mu 필요
func (a *App) afterBack(j *Job, ar *Archive, failed map[string]bool) {
	var keep []*Bundle
	for _, b := range ar.Bundles {
		bad := map[string]bool{} // 아직 지우면 안 되는 줄인 파일
		for _, e := range b.Files {
			p := srcPath(ar, e)
			if !j.wants(e) || failed[e.Rel] || !already(p, e) {
				bad[e.Member] = true
				continue
			}
			if st, err := os.Lstat(p); err == nil { // PNG 를 다시 만들었으므로 크기가 다를 수 있다
				e.Size, e.MTime = st.Size(), st.ModTime().UnixNano()
			}
		}
		if j.drop && b.Done {
			gone := map[string]bool{}
			var parts []Part
			b.Size = 0
			for _, p := range b.Parts {
				f := filepath.Join(ar.Root, filepath.FromSlash(p.Name))
				os.Chmod(f, 0o644)
				if !bad[p.Name] && (os.Remove(f) == nil || !exists(f)) {
					gone[p.Name] = true
					continue
				}
				os.Chmod(f, 0o444)
				parts = append(parts, p)
				b.Size += p.Size
			}
			var fs []*Entry
			b.Raw = 0
			for _, e := range b.Files {
				if !gone[e.Member] {
					fs = append(fs, e)
					b.Raw += e.Size
				}
			}
			b.Parts, b.Files = parts, fs
		}
		if len(b.Files) > 0 {
			keep = append(keep, b)
		}
	}
	if ar.Bundles = keep; len(keep) == 0 {
		a.forget(ar)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

type sceneView struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Files int    `json:"files"`
	Raw   int64  `json:"raw"`
	Size  int64  `json:"size"`
	Out   int    `json:"out"` // PC에 PNG 가 없는 장수
	Lost  bool   `json:"lost"`
	Thumb string `json:"thumb,omitempty"`
}

func sceneList(ar *Archive) []*sceneView { // a.mu 필요
	m, out := map[string]*sceneView{}, []*sceneView{}
	for _, b := range ar.Bundles {
		if !b.Done {
			continue
		}
		size, keyOf := map[string]int64{}, map[string]string{}
		for _, p := range b.Parts {
			size[p.Name] = p.Size
		}
		for _, e := range b.Files {
			k := sceneKey(e)
			s := m[k]
			if s == nil {
				s = &sceneView{Key: k, Name: sceneName(ar, e)}
				m[k] = s
				out = append(out, s)
			}
			s.Files++
			s.Raw += e.Size
			if e.Deleted {
				s.Out++
			}
			if keyOf[e.Member] == "" {
				keyOf[e.Member] = k
				s.Size += size[e.Member]
				s.Lost = s.Lost || !exists(filepath.Join(ar.Root, filepath.FromSlash(e.Member)))
			}
		}
	}
	return out
}

// adopt: 검사하다 찾은 기록. 프로젝트 폴더를 옮겼거나 다른 PC에서 가져온 것이면 지금 위치에 맞춘다.
func (a *App) adopt(root, rel string) {
	dir, id := relDir(rel), strings.TrimSuffix(strings.TrimPrefix(path.Base(rel), infoHead), ".json")
	a.mu.Lock()
	defer a.mu.Unlock()
	ar := a.archives[id]
	if ar != nil && (ar.Root == root && ar.Rel == dir || exists(infoPath(ar))) {
		return
	}
	for _, j := range a.jobs {
		if j.Arch == id && j.active() {
			return
		}
	}
	x, err := loadArchive(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || x.ID != id || x.Mode != modeIn || dir == "" || x.Rel == "" {
		a.logf("압축 정보를 읽지 못함 %s: %v", rel, err)
		return
	}
	move := func(s string) (string, bool) {
		t, ok := strings.CutPrefix(s, x.Rel+"/")
		return dir + "/" + t, ok
	}
	ok := true
	for _, b := range x.Bundles {
		for _, e := range b.Files {
			var o1, o2 bool
			e.Rel, o1 = move(e.Rel)
			e.Member, o2 = move(e.Member)
			ok = ok && o1 && o2
		}
		for i := range b.Parts {
			var o bool
			b.Parts[i].Name, o = move(b.Parts[i].Name)
			ok = ok && o
		}
	}
	if !ok {
		a.logf("압축 정보가 잘못됨 %s", rel)
		return
	}
	x.Root, x.Rel, x.Title = root, dir, dir
	if a.saveArchive(x) == nil {
		a.archives[id] = x
		a.logf("압축 정보를 가져옴 %s", rel)
	}
}
