package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// 확장 코덱: TIFF, TGA 를 읽고 다시 쓰는 ffmpeg (tools/ffmpeg-min.sh ext 로 만들어 배포 파일에 붙인다).
// 필요할 때만 받아 %APPDATA%\SIDBackup\codec 에 둔다. 기본 압축은 작은 ffmpeg 가 한다.

const (
	codecZip = "ffmpeg-ext.zip"
	codecURL = "https://github.com/min2786/sidbackup/releases/latest/download/"
)

type codecState struct {
	Ext   bool   `json:"ext"`
	Busy  bool   `json:"busy"`
	Got   int64  `json:"got"`
	Total int64  `json:"total"`
	Err   string `json:"err"`
	Ask   string `json:"ask"` // ask, auto, never
}

func (a *App) codecPath() string { return filepath.Join(a.dir, "codec", "ffmpeg.exe") }

// findExt: 받아 둔 확장 코덱. 시험할 때는 SIDBACKUP_FFX 로 정한다.
func (a *App) findExt() string {
	if p := os.Getenv("SIDBACKUP_FFX"); p != "" {
		return p
	}
	if exists(a.codecPath()) {
		return a.codecPath()
	}
	return ""
}

// a.mu 필요
func (a *App) codecView() codecState {
	s := a.dl
	s.Ext = a.ffx != ""
	s.Ask = a.cfg.CodecAsk
	if s.Ask == "" {
		s.Ask = "ask"
	}
	return s
}

func (a *App) getCodec() error {
	a.mu.Lock()
	if a.dl.Busy {
		a.mu.Unlock()
		return nil
	}
	a.dl = codecState{Busy: true}
	a.mu.Unlock()
	go func() {
		err := a.downloadCodec()
		a.mu.Lock()
		a.dl.Busy = false
		if err != nil {
			a.dl.Err = err.Error()
			a.logf("확장 코덱 받기 실패: %v", err)
		} else {
			a.ffx = a.codecPath()
			a.logf("확장 코덱을 받았습니다 (%s)", human(uint64(a.dl.Total)))
		}
		a.mu.Unlock()
	}()
	return nil
}

func (a *App) downloadCodec() error {
	cl := &http.Client{Timeout: 30 * time.Minute}
	base := os.Getenv("SIDBACKUP_CODEC_URL")
	if base == "" {
		base = codecURL
	}
	// 체크섬 목록에서 zip 의 sha256 을 찾는다
	r, err := cl.Get(base + "ffmpeg-ext.sha256")
	if err != nil {
		return errors.New("인터넷에 연결할 수 없습니다")
	}
	sums, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body.Close()
	want := ""
	for _, l := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(l); len(f) == 2 && strings.TrimPrefix(f[1], "*") == codecZip {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return errors.New("확장 코덱의 체크섬을 찾지 못했습니다")
	}
	r, err = cl.Get(base + codecZip)
	if err != nil {
		return errors.New("확장 코덱을 받지 못했습니다")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("확장 코덱을 받지 못했습니다 (%d)", r.StatusCode)
	}
	dir := filepath.Dir(a.codecPath())
	os.MkdirAll(dir, 0o755)
	tmp := filepath.Join(dir, "download.zip")
	defer os.Remove(tmp)
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.dl.Total = r.ContentLength
	a.mu.Unlock()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		n, e := r.Body.Read(buf)
		if n > 0 {
			f.Write(buf[:n])
			h.Write(buf[:n])
			a.mu.Lock()
			a.dl.Got += int64(n)
			a.mu.Unlock()
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			f.Close()
			return errors.New("받는 중에 연결이 끊겼습니다")
		}
	}
	f.Close()
	if hex.EncodeToString(h.Sum(nil)) != want {
		return errors.New("받은 파일이 손상되었습니다. 다시 받아 주세요")
	}
	z, err := zip.OpenReader(tmp)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, zf := range z.File {
		if zf.Name == "ffmpeg.exe" {
			rc, err := zf.Open()
			if err != nil {
				return err
			}
			out := a.codecPath() + ".new"
			w, err := os.Create(out)
			if err == nil {
				_, err = io.Copy(w, rc)
				w.Close()
			}
			rc.Close()
			if err != nil {
				return err
			}
			return os.Rename(out, a.codecPath())
		}
	}
	return errors.New("받은 파일에 ffmpeg.exe 가 없습니다")
}

// ── TIFF, TGA 읽고 쓰기 ──

var extFmt = map[string]string{".tif": "tiff", ".tiff": "tiff", ".tga": "targa"}

func isExt(rel string) bool { return extFmt[strings.ToLower(filepath.Ext(rel))] != "" }

