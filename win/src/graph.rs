//! 용량 그래프: 막대와 큰 숫자를 GDI 로 직접 그린다 (윈도우 기본 화면은 그대로).

use super::*;

pub const GRAPH: PCWSTR = w!("SIDGraph");
// 색 (BGR)
pub const C_RAW: u32 = 0xD9D9D9;
pub const C_AFTER: u32 = 0x2A2623; // #23262A
pub const C_AFTER2: u32 = 0x554F4A; // #4A4F55
pub const C_KEEP: u32 = 0xA6A09A; // #9AA0A6
pub const C_DONE: u32 = 0x34D3B5; // #B5D334 확정
pub const C_EST: u32 = 0xA0EFE4; // #E4EFA0 예상
const C_LINE: u32 = 0xBDBDBD;
const C_MUTED: u32 = 0x666666;

pub struct Seg {
    pub v: i64,
    pub c: u32,
    pub t: String,
}
pub fn seg(v: i64, c: u32, t: impl Into<String>) -> Seg {
    Seg { v, c, t: t.into() }
}

pub fn register() {
    unsafe {
        let wc = WNDCLASSEXW {
            cbSize: std::mem::size_of::<WNDCLASSEXW>() as u32,
            lpfnWndProc: Some(graph_proc),
            hInstance: GetModuleHandleW(None).unwrap_or_default().into(),
            hCursor: LoadCursorW(None, IDC_ARROW).unwrap_or_default(),
            hbrBackground: HBRUSH((COLOR_WINDOW.0 + 1) as isize as *mut c_void),
            lpszClassName: GRAPH,
            ..Default::default()
        };
        RegisterClassExW(&wc);
    }
}

extern "system" fn graph_proc(h: HWND, m: u32, wp: WPARAM, lp: LPARAM) -> LRESULT {
    unsafe {
        match m {
            WM_PAINT => {
                let mut ps = PAINTSTRUCT::default();
                let dc = BeginPaint(h, &mut ps);
                let mut rc = RECT::default();
                let _ = GetClientRect(h, &mut rc);
                // 깜빡이지 않게 메모리에 그려서 한 번에 옮긴다
                let mdc = CreateCompatibleDC(dc);
                let bm = CreateCompatibleBitmap(dc, rc.right, rc.bottom);
                let old = SelectObject(mdc, bm);
                fill(mdc, &rc, 0xFFFFFF);
                if let Some(u) = GetParent(h).ok().and_then(ui_of) {
                    let id = GetDlgCtrlID(h) as usize;
                    u.paint_graph(id, mdc, rc);
                }
                let _ = BitBlt(dc, 0, 0, rc.right, rc.bottom, mdc, 0, 0, SRCCOPY);
                SelectObject(mdc, old);
                let _ = DeleteObject(bm);
                let _ = DeleteDC(mdc);
                let _ = EndPaint(h, &ps);
                LRESULT(0)
            }
            WM_ERASEBKGND => LRESULT(1),
            _ => DefWindowProcW(h, m, wp, lp),
        }
    }
}

pub fn fill(dc: HDC, r: &RECT, c: u32) {
    unsafe {
        let b = CreateSolidBrush(COLORREF(c));
        FillRect(dc, r, b);
        let _ = DeleteObject(b);
    }
}

pub fn frame(dc: HDC, r: &RECT, c: u32) {
    unsafe {
        let b = CreateSolidBrush(COLORREF(c));
        FrameRect(dc, r, b);
        let _ = DeleteObject(b);
    }
}

pub fn text(dc: HDC, r: RECT, s: &str, font: HFONT, c: u32, fl: DRAW_TEXT_FORMAT) -> i32 {
    unsafe {
        let old = SelectObject(dc, font);
        SetBkMode(dc, TRANSPARENT);
        SetTextColor(dc, COLORREF(c));
        let mut w: Vec<u16> = s.encode_utf16().collect();
        let mut r = r;
        let mut m = r;
        DrawTextW(dc, &mut w, &mut m, fl | DT_CALCRECT | DT_SINGLELINE | DT_NOPREFIX);
        DrawTextW(dc, &mut w, &mut r, fl | DT_SINGLELINE | DT_NOPREFIX | DT_VCENTER | DT_END_ELLIPSIS);
        SelectObject(dc, old);
        m.right - m.left
    }
}

