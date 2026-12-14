package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

// PNG 을 픽셀(raw)과 부가정보(ICC, 감마, DPI 등 원본 청크)로 나눠 읽고 다시 만든다.
// 픽셀 값은 변환하지 않고, 부가 청크는 바이트 그대로 보존한다.

var errPNGUnsupported = errors.New("영상/JXL 압축 대상이 아닌 PNG")

const maxRaw = 1 << 30

var pngSig = []byte("\x89PNG\r\n\x1a\n")

// PngMeta: IHDR 값과, IDAT 앞/뒤에 있던 청크들의 원본 바이트.
type PngMeta struct {
	W, H         int
	Depth, Color int
	Pre, Post    []byte
	Ext          string `json:",omitempty"` // 확장 형식: tiff, targa (없으면 PNG)
	Src          string `json:",omitempty"` // 확장 형식의 원래 픽셀 형식
}

func (m *PngMeta) channels() int {
	switch m.Color {
	case 0:
		return 1
	case 2:
		return 3
	case 4:
		return 2
	case 6:
		return 4
	}
	return 0
}
func (m *PngMeta) bpp() int     { return m.channels() * m.Depth / 8 }
func (m *PngMeta) rawSize() int { return m.W * m.H * m.bpp() }

// ffmpeg 의 raw 픽셀 형식 이름. PNG 원본 배열(빅엔디언)과 같은 배치.
func (m *PngMeta) pixFmt() string {
	switch [2]int{m.Color, m.Depth} {
	case [2]int{0, 8}:
		return "gray"
	case [2]int{0, 16}:
		return "gray16be"
	case [2]int{2, 8}:
		return "rgb24"
	case [2]int{2, 16}:
		return "rgb48be"
	case [2]int{4, 8}:
		return "ya8"
	case [2]int{4, 16}:
		return "ya16be"
	case [2]int{6, 8}:
		return "rgba"
	case [2]int{6, 16}:
		return "rgba64be"
	}
	return ""
}

func readPNG(path string) (*PngMeta, []byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	return decodePNG(bufio.NewReaderSize(f, 1<<20))
}

// readPNGHeader 는 앞 33바이트만 읽어 종류를 빠르게 판별한다.
func readPNGHeader(path string) (*PngMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, 33)
	if _, err := io.ReadFull(f, b); err != nil {
		return nil, errPNGUnsupported
	}
	if !bytes.Equal(b[:8], pngSig) || string(b[12:16]) != "IHDR" {
		return nil, errPNGUnsupported
	}
	return parseIHDR(b[16:29])
}

func parseIHDR(d []byte) (*PngMeta, error) {
	if len(d) != 13 {
		return nil, errPNGUnsupported
	}
	w, h := binary.BigEndian.Uint32(d), binary.BigEndian.Uint32(d[4:])
	if w == 0 || h == 0 || w > 65535 || h > 65535 || d[10] != 0 || d[11] != 0 || d[12] != 0 {
		return nil, errPNGUnsupported // 인터레이스 등
	}
	m := &PngMeta{W: int(w), H: int(h), Depth: int(d[8]), Color: int(d[9])}
	if m.pixFmt() == "" || int64(m.W)*int64(m.H)*int64(m.bpp()) > maxRaw {
		return nil, errPNGUnsupported // 팔레트 등
	}
	return m, nil
}

func decodePNG(r io.Reader) (*PngMeta, []byte, error) {
	sig := make([]byte, 8)
	if _, err := io.ReadFull(r, sig); err != nil || !bytes.Equal(sig, pngSig) {
		return nil, nil, errPNGUnsupported
	}
	var m *PngMeta
	var idat bytes.Buffer
	state := 0 // 0: IDAT 전, 1: IDAT 중, 2: IDAT 후
	for {
		var hd [8]byte
		if _, err := io.ReadFull(r, hd[:]); err != nil {
			return nil, nil, errPNGUnsupported
		}
		n := binary.BigEndian.Uint32(hd[:4])
		typ := string(hd[4:])
		if n > maxRaw {
			return nil, nil, errPNGUnsupported
		}
		data := make([]byte, n+4)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, nil, errPNGUnsupported
		}
		body := data[:n]
		c := crc32.NewIEEE()
		c.Write(hd[4:])
		c.Write(body)
		if c.Sum32() != binary.BigEndian.Uint32(data[n:]) {
			return nil, nil, errPNGUnsupported
		}
		if m == nil {
			if typ != "IHDR" {
				return nil, nil, errPNGUnsupported
			}
			var err error
			if m, err = parseIHDR(body); err != nil {
				return nil, nil, err
			}
			continue
		}
		switch typ {
		case "IDAT":
			if state == 2 {
				return nil, nil, errPNGUnsupported
			}
			state = 1
			idat.Write(body)
			continue
		case "IHDR", "acTL", "fcTL", "fdAT":
			return nil, nil, errPNGUnsupported
		case "IEND":
			// IEND 뒤에 데이터가 더 있으면 되살릴 수 없으므로 원본 그대로 보관
			var one [1]byte
			if k, _ := r.Read(one[:]); k > 0 || state == 0 {
				return nil, nil, errPNGUnsupported
			}
			raw, err := unfilter(m, &idat)
			return m, raw, err
		}
		raw := append(append([]byte{}, hd[:]...), data...)
		if state == 0 {
			m.Pre = append(m.Pre, raw...)
		} else {
			state = 2
			m.Post = append(m.Post, raw...)
		}
		if len(m.Pre)+len(m.Post) > 8<<20 {
			return nil, nil, errPNGUnsupported
		}
	}
}

