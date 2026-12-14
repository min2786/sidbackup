package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var thumbMu sync.Mutex // 큰 이미지를 한꺼번에 여러 장 풀지 않는다

func readImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c, _, err := image.DecodeConfig(f)
	if err != nil || c.Width*c.Height > 100e6 || c.Width < 1 || c.Height < 1 {
		return nil, fmt.Errorf("읽을 수 없는 이미지")
	}
	f.Seek(0, 0)
	img, _, err := image.Decode(f)
	return img, err
}

// thumbOf: 작은 JPEG 와, 화면이 비었거나 어두운지 가늠하는 값(밝기 차이)을 돌려준다.
func thumbOf(path string, w int) ([]byte, int, error) {
	thumbMu.Lock()
	defer thumbMu.Unlock()
	img, err := readImage(path)
	if err != nil {
		return nil, 0, err
	}
	b := img.Bounds()
	h := max(1, b.Dy()*w/b.Dx())
	if h > w {
		h, w = w, max(1, b.Dx()*w/b.Dy())
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	lo, hi := uint32(0xffff), uint32(0)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// 네 점의 평균으로 줄여 계단 현상을 줄인다
			var r, g, bl uint32
			for k := 0; k < 4; k++ {
				sx := b.Min.X + min(b.Dx()-1, (4*x+1+2*(k&1))*b.Dx()/(4*w))
				sy := b.Min.Y + min(b.Dy()-1, (4*y+1+2*(k>>1))*b.Dy()/(4*h))
				cr, cg, cb, ca := img.At(sx, sy).RGBA()
				n := 0xffff - ca // 투명한 곳은 흰색
				r, g, bl = r+cr+n, g+cg+n, bl+cb+n
			}
			l := (r + g + bl) / 12
			lo, hi = min(lo, l), max(hi, l)
			out.Set(x, y, color.RGBA64{uint16(r / 4), uint16(g / 4), uint16(bl / 4), 0xffff})
		}
	}
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 84})
	return buf.Bytes(), int(hi-lo) >> 8, err
}

func thumbable(e *Entry) bool {
	x := strings.ToLower(filepath.Ext(e.Rel))
	return (e.Kind == "render" || e.Kind == "image") && (x == ".png" || x == ".jpg" || x == ".jpeg") && e.Size < 200<<20
}

// frames: 대표로 쓸 만한 이미지를 고르게 최대 n 장. 렌더가 있으면 렌더에서만.
func frames(files []*Entry, n int) (out []*Entry) {
	for _, kind := range []string{"render", "image"} {
		var l []*Entry
		for _, e := range files {
			if e.Kind == kind && thumbable(e) {
				l = append(l, e)
			}
		}
		if len(l) == 0 {
			continue
		}
		n = min(n, len(l))
		for i := 0; i < n; i++ {
			out = append(out, l[(2*i+1)*len(l)/(2*n)])
		}
		return
	}
	return
}

// makeThumbs: 디스크 없이도 알아볼 수 있게 대표 장면 10장을 남긴다.
func (a *App) makeThumbs(ar *Archive) {
	var files []*Entry
	for _, b := range ar.Bundles {
		files = append(files, b.Files...)
	}
	dir := filepath.Join(a.dir, "catalog", "thumbs")
	os.MkdirAll(dir, 0o755)
	best, score := 0, -1
	for i, e := range frames(files, 10) {
		b, s, err := thumbOf(srcPath(ar, e), 1280)
		if err != nil || os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%d.jpg", ar.ID, i)), b, 0o644) != nil {
			continue
		}
		s = min(s, 60) - abs(i-5) // 비어 있지 않으면서 가운데에 가까운 장면
		if s > score {
			best, score = i, s
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ar.Thumb = best
	a.saveArchive(ar)
}

func (a *App) thumbPath(id string, n int) string {
	p := filepath.Join(a.dir, "catalog", "thumbs", fmt.Sprintf("%s-%d.jpg", id, n))
	if _, err := os.Stat(p); err != nil {
		if o := filepath.Join(a.dir, "catalog", "thumbs", id+".jpg"); n == 0 {
			return o // 0.1 버전에서 만든 것
		}
	}
	return p
}

// projThumb: 아직 백업하지 않은 프로젝트의 대표 이미지. 한 번 만들면 다시 쓴다.
func (a *App) projThumb(root, rel string) string {
	h := sha256.Sum256([]byte(root + "|" + rel))
	p := filepath.Join(a.dir, "pthumb", hex.EncodeToString(h[:8])+"-L.jpg")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	files, _, err := listFiles(root, rel)
	if err != nil {
		return ""
	}
	var keep []byte
	for _, e := range frames(files, 3) {
		b, s, err := thumbOf(filepath.Join(root, filepath.FromSlash(e.Rel)), 1280)
		if err != nil {
			continue
		}
		if keep = b; s > 25 {
			break
		}
	}
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, keep, 0o644) // 이미지가 없으면 빈 파일로 남겨 다시 찾지 않는다
	return p
}

