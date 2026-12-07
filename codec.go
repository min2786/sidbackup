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

// encodeMKV: 8비트 RGB 프레임들을 무손실 H.264(RGB)로 묶는다.
func (a *App) encodeMKV(ctx context.Context, dst string, m *PngMeta, mode string, n int, frame func(i int) ([]byte, error)) error {
	preset := "veryfast"
	if mode == "max" {
		preset = "slow"
	}
	c := a.ff(ctx, "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", size(m), "-r", "30", "-i", "pipe:0",
		"-c:v", "libx264rgb", "-preset", preset, "-qp", "0", "-g", "30", "-f", "matroska", dst)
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
			_, werr = in.Write(raw)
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