/// 왼쪽부터 쌓는 막대. 전체 길이는 total 기준.
pub fn bar(dc: HDC, r: RECT, total: i64, segs: &[Seg], font: HFONT) {
    fill(dc, &r, 0xFFFFFF);
    let w = (r.right - r.left - 2).max(1) as f64;
    let mut x = r.left + 1;
    let n = segs.len();
    for (i, s) in segs.iter().enumerate() {
        if s.v <= 0 {
            continue;
        }
        let mut x2 = x + (w * s.v as f64 / total.max(1) as f64).round() as i32;
        if i == n - 1 || x2 > r.right - 1 {
            x2 = x2.min(r.right - 1);
        }
        let sr = RECT { left: x, top: r.top + 1, right: x2, bottom: r.bottom - 1 };
        fill(dc, &sr, s.c);
        if sr.right - sr.left > 40 && !s.t.is_empty() {
            let dark = matches!(s.c, C_AFTER | C_AFTER2);
            let tr = RECT { left: sr.left + 6, right: sr.right - 4, ..sr };
            text(dc, tr, &s.t, font, if dark { 0xFFFFFF } else { 0 }, DT_LEFT);
        }
        // 칸 사이 흰 줄
        if x2 < r.right - 2 {
            fill(dc, &RECT { left: x2, top: r.top + 1, right: x2 + 1, bottom: r.bottom - 1 }, 0xFFFFFF);
        }
        x = x2 + 1;
    }
    frame(dc, &r, C_LINE);
}

/// 목록 칸 안의 작은 막대: 어두운 칸이 남는 양, 라임이 줄어든 양
pub fn mini(dc: HDC, r: RECT, pct: f64, est: bool, font: HFONT, label: &str) {
    let h = ((r.bottom - r.top) / 3).max(6);
    let bw = ((r.right - r.left) * 55 / 100).min(110);
    let br = RECT { left: r.left + 6, top: r.top + (r.bottom - r.top - h) / 2, right: r.left + 6 + bw, bottom: r.top + (r.bottom - r.top - h) / 2 + h };
    if pct <= 0.0 {
        fill(dc, &br, 0xF0F0F0); // 아직 줄어든 것이 없으면 빈 막대
        frame(dc, &br, C_LINE);
        text(dc, RECT { left: br.right + 6, ..r }, label, font, 0x666666, DT_LEFT);
        return;
    }
    fill(dc, &br, C_AFTER);
    let lw = ((bw as f64) * pct.clamp(0.0, 1.0)).round() as i32;
    fill(dc, &RECT { left: br.right - lw, ..br }, if est { C_EST } else { C_DONE });
    frame(dc, &br, C_LINE);
    let tr = RECT { left: br.right + 6, ..r };
    text(dc, tr, label, font, 0, DT_LEFT);
}

pub fn legend(dc: HDC, r: RECT, items: &[(u32, &str)], font: HFONT, dpi: i32) -> i32 {
    let s = |v: i32| v * dpi / 96;
    let mut x = r.left;
    for (c, t) in items {
        let sq = RECT { left: x, top: r.top + (r.bottom - r.top - s(11)) / 2, right: x + s(11), bottom: r.top + (r.bottom - r.top - s(11)) / 2 + s(11) };
        fill(dc, &sq, *c);
        frame(dc, &sq, C_LINE);
        let w = text(dc, RECT { left: x + s(16), right: r.right, ..r }, t, font, 0, DT_LEFT);
        x += s(16) + w + s(16);
    }
    x
}

impl Ui {
    pub fn paint_graph(&self, id: usize, dc: HDC, rc: RECT) {
        match id {
            ID_G0 => self.paint_plan(dc, rc),
            ID_G1 => self.paint_vault(dc, rc),
            _ => self.paint_job(dc, rc),
        }
    }

