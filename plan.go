package main

// 압축하기 전 "얼마나 줄어들지" 예상. 이미 압축한 기록의 실제 비율을 쓰고, 없으면 기본값.

type ratios struct {
	Img float64 `json:"img"`
	Gen float64 `json:"gen"`
}

// ratios: 끝난 묶음에서 (압축한 뒤 / 원래). a.mu 필요
func (a *App) ratios() ratios {
	var ir, is, gr, gs int64
	for _, ar := range a.archives {
		if ar.Mode != modeIn {
			continue
		}
		for _, b := range ar.Bundles {
			if !b.Done || b.Raw <= 0 || len(b.Files) == 0 {
				continue
			}
			switch howOf(b.Files) {
			case "이미지 압축":
				ir, is = ir+b.Raw, is+b.Size
			case "일반 압축":
				gr, gs = gr+b.Raw, gs+b.Size
			}
		}
	}
	r := ratios{0.45, 0.86}
	if ir > 1<<30 { // 1GB 넘게 해 봤으면 실제 비율
		r.Img = min(1, float64(is)/float64(ir))
	}
	if gr > 1<<30 {
		r.Gen = min(1, float64(gs)/float64(gr))
	}
	return r
}

type planView struct {
	ImgRaw int64  `json:"imgRaw"`
	ImgEst int64  `json:"imgEst"`
	GenRaw int64  `json:"genRaw"`
	GenEst int64  `json:"genEst"`
	GenLo  int64  `json:"genLo"`
	GenHi  int64  `json:"genHi"`
	Keep   int64  `json:"keep"`
	Free   uint64 `json:"free"`
	Ratio  ratios `json:"ratio"`
}

// plan: 고른 폴더(와 그 안에서 고른 묶음)를 압축하면 어떻게 될지
func (a *App) plan(items []planItem) (*planView, error) {
	a.mu.Lock()
	r := a.ratios()
	root := a.cfg.Root
	a.mu.Unlock()
	p := &planView{Ratio: r}
	for _, it := range items {
		dir, err := a.where(it.Root, it.Rel)
		if err != nil {
			return nil, err
		}
		if root == "" {
			root = dir
		}
		gs, err := a.groupsOf(dir, it.Rel)
		if err != nil {
			return nil, err
		}
		pick := map[string]bool{}
		for _, k := range it.Pick {
			pick[k] = true
		}
		for _, g := range gs {
			if g.Done || g.Codec == "pinned" || len(pick) > 0 && !pick[g.Key] {
				continue
			}
			c := g.Codec
			if c == "ext" && a.ffx == "" {
				c = "gen"
			}
			switch c {
			case "base", "ext":
				p.ImgRaw += g.Bytes
			case "gen":
				p.GenRaw += g.Bytes
			default:
				p.Keep += g.Bytes
			}
		}
		if it.Root != "" {
			root = it.Root
		}
	}
	p.ImgEst = int64(float64(p.ImgRaw) * r.Img)
	p.GenEst = int64(float64(p.GenRaw) * r.Gen)
	p.GenLo = int64(float64(p.GenRaw) * max(0.5, r.Gen-0.12))
	p.GenHi = int64(float64(p.GenRaw) * min(1, r.Gen+0.08))
	p.Free = freeOf(root)
	return p, nil
}

type planItem struct {
	Root, Rel string
	Pick      []string
}
