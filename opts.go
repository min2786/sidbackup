package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Options: 상세 설정. 표준은 stdOptions 그대로.
type Options struct {
	Scope   string   `json:"scope"` // w: 작업파일은 남기기, a: 모두 백업하기
	Seq     string   `json:"seq"`   // 일반 시퀀스. m: MKV, x: JPEG XL, o: 원본 그대로
	Alp     string   `json:"alp"`   // 투명 시퀀스
	Dep     string   `json:"dep"`   // 16비트 시퀀스
	One     string   `json:"one"`   // 단일 이미지. x, o
	Form    string   `json:"form"`  // z: ZIP, f: 폴더 그대로
	Unit    string   `json:"unit"`  // s: 씬·폴더별, p: 프로젝트 하나
	Place   string   `json:"place"` // d: 외장 디스크, c: 이 PC
	Split   string   `json:"split"` // a: 자동, s: 크기 정하기, n: 나누지 않기
	SplitGB float64  `json:"splitGB"`
	Eff     string   `json:"eff"`            // f: 빠르게, m: 최대
	End     string   `json:"end"`            // a: 삭제 승인 받기, k: PC에 남기기
	Pick    []string `json:"pick,omitempty"` // 사용자가 고른 묶음 키. 없으면 미리 체크할 형식
}

func stdOptions() *Options {
	return &Options{Scope: "w", Seq: "m", Alp: "m", Dep: "m", One: "x", Form: "z", Unit: "s", Place: "d", Split: "a", SplitGB: 25, Eff: "f", End: "a"}
}

func (o *Options) valid() bool {
	in := func(v, set string) bool { return len(v) == 1 && strings.Contains(set, v) }
	return in(o.Scope, "wa") && in(o.Seq, "mxo") && in(o.Alp, "mxo") && in(o.Dep, "mxo") && in(o.One, "xo") && in(o.Form, "zf") && in(o.Unit, "sp") &&
		in(o.Place, "dc") && in(o.Split, "asn") && in(o.Eff, "fm") && in(o.End, "ak") && o.SplitGB >= 0.1 && o.SplitGB <= 2000
}

// pngType: 시퀀스 종류별로 고른 설정을 찾는 데 쓴다.
func pngType(m *PngMeta) string {
	switch {
	case m.Depth == 16:
		return "dep"
	case m.Color == 4 || m.Color == 6:
		return "alp"
	}
	return "seq"
}

func (o *Options) pick(m *PngMeta) string {
	switch pngType(m) {
	case "dep":
		return o.Dep
	case "alp":
		return o.Alp
	}
	return o.Seq
}

func (o *Options) keeps(kind string) bool {
	return o.Scope == "w" && (kind == "work" || kind == "texture")
}

func (o *Options) summary() string {
	s := []string{"작업파일은 남기기"}
	if o.Scope == "a" {
		s[0] = "모두 백업하기"
	}
	switch {
	case o.Form == "f":
		s = append(s, "폴더 그대로")
	case o.Unit == "p":
		s = append(s, "폴더 하나로 ZIP")
	default:
		s = append(s, "씬·폴더별 ZIP")
	}
	if o.Form == "z" && o.Split == "s" {
		s = append(s, fmt.Sprintf("%gGB씩 나눔", o.SplitGB))
	}
	s = append(s, map[string]string{"m": "시퀀스 MKV", "x": "시퀀스 JPEG XL", "o": "시퀀스 원본 그대로"}[o.Seq])
	return strings.Join(s, ", ")
}

// niceDir: 탐색기에서 알아볼 수 있는 폴더 이름
func niceDir(title, id string) string {
	s := []rune(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == ' ' {
			return r
		}
		return '_'
	}, title))
	if len(s) > 60 {
		s = s[:60]
	}
	return strings.TrimSpace(string(s)) + "_" + id
}

// seqName: "scene_0000-0239.mkv"
func seqName(first, last string) string {
	base := func(r string) string { return strings.TrimSuffix(path.Base(r), path.Ext(r)) }
	m1, m2 := seqRe.FindStringSubmatch(base(first)), seqRe.FindStringSubmatch(base(last))
	if m1 == nil || m2 == nil {
		return base(first)
	}
	return m1[1] + m1[2] + "-" + m2[2]
}

// ── 보관목록.txt ─────────────────────────────

const listName, listHead = "보관목록.txt", "[보관 목록]"

func isListName(n string) bool { return n == listName || n == "보관목록 (SID).txt" }