    /// 제목줄 + 막대 두 줄 + 범례. 오른쪽 위 큰 숫자.
    fn graph_frame(&self, dc: HDC, rc: RECT, title: &str, big: &[(String, bool)], rows: &[(&str, i64, Vec<Seg>, String)], total: i64, legend_: &[(u32, &str)], note: &str) {
        let s = |v: i32| self.s(v);
        frame(dc, &rc, 0xD9D9D9);
        let top = RECT { left: s(12), top: s(6), right: rc.right - s(12), bottom: s(36) };
        text(dc, top, title, self.bold, 0, DT_LEFT);
        // 큰 숫자 (오른쪽부터)
        let mut x = top.right;
        for (t, strong) in big.iter().rev() {
            let f = if *strong { self.big } else { self.font };
            let w = text(dc, RECT { left: top.left, right: x, ..top }, t, f, if *strong { 0x2A2623 } else { C_MUTED }, DT_RIGHT);
            if *strong {
                fill(dc, &RECT { left: x - w, top: top.bottom - s(2), right: x, bottom: top.bottom + s(1) }, C_DONE);
            }
            x -= w + s(10);
        }
        let lw = s(72);
        let rw = s(110);
        let mut y = s(42);
        for (lab, _v, segs, right) in rows {
            let r = RECT { left: s(12), top: y, right: rc.right - s(12), bottom: y + s(22) };
            text(dc, RECT { right: r.left + lw, ..r }, lab, self.font, 0, DT_LEFT);
            bar(dc, RECT { left: r.left + lw, right: r.right - rw, ..r }, total, segs, self.font);
            text(dc, RECT { left: r.right - rw, ..r }, right, self.font, 0, DT_RIGHT);
            y += s(28);
        }
        let lr = RECT { left: s(12), top: y, right: rc.right - s(12), bottom: y + s(20) };
        let x = legend(dc, lr, legend_, self.font, self.dpi as i32);
        if !note.is_empty() {
            text(dc, RECT { left: x + s(8), ..lr }, note, self.font, C_MUTED, DT_RIGHT);
        }
    }

    fn paint_plan(&self, dc: HDC, rc: RECT) {
        let Some(p) = self.plan.as_ref().filter(|p| p.raw() > 0 && self.shrink()) else {
            frame(dc, &rc, 0xD9D9D9);
            let t = if self.plan_busy { "얼마나 줄어들지 계산하는 중..." } else if self.shrink() { "폴더나 파일을 고르면 얼마나 줄어들지 여기에 보여 줍니다." } else { "외장으로 백업할 때는 크기가 그대로 옮겨집니다." };
            text(dc, RECT { left: self.s(12), top: 0, right: rc.right, bottom: rc.bottom }, t, self.font, C_MUTED, DT_LEFT);
            return;
        };
        let (lo, hi) = p.range();
        let big = vec![("되찾을 공간 예상".to_string(), false), (format!("약 {}", sz(p.saved())), true), (if p.gen_raw > 0 { format!("({}~{})", sz(lo), sz(hi)) } else { String::new() }, false)];
        let rows = vec![
            ("지금", p.raw(), vec![seg(p.img_raw, C_RAW, format!("이미지 {}", sz(p.img_raw))), seg(p.gen_raw, C_RAW, format!("작업파일, 그 밖의 파일 {}", sz(p.gen_raw))), seg(p.keep, C_KEEP, "")], sz(p.raw())),
            (
                "압축한 뒤",
                p.after(),
                vec![seg(p.img_est, C_AFTER, format!("이미지 {}", sz(p.img_est))), seg(p.gen_est, C_AFTER2, format!("일반 압축 약 {}", sz(p.gen_est))), seg(p.keep, C_KEEP, ""), seg(p.saved(), C_EST, format!("되찾을 공간 약 {}", sz(p.saved())))],
                format!("약 {}", sz(p.after())),
            ),
        ];
        let note = format!("이 PC 남은 공간 {} → 지운 뒤 약 {}", sz(p.free), sz(p.free + p.saved()));
        let t = format!("고른 {}  압축하면", sz(p.raw()));
        self.graph_frame(dc, rc, &t, &big, &rows, p.raw(), &[(C_RAW, "원래"), (C_AFTER, "압축한 뒤"), (C_KEEP, "그대로 두는 파일"), (C_EST, "되찾을 공간 (예상)")], &note);
    }