// sceneThumb: 압축한 폴더 보기에서 쓸 씬별 작은 그림 (BMP, 160x100). 원본을 지우기 전에 만든다.
func (a *App) sceneThumb(id, key string) string {
	h := sha256.Sum256([]byte(key))
	return filepath.Join(a.dir, "catalog", "thumbs", id+"-s"+hex.EncodeToString(h[:6])+".bmp")
}

func (a *App) sceneThumbs(ar *Archive) {
	a.mu.Lock()
	by, order := map[string][]*Entry{}, []string{}
	for _, b := range ar.Bundles {
		for _, e := range b.Files {
			if !thumbable(e) || e.Deleted {
				continue
			}
			k := sceneKey(e)
			if by[k] == nil {
				order = append(order, k)
			}
			by[k] = append(by[k], e)
		}
	}
	a.mu.Unlock()
	os.MkdirAll(filepath.Join(a.dir, "catalog", "thumbs"), 0o755)
	for _, k := range order {
		p := a.sceneThumb(ar.ID, k)
		if exists(p) {
			continue
		}
		l := by[k]
		if b, err := thumbBMP(srcPath(ar, l[len(l)/2]), 160, 100); err == nil {
			os.WriteFile(p, b, 0o644)
		}
	}
}

// thumbBMP: w x h 흰 바탕 가운데에 맞춘 24비트 BMP. 화면 쪽에서 따로 풀 필요가 없다.
func thumbBMP(path string, w, h int) ([]byte, error) {
	thumbMu.Lock()
	defer thumbMu.Unlock()
	img, err := readImage(path)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	tw, th := w, max(1, b.Dy()*w/b.Dx())
	if th > h {
		tw, th = max(1, b.Dx()*h/b.Dy()), h
	}
	ox, oy := (w-tw)/2, (h-th)/2
	row := (w*3 + 3) &^ 3
	out := make([]byte, 54+row*h)
	le := func(o int, v uint32) {
		out[o], out[o+1], out[o+2], out[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	out[0], out[1] = 'B', 'M'
	le(2, uint32(len(out)))
	le(10, 54)
	le(14, 40)
	le(18, uint32(w))
	le(22, uint32(h))
	out[26], out[28] = 1, 24
	le(34, uint32(row*h))
	for i := 54; i < len(out); i++ {
		out[i] = 0xff
	}
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			var r, g, bl uint32
			for k := 0; k < 4; k++ {
				sx := b.Min.X + min(b.Dx()-1, (4*x+1+2*(k&1))*b.Dx()/(4*tw))
				sy := b.Min.Y + min(b.Dy()-1, (4*y+1+2*(k>>1))*b.Dy()/(4*th))
				cr, cg, cb, ca := img.At(sx, sy).RGBA()
				n := 0xffff - ca
				r, g, bl = r+cr+n, g+cg+n, bl+cb+n
			}
			o := 54 + (h-1-(oy+y))*row + (ox+x)*3
			out[o], out[o+1], out[o+2] = byte(bl/4>>8), byte(g/4>>8), byte(r/4>>8)
		}
	}
	return out, nil
}