// listText: 폴더 구조를 사람이 읽는 목록으로. 긴 시퀀스는 한 줄로 줄인다.
func listText(title, when string, disks []string, rels []string) string {
	type dir struct {
		subs  map[string]*dir
		files []string
	}
	root := &dir{subs: map[string]*dir{}}
	for _, r := range rels {
		d := root
		ps := strings.Split(r, "/")
		for _, p := range ps[:len(ps)-1] {
			if d.subs[p] == nil {
				d.subs[p] = &dir{subs: map[string]*dir{}}
			}
			d = d.subs[p]
		}
		d.files = append(d.files, ps[len(ps)-1])
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\xEF\xBB\xBF%s %s\r\n보관한 날  %s\r\n위치       %s\r\n되돌리기   SID Backup의 보관함에서 작업 재개\r\n\r\n", listHead, title, when, strings.Join(disks, ", "))
	var walk func(d *dir, ind string)
	walk = func(d *dir, ind string) {
		sort.Strings(d.files)
		seqs := map[string][]string{}
		for _, f := range d.files {
			if k, _, ok := seqKey(f); ok {
				seqs[k] = append(seqs[k], f)
			}
		}
		for _, f := range d.files {
			if k, _, ok := seqKey(f); ok && len(seqs[k]) >= minSeq {
				if l := seqs[k]; l[0] == f {
					fmt.Fprintf(&b, "%s|- %s ~ %s (%d개)\r\n", ind, f, l[len(l)-1], len(l))
				}
				continue
			}
			fmt.Fprintf(&b, "%s|- %s\r\n", ind, f)
		}
		var ns []string
		for n := range d.subs {
			ns = append(ns, n)
		}
		sort.Strings(ns)
		for _, n := range ns {
			fmt.Fprintf(&b, "%s-%s\r\n", ind, n)
			walk(d.subs[n], ind+"  ")
		}
	}
	walk(root, "")
	return b.String()
}

// writeList: 프로젝트 폴더의 보관목록을 지금 상태에 맞게 다시 쓴다. a.mu 필요
func (a *App) writeList(ar *Archive) {
	if ar.Rel == "" {
		return
	}
	seen, rels, disks, when := map[string]bool{}, []string{}, []string{}, ""
	for _, x := range a.archives {
		if x.Root != ar.Root || x.Rel != ar.Rel {
			continue
		}
		for _, b := range x.Bundles {
			for _, e := range b.Files {
				if !e.Deleted || seen[e.Rel] || !strings.HasPrefix(e.Rel, ar.Rel+"/") {
					continue
				}
				seen[e.Rel] = true
				rels = append(rels, e.Rel[len(ar.Rel)+1:])
				when = max(when, x.Created.Format("2006-01-02"))
				if x.Mode == modeIn && !contains(disks, "이 PC") {
					disks = append(disks, "이 PC")
				}
				for _, d := range b.Disks {
					if k := a.cfg.Disks[d]; k != nil && !contains(disks, k.Label) {
						disks = append(disks, k.Label)
					}
				}
			}
		}
	}
	sort.Strings(disks)
	dir := filepath.Join(ar.Root, filepath.FromSlash(ar.Rel))
	p := filepath.Join(dir, listName)
	mine := func(p string) bool {
		b, err := os.ReadFile(p)
		return errors.Is(err, os.ErrNotExist) || (err == nil && strings.HasPrefix(string(b), "\xEF\xBB\xBF"+listHead))
	}
	if !mine(p) { // 사용자가 만든 같은 이름의 파일은 건드리지 않는다
		if p = filepath.Join(dir, "보관목록 (SID).txt"); !mine(p) {
			return
		}
	}
	if len(rels) == 0 {
		os.Remove(p)
		return
	}
	if err := os.WriteFile(p, []byte(listText(path.Base(ar.Rel), when, disks, rels)), 0o644); err != nil {
		a.logf("보관목록을 쓰지 못함 %s: %v", p, err)
	}
}

// ── 예상 용량 ─────────────────────────────

type EstType struct {
	Files int     `json:"files"`
	Bytes int64   `json:"bytes"`
	M     float64 `json:"m"` // MKV 로 줄였을 때 비율. 0 이면 아직 모름
	X     float64 `json:"x"`
}
type Estimate struct {
	Ready bool                `json:"ready"` // 실제로 압축해 보고 잰 값인지
	Types map[string]*EstType `json:"types"`
}

func (a *App) estimate(root, rel string) (*Estimate, error) {
	if !safeRel(rel) {
		return nil, errors.New("잘못된 요청입니다")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	key := root + "|" + rel
	if e := a.est[key]; e != nil {
		c := *e
		c.Types = map[string]*EstType{}
		for k, v := range e.Types {
			t := *v
			c.Types[k] = &t
		}
		return &c, nil
	}
	e := &Estimate{Types: map[string]*EstType{}}
	for _, k := range []string{"seq", "alp", "dep", "one", "wrk", "etc"} {
		e.Types[k] = &EstType{}
	}
	a.est[key] = e
	go a.measure(e, root, rel)
	return &Estimate{Types: map[string]*EstType{}}, nil
}

func (a *App) measure(e *Estimate, root, rel string) {
	files, _, err := listFiles(root, rel)
	if err != nil {
		a.logf("예상 용량 계산 실패 %s: %v", rel, err)
	}
	abs := func(f *Entry) string { return filepath.Join(root, filepath.FromSlash(f.Rel)) }
	groups, samples, small := map[string][]*Entry{}, map[string][]*Entry{}, []*Entry{}
	add := func(t string, f *Entry) {
		a.mu.Lock()
		e.Types[t].Files++
		e.Types[t].Bytes += f.Size
		a.mu.Unlock()
	}
	for _, f := range files {
		a.mu.Lock()
		pin := a.cfg.at(root).effective(relDir(f.Rel)).Pinned
		a.mu.Unlock()
		png := strings.EqualFold(filepath.Ext(f.Rel), ".png")
		switch {
		case pin:
		case f.Kind == "work" || f.Kind == "texture":
			add("wrk", f)
		case f.Kind == "render" && png:
			k, _, _ := seqKey(f.Rel)
			groups[k] = append(groups[k], f)
		case png && f.Kind == "image":
			add("one", f)
			small = append(small, f)
		default:
			add("etc", f)
		}
	}
	for _, g := range groups {
		sort.Slice(g, func(i, j int) bool { return g[i].Rel < g[j].Rel })
		t := "etc"
		if m, err := readPNGHeader(abs(g[0])); err == nil {
			t = pngType(m)
		}
		for _, f := range g {
			add(t, f)
		}
		if t != "etc" && len(g) > len(samples[t]) {
			samples[t] = g
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	tmp, err := os.MkdirTemp("", "sidest")
	if a.ffmpeg != "" && err == nil {
		defer os.RemoveAll(tmp)
		ratio := func(out, in int64, cut float64) float64 {
			if r := float64(out) / float64(max(in, 1)); r < cut {
				return r
			}
			return 1 // 이만큼도 줄지 않으면 원본 그대로 담는다
		}
		jxl := func(fs []*Entry) float64 {
			var in, out int64
			for _, f := range fs {
				m, raw, err := readPNG(abs(f))
				p := filepath.Join(tmp, "x.jxl")
				if err != nil || a.encodeJXL(ctx, p, m, "fast", raw) != nil {
					continue
				}
				if st, err := os.Stat(p); err == nil {
					in, out = in+f.Size, out+st.Size()
				}
			}
			if in == 0 {
				return 1
			}
			return ratio(out, in, .95)
		}
		for t, g := range samples {
			mid := max(0, len(g)/2-6)
			s := g[mid:min(len(g), mid+12)]
			m0, err := readPNGHeader(abs(s[0]))
			if err != nil {
				continue
			}
			var in int64
			p, mkv := filepath.Join(tmp, "x.mkv"), 1.0
			if md := seqMethod(m0); md != "" && a.encodeSeq(ctx, p, md, m0, "fast", len(s), func(i int) ([]byte, error) {
				m, raw, err := readPNG(abs(s[i]))
				if err == nil && (m.W != m0.W || m.H != m0.H || m.Color != m0.Color || m.Depth != m0.Depth) {
					err = errPNGUnsupported
				}
				in += s[i].Size
				return raw, err
			}) == nil {
				if st, err := os.Stat(p); err == nil {
					mkv = ratio(st.Size(), in, .9)
				}
			}
			x := jxl(s[:min(2, len(s))])
			a.mu.Lock()
			e.Types[t].M, e.Types[t].X = mkv, x
			a.mu.Unlock()
		}
		if len(small) > 0 {
			n := len(small) / 2
			x := jxl(small[n:min(len(small), n+3)])
			a.mu.Lock()
			e.Types["one"].X = x
			a.mu.Unlock()
		}
	}
	a.mu.Lock()
	e.Ready = true
	a.mu.Unlock()
}