    fn paint_job(&self, dc: HDC, rc: RECT) {
        let Some(j) = self.cur_job() else { return frame(dc, &rc, 0xD9D9D9) };
        let Some(sc) = j.scenes.as_ref().filter(|s| !s.is_empty()) else {
            frame(dc, &rc, 0xD9D9D9);
            text(dc, RECT { left: self.s(12), ..rc }, "이 작업은 크기가 바뀌지 않습니다 (외장 백업, 복원).", self.font, C_MUTED, DT_LEFT);
            return;
        };
        let r = &self.st.ratio;
        let (mut draw, mut dsize, mut lraw, mut lest) = (0i64, 0i64, 0i64, 0i64);
        for x in sc {
            if x.state == "done" || x.state == "skip" {
                draw += x.raw;
                dsize += if x.state == "skip" { x.raw } else { x.size };
            } else {
                lraw += x.raw;
                let k = match x.how.as_str() {
                    "이미지 압축" => r.img,
                    "일반 압축" => r.gen,
                    _ => (r.img + r.gen) / 2.0,
                };
                lest += (x.raw as f64 * k) as i64;
            }
        }
        let total = draw + lraw;
        let saved = (draw - dsize).max(0);
        let more = (lraw - lest).max(0);
        let fin = j.state != "running" && j.state != "queued" && j.state != "waiting";
        let big = if fin || lraw == 0 {
            vec![("줄인 양".to_string(), false), (sz(saved), true)]
        } else {
            vec![("지금까지 줄인 양".to_string(), false), (sz(saved), true), ("다 끝나면 예상".to_string(), false), (format!("약 {}", sz(saved + more)), false)]
        };
        let rows = vec![
            ("원래", total, vec![seg(draw, C_RAW, format!("끝난 {}", sz(draw))), seg(lraw, C_RAW, if lraw > 0 { format!("남은 {}", sz(lraw)) } else { String::new() })], sz(total)),
            (
                "압축한 뒤",
                dsize + lest,
                vec![seg(dsize, C_AFTER, sz(dsize)), seg(saved, C_DONE, format!("{} 줄임", sz(saved))), seg(lest, C_AFTER2, if lraw > 0 { format!("남은 것 압축 후 약 {}", sz(lest)) } else { String::new() }), seg(more, C_EST, if more > 0 { format!("약 {}", sz(more)) } else { String::new() })],
                if lraw > 0 { format!("약 {}", sz(dsize + lest)) } else { sz(dsize) },
            ),
        ];
        self.graph_frame(dc, rc, "용량 변화", &big, &rows, total, &[(C_RAW, "원래"), (C_AFTER, "압축한 뒤"), (C_DONE, "줄인 양 (확정)"), (C_EST, "줄일 양 (예상)")], "");
    }

    fn paint_vault(&self, dc: HDC, rc: RECT) {
        let s = |v: i32| self.s(v);
        frame(dc, &rc, 0xD9D9D9);
        let (raw, now, freed) = self.st.archives.iter().fold((0i64, 0i64, 0i64), |a, x| (a.0 + x.raw, a.1 + x.on_pc(), a.2 + x.freed()));
        let l = RECT { left: s(14), top: s(8), right: s(250), bottom: s(28) };
        text(dc, l, "SID Backup으로 이 PC에서 되찾은 공간", self.font, 0, DT_LEFT);
        let br = RECT { left: s(14), top: s(30), right: s(250), bottom: s(66) };
        let w = text(dc, br, &sz(freed), self.huge, 0x2A2623, DT_LEFT);
        fill(dc, &RECT { left: br.left, top: br.bottom, right: br.left + w, bottom: br.bottom + s(4) }, C_DONE);
        let x0 = s(270);
        let lw = s(64);
        let rw = s(90);
        let rows = [("원래", vec![seg(raw, C_RAW, format!("압축한 폴더 {}개, 원래 {}", self.st.archives.len(), sz(raw)))], sz(raw)), ("지금 PC", vec![seg(now, C_AFTER, format!("이 PC에 {}", sz(now))), seg(freed, C_DONE, format!("되찾음 {}", sz(freed)))], sz(now))];
        let mut y = s(12);
        for (lab, segs, right) in rows {
            let r = RECT { left: x0, top: y, right: rc.right - s(14), bottom: y + s(22) };
            text(dc, RECT { right: r.left + lw, ..r }, lab, self.font, 0, DT_LEFT);
            bar(dc, RECT { left: r.left + lw, right: r.right - rw, ..r }, raw.max(now + freed), &segs, self.font);
            text(dc, RECT { left: r.right - rw, ..r }, &right, self.font, 0, DT_RIGHT);
            y += s(30);
        }
        if self.st.archives.is_empty() {
            text(dc, RECT { left: x0, top: s(12), right: rc.right, bottom: s(70) }, "아직 압축한 폴더가 없습니다.", self.font, C_MUTED, DT_LEFT);
        }
    }