func unfilter(m *PngMeta, idat io.Reader) ([]byte, error) {
	zr, err := zlib.NewReader(idat)
	if err != nil {
		return nil, errPNGUnsupported
	}
	bpp, stride := m.bpp(), m.W*m.bpp()
	out := make([]byte, m.rawSize())
	prev := make([]byte, stride)
	var ft [1]byte
	for y := 0; y < m.H; y++ {
		if _, err := io.ReadFull(zr, ft[:]); err != nil {
			return nil, errPNGUnsupported
		}
		cur := out[y*stride : (y+1)*stride]
		if _, err := io.ReadFull(zr, cur); err != nil {
			return nil, errPNGUnsupported
		}
		switch ft[0] {
		case 0:
		case 1:
			for i := bpp; i < stride; i++ {
				cur[i] += cur[i-bpp]
			}
		case 2:
			for i := range cur {
				cur[i] += prev[i]
			}
		case 3:
			for i := range cur {
				l := 0
				if i >= bpp {
					l = int(cur[i-bpp])
				}
				cur[i] += byte((l + int(prev[i])) / 2)
			}
		case 4:
			for i := range cur {
				var a, c int
				if i >= bpp {
					a, c = int(cur[i-bpp]), int(prev[i-bpp])
				}
				cur[i] += paeth(a, int(prev[i]), c)
			}
		default:
			return nil, errPNGUnsupported
		}
		prev = cur
	}
	// 끝까지 읽어 zlib 체크섬 확인. 픽셀이 더 남아 있으면 비정상 파일.
	if n, err := io.Copy(io.Discard, zr); err != nil || n != 0 {
		return nil, errPNGUnsupported
	}
	return out, nil
}

func paeth(a, b, c int) byte {
	p := a + b - c
	pa, pb, pc := abs(p-a), abs(p-b), abs(p-c)
	if pa <= pb && pa <= pc {
		return byte(a)
	}
	if pb <= pc {
		return byte(b)
	}
	return byte(c)
}
func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

type idatWriter struct{ w io.Writer }

func (i idatWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return len(p), writeChunk(i.w, "IDAT", p)
}

func writeChunk(w io.Writer, typ string, data []byte) error {
	var b [8]byte
	binary.BigEndian.PutUint32(b[:], uint32(len(data)))
	copy(b[4:], typ)
	c := crc32.NewIEEE()
	c.Write(b[4:])
	c.Write(data)
	if _, err := w.Write(b[:]); err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	return binary.Write(w, binary.BigEndian, c.Sum32())
}

func encodePNG(w io.Writer, m *PngMeta, raw []byte) error {
	if len(raw) != m.rawSize() {
		return fmt.Errorf("픽셀 크기가 맞지 않습니다")
	}
	if _, err := w.Write(pngSig); err != nil {
		return err
	}
	ih := make([]byte, 13)
	binary.BigEndian.PutUint32(ih, uint32(m.W))
	binary.BigEndian.PutUint32(ih[4:], uint32(m.H))
	ih[8], ih[9] = byte(m.Depth), byte(m.Color)
	if err := writeChunk(w, "IHDR", ih); err != nil {
		return err
	}
	if _, err := w.Write(m.Pre); err != nil {
		return err
	}
	bw := bufio.NewWriterSize(idatWriter{w}, 1<<20)
	zw, _ := zlib.NewWriterLevel(bw, 6)
	bpp, stride := m.bpp(), m.W*m.bpp()
	zero := make([]byte, stride)
	cand := make([][]byte, 4)
	for i := range cand {
		cand[i] = make([]byte, stride+1)
	}
	types := []byte{0, 1, 2, 4}
	for y := 0; y < m.H; y++ {
		cur := raw[y*stride : (y+1)*stride]
		prev := zero
		if y > 0 {
			prev = raw[(y-1)*stride : y*stride]
		}
		var sum [4]int
		for k := range cand {
			cand[k][0] = types[k]
		}
		for i, v := range cur {
			var a, c byte
			if i >= bpp {
				a, c = cur[i-bpp], prev[i-bpp]
			}
			b := prev[i]
			vals := [4]byte{v, v - a, v - b, v - paeth(int(a), int(b), int(c))}
			for k, x := range vals {
				cand[k][i+1] = x
				sum[k] += abs(int(int8(x)))
			}
		}
		best := 0
		for k := 1; k < 4; k++ {
			if sum[k] < sum[best] {
				best = k
			}
		}
		if _, err := zw.Write(cand[best]); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	if _, err := w.Write(m.Post); err != nil {
		return err
	}
	return writeChunk(w, "IEND", nil)
}