// 원본 픽셀 형식 → PNG 와 같은 배치의 (색 종류, 비트)
var extPix = map[string][2]int{
	"gray": {0, 8}, "gray16le": {0, 16}, "gray16be": {0, 16},
	"rgb24": {2, 8}, "bgr24": {2, 8}, "rgb48le": {2, 16}, "rgb48be": {2, 16},
	"ya8": {4, 8}, "ya16le": {4, 16}, "ya16be": {4, 16},
	"rgba": {6, 8}, "bgra": {6, 8}, "rgba64le": {6, 16}, "rgba64be": {6, 16},
}

var probeRe = regexp.MustCompile(`Video: (\w+)[^,]*, (\w+)[^,]*, (\d+)x(\d+)`)

func (a *App) ffxCmd(ctx context.Context, args ...string) (*exec.Cmd, error) {
	a.mu.Lock()
	p := a.ffx
	a.mu.Unlock()
	if p == "" {
		return nil, errors.New("확장 코덱이 없습니다")
	}
	c := exec.CommandContext(ctx, p, append([]string{"-nostdin", "-hide_banner", "-y"}, args...)...)
	hideWindow(c)
	return c, nil
}

// extHeader: 크기와 픽셀 형식만 본다.
func (a *App) extHeader(path string) (*PngMeta, error) {
	return a.extHeaderAs(path, extFmt[strings.ToLower(filepath.Ext(path))])
}

// inArgs: TGA 는 파일 앞부분으로 알아볼 수 없어 형식을 정해 준다.
func inArgs(path, ext string) []string { return []string{"-f", "image2", "-c:v", ext, "-i", path} }

func (a *App) extHeaderAs(path, ext string) (*PngMeta, error) {
	c, err := a.ffxCmd(context.Background(), inArgs(path, ext)...)
	if err != nil {
		return nil, err
	}
	o, _ := c.CombinedOutput()
	m := probeRe.FindStringSubmatch(string(o))
	if m == nil {
		return nil, errPNGUnsupported
	}
	cd, ok := extPix[m[2]]
	if !ok {
		return nil, errPNGUnsupported // CMYK, 부동소수점 등은 그대로 둔다
	}
	var w, h int
	fmt.Sscanf(m[3]+" "+m[4], "%d %d", &w, &h)
	return &PngMeta{W: w, H: h, Color: cd[0], Depth: cd[1], Ext: ext, Src: m[2]}, nil
}

// readImg: PNG 는 직접, TIFF·TGA 는 확장 코덱으로 PNG 와 같은 배치의 픽셀을 얻는다.
func (a *App) readImg(path string) (*PngMeta, []byte, error) {
	if !isExt(path) {
		return readPNG(path)
	}
	return a.readExt(path, extFmt[strings.ToLower(filepath.Ext(path))])
}

// readExt: 이름과 상관없이 확장 형식으로 읽는다 (되돌릴 때 임시 파일).
func (a *App) readExt(path, ext string) (*PngMeta, []byte, error) {
	m, err := a.extHeaderAs(path, ext)
	if err != nil {
		return nil, nil, err
	}
	c, err := a.ffxCmd(context.Background(), append(append([]string{"-v", "error"}, inArgs(path, ext)...), "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", m.pixFmt(), "pipe:1")...)
	if err != nil {
		return nil, nil, err
	}
	var eb bytes.Buffer
	c.Stderr = &eb
	raw, err := c.Output()
	if err != nil || len(raw) != m.rawSize() {
		return nil, nil, fmt.Errorf("%s 를 읽지 못했습니다: %v %s", filepath.Base(path), err, strings.TrimSpace(eb.String()))
	}
	return m, raw, nil
}

func (a *App) readImgHeader(path string) (*PngMeta, error) {
	if !isExt(path) {
		return readPNGHeader(path)
	}
	return a.extHeader(path)
}

// encodeImg: 되돌릴 때 원래 형식으로 쓴다.
func (a *App) encodeImg(w io.Writer, m *PngMeta, raw []byte) error {
	if m.Ext == "" {
		return encodePNG(w, m, raw)
	}
	args := []string{"-v", "error", "-f", "rawvideo", "-pix_fmt", m.pixFmt(), "-s", size(m), "-i", "pipe:0", "-frames:v", "1", "-c:v", m.Ext, "-pix_fmt", m.Src}
	if m.Ext == "tiff" {
		args = append(args, "-compression_algo", "lzw")
	}
	c, err := a.ffxCmd(context.Background(), append(args, "-f", "image2pipe", "pipe:1")...)
	if err != nil {
		return err
	}
	var eb bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = bytes.NewReader(raw), bufio.NewWriter(w), &eb
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s 로 되돌리지 못했습니다: %v %s", m.Ext, err, strings.TrimSpace(eb.String()))
	}
	return c.Stdout.(*bufio.Writer).Flush()
}