    /// 목록의 막대 칸. 그렸으면 true.
    pub fn list_draw(&self, cd: &mut NMLVCUSTOMDRAW) -> LRESULT {
        let id = cd.nmcd.hdr.idFrom;
        let stage = cd.nmcd.dwDrawStage;
        if stage == CDDS_PREPAINT {
            return LRESULT(CDRF_NOTIFYITEMDRAW as isize);
        }
        if stage == CDDS_ITEMPREPAINT {
            return LRESULT(CDRF_NOTIFYSUBITEMDRAW as isize);
        }
        if stage.0 != (CDDS_ITEMPREPAINT.0 | CDDS_SUBITEM.0) {
            return LRESULT(CDRF_DODEFAULT as isize);
        }
        let i = cd.nmcd.dwItemSpec;
        let sub = cd.iSubItem;
        let v: Option<(f64, bool, String)> = match id {
            ID_GRP if sub == 6 => self.groups.get(i).and_then(|g| {
                let r = &self.st.ratio;
                let k = match g.codec.as_str() {
                    _ if g.done => return None,
                    "base" => r.img,
                    "ext" if self.st.codec.ext => r.img,
                    "ext" | "gen" => r.gen,
                    _ => return Some((0.0, true, "줄지 않음".into())),
                };
                Some((1.0 - k, true, format!("약 {:.0}%", (1.0 - k) * 100.0)))
            }),
            ID_SCN if sub == 4 => self.cur_job().and_then(|j| j.scenes.as_ref()).and_then(|sc| sc.get(i)).map(|x| {
                if x.state == "done" && x.raw > 0 {
                    let p = 1.0 - x.size as f64 / x.raw as f64;
                    (p, false, format!("{:.0}% 줄임", p * 100.0))
                } else if x.state == "skip" {
                    (0.0, false, "0%".into())
                } else {
                    let k = if x.how == "이미지 압축" { self.st.ratio.img } else { self.st.ratio.gen };
                    (1.0 - k, true, format!("약 {:.0}% (예상)", (1.0 - k) * 100.0))
                }
            }),
            ID_ARCH if sub == 4 => self.arch.get(i).map(|&k| &self.st.archives[k]).map(|a| {
                let p = if a.raw > 0 { a.freed() as f64 / a.raw as f64 } else { 0.0 };
                (p, false, if a.freed() > 0 { format!("{} 되찾음", sz(a.freed())) } else { "원본이 PC에 있음".into() })
            }),
            _ => None,
        };
        let Some((p, est, label)) = v else { return LRESULT(CDRF_DODEFAULT as isize) };
        let h = self.c[&id];
        let mut r = RECT { top: sub, left: LVIR_BOUNDS as i32, ..Default::default() };
        unsafe {
            SendMessageW(h, LVM_GETSUBITEMRECT, WPARAM(i), LPARAM(&mut r as *mut _ as isize));
            let sel = SendMessageW(h, LVM_GETITEMSTATE, WPARAM(i), LPARAM(LVIS_SELECTED.0 as isize)).0 != 0;
            fill(cd.nmcd.hdc, &r, if sel { 0xFFE8CC } else { 0xFFFFFF });
        }
        mini(cd.nmcd.hdc, r, p, est, self.font, &label);
        LRESULT(CDRF_SKIPDEFAULT as isize)
    }
}
