package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func findFFmpeg() string {
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		if p, err = filepath.Abs(p); err == nil {
			return p
		}
	}
	return ""
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func (a *App) ff(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, a.ffmpeg, append([]string{"-nostdin", "-hide_banner", "-v", "error", "-y"}, args...)...)
	hideWindow(c)
	return c
}

func size(m *PngMeta) string { return fmt.Sprintf("%dx%d", m.W, m.H) }

// 시퀀스 전체를 무손실 영상 파일 하나로 묶는 방식들.
//
//	mkv  8비트 RGB: 무손실 H.264(RGB)
//	mkva 8비트 투명: 세로로 두 배인 화면의 위쪽에 색, 아래쪽에 투명 값을 담은 무손실 H.264(RGB)
//	ffv1 16비트와 흑백: FFV1
func seqMethod(m *PngMeta) string {
	switch {
	case m.Color == 2 && m.Depth == 8:
		return "mkv"
	case m.Color == 6 && m.Depth == 8:
		return "mkva"
	case ffv1Fmt(m) != "":
		return "ffv1"
	}
	return ""
}

func ffv1Fmt(m *PngMeta) string {
	return map[string]string{"gray": "gray", "gray16be": "gray16le", "rgb48be": "gbrp16le", "rgba64be": "gbrap16le"}[m.pixFmt()]
}

// coded: 영상 안에 실제로 담기는 화면의 크기와 형식
func coded(method string, m *PngMeta) *PngMeta {
	if method == "mkva" {
		return &PngMeta{W: m.W, H: m.H * 2, Color: 2, Depth: 8}
	}
	return m
}

func packFrame(method string, m *PngMeta, raw []byte) []byte {
	if method != "mkva" {
		return raw
	}
	n := m.W * m.H
	out := make([]byte, n*6)
	for i := 0; i < n; i++ {
		copy(out[i*3:], raw[i*4:i*4+3])
		v := raw[i*4+3]
		k := (n + i) * 3
		out[k], out[k+1], out[k+2] = v, v, v
	}
	return out
}

func unpackFrame(method string, m *PngMeta, raw []byte) []byte {
	if method != "mkva" {
		return raw
	}
	n := m.W * m.H
	out := make([]byte, n*4)
	for i := 0; i < n; i++ {
		copy(out[i*4:], raw[i*3:i*3+3])
		out[i*4+3] = raw[(n+i)*3]
	}
	return out
}

func (a *App) encodeSeq(ctx context.Context, dst, method string, m *PngMeta, mode string, n int, frame func(i int) ([]byte, error)) error {
	preset := "veryfast"
	if mode == "max" {
		preset = "slow"
	}
	cm := coded(method, m)
	args := []string{"-f", "rawvideo", "-pix_fmt", cm.pixFmt(), "-s", size(cm), "-r", "30", "-i", "pipe:0"}
	if method == "ffv1" {
		args = append(args, "-c:v", "ffv1", "-level", "3", "-g", "1", "-context", "1", "-slicecrc", "1", "-pix_fmt", ffv1Fmt(m))
	} else {
		args = append(args, "-c:v", "libx264rgb", "-preset", preset, "-qp", "0", "-g", "30")
	}
	c := a.ff(ctx, append(args, "-f", "matroska", dst)...)
	var eb bytes.Buffer
	c.Stderr = &eb
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	var werr error
	for i := 0; i < n && werr == nil; i++ {
		var raw []byte
		if raw, werr = frame(i); werr == nil {
			_, werr = in.Write(packFrame(method, m, raw))
		}
	}
	in.Close()
	err = c.Wait()
	if werr != nil && err == nil {
		return werr
	}
	if err != nil {
		return fmt.Errorf("영상 압축 실패: %v %s", err, eb.String())
	}
	return nil
}

// decodeRaw: 압축 파일을 풀어 프레임마다 fn 을 부른다. n 장보다 많거나 적으면 오류.
func (a *App) decodeRaw(ctx context.Context, src string, m *PngMeta, n int, fn func(i int, raw []byte) error) error {
	args := []string{"-i", src, "-f", "rawvideo", "-pix_fmt", m.pixFmt()}
	if n > 1 {
		args = append(args, "-fps_mode", "passthrough")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := a.ff(ctx, append(args, "pipe:1")...)
	var eb bytes.Buffer
	c.Stderr = &eb
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	buf := make([]byte, m.rawSize())
	for i := 0; i < n; i++ {
		if _, err := io.ReadFull(out, buf); err != nil {
			cancel()
			c.Wait()
			return fmt.Errorf("압축 해제 실패(%d/%d장): %s", i, n, eb.String())
		}
		if err := fn(i, buf); err != nil {
			cancel()
			c.Wait()
			return err
		}
	}
	extra, _ := io.Copy(io.Discard, out)
	if err := c.Wait(); err != nil {
		return err
	}
	if extra != 0 {
		return fmt.Errorf("압축 해제 결과가 예상보다 큽니다")
	}
	return nil
}

func (a *App) encodeJXL(ctx context.Context, dst string, m *PngMeta, mode string, raw []byte) error {
	effort := "3"
	if mode == "max" {
		effort = "7"
	}
	c := a.ff(ctx, "-f", "rawvideo", "-pix_fmt", m.pixFmt(), "-s", size(m), "-i", "pipe:0",
		"-frames:v", "1", "-c:v", "libjxl", "-distance", "0", "-effort", effort, "-f", "image2pipe", dst)
	c.Stdin = bytes.NewReader(raw)
	if o, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("JXL 압축 실패: %v %s", err, o)
	}
	return nil
}
