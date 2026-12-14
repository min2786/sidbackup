package main

import (
	"compress/flate"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// 일반 압축: 이미지가 아닌 파일(작업파일, EXR 등)을 한 글자도 다르지 않게 줄인다.
// 원래 파일 옆에 "이름.sidz" 로 두고, 되돌릴 때 내용 해시로 확인한다.

const genExt = ".sidz"

// 이미 압축된 형식이라 줄지 않는 파일
var keepExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".heic": true, ".avif": true,
	".mp4": true, ".mov": true, ".avi": true, ".mkv": true, ".m4v": true, ".wmv": true, ".webm": true,
	".mp3": true, ".aac": true, ".m4a": true, ".ogg": true, ".flac": true,
	".zip": true, ".7z": true, ".rar": true, ".gz": true, ".xz": true, ".zst": true, genExt: true,
}

func genOK(rel string) bool {
	return !keepExt[strings.ToLower(filepath.Ext(rel))] && !isInfo(filepath.Base(rel)) && !strings.Contains(rel, pcFolder)
}

// compressGen: 아직 줄이지 않은 파일을 일반 압축한다. 3% 넘게 줄지 않으면 그대로 둔다.
func (a *App) compressGen(j *Job, ar *Archive, files []*Entry, tmp string) (members []member, err error) {
	for i, e := range files {
		if e.Method != "store" || !genOK(e.Rel) {
			continue
		}
		if j.ctx.Err() != nil {
			return nil, j.ctx.Err()
		}
		a.set(j, func() { j.Msg = fmt.Sprintf("%s 일반 압축 중", filepath.Base(e.Rel)) })
		src, err := os.Open(srcPath(ar, e))
		if err != nil {
			continue
		}
		t := filepath.Join(tmp, fmt.Sprintf("g%d%s", i, genExt))
		out, err := os.Create(t)
		if err != nil {
			src.Close()
			return nil, err
		}
		h := sha256.New()
		zw, _ := flate.NewWriter(out, 6)
		_, err = io.CopyBuffer(io.MultiWriter(zw, h), ctlReader{a, j, src, true}, make([]byte, 1<<20))
		src.Close()
		if err == nil {
			err = zw.Close()
		}
		if err == nil {
			err = out.Sync()
		}
		out.Close()
		if err != nil {
			os.Remove(t)
			if j.ctx.Err() != nil {
				return nil, j.ctx.Err()
			}
			continue
		}
		st, _ := os.Stat(t)
		if st == nil || float64(st.Size()) > float64(e.Size)*0.97 {
			os.Remove(t) // 줄지 않음: 그대로 둔다
			continue
		}
		sha := hex.EncodeToString(h.Sum(nil))
		// 풀어서 원본과 같은지 확인
		if got, err := unflateSHA(t); err != nil || got != sha {
			os.Remove(t)
			continue
		}
		name := e.Rel + genExt
		for n := 1; exists(filepath.Join(ar.Root, filepath.FromSlash(name))); n++ {
			name = fmt.Sprintf("%s (%d)%s", e.Rel, n, genExt)
		}
		e.Method, e.Member, e.SHA = "z", name, sha
		members = append(members, member{tmp: filepath.Base(t), name: name})
	}
	return members, nil
}

func unflateSHA(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, flate.NewReader(f), make([]byte, 1<<20)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// restoreGen: 일반 압축한 파일 하나를 되돌린다.
func restoreGen(r io.Reader, w io.Writer, sha string) error {
	h := sha256.New()
	if _, err := io.CopyBuffer(io.MultiWriter(w, h), flate.NewReader(r), make([]byte, 1<<20)); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		return errors.New("내용이 손상되었습니다")
	}
	return nil
}
