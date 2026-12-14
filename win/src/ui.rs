//! 메인 창
//!
//! 메뉴: 파일 · 보기 · 도구 · 도움말
//! 탭: 압축할 폴더 | 압축한 폴더 | 작업
//! 아래: 상태 표시줄

#[path = "graph.rs"]
mod graph;
use crate::model::*;
use graph::*;
use crate::net::Api;
use serde_json::{json, Value};
use std::collections::{HashMap, HashSet};
use std::ffi::c_void;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::Duration;
use windows::core::HRESULT;
use windows::core::{w, PCWSTR, PWSTR};
use windows::Win32::Foundation::*;
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY;
use windows::Win32::System::Com::*;
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::*;
use windows::Win32::UI::HiDpi::*;
use windows::Win32::UI::Input::KeyboardAndMouse::*;
use windows::Win32::UI::Shell::*;
use windows::Win32::UI::WindowsAndMessaging::*;

const CLASS: PCWSTR = w!("SIDBackupMain");
const WM_STATE: u32 = WM_APP + 1;
const WM_DEAD: u32 = WM_APP + 2;
const WM_PLAN: u32 = WM_APP + 5;
const LIME: COLORREF = COLORREF(0x3ADBC3); // #C3DB3A (BGR)

// 컨트롤
const ID_TAB: usize = 10;
const ID_LOC: usize = 11;
const ID_ADD: usize = 12;
const ID_DROP: usize = 13;
const ID_WAY_S: usize = 14;
const ID_WAY_D: usize = 15;
const ID_TREE: usize = 16;
const ID_SUM: usize = 17;
const ID_START: usize = 18;
const ID_HINT: usize = 19;
const ID_ARCH: usize = 30;
const ID_BACK: usize = 31;
const ID_DEL: usize = 32;
const ID_CONT: usize = 33;
const ID_OPEN: usize = 34;
const ID_EXT: usize = 35;
const ID_PART: usize = 36;
const ID_VSCN: usize = 37;
const ID_VTH: usize = 38;
const ID_VL1: usize = 39;
const ID_VL2: usize = 40;
const ID_G0: usize = 41;
const ID_G1: usize = 42;
const ID_G2: usize = 43;
const ID_JOBS: usize = 50;
const ID_JT: usize = 51;
const ID_PROG: usize = 52;
const ID_JD: usize = 53;
const ID_SCN: usize = 54;
const ID_PAUSE: usize = 55;
const ID_STOP: usize = 56;
const ID_JDEL: usize = 57;
const ID_DISK: usize = 58;
const ID_REPORT: usize = 59;
const ID_CLEAR: usize = 60;
const ID_STATUS: usize = 70;
const ID_PATH: usize = 20;
const ID_GRP: usize = 21;
const ID_CHIP: usize = 22; // ..26 PNG TIFF TGA EXR DPX
const ID_FMTSET: usize = 27;
const ID_ASK: usize = 28;
const ID_FMTL: usize = 29;
const M_FSEQ: usize = 240;
const M_FONE: usize = 241;
const M_CODEC: usize = 242;

// 메뉴
const M_ADD: usize = 200;
const M_ROOT: usize = 201;
const M_SCAN: usize = 202;
const M_LOGS: usize = 203;
const M_REPORT: usize = 204;
const M_CLOSE: usize = 205;
const M_QUIT: usize = 206;
const M_TAB0: usize = 210; // ..212
const M_WEB: usize = 220;
const M_BOOT: usize = 221;
const M_UPD: usize = 230;
const M_ABOUT: usize = 231;
const M_DISK0: usize = 300; // 디스크 고르기 팝업

fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain(Some(0)).collect()
}

struct Ui {
    hwnd: HWND,
    api: Api,
    kick: Arc<AtomicBool>,
    dpi: u32,
    font: HFONT,
    bold: HFONT,
    big: HFONT,
    glyph: HFONT,
    tab: HWND,
    status: HWND,
    pages: [Vec<HWND>; 3],
    page: usize,
    c: HashMap<usize, HWND>,
    st: State,
    locs: Vec<Loc>,
    loc: usize,
    tree: Tree,
    rows: Vec<(usize, usize)>,
    arch: Vec<usize>, // st.archives 순번
    jobs: Vec<usize>, // st.jobs 순번, 새것부터
    job: String,
    eta: HashMap<String, Eta>,
    asked: HashSet<String>,
    first: bool,
    ask_later: Option<String>,
    icon_shut: i32,
    icon_open: i32,
    mounts_menu: Vec<String>,
    disk_for: String,
    focus: String,
    groups: Vec<Group>,
    groups_for: String,
    picks: HashMap<String, HashSet<String>>,
    pick_bytes: HashMap<String, i64>,
    fmts: HashSet<String>,
    codec_choice: i32,
    scenes: Vec<Piece>,
    scenes_sig: String,
    thumbs: HIMAGELIST,
    huge: HFONT,
    plan: Option<Plan>,
    plan_busy: bool,
    plan_sig: String,
    plan_gen: u64,
}

pub fn run() {
    let url = std::env::var("SIDBACKUP_URL").unwrap_or_default();
    let api = match Api::from_url(&url) {
        Some(a) => a,
        None => {
            // 직접 실행하면 엔진을 켠다 (엔진이 이 화면을 다시 띄운다)
            if let Ok(exe) = std::env::current_exe() {
                let e = exe.with_file_name("SID Backup.exe");
                if std::process::Command::new(e).spawn().is_ok() {
                    return;
                }
            }
            msg(
                HWND::default(),
                "SID Backup",
                "SID Backup.exe 를 찾을 수 없습니다. 프로그램을 다시 설치해 주세요.",
            );
            return;
        }
    };
    let _ = API.set(api.clone());
    unsafe {
        let _ = SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
        let _ = CoInitializeEx(None, COINIT_APARTMENTTHREADED);
        let icc = INITCOMMONCONTROLSEX {
            dwSize: std::mem::size_of::<INITCOMMONCONTROLSEX>() as u32,
            dwICC: ICC_LISTVIEW_CLASSES
                | ICC_BAR_CLASSES
                | ICC_TAB_CLASSES
                | ICC_PROGRESS_CLASS
                | ICC_STANDARD_CLASSES,
        };
        let _ = InitCommonControlsEx(&icc);
        let hinst = GetModuleHandleW(None).unwrap_or_default();
        let icon = LoadIconW(hinst, PCWSTR(1 as *const u16)).unwrap_or_default();
        let wc = WNDCLASSEXW {
            cbSize: std::mem::size_of::<WNDCLASSEXW>() as u32,
            lpfnWndProc: Some(wndproc),
            hInstance: hinst.into(),
            hIcon: icon,
            hIconSm: icon,
            hCursor: LoadCursorW(None, IDC_ARROW).unwrap_or_default(),
            hbrBackground: HBRUSH((COLOR_WINDOW.0 + 1) as isize as *mut c_void),
            lpszClassName: CLASS,
            ..Default::default()
        };
        RegisterClassExW(&wc);
        graph::register();
        let dpi = GetDpiForSystem().max(96);
        let sc = |v: i32| v * dpi as i32 / 96;
        let hwnd = CreateWindowExW(
            WINDOW_EX_STYLE(0),
            CLASS,
            w!("SID Backup"),
            WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN,
            CW_USEDEFAULT,
            CW_USEDEFAULT,
            sc(1040),
            sc(720),
            None,
            None,
            hinst,
            None,
        )
        .unwrap();
        let kick = Arc::new(AtomicBool::new(true));
        let mut u = Box::new(Ui {
            hwnd,
            api: api.clone(),
            kick: kick.clone(),
            dpi: GetDpiForWindow(hwnd).max(96),
            font: HFONT::default(),
            bold: HFONT::default(),
            big: HFONT::default(),
            glyph: HFONT::default(),
            tab: HWND::default(),
            status: HWND::default(),
            pages: [vec![], vec![], vec![]],
            page: 0,
            c: HashMap::new(),
            st: State::default(),
            locs: vec![],
            loc: 0,
            tree: Tree {
                shrink: true,
                ..Default::default()
            },
            rows: vec![],
            arch: vec![],
            jobs: vec![],
            job: String::new(),
            eta: HashMap::new(),
            asked: HashSet::new(),
            first: true,
            ask_later: None,
            icon_shut: 0,
            icon_open: 0,
            mounts_menu: vec![],
            disk_for: String::new(),
            focus: String::new(),
            groups: vec![],
            groups_for: String::new(),
            picks: HashMap::new(),
            pick_bytes: HashMap::new(),
            codec_choice: 0,
            scenes: Vec::new(),
            scenes_sig: String::new(),
            thumbs: HIMAGELIST::default(),
            huge: HFONT::default(),
            plan: None,
            plan_busy: false,
            plan_sig: String::new(),
            plan_gen: 0,
            fmts: ["seq", "one"].iter().map(|x| x.to_string()).collect(),
        });
        u.build();
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, Box::into_raw(u) as isize);
        let _ = ShowWindow(hwnd, SW_SHOW);
        poller(api, hwnd, kick);
        let mut m = MSG::default();
        while GetMessageW(&mut m, None, 0, 0).as_bool() {
            if m.message == WM_KEYDOWN && (GetKeyState(VK_CONTROL.0 as i32) as u16 & 0x8000) != 0 {
                let k = m.wParam.0 as u32;
                if (0x31..=0x33).contains(&k) {
                    let _ = PostMessageW(
                        hwnd,
                        WM_COMMAND,
                        WPARAM(M_TAB0 + (k - 0x31) as usize),
                        LPARAM(0),
                    );
                    continue;
                }
            }
            if m.message == WM_KEYDOWN && m.wParam.0 as u16 == VK_F5.0 {
                let _ = PostMessageW(hwnd, WM_COMMAND, WPARAM(M_SCAN), LPARAM(0));
                continue;
            }
            if !IsDialogMessageW(hwnd, &m).as_bool() {
                let _ = TranslateMessage(&m);
                DispatchMessageW(&m);
            }
        }
    }
}

struct Update {
    st: State,
    locs: Option<Vec<Loc>>,
}

/// 엔진 상태를 1초마다 받아 창에 넘긴다.
fn poller(api: Api, hwnd: HWND, kick: Arc<AtomicBool>) {
    let h = hwnd.0 as isize;
    std::thread::spawn(move || {
        let hwnd = HWND(h as *mut c_void);
        let (mut last_n, mut fail, mut tick) = (-1i64, 0, 0u32);
        loop {
            match api.call("state", &json!({})) {
                Ok(v) => {
                    fail = 0;
                    let st: State = serde_json::from_value(v).unwrap_or_default();
                    let mut locs = None;
                    if st.scan_n != last_n || tick % 30 == 0 {
                        if let Ok(d) = api.call("dirs", &json!({})) {
                            last_n = d.get("n").and_then(|x| x.as_i64()).unwrap_or(-1);
                            locs = serde_json::from_value(
                                d.get("locs").cloned().unwrap_or(Value::Null),
                            )
                            .ok();
                        }
                    }
                    let b = Box::new(Update { st, locs });
                    unsafe {
                        if PostMessageW(
                            hwnd,
                            WM_STATE,
                            WPARAM(0),
                            LPARAM(Box::into_raw(b) as isize),
                        )
                        .is_err()
                        {
                            return;
                        }
                    }
                }
                Err(_) => {
                    fail += 1;
                    if fail == 5 {
                        unsafe {
                            let _ = PostMessageW(hwnd, WM_DEAD, WPARAM(0), LPARAM(0));
                        }
                    }
                }
            }
            tick += 1;
            for _ in 0..10 {
                std::thread::sleep(Duration::from_millis(80));
                if kick.swap(false, Ordering::SeqCst) {
                    break;
                }
            }
        }
    });
}

static API: std::sync::OnceLock<Api> = std::sync::OnceLock::new();

/// 묶음 키가 TIFF, TGA 인가
fn is_ext_key(k: &str) -> bool {
    let l = k.to_lowercase();
    [".tif", ".tiff", ".tga"].iter().any(|e| l.ends_with(e))
}

fn codec_state() -> CodecSt {
    API.get()
        .and_then(|a| a.call("state", &json!({})).ok())
        .and_then(|v| serde_json::from_value(v.get("codec").cloned().unwrap_or(Value::Null)).ok())
        .unwrap_or_default()
}

/// 받는 중 창: 0.5초마다 엔진에 묻고 끝나면 닫는다
extern "system" fn td_download(
    h: HWND,
    n: TASKDIALOG_NOTIFICATIONS,
    _wp: WPARAM,
    _lp: LPARAM,
    _d: isize,
) -> HRESULT {
    unsafe {
        if n == TDN_CREATED {
            SendMessageW(
                h,
                TDM_SET_PROGRESS_BAR_RANGE.0 as u32,
                WPARAM(0),
                LPARAM((1000 << 16) as isize),
            );
        } else if n == TDN_TIMER {
            let c = codec_state();
            let p = if c.total > 0 {
                c.got * 1000 / c.total
            } else {
                0
            };
            SendMessageW(
                h,
                TDM_SET_PROGRESS_BAR_POS.0 as u32,
                WPARAM(p as usize),
                LPARAM(0),
            );
            let t = wide(&if c.total > 0 {
                format!("{} / {}", sz(c.got), sz(c.total))
            } else {
                "연결하는 중...".into()
            });
            SendMessageW(
                h,
                TDM_SET_ELEMENT_TEXT.0 as u32,
                WPARAM(TDE_CONTENT.0 as usize),
                LPARAM(t.as_ptr() as isize),
            );
            if !c.busy {
                SendMessageW(
                    h,
                    TDM_CLICK_BUTTON.0 as u32,
                    WPARAM(if c.ext { 1 } else { 2 }),
                    LPARAM(0),
                );
            }
        }
    }
    S_OK
}

fn msg(h: HWND, title: &str, text: &str) {
    unsafe {
        MessageBoxW(
            h,
            PCWSTR(wide(text).as_ptr()),
            PCWSTR(wide(title).as_ptr()),
            MB_OK | MB_ICONINFORMATION,
        );
    }
}

fn ask(h: HWND, title: &str, text: &str) -> bool {
    unsafe {
        MessageBoxW(
            h,
            PCWSTR(wide(text).as_ptr()),
            PCWSTR(wide(title).as_ptr()),
            MB_OKCANCEL | MB_ICONQUESTION,
        ) == IDOK
    }
}

impl Ui {
    fn s(&self, v: i32) -> i32 {
        v * self.dpi as i32 / 96
    }

    fn log(&self, t: &str) {
        let _ = self.api.call("log", &json!({ "note": t }));
    }

    /// 요청하고, 실패하면 알려 준다
    fn call(&self, name: &str, body: Value) -> Option<Value> {
        match self.api.call(name, &body) {
            Ok(v) => {
                self.kick.store(true, Ordering::SeqCst);
                Some(v)
            }
            Err(e) => {
                msg(self.hwnd, "SID Backup", &e);
                None
            }
        }
    }

    fn fonts(&mut self) {
        unsafe {
            let mut ncm = NONCLIENTMETRICSW {
                cbSize: std::mem::size_of::<NONCLIENTMETRICSW>() as u32,
                ..Default::default()
            };
            let _ = SystemParametersInfoForDpi(
                SPI_GETNONCLIENTMETRICS.0,
                ncm.cbSize,
                Some(&mut ncm as *mut _ as *mut c_void),
                0,
                self.dpi,
            );
            let mut lf = ncm.lfMessageFont;
            lf.lfHeight = -self.s(13);
            self.font = CreateFontIndirectW(&lf);
            lf.lfWeight = 700;
            self.bold = CreateFontIndirectW(&lf);
            lf.lfHeight = -self.s(20);
            self.big = CreateFontIndirectW(&lf);
            lf.lfHeight = -self.s(30);
            self.huge = CreateFontIndirectW(&lf);
            // 윈도우 내장 아이콘 글꼴 (11: Segoe Fluent Icons, 10: Segoe MDL2 Assets)
            self.glyph = HFONT::default();
            for name in ["Segoe Fluent Icons", "Segoe MDL2 Assets"] {
                let mut g = LOGFONTW {
                    lfHeight: -self.s(10),
                    lfCharSet: DEFAULT_CHARSET,
                    ..Default::default()
                };
                let n: Vec<u16> = name.encode_utf16().collect();
                g.lfFaceName[..n.len()].copy_from_slice(&n);
                let f = CreateFontIndirectW(&g);
                let dc = GetDC(self.hwnd);
                let old = SelectObject(dc, f);
                let mut face = [0u16; 32];
                let k = GetTextFaceW(dc, Some(&mut face)) as usize;
                SelectObject(dc, old);
                ReleaseDC(self.hwnd, dc);
                if String::from_utf16_lossy(&face[..k.saturating_sub(1).min(32)])
                    .trim_end_matches('\0')
                    == name
                {
                    self.glyph = f;
                    break;
                }
                let _ = DeleteObject(f);
            }
        }
    }

    fn ctl(
        &mut self,
        page: Option<usize>,
        id: usize,
        class: PCWSTR,
        text: &str,
        style: WINDOW_STYLE,
        ex: WINDOW_EX_STYLE,
    ) -> HWND {
        unsafe {
            let hinst = GetModuleHandleW(None).unwrap_or_default();
            let t = wide(text);
            let h = CreateWindowExW(
                ex,
                class,
                PCWSTR(t.as_ptr()),
                WS_CHILD | style,
                0,
                0,
                10,
                10,
                self.hwnd,
                HMENU(id as *mut c_void),
                hinst,
                None,
            )
            .unwrap_or_default();
            SendMessageW(h, WM_SETFONT, WPARAM(self.font.0 as usize), LPARAM(1));
            if let Some(p) = page {
                self.pages[p].push(h);
            }
            self.c.insert(id, h);
            h
        }
    }

    fn btn(&mut self, p: usize, id: usize, t: &str) -> HWND {
        self.ctl(
            Some(p),
            id,
            w!("BUTTON"),
            t,
            WS_TABSTOP | WINDOW_STYLE(BS_PUSHBUTTON as u32),
            WINDOW_EX_STYLE(0),
        )
    }

    fn list(&mut self, p: usize, id: usize, cols: &[(&str, i32, bool)], checks: bool) -> HWND {
        let h = self.ctl(
            Some(p),
            id,
            WC_LISTVIEWW,
            "",
            WS_TABSTOP
                | WS_BORDER
                | WINDOW_STYLE(
                    (LVS_REPORT | LVS_OWNERDATA | LVS_SINGLESEL | LVS_SHOWSELALWAYS) as u32,
                ),
            WINDOW_EX_STYLE(0),
        );
        unsafe {
            let mut ex = LVS_EX_FULLROWSELECT | LVS_EX_DOUBLEBUFFER | LVS_EX_LABELTIP;
            if checks {
                ex |= LVS_EX_CHECKBOXES;
            }
            SendMessageW(
                h,
                LVM_SETEXTENDEDLISTVIEWSTYLE,
                WPARAM(ex as usize),
                LPARAM(ex as isize),
            );
            let _ = SetWindowTheme(h, w!("Explorer"), None);
            for (i, (name, wd, right)) in cols.iter().enumerate() {
                let t = wide(name);
                let c = LVCOLUMNW {
                    mask: LVCF_TEXT | LVCF_WIDTH | LVCF_FMT,
                    fmt: if *right { LVCFMT_RIGHT } else { LVCFMT_LEFT },
                    cx: self.s(*wd),
                    pszText: PWSTR(t.as_ptr() as *mut u16),
                    ..Default::default()
                };
                SendMessageW(
                    h,
                    LVM_INSERTCOLUMNW,
                    WPARAM(i),
                    LPARAM(&c as *const _ as isize),
                );
            }
            if checks {
                SendMessageW(
                    h,
                    LVM_SETCALLBACKMASK,
                    WPARAM(LVIS_STATEIMAGEMASK.0 as usize),
                    LPARAM(0),
                );
            }
        }
        h
    }

    fn build(&mut self) {
        self.fonts();
        unsafe {
            // 메뉴
            let m = CreateMenu().unwrap();
            let add = |mm: HMENU, id: usize, t: &str| {
                let _ = AppendMenuW(mm, MF_STRING, id, PCWSTR(wide(t).as_ptr()));
            };
            let sep = |mm: HMENU| {
                let _ = AppendMenuW(mm, MF_SEPARATOR, 0, None);
            };
            let f = CreatePopupMenu().unwrap();
            add(f, M_ADD, "다른 폴더 추가...");
            add(f, M_ROOT, "기본 작업 폴더 바꾸기...");
            add(f, M_SCAN, "다시 검사\tF5");
            sep(f);
            add(f, M_LOGS, "로그 폴더 열기");
            add(f, M_REPORT, "오류 보고 파일 만들기");
            sep(f);
            add(f, M_CLOSE, "창 닫기 (트레이에서 계속)");
            add(f, M_QUIT, "SID Backup 끝내기");
            let v = CreatePopupMenu().unwrap();
            add(v, M_TAB0, "압축할 폴더\tCtrl+1");
            add(v, M_TAB0 + 1, "압축한 폴더\tCtrl+2");
            add(v, M_TAB0 + 2, "작업\tCtrl+3");
            let t = CreatePopupMenu().unwrap();
            add(t, M_WEB, "작업 이력 · 라벨 인쇄 · 상세 설정 (브라우저)");
            add(t, M_CODEC, "확장 코덱 (TIFF, TGA)...");
            add(t, M_BOOT, "윈도우를 켤 때 함께 실행");
            let hp = CreatePopupMenu().unwrap();
            add(hp, M_UPD, "업데이트 확인");
            add(hp, M_ABOUT, "SID Backup 정보");
            for (mm, name) in [
                (f, "파일(&F)"),
                (v, "보기(&V)"),
                (t, "도구(&T)"),
                (hp, "도움말(&H)"),
            ] {
                let _ = AppendMenuW(m, MF_POPUP, mm.0 as usize, PCWSTR(wide(name).as_ptr()));
            }
            let _ = SetMenu(self.hwnd, m);
        }
        self.tab = self.ctl(
            None,
            ID_TAB,
            WC_TABCONTROLW,
            "",
            WS_VISIBLE | WS_CLIPSIBLINGS | WS_TABSTOP,
            WINDOW_EX_STYLE(0),
        );
        for (i, n) in ["압축할 폴더", "압축한 폴더", "작업"].iter().enumerate() {
            let t = wide(n);
            let it = TCITEMW {
                mask: TCIF_TEXT,
                pszText: PWSTR(t.as_ptr() as *mut u16),
                ..Default::default()
            };
            unsafe {
                SendMessageW(
                    self.tab,
                    TCM_INSERTITEMW,
                    WPARAM(i),
                    LPARAM(&it as *const _ as isize),
                );
            }
        }
        // ── 압축할 폴더
        let cb = WS_TABSTOP | WS_VSCROLL | WINDOW_STYLE(CBS_DROPDOWNLIST as u32);
        self.ctl(Some(0), ID_LOC, WC_COMBOBOXW, "", cb, WINDOW_EX_STYLE(0));
        self.btn(0, ID_ADD, "다른 폴더 추가");
        self.btn(0, ID_DROP, "목록에서 빼기");
        self.ctl(
            Some(0),
            ID_WAY_S,
            w!("BUTTON"),
            "압축하기",
            WS_TABSTOP | WS_GROUP | WINDOW_STYLE(BS_AUTORADIOBUTTON as u32),
            WINDOW_EX_STYLE(0),
        );
        self.ctl(
            Some(0),
            ID_WAY_D,
            w!("BUTTON"),
            "외장으로 백업",
            WINDOW_STYLE(BS_AUTORADIOBUTTON as u32),
            WINDOW_EX_STYLE(0),
        );
        unsafe {
            SendMessageW(self.c[&ID_WAY_S], BM_SETCHECK, WPARAM(1), LPARAM(0));
        }
        let tr = self.list(
            0,
            ID_TREE,
            &[("폴더", 230, false), ("크기", 80, true), ("", 90, false)],
            true,
        );
        unsafe {
            // 탐색기와 같은 폴더 아이콘 (닫힘 / 열림)
            let mut fi = SHFILEINFOW::default();
            let il = SHGetFileInfoW(
                w!("folder"),
                FILE_ATTRIBUTE_DIRECTORY,
                Some(&mut fi),
                std::mem::size_of::<SHFILEINFOW>() as u32,
                SHGFI_USEFILEATTRIBUTES | SHGFI_SYSICONINDEX | SHGFI_SMALLICON,
            );
            self.icon_shut = fi.iIcon;
            SHGetFileInfoW(
                w!("folder"),
                FILE_ATTRIBUTE_DIRECTORY,
                Some(&mut fi),
                std::mem::size_of::<SHFILEINFOW>() as u32,
                SHGFI_USEFILEATTRIBUTES | SHGFI_SYSICONINDEX | SHGFI_SMALLICON | SHGFI_OPENICON,
            );
            self.icon_open = fi.iIcon;
            let style = GetWindowLongW(tr, GWL_STYLE);
            SetWindowLongW(tr, GWL_STYLE, style | LVS_SHAREIMAGELISTS as i32);
            SendMessageW(
                tr,
                LVM_SETIMAGELIST,
                WPARAM(LVSIL_SMALL as usize),
                LPARAM(il as isize),
            );
        }
        self.ctl(
            Some(0),
            ID_HINT,
            w!("STATIC"),
            "이름을 누르면 하나만, 체크하면 여러 개를 고릅니다.",
            WINDOW_STYLE(0),
            WINDOW_EX_STYLE(0),
        );
        let p = self.ctl(
            Some(0),
            ID_PATH,
            w!("STATIC"),
            "왼쪽에서 폴더를 고르면 안의 파일이 여기에 나옵니다.",
            WINDOW_STYLE(0xC | 0x4000),
            WINDOW_EX_STYLE(0),
        );
        unsafe {
            SendMessageW(p, WM_SETFONT, WPARAM(self.bold.0 as usize), LPARAM(1));
        }
        self.ctl(
            Some(0),
            ID_FMTL,
            w!("STATIC"),
            "체크한 파일을 모두 압축합니다. 파일마다 가장 잘 줄어드는 방법을 프로그램이 고릅니다.",
            WINDOW_STYLE(0),
            WINDOW_EX_STYLE(0),
        );
        self.list(
            0,
            ID_GRP,
            &[
                ("파일 묶음", 230, false),
                ("위치", 110, false),
                ("형식", 90, false),
                ("장수", 56, true),
                ("크기", 66, true),
                ("방법", 170, false),
                ("줄어듦 예상", 150, false),
            ],
            true,
        );
        let ask = self.ctl(
            Some(0),
            ID_ASK,
            w!("BUTTON"),
            "끝나면 원본을 지울지 묻기",
            WS_TABSTOP | WINDOW_STYLE(BS_AUTOCHECKBOX as u32),
            WINDOW_EX_STYLE(0),
        );
        unsafe {
            SendMessageW(ask, BM_SETCHECK, WPARAM(1), LPARAM(0));
        }
        let sum = self.ctl(
            Some(0),
            ID_SUM,
            w!("STATIC"),
            "",
            WINDOW_STYLE(0),
            WINDOW_EX_STYLE(0),
        );
        unsafe {
            SendMessageW(sum, WM_SETFONT, WPARAM(self.bold.0 as usize), LPARAM(1));
        }
        let st = self.btn(0, ID_START, "용량 줄이기 시작");
        unsafe {
            SendMessageW(
                st,
                BM_SETSTYLE,
                WPARAM(BS_DEFPUSHBUTTON as usize),
                LPARAM(1),
            );
        }
        // ── 압축한 폴더
        self.list(
            1,
            ID_ARCH,
            &[
                ("이름", 220, false),
                ("종류", 90, false),
                ("지금", 80, true),
                ("원래", 80, true),
                ("되찾은 공간", 200, false),
                ("상태", 230, false),
                ("날짜", 120, false),
                ("위치", 300, false),
            ],
            false,
        );
        self.ctl(
            Some(1),
            ID_VL1,
            w!("STATIC"),
            "원래 폴더 구조",
            WINDOW_STYLE(0),
            WINDOW_EX_STYLE(0),
        );
        self.ctl(
            Some(1),
            ID_VL2,
            w!("STATIC"),
            "미리보기 (되돌리지 않고 봄)",
            WINDOW_STYLE(0),
            WINDOW_EX_STYLE(0),
        );
        let v = self.list(
            1,
            ID_VSCN,
            &[
                ("원래 위치", 300, false),
                ("파일", 60, true),
                ("원래", 70, true),
                ("지금", 70, true),
                ("PC에", 130, false),
            ],
            false,
        );
        unsafe {
            // 여러 줄을 골라 일부만 되돌린다
            let st = GetWindowLongPtrW(v, GWL_STYLE);
            SetWindowLongPtrW(v, GWL_STYLE, st & !(LVS_SINGLESEL as isize));
            let th = self.ctl(
                Some(1),
                ID_VTH,
                WC_LISTVIEWW,
                "",
                WS_TABSTOP
                    | WS_BORDER
                    | WINDOW_STYLE((LVS_ICON | LVS_SHOWSELALWAYS | LVS_SINGLESEL) as u32),
                WINDOW_EX_STYLE(0),
            );
            let ex = LVS_EX_DOUBLEBUFFER | LVS_EX_LABELTIP;
            SendMessageW(
                th,
                LVM_SETEXTENDEDLISTVIEWSTYLE,
                WPARAM(ex as usize),
                LPARAM(ex as isize),
            );
            let _ = SetWindowTheme(th, w!("Explorer"), None);
            self.thumbs = ImageList_Create(160, 100, ILC_COLOR24, 8, 8);
            SendMessageW(
                th,
                LVM_SETIMAGELIST,
                WPARAM(LVSIL_NORMAL as usize),
                LPARAM(self.thumbs.0 as isize),
            );
        }
        self.btn(1, ID_BACK, "모두 되돌리기...");
        self.btn(1, ID_PART, "일부만 되돌리기...");
        self.btn(1, ID_DEL, "원본 지우기...");
        self.btn(1, ID_CONT, "이어하기");
        self.btn(1, ID_OPEN, "폴더 열기");
        self.btn(1, ID_EXT, "외장 백업에서 복원 (브라우저)");
        // ── 작업
        self.list(
            2,
            ID_JOBS,
            &[
                ("작업", 330, false),
                ("상태", 170, false),
                ("진행", 70, true),
                ("남은 시간", 120, false),
            ],
            false,
        );
        let jt = self.ctl(
            Some(2),
            ID_JT,
            w!("STATIC"),
            "",
            WINDOW_STYLE(0xC | 0x4000),
            WINDOW_EX_STYLE(0),
        );
        unsafe {
            SendMessageW(jt, WM_SETFONT, WPARAM(self.big.0 as usize), LPARAM(1));
        }
        self.ctl(
            Some(2),
            ID_PROG,
            PROGRESS_CLASSW,
            "",
            WINDOW_STYLE(PBS_SMOOTH),
            WINDOW_EX_STYLE(0),
        );
        unsafe {
            SendMessageW(self.c[&ID_PROG], PBM_SETRANGE32, WPARAM(0), LPARAM(1000));
        }
        self.ctl(
            Some(2),
            ID_JD,
            w!("STATIC"),
            "",
            WINDOW_STYLE(0),
            WINDOW_EX_STYLE(0),
        );
        self.list(
            2,
            ID_SCN,
            &[
                ("씬", 280, false),
                ("방법", 150, false),
                ("상태", 220, false),
                ("크기", 170, true),
                ("줄어든 비율", 190, false),
            ],
            false,
        );
        self.ctl(Some(0), ID_G0, GRAPH, "", WINDOW_STYLE(0), WINDOW_EX_STYLE(0));
        self.ctl(Some(1), ID_G1, GRAPH, "", WINDOW_STYLE(0), WINDOW_EX_STYLE(0));
        self.ctl(Some(2), ID_G2, GRAPH, "", WINDOW_STYLE(0), WINDOW_EX_STYLE(0));
        self.btn(2, ID_PAUSE, "일시정지");
        self.btn(2, ID_STOP, "중지");
        self.btn(2, ID_JDEL, "원본 지우기...");
        self.btn(2, ID_DISK, "디스크 고르기...");
        self.btn(2, ID_REPORT, "확인할 파일 보기");
        self.btn(2, ID_CLEAR, "목록에서 지우기");
        self.status = self.ctl(
            None,
            ID_STATUS,
            STATUSCLASSNAMEW,
            "엔진과 연결하는 중...",
            WS_VISIBLE | WINDOW_STYLE(SBARS_SIZEGRIP),
            WINDOW_EX_STYLE(0),
        );
        self.show_page(0);
    }

    fn show_page(&mut self, p: usize) {
        self.page = p;
        unsafe {
            SendMessageW(self.tab, TCM_SETCURSEL, WPARAM(p), LPARAM(0));
            for (i, l) in self.pages.iter().enumerate() {
                for &h in l {
                    let _ = ShowWindow(h, if i == p { SW_SHOW } else { SW_HIDE });
                }
            }
        }
        self.layout();
        self.refresh();
    }

    fn layout(&mut self) {
        unsafe {
            let mut rc = RECT::default();
            let _ = GetClientRect(self.hwnd, &mut rc);
            SendMessageW(self.status, WM_SIZE, WPARAM(0), LPARAM(0));
            let mut sr = RECT::default();
            let _ = GetWindowRect(self.status, &mut sr);
            let sh = sr.bottom - sr.top;
            let (w, h) = (rc.right, rc.bottom - sh);
            let m = self.s(10);
            let top = self.s(4);
            let _ = MoveWindow(self.tab, m, top + m / 2, w - 2 * m, h - top - m, true);
            let mut r = RECT {
                left: m,
                top: top + m / 2,
                right: w - m,
                bottom: h - m / 2,
            };
            SendMessageW(
                self.tab,
                TCM_ADJUSTRECT,
                WPARAM(0),
                LPARAM(&mut r as *mut _ as isize),
            );
            let (x0, y0, x1, y1) = (
                r.left + self.s(6),
                r.top + self.s(8),
                r.right - self.s(6),
                r.bottom - self.s(6),
            );
            let bh = self.s(30);
            let gap = self.s(8);
            let mv = |id: usize, x: i32, y: i32, ww: i32, hh: i32| {
                let _ = MoveWindow(self.c[&id], x, y, ww, hh, true);
                let _ = SetWindowPos(self.c[&id], HWND_TOP, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE);
            };
            match self.page {
                0 => {
                    let bw = self.s(120);
                    let lw = (x1 - x0 - 2 * bw - 2 * gap - self.s(300))
                        .min(self.s(440))
                        .max(self.s(200));
                    mv(ID_LOC, x0, y0, lw, self.s(300));
                    mv(ID_ADD, x0 + lw + gap, y0 - 1, bw, bh);
                    mv(ID_DROP, x0 + lw + bw + 2 * gap, y0 - 1, bw, bh);
                    mv(
                        ID_WAY_S,
                        x1 - self.s(240),
                        y0 + self.s(4),
                        self.s(110),
                        self.s(22),
                    );
                    mv(
                        ID_WAY_D,
                        x1 - self.s(124),
                        y0 + self.s(4),
                        self.s(124),
                        self.s(22),
                    );
                    let ly = y0 + bh + gap;
                    let gh = self.s(122);
                    let foot = self.s(58) + gh;
                    let bottom = y1 - foot;
                    let tw = ((x1 - x0) * 36 / 100).max(self.s(260));
                    mv(ID_TREE, x0, ly, tw, bottom - ly - self.s(26));
                    mv(ID_HINT, x0, bottom - self.s(20), tw, self.s(18));
                    let rx = x0 + tw + gap;
                    let rw = x1 - rx;
                    mv(ID_PATH, rx, ly + self.s(2), rw, self.s(22));
                    mv(ID_FMTL, rx, ly + self.s(30), rw, self.s(20));
                    let gy = ly + self.s(58);
                    mv(ID_GRP, rx, gy, rw, bottom - gy - self.s(6));
                    mv(ID_G0, x0, bottom + self.s(6), x1 - x0, gh - self.s(6));
                    let bottom = bottom + gh;
                    mv(
                        ID_SUM,
                        x0,
                        bottom + self.s(10),
                        x1 - x0 - self.s(470),
                        self.s(40),
                    );
                    mv(
                        ID_ASK,
                        x1 - self.s(460),
                        bottom + self.s(16),
                        self.s(260),
                        self.s(24),
                    );
                    mv(
                        ID_START,
                        x1 - self.s(190),
                        bottom + self.s(10),
                        self.s(190),
                        self.s(36),
                    );
                }
                1 => {
                    let gh = self.s(84);
                    mv(ID_G1, x0, y0, x1 - x0, gh);
                    let y0 = y0 + gh + gap;
                    let ah = (y1 - y0 - bh) * 36 / 100;
                    mv(ID_ARCH, x0, y0, x1 - x0, ah);
                    let ly = y0 + ah + self.s(12);
                    let lw = (x1 - x0) * 52 / 100;
                    let rx = x0 + lw + gap;
                    mv(ID_VL1, x0, ly, lw, self.s(20));
                    mv(ID_VL2, rx, ly, x1 - rx, self.s(20));
                    let vy = ly + self.s(24);
                    let vh = y1 - bh - gap - vy;
                    mv(ID_VSCN, x0, vy, lw, vh);
                    mv(ID_VTH, rx, vy, x1 - rx, vh);
                    let mut x = x0;
                    for (id, ww) in [
                        (ID_BACK, 130),
                        (ID_PART, 140),
                        (ID_DEL, 110),
                        (ID_CONT, 90),
                        (ID_OPEN, 90),
                        (ID_EXT, 210),
                    ] {
                        mv(id, x, y1 - bh, self.s(ww), bh);
                        x += self.s(ww) + gap;
                    }
                }
                _ => {
                    let lh = self.s(100);
                    mv(ID_JOBS, x0, y0, x1 - x0, lh);
                    let mut y = y0 + lh + self.s(14);
                    mv(ID_JT, x0, y, x1 - x0, self.s(30));
                    y += self.s(36);
                    mv(ID_PROG, x0, y, x1 - x0, self.s(14));
                    y += self.s(22);
                    mv(ID_JD, x0, y, x1 - x0, self.s(38));
                    y += self.s(42);
                    mv(ID_G2, x0, y, x1 - x0, self.s(118));
                    y += self.s(126);
                    mv(ID_SCN, x0, y, x1 - x0, y1 - y - bh - gap);
                    let mut x = x0;
                    for (id, ww) in [
                        (ID_PAUSE, 90),
                        (ID_STOP, 80),
                        (ID_JDEL, 140),
                        (ID_DISK, 120),
                        (ID_REPORT, 130),
                        (ID_CLEAR, 120),
                    ] {
                        mv(id, x, y1 - bh, self.s(ww), bh);
                        x += self.s(ww) + gap;
                    }
                }
            }
            let parts = [self.s(360), self.s(620), -1];
            SendMessageW(
                self.status,
                SB_SETPARTS,
                WPARAM(3),
                LPARAM(parts.as_ptr() as isize),
            );
        }
    }

    // ───────── 상태 받기 ─────────

    fn on_state(&mut self, up: Update) {
        let old: HashMap<String, String> = self
            .st
            .jobs
            .iter()
            .map(|j| (j.id.clone(), j.state.clone()))
            .collect();
        self.st = up.st;
        if self.st.jobs.iter().any(|j| old.get(&j.id) != Some(&j.state)) {
            self.plan_sig.clear(); // 압축이 끝나면 예상을 다시 잡는다
        }
        self.redraw(ID_G1);
        self.redraw(ID_G2);
        if let Some(l) = up.locs {
            self.locs = l;
            self.loc = self.loc.min(self.locs.len().saturating_sub(1));
            self.fill_locs();
            self.load_tree();
        }
        let mut jump = None;
        for j in &self.st.jobs {
            let p = j.pct();
            self.eta
                .entry(j.id.clone())
                .or_default()
                .tick(p, j.state == "running" && !j.paused && !j.auto);
            // 새로 시작한 작업은 작업 탭으로
            if !self.first && !old.contains_key(&j.id) && j.live() {
                jump = Some(j.id.clone());
            }
        }
        if let Some(id) = jump {
            self.job = id;
            if self.page != 2 {
                self.page = 2;
                self.show_page(2);
            }
        }
        // 줄이기가 끝나면 원본 지우기를 물어본다 (한 번만)
        let done: Vec<(String, String)> = self
            .st
            .jobs
            .iter()
            .filter(|j| j.typ == "shrink" && j.state == "done" && j.end == "a")
            .map(|j| (j.id.clone(), j.arch.clone()))
            .collect();
        for (id, arch) in done {
            if self.first {
                self.asked.insert(id);
                continue;
            }
            if self.asked.insert(id)
                && self
                    .st
                    .archives
                    .iter()
                    .any(|a| a.id == arch && a.deleted < a.files)
            {
                unsafe {
                    if GetForegroundWindow() == self.hwnd {
                        let h = self.hwnd;
                        let _ = PostMessageW(h, WM_COMMAND, WPARAM(ID_JDEL), LPARAM(0));
                        self.ask_later = Some(arch);
                    } else {
                        self.ask_later = Some(arch);
                        let _ = FlashWindow(self.hwnd, true);
                    }
                }
            }
        }
        if let Some(f) = &self.st.cfg.fmts {
            self.fmts = f
                .iter()
                .filter(|(_, v)| **v)
                .map(|(k, _)| k.clone())
                .collect();
        }
        if self.focus.is_empty() || self.focus_node().is_none() {
            // 처음에는 줄일 PNG 가 있는 첫 폴더를 끝까지 펼쳐 보여 준다 (체크는 하지 않음)
            let mut f = self.tree.top.iter().copied().find(|&i| self.tree.vis(i));
            while let Some(i) = f {
                match self.tree.nodes[i]
                    .kids
                    .iter()
                    .copied()
                    .find(|&k| self.tree.vis(k))
                {
                    Some(k) => {
                        self.tree.open.insert(self.tree.nodes[i].key.clone());
                        f = Some(k)
                    }
                    None => {
                        self.focus = self.tree.nodes[i].key.clone();
                        break;
                    }
                }
            }
        }
        if self.page == 0 && !self.focus.is_empty() {
            self.load_groups(false);
        }
        self.first = false;
        self.refresh();
    }

    fn fill_locs(&mut self) {
        let h = self.c[&ID_LOC];
        unsafe {
            SendMessageW(h, CB_RESETCONTENT, WPARAM(0), LPARAM(0));
            for l in &self.locs {
                let t = if l.rel.is_empty() {
                    format!("{}  (기본 작업 폴더)", l.path)
                } else {
                    l.path.clone()
                };
                SendMessageW(
                    h,
                    CB_ADDSTRING,
                    WPARAM(0),
                    LPARAM(wide(&t).as_ptr() as isize),
                );
            }
            SendMessageW(h, CB_SETCURSEL, WPARAM(self.loc), LPARAM(0));
        }
    }

    fn load_tree(&mut self) {
        if let Some(l) = self.locs.get(self.loc).cloned() {
            self.tree.load(&l);
        } else {
            self.tree = Tree {
                shrink: self.tree.shrink,
                ..Default::default()
            };
        }
        self.rows = self.tree.rows();
    }

    fn shrink(&self) -> bool {
        self.tree.shrink
    }

    fn set_count(&self, id: usize, n: usize) {
        unsafe {
            SendMessageW(
                self.c[&id],
                LVM_SETITEMCOUNT,
                WPARAM(n),
                LPARAM((LVSICF_NOINVALIDATEALL | LVSICF_NOSCROLL) as isize),
            );
            let _ = InvalidateRect(self.c[&id], None, false);
        }
    }

    fn enable(&self, id: usize, on: bool) {
        unsafe {
            let _ = EnableWindow(self.c[&id], on);
        }
    }

    fn text(&self, id: usize, t: &str) {
        unsafe {
            let _ = SetWindowTextW(self.c[&id], PCWSTR(wide(t).as_ptr()));
        }
    }

    fn status_text(&self, part: usize, t: &str) {
        unsafe {
            SendMessageW(
                self.status,
                SB_SETTEXTW,
                WPARAM(part),
                LPARAM(wide(t).as_ptr() as isize),
            );
        }
    }

    fn busy_arch(&self, id: &str) -> bool {
        self.st.jobs.iter().any(|j| j.arch == id && j.live())
    }

    fn refresh(&mut self) {
        let st = &self.st;
        // 상태 표시줄
        let l = self.locs.get(self.loc);
        let scan = if st.scanning {
            "폴더를 검사하는 중...".to_string()
        } else if !st.scan_err.is_empty() {
            format!("검사 오류: {}", st.scan_err)
        } else if let Some(l) = l {
            format!("{}: 파일 {}개, {}", l.name, nf(l.files), sz(l.bytes))
        } else {
            String::new()
        };
        self.status_text(0, &scan);
        self.status_text(1, &format!("이 PC 남은 공간 {}", sz(st.free as i64)));
        let live: Vec<&Job> = st.jobs.iter().filter(|j| j.live()).collect();
        let jt = match live.first() {
            Some(j) => format!(
                "{} {}%{}",
                j.verb(true),
                j.pct().floor(),
                if live.len() > 1 {
                    format!(" 외 {}개", live.len() - 1)
                } else {
                    String::new()
                }
            ),
            None if st.version.is_empty() => String::new(),
            None => format!("버전 {}", st.version),
        };
        self.status_text(2, &jt);
        unsafe {
            let t = wide(&format!("작업 ({})", live.len()));
            let it = TCITEMW {
                mask: TCIF_TEXT,
                pszText: PWSTR(t.as_ptr() as *mut u16),
                ..Default::default()
            };
            SendMessageW(
                self.tab,
                TCM_SETITEMW,
                WPARAM(2),
                LPARAM(&it as *const _ as isize),
            );
        }
        match self.page {
            0 => self.refresh_tree(),
            1 => self.refresh_arch(),
            _ => self.refresh_job(),
        }
    }

    fn redraw(&self, id: usize) {
        if let Some(&h) = self.c.get(&id) {
            unsafe {
                let _ = InvalidateRect(h, None, false);
            }
        }
    }

    /// 고른 폴더(와 묶음) 목록. 시작할 때와 예상할 때 같이 쓴다.
    fn pick_items(&self, sh: bool) -> Vec<Value> {
        self.tree
            .picked()
            .iter()
            .map(|&i| {
                let nd = &self.tree.nodes[i];
                let mut o = json!({"scope":"w","seq":"m","alp":"m","dep":"m","one":"x","form":"z","unit":"s","place": if sh {"c"} else {"d"},"split":"a","splitGB":25,"eff":"f","end": if self.ask_delete() {"a"} else {"k"}});
                if let Some(p) = self.picks.get(&nd.key).filter(|_| sh) {
                    let mut v: Vec<&String> = p.iter().collect();
                    v.sort();
                    o["pick"] = json!(v);
                }
                json!({"Root": self.tree.root, "Rel": nd.rel, "Opt": o})
            })
            .collect()
    }

    /// 얼마나 줄어들지 엔진에 물어본다 (폴더를 읽어야 해서 따로 돌린다)
    fn request_plan(&mut self, sh: bool) {
        let items = if sh { self.pick_items(true) } else { vec![] };
        let sig = serde_json::to_string(&items).unwrap_or_default();
        if sig == self.plan_sig {
            return;
        }
        self.plan_sig = sig;
        self.plan_gen += 1;
        if items.is_empty() {
            self.plan = None;
            self.plan_busy = false;
            self.redraw(ID_G0);
            return;
        }
        self.plan_busy = true;
        self.plan = None;
        self.redraw(ID_G0);
        let (api, g, h) = (self.api.clone(), self.plan_gen, self.hwnd.0 as isize);
        std::thread::spawn(move || {
            let p = api.call("plan", &json!({"items": items})).ok().and_then(|v| serde_json::from_value::<Plan>(v).ok());
            let b = Box::new((g, p));
            unsafe {
                let _ = PostMessageW(HWND(h as *mut c_void), WM_PLAN, WPARAM(0), LPARAM(Box::into_raw(b) as isize));
            }
        });
    }

    fn refresh_tree(&mut self) {
        self.rows = self.tree.rows();
        self.set_count(ID_TREE, self.rows.len());
        let pick = self.tree.picked();
        let sh = self.shrink();
        let total: i64 = pick
            .iter()
            .map(|&i| {
                let nd = &self.tree.nodes[i];
                match self.picks.get(&nd.key) {
                    Some(_) => self.pick_bytes.get(&nd.key).copied().unwrap_or(0),
                    _ if sh => nd.s,
                    _ => nd.f,
                }
            })
            .sum();
        if self.page == 0 {
            unsafe {
                let _ = InvalidateRect(self.c[&ID_GRP], None, false);
            }
        }
        let l = self.locs.get(self.loc);
        let t = if self.locs.is_empty() || self.st.scanning && self.tree.nodes.is_empty() {
            "폴더를 검사하고 있습니다.".to_string()
        } else if l.is_some_and(|l| !l.ok) {
            format!("폴더를 열 수 없습니다: {}", l.unwrap().path)
        } else if l.is_some_and(|l| l.pin) {
            "모든 폴더가 '건드리지 않음'으로 설정되어 있습니다. 도구 메뉴의 상세 설정에서 풀 수 있습니다.".into()
        } else if self.tree.nodes.is_empty() {
            format!(
                "이 위치에서 폴더를 찾지 못했습니다 (파일 {}개).",
                nf(l.map(|l| l.files).unwrap_or(0))
            )
        } else if pick.is_empty() {
            if sh {
                "압축할 폴더를 고르세요."
            } else {
                "백업할 폴더를 고르세요."
            }
            .into()
        } else if sh {
            format!("{}개 폴더, {} 선택\n줄인 뒤 원본과 같은지 모두 확인합니다. 일반 압축은 끝나야 얼마나 줄었는지 압니다.", pick.len(), sz(total))
        } else {
            format!(
                "{}개 폴더, {}를 외장 디스크에 백업합니다.",
                pick.len(),
                sz(total)
            )
        };
        self.text(ID_SUM, &t);
        self.text(
            ID_START,
            if sh {
                "압축 시작"
            } else {
                "외장으로 백업 시작"
            },
        );
        self.enable(ID_START, !pick.is_empty() && (!sh || self.st.ffmpeg));
        self.enable(ID_DROP, l.is_some_and(|l| !l.rel.is_empty()));
        self.request_plan(sh);
        unsafe {
            let t = wide(if sh { "크기" } else { "백업할 용량" });
            let c = LVCOLUMNW {
                mask: LVCF_TEXT,
                pszText: PWSTR(t.as_ptr() as *mut u16),
                ..Default::default()
            };
            SendMessageW(
                self.c[&ID_TREE],
                LVM_SETCOLUMNW,
                WPARAM(1),
                LPARAM(&c as *const _ as isize),
            );
        }
    }

    fn refresh_arch(&mut self) {
        let mut v: Vec<usize> = (0..self.st.archives.len()).collect();
        v.sort_by(|&a, &b| {
            self.st.archives[b]
                .created
                .cmp(&self.st.archives[a].created)
        });
        self.arch = v;
        self.set_count(ID_ARCH, self.arch.len());
        if self.sel_idx(ID_ARCH).is_none() && !self.arch.is_empty() {
            // 처음에는 가장 최근 것을 골라 구조와 미리보기를 보여 준다
            let it = LVITEMW {
                stateMask: LIST_VIEW_ITEM_STATE_FLAGS(LVIS_SELECTED.0 | LVIS_FOCUSED.0),
                state: LIST_VIEW_ITEM_STATE_FLAGS(LVIS_SELECTED.0 | LVIS_FOCUSED.0),
                ..Default::default()
            };
            unsafe {
                SendMessageW(
                    self.c[&ID_ARCH],
                    LVM_SETITEMSTATE,
                    WPARAM(0),
                    LPARAM(&it as *const _ as isize),
                );
            }
            return; // 고른 뒤 다시 불린다
        }
        let a = self.sel_arch().cloned();
        let busy = a.as_ref().is_some_and(|a| self.busy_arch(&a.id));
        self.enable(
            ID_BACK,
            a.as_ref()
                .is_some_and(|a| a.in_place() && a.deleted > 0 && !busy),
        );
        let part = a.as_ref().is_some_and(|a| a.in_place() && !busy)
            && self.sel_scenes().iter().any(|s| s.back_ok());
        self.enable(ID_PART, part);
        let sig = a
            .as_ref()
            .map(|a| format!("{}|{}|{}|{}", a.id, a.files, a.deleted, a.done))
            .unwrap_or_default();
        if sig != self.scenes_sig {
            self.scenes_sig = sig;
            self.load_scenes(a.as_ref().map(|a| a.id.clone()));
        }
        self.enable(
            ID_DEL,
            a.as_ref()
                .is_some_and(|a| a.done && a.deleted < a.files && !busy),
        );
        self.enable(ID_CONT, a.as_ref().is_some_and(|a| !a.done && !busy));
        self.enable(ID_OPEN, a.is_some());
        self.enable(ID_EXT, a.as_ref().is_some_and(|a| !a.in_place()));
    }

    /// 압축한 폴더의 원래 구조와 미리보기를 채운다
    fn load_scenes(&mut self, id: Option<String>) {
        self.scenes = id
            .and_then(|id| self.api.call("scenes", &json!({"id": id})).ok())
            .and_then(|v| serde_json::from_value(v).ok())
            .unwrap_or_default();
        self.scenes.sort_by(|a, b| a.name.cmp(&b.name));
        self.set_count(ID_VSCN, self.scenes.len());
        let th = self.c[&ID_VTH];
        unsafe {
            SendMessageW(th, LVM_DELETEALLITEMS, WPARAM(0), LPARAM(0));
            let _ = ImageList_Remove(self.thumbs, -1);
            let mut n = 0;
            for (i, s) in self.scenes.iter().enumerate() {
                if s.thumb.is_empty() {
                    continue;
                }
                let Ok(h) = LoadImageW(
                    None,
                    PCWSTR(wide(&s.thumb).as_ptr()),
                    IMAGE_BITMAP,
                    0,
                    0,
                    LR_LOADFROMFILE,
                ) else {
                    continue;
                };
                let bm = HBITMAP(h.0);
                let k = ImageList_Add(self.thumbs, bm, HBITMAP::default());
                let _ = DeleteObject(bm);
                if k < 0 {
                    continue;
                }
                let t = wide(&base(&s.name));
                let it = LVITEMW {
                    mask: LVIF_TEXT | LVIF_IMAGE | LVIF_PARAM,
                    iItem: n,
                    pszText: PWSTR(t.as_ptr() as *mut u16),
                    iImage: k,
                    lParam: LPARAM(i as isize),
                    ..Default::default()
                };
                SendMessageW(
                    th,
                    LVM_INSERTITEMW,
                    WPARAM(0),
                    LPARAM(&it as *const _ as isize),
                );
                n += 1;
            }
        }
    }

    fn sel_scenes(&self) -> Vec<Piece> {
        let h = self.c[&ID_VSCN];
        let mut out = Vec::new();
        let mut i = -1isize;
        loop {
            i = unsafe {
                SendMessageW(
                    h,
                    LVM_GETNEXTITEM,
                    WPARAM(i as usize),
                    LPARAM(LVNI_SELECTED as isize),
                )
                .0
            };
            if i < 0 {
                break;
            }
            if let Some(s) = self.scenes.get(i as usize) {
                out.push(s.clone());
            }
        }
        out
    }

    fn sel_idx(&self, id: usize) -> Option<usize> {
        let r = unsafe {
            SendMessageW(
                self.c[&id],
                LVM_GETNEXTITEM,
                WPARAM(usize::MAX),
                LPARAM(LVNI_SELECTED as isize),
            )
            .0
        };
        (r >= 0).then_some(r as usize)
    }

    fn sel_arch(&self) -> Option<&Arch> {
        self.sel_idx(ID_ARCH)
            .and_then(|i| self.arch.get(i))
            .map(|&i| &self.st.archives[i])
    }

    fn cur_job(&self) -> Option<&Job> {
        self.st.jobs.iter().find(|j| j.id == self.job)
    }

    fn refresh_job(&mut self) {
        let mut v: Vec<usize> = (0..self.st.jobs.len()).collect();
        v.reverse();
        self.jobs = v;
        if self.cur_job().is_none() {
            self.job = self
                .st
                .jobs
                .iter()
                .rev()
                .find(|j| j.live())
                .or(self.st.jobs.last())
                .map(|j| j.id.clone())
                .unwrap_or_default();
        }
        self.set_count(ID_JOBS, self.jobs.len());
        if let Some(pos) = self
            .jobs
            .iter()
            .position(|&i| self.st.jobs[i].id == self.job)
        {
            unsafe {
                let it = LVITEMW {
                    stateMask: LIST_VIEW_ITEM_STATE_FLAGS(LVIS_SELECTED.0 | LVIS_FOCUSED.0),
                    state: LIST_VIEW_ITEM_STATE_FLAGS(LVIS_SELECTED.0 | LVIS_FOCUSED.0),
                    ..Default::default()
                };
                SendMessageW(
                    self.c[&ID_JOBS],
                    LVM_SETITEMSTATE,
                    WPARAM(pos),
                    LPARAM(&it as *const _ as isize),
                );
            }
        }
        let Some(j) = self.cur_job().cloned() else {
            self.text(ID_JT, "진행 중인 작업이 없습니다.");
            self.text(ID_JD, "압축할 폴더 탭에서 폴더를 고르고 시작하세요.");
            for id in [ID_PAUSE, ID_STOP, ID_JDEL, ID_DISK, ID_REPORT, ID_CLEAR] {
                self.enable(id, false);
            }
            self.set_count(ID_SCN, 0);
            unsafe {
                SendMessageW(self.c[&ID_PROG], PBM_SETPOS, WPARAM(0), LPARAM(0));
            }
            return;
        };
        let a = self.st.archives.iter().find(|a| a.id == j.arch).cloned();
        let inp = a.as_ref().map(|a| a.in_place()).unwrap_or(true);
        let name = base(&j.title);
        let head = match j.state.as_str() {
            "waiting" => j.msg.clone(),
            "queued" => format!("{} - 차례를 기다리고 있습니다", name),
            "running" if j.paused => format!("{} - 일시정지", name),
            "running" if j.auto => format!("{} - 렌더 중이라 잠시 멈춤", name),
            "running" => format!("{} - {} 중", name, j.verb(inp)),
            "done" if !j.report.is_empty() => {
                format!("{} - 끝남, 확인할 파일 {}개", name, j.report.len())
            }
            "done" => format!("{} - {} 끝", name, j.verb(inp)),
            "canceled" => format!("{} - 중지함", name),
            _ => format!("{} - 끝내지 못함", name),
        };
        self.text(ID_JT, &head);
        let p = j.pct();
        unsafe {
            SendMessageW(
                self.c[&ID_PROG],
                PBM_SETPOS,
                WPARAM((p * 10.0) as usize),
                LPARAM(0),
            );
            let ps = if j.paused || j.auto || j.state == "waiting" {
                PBST_PAUSED
            } else if j.state == "error" {
                PBST_ERROR
            } else {
                PBST_NORMAL
            };
            SendMessageW(
                self.c[&ID_PROG],
                PBM_SETSTATE,
                WPARAM(ps as usize),
                LPARAM(0),
            );
        }
        let half = if j.typ == "backup" { 2 } else { 1 };
        let all = j.total / half;
        let left = self.eta.get(&j.id).and_then(|e| e.left);
        let mut d = if j.state == "done" {
            if j.scenes.is_some() {
                let sc = j.scenes.as_ref().unwrap();
                let (raw, out): (i64, i64) = sc.iter().fold((0, 0), |(r, o), x| {
                    (
                        r + x.raw,
                        o + if x.state == "skip" { x.raw } else { x.size },
                    )
                });
                format!(
                    "{}를 {}로 줄였습니다. 원본과 같은지 모두 확인했습니다.",
                    sz(raw),
                    sz(out)
                )
            } else {
                format!(
                    "{} 끝. {}",
                    sz(all),
                    if j.report.is_empty() {
                        "원본과 모두 같습니다."
                    } else {
                        "확인할 파일이 있습니다."
                    }
                )
            }
        } else if all > 0 {
            format!(
                "{} 중 {} 끝 ({:.0}%)   남은 시간: {}",
                sz(all),
                sz((all as f64 * p / 100.0) as i64),
                p.floor(),
                if j.live() && j.state == "running" && !j.paused {
                    mins(left)
                } else {
                    "멈춰 있음".into()
                }
            )
        } else {
            "준비하는 중".into()
        };
        if !j.msg.is_empty() && j.state != "waiting" && j.state != "done" {
            d = format!("{d}\n{}", j.msg);
        }
        self.text(ID_JD, &d);
        self.set_count(ID_SCN, self.scene_rows(&j).len());
        let live = j.live();
        self.text(ID_PAUSE, if j.paused { "계속" } else { "일시정지" });
        self.enable(ID_PAUSE, live && j.state != "queued");
        self.enable(ID_STOP, live);
        self.enable(
            ID_JDEL,
            !live && a.as_ref().is_some_and(|a| a.done && a.deleted < a.files) && j.state == "done",
        );
        self.enable(ID_DISK, j.pick || (j.state == "waiting" && !inp));
        self.enable(ID_REPORT, !j.report.is_empty());
        self.enable(ID_CLEAR, !live);
    }

    /// 작업 아래 목록: 씬, 디스크 또는 단계
    fn scene_rows(&self, j: &Job) -> Vec<[String; 4]> {
        let mut out = vec![];
        if let Some(sc) = &j.scenes {
            let f = if j.frames > 0 { j.frames } else { 0 };
            for x in sc {
                let (s, size) = match x.state.as_str() {
                    "done" => (
                        "끝, 원본과 같음".to_string(),
                        format!("{} → {}", sz(x.raw), sz(x.size)),
                    ),
                    "skip" => ("더 줄지 않아 그대로 둠".into(), sz(x.raw)),
                    "run" if j.check => (
                        format!("원본과 비교 {}/{}장", nf(j.frame), nf(f)),
                        sz(x.raw),
                    ),
                    "run" => (
                        format!("줄이는 중 {}/{}장", nf(j.frame), nf(f.max(x.files))),
                        sz(x.raw),
                    ),
                    _ => ("기다리는 중".into(), sz(x.raw)),
                };
                out.push([x.name.clone(), x.how.clone(), s, size]);
            }
            if j.end == "a" {
                out.push([
                    "원본 지우기".into(),
                    String::new(),
                    if j.state == "done" {
                        "물어본 뒤 지웁니다"
                    } else {
                        "끝나면 물어봅니다"
                    }
                    .into(),
                    String::new(),
                ]);
            }
        } else if let Some(ds) = j.disks.as_ref().filter(|d| !d.is_empty()) {
            let c = if j.state == "done" {
                ds.len()
            } else {
                ds.iter().position(|d| *d == j.cur).unwrap_or(0)
            };
            for (i, d) in ds.iter().enumerate() {
                let s = if i < c {
                    "복원 끝, 빼도 됩니다"
                } else if i == c && j.state == "waiting" {
                    "꽂아 주세요"
                } else if i == c {
                    "복원하는 중"
                } else {
                    "다음 차례"
                };
                out.push([d.clone(), String::new(), s.into(), String::new()]);
            }
        }
        out
    }

    // ───────── 목록 글자 ─────────

    fn dispinfo(&self, id: usize, di: &mut NMLVDISPINFOW) {
        let i = di.item.iItem as usize;
        let sub = di.item.iSubItem as usize;
        let text: String = match id {
            ID_TREE => {
                let Some(&(n, depth)) = self.rows.get(i) else {
                    return;
                };
                let t = &self.tree;
                let nd = &t.nodes[n];
                let can = t.vis(n);
                let sh = self.shrink();
                if di.item.mask.0 & LVIF_INDENT.0 != 0 {
                    di.item.iIndent = depth as i32;
                }
                if di.item.mask.0 & LVIF_IMAGE.0 != 0 {
                    di.item.iImage = if t.open.contains(&nd.key) && !nd.kids.is_empty() {
                        self.icon_open
                    } else {
                        self.icon_shut
                    };
                }
                if di.item.mask.0 & LVIF_STATE.0 != 0 {
                    let s = if !can {
                        0
                    } else if t.whole(n) {
                        2
                    } else {
                        1
                    };
                    di.item.state = LIST_VIEW_ITEM_STATE_FLAGS((s as u32) << 12);
                    di.item.stateMask = LVIS_STATEIMAGEMASK;
                }
                match sub {
                    0 if !self.glyph.is_invalid() => format!("     {}", nd.name),
                    0 => format!(
                        "{}{}",
                        if nd.kids.is_empty() {
                            "    "
                        } else if t.open.contains(&nd.key) {
                            "▾ "
                        } else {
                            "▸ "
                        },
                        nd.name
                    ),
                    1 if can => sz(if sh { nd.s } else { nd.f }),
                    2 if self.picks.contains_key(&nd.key) => "직접 고름".into(),
                    2 if !t.whole(n) && t.part(n) => "일부 선택".into(),
                    _ => String::new(),
                }
            }
            ID_GRP => {
                let Some(g) = self.groups.get(i) else { return };
                if di.item.mask.0 & LVIF_STATE.0 != 0 {
                    let st = if !g.can() {
                        0
                    } else if self.group_on(g) {
                        2
                    } else {
                        1
                    };
                    di.item.state = LIST_VIEW_ITEM_STATE_FLAGS((st as u32) << 12);
                    di.item.stateMask = LVIS_STATEIMAGEMASK;
                }
                match sub {
                    0 => g.name.clone(),
                    1 => g.dir.replace('/', "\\"),
                    2 => g.fmt.clone(),
                    3 => format!("{}{}", nf(g.n), if g.codec == "work" { "개" } else { "장" }),
                    4 => sz(g.bytes),
                    5 => g.how().into(),
                    _ => g
                        .guess()
                        .map(|x| format!("약 {}", sz(x)))
                        .unwrap_or_default(),
                }
            }
            ID_ARCH => {
                let Some(&k) = self.arch.get(i) else { return };
                let a = &self.st.archives[k];
                match sub {
                    0 => a.name(),
                    1 => if a.in_place() {
                        "이 PC에 압축"
                    } else {
                        "외장 백업"
                    }
                    .into(),
                    2 => sz(a.size),
                    3 => sz(a.raw),
                    4 => String::new(),
                    5 => a.state_text(self.busy_arch(&a.id)),
                    6 => a.created.clone(),
                    _ => {
                        if a.in_place() {
                            format!("{}\\{}", a.root, a.rel.replace('/', "\\"))
                        } else {
                            a.disks.join(", ")
                        }
                    }
                }
            }
            ID_VSCN => {
                let Some(sc) = self.scenes.get(i) else { return };
                match sub {
                    0 => sc.name.replace('/', "\\"),
                    1 => nf(sc.files),
                    2 => sz(sc.raw),
                    3 => sz(sc.size),
                    _ => sc.where_text(),
                }
            }
            ID_JOBS => {
                let Some(&k) = self.jobs.get(i) else { return };
                let j = &self.st.jobs[k];
                let inp = self
                    .st
                    .archives
                    .iter()
                    .find(|a| a.id == j.arch)
                    .map(|a| a.in_place())
                    .unwrap_or(true);
                match sub {
                    0 => format!("{}: {}", j.verb(inp), base(&j.title)),
                    1 => j.state_text(),
                    2 => format!("{:.0}%", j.pct().floor()),
                    _ if j.live() && j.state == "running" && !j.paused => {
                        mins(self.eta.get(&j.id).and_then(|e| e.left))
                    }
                    _ => String::new(),
                }
            }
            ID_SCN => {
                let Some(j) = self.cur_job() else { return };
                let r = self.scene_rows(j);
                r.get(i).map(|x| x[sub.min(3)].clone()).unwrap_or_default()
            }
            _ => return,
        };
        if di.item.mask.0 & LVIF_TEXT.0 != 0 && !di.item.pszText.is_null() && di.item.cchTextMax > 0
        {
            let w: Vec<u16> = text
                .encode_utf16()
                .take(di.item.cchTextMax as usize - 1)
                .collect();
            unsafe {
                std::ptr::copy_nonoverlapping(w.as_ptr(), di.item.pszText.0, w.len());
                *di.item.pszText.0.add(w.len()) = 0;
            }
        }
    }

    // ───────── 파일 묶음 ─────────

    fn focus_node(&self) -> Option<usize> {
        self.tree.nodes.iter().position(|n| n.key == self.focus)
    }

    /// 지금 보고 있는 폴더에서 이 묶음이 체크되어 있는가
    fn group_on(&self, g: &Group) -> bool {
        if let Some(p) = self.picks.get(&self.focus) {
            return p.contains(&g.key);
        }
        self.focus_node().is_some_and(|n| self.tree.cov(n)) && g.on
    }

    fn load_groups(&mut self, force: bool) {
        let k = format!("{}#{}", self.focus, self.st.scan_n);
        if !force && k == self.groups_for {
            return;
        }
        self.groups_for = k;
        self.groups.clear();
        if let Some(n) = self.focus_node() {
            let (root, rel) = (self.tree.root.clone(), self.tree.nodes[n].rel.clone());
            let c = unsafe { LoadCursorW(None, IDC_WAIT).ok() };
            if let Some(c) = c {
                unsafe { SetCursor(c) };
            }
            match self.api.call("groups", &json!({"root": root, "rel": rel})) {
                Ok(v) => {
                    self.groups = serde_json::from_value(v).unwrap_or_default();
                    let (ok, have) = (self.st.codec.ask != "never", self.st.codec.ext);
                    for g in &mut self.groups {
                        g.ext_ok = ok;
                        g.ext_have = have;
                    }
                }
                Err(e) => self.log(&format!("파일 묶음을 읽지 못함 {rel}: {e}")),
            }
            self.text(
                ID_PATH,
                &format!(
                    "{}  ›  {}",
                    self.locs
                        .get(self.loc)
                        .map(|l| l.name.clone())
                        .unwrap_or_default(),
                    rel.replace('/', "  ›  ")
                ),
            );
        }
        self.set_count(ID_GRP, self.groups.len());
    }

    /// 묶음 체크를 바꾼다. 이 폴더는 직접 고른 폴더가 된다.
    fn set_groups(&mut self, keys: &[String], on: bool) {
        let Some(n) = self.focus_node() else { return };
        if !self.picks.contains_key(&self.focus) {
            let cur: HashSet<String> = self
                .groups
                .iter()
                .filter(|g| g.can() && self.group_on(g))
                .map(|g| g.key.clone())
                .collect();
            if self.tree.cov(n) && !self.tree.sel.contains(&self.focus) {
                self.tree.tick(n); // 위 폴더에서 이 폴더만 떼어 낸다
            }
            self.picks.insert(self.focus.clone(), cur);
        }
        let p = self.picks.get_mut(&self.focus).unwrap();
        for k in keys {
            if on {
                p.insert(k.clone());
            } else {
                p.remove(k);
            }
        }
        let b: i64 = self
            .groups
            .iter()
            .filter(|g| p.contains(&g.key))
            .map(|g| g.bytes)
            .sum();
        self.pick_bytes.insert(self.focus.clone(), b);
        if p.is_empty() {
            self.picks.remove(&self.focus);
            self.tree.sel.remove(&self.focus);
        } else {
            self.tree.sel.insert(self.focus.clone());
        }
        self.refresh_tree();
    }

    fn group_click(&mut self, i: i32, on_box: bool) {
        let Some(g) = self.groups.get(i.max(0) as usize).cloned() else {
            return;
        };
        if !on_box || !g.can() {
            return;
        }
        let on = self.group_on(&g);
        self.set_groups(&[g.key], !on);
    }

    // ───────── 폴더 나무 누르기 ─────────

    fn tree_click(&mut self, ia: &NMITEMACTIVATE, dbl: bool) {
        if ia.iItem < 0 {
            return;
        }
        let Some(&(n, _)) = self.rows.get(ia.iItem as usize) else {
            return;
        };
        let mut ht = LVHITTESTINFO {
            pt: ia.ptAction,
            ..Default::default()
        };
        unsafe {
            SendMessageW(
                self.c[&ID_TREE],
                LVM_SUBITEMHITTEST,
                WPARAM(0),
                LPARAM(&mut ht as *mut _ as isize),
            );
        }
        let has = !self.tree.nodes[n].kids.is_empty();
        let can = self.tree.vis(n);
        self.focus = self.tree.nodes[n].key.clone();
        if ht.flags.0 & LVHT_ONITEMSTATEICON.0 != 0 && can {
            self.clear_picks(n);
            self.tree.tick(n);
        } else if dbl || (!can && has) || (has && self.on_arrow(ia.iItem, ia.ptAction.x)) {
            if has {
                self.tree.toggle(n);
            }
        } else if can {
            self.picks.clear();
            self.tree.only(n);
        }
        self.load_groups(false);
        self.refresh_tree();
    }

    /// 폴더를 체크하거나 풀면 그 안에서 직접 고른 것은 처음으로 돌린다
    fn clear_picks(&mut self, n: usize) {
        let k = self.tree.nodes[n].key.clone();
        let pre = format!("{}/", k);
        self.picks.retain(|x, _| x != &k && !x.starts_with(&pre));
    }

    /// 펼치기 화살표를 아이콘 글꼴로 그린다
    fn tree_draw(&self, cd: &mut NMLVCUSTOMDRAW) -> LRESULT {
        match cd.nmcd.dwDrawStage {
            CDDS_PREPAINT if !self.glyph.is_invalid() => LRESULT(CDRF_NOTIFYITEMDRAW as isize),
            CDDS_ITEMPREPAINT => LRESULT(CDRF_NOTIFYPOSTPAINT as isize),
            CDDS_ITEMPOSTPAINT => {
                let i = cd.nmcd.dwItemSpec;
                if let Some(&(n, _)) = self.rows.get(i) {
                    let nd = &self.tree.nodes[n];
                    if !nd.kids.is_empty() {
                        let mut r = RECT {
                            left: LVIR_LABEL as i32,
                            ..Default::default()
                        };
                        unsafe {
                            SendMessageW(
                                self.c[&ID_TREE],
                                LVM_GETITEMRECT,
                                WPARAM(i),
                                LPARAM(&mut r as *mut _ as isize),
                            );
                            r.left += self.s(3);
                            r.right = r.left + self.s(14);
                            let dc = cd.nmcd.hdc;
                            let old = SelectObject(dc, self.glyph);
                            SetBkMode(dc, TRANSPARENT);
                            SetTextColor(dc, COLORREF(0x6A6662));
                            let g: Vec<u16> = if self.tree.open.contains(&nd.key) {
                                vec![0xE70D]
                            } else {
                                vec![0xE76C]
                            };
                            let mut g = g;
                            DrawTextW(
                                dc,
                                &mut g,
                                &mut r,
                                DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX,
                            );
                            SelectObject(dc, old);
                        }
                    }
                }
                LRESULT(CDRF_DODEFAULT as isize)
            }
            _ => LRESULT(CDRF_DODEFAULT as isize),
        }
    }

    fn on_arrow(&self, item: i32, x: i32) -> bool {
        let mut r = RECT {
            left: LVIR_LABEL as i32,
            ..Default::default()
        };
        unsafe {
            SendMessageW(
                self.c[&ID_TREE],
                LVM_GETITEMRECT,
                WPARAM(item as usize),
                LPARAM(&mut r as *mut _ as isize),
            );
        }
        x >= r.left && x < r.left + self.s(18)
    }

    fn tree_key(&mut self, vk: u16) {
        let Some(i) = self.sel_idx(ID_TREE) else {
            return;
        };
        let Some(&(n, _)) = self.rows.get(i) else {
            return;
        };
        let open = self.tree.open.contains(&self.tree.nodes[n].key);
        match VIRTUAL_KEY(vk) {
            VK_SPACE if self.tree.vis(n) => {
                self.clear_picks(n);
                self.tree.tick(n)
            }
            VK_RIGHT if !open && !self.tree.nodes[n].kids.is_empty() => self.tree.toggle(n),
            VK_LEFT if open => self.tree.toggle(n),
            VK_RETURN if self.tree.vis(n) => {
                self.picks.clear();
                self.tree.only(n)
            }
            _ => return,
        }
        self.refresh_tree();
    }

    // ───────── 하는 일 ─────────

    fn start(&mut self) {
        let pick = self.tree.picked();
        if pick.is_empty() {
            return;
        }
        let sh = self.shrink();
        // TIFF, TGA 를 골랐는데 확장 코덱이 없으면 받는다
        let n: usize = pick
            .iter()
            .map(|&i| {
                let nd = &self.tree.nodes[i];
                match self.picks.get(&nd.key) {
                    Some(p) => p.iter().filter(|k| is_ext_key(k)).count(),
                    None => nd.x as usize,
                }
            })
            .sum();
        if sh && n > 0 && !self.st.codec.ext && self.st.codec.ask != "never" {
            let go = self.st.codec.ask == "auto" || self.ask_codec(n);
            match go {
                true if !self.download_codec() => return,
                true => {}
                false => {
                    if self.codec_choice != 2 {
                        return; // 취소
                    }
                }
            }
        }
        let pick = self.tree.picked();
        let items: Vec<Value> = pick
            .iter()
            .map(|&i| {
                let nd = &self.tree.nodes[i];
                let mut o = json!({"scope":"w","seq":"m","alp":"m","dep":"m","one":"x","form":"z","unit":"s","place": if sh {"c"} else {"d"},"split":"a","splitGB":25,"eff":"f","end": if self.ask_delete() {"a"} else {"k"}});
                if let Some(p) = self.picks.get(&nd.key).filter(|_| sh) {
                    o["pick"] = json!(p.iter().collect::<Vec<_>>());
                }
                json!({"Root": self.tree.root, "Rel": nd.rel, "Opt": o})
            })
            .collect();
        if sh {
            self.log(&format!("용량 줄이기 시작: {}개 폴더", items.len()));
            if let Some(v) = self.call("backup", json!({"items": items, "drive": ""})) {
                self.after_start(v);
            }
            return;
        }
        let ms: Vec<Mount> = self
            .st
            .mounts
            .iter()
            .filter(|m| m.bad.is_empty() && !m.pc)
            .cloned()
            .collect();
        if ms.is_empty() {
            msg(self.hwnd, "외장 디스크가 없습니다", "외장 디스크를 꽂은 뒤 다시 시작하세요.\n디스크 없이 이 PC에서 용량만 줄일 수도 있습니다.");
            return;
        }
        let drive = if ms.len() == 1 {
            Some(ms[0].path.clone())
        } else {
            self.pick_mount(&ms)
        };
        let Some(drive) = drive else { return };
        self.log(&format!(
            "외장 백업 시작: {}개 폴더 → {}",
            items.len(),
            drive
        ));
        if let Some(v) = self.call("backup", json!({"items": items, "drive": drive})) {
            self.after_start(v);
        }
    }

    fn ask_delete(&self) -> bool {
        unsafe { SendMessageW(self.c[&ID_ASK], BM_GETCHECK, WPARAM(0), LPARAM(0)).0 == 1 }
    }

    fn after_start(&mut self, v: Value) {
        self.tree.sel.clear();
        self.picks.clear();
        self.groups_for.clear();
        self.show_page(2);
        // 이미 줄여 둔 것은 지우기만 남았다
        if let Some(id) = v
            .get("ready")
            .and_then(|r| r.as_array())
            .and_then(|r| r.first())
            .and_then(|x| x.as_str())
        {
            self.approve_delete(id.to_string());
        }
    }

    fn pick_mount(&mut self, ms: &[Mount]) -> Option<String> {
        unsafe {
            let m = CreatePopupMenu().ok()?;
            self.mounts_menu = ms.iter().map(|m| m.path.clone()).collect();
            for (i, x) in ms.iter().enumerate() {
                let t = format!(
                    "{}  {}  (남은 공간 {})",
                    if x.label.is_empty() {
                        "새 디스크"
                    } else {
                        &x.label
                    },
                    x.name,
                    sz(x.free as i64)
                );
                let _ = AppendMenuW(m, MF_STRING, M_DISK0 + i, PCWSTR(wide(&t).as_ptr()));
            }
            let mut p = POINT::default();
            let _ = GetCursorPos(&mut p);
            let r = TrackPopupMenu(
                m,
                TPM_RETURNCMD | TPM_NONOTIFY,
                p.x,
                p.y,
                0,
                self.hwnd,
                None,
            );
            let _ = DestroyMenu(m);
            let i = r.0 as usize;
            (i >= M_DISK0)
                .then(|| self.mounts_menu.get(i - M_DISK0).cloned())
                .flatten()
        }
    }

    /// 원본 PNG 지우기: 지울 목록을 받아, 사용자가 승인해야 지운다.
    fn approve_delete(&mut self, arch: String) {
        let Some(p) = self.call("deletable", json!({"id": arch})) else {
            return;
        };
        let files = p.get("files").and_then(|x| x.as_i64()).unwrap_or(0);
        let bytes = p.get("bytes").and_then(|x| x.as_i64()).unwrap_or(0);
        let token = p
            .get("token")
            .and_then(|x| x.as_str())
            .unwrap_or("")
            .to_string();
        if files == 0 {
            msg(self.hwnd, "SID Backup", "지울 수 있는 원본이 없습니다.");
            return;
        }
        let size = self
            .st
            .archives
            .iter()
            .find(|a| a.id == arch)
            .map(|a| a.size)
            .unwrap_or(0);
        let sample: Vec<String> = p
            .get("sample")
            .and_then(|x| x.as_array())
            .map(|a| {
                a.iter()
                    .take(12)
                    .filter_map(|s| s.as_str().map(String::from))
                    .collect()
            })
            .unwrap_or_default();
        let title = wide("SID Backup");
        let inst = wide("원본을 지울까요?");
        let content = wide(&format!(
            "원본 파일 {}개({})를 이 PC에서 지우고 {}를 되찾습니다.\n압축한 파일이 원본과 같은지 확인을 마쳤습니다.\n\n휴지통에 남지 않습니다. 압축한 폴더 탭에서 언제든 원래대로 되돌릴 수 있습니다.",
            nf(files),
            sz(bytes),
            sz((bytes - size).max(0))
        ));
        let verify = wide(&format!("파일 {}개를 지우는 것을 승인합니다", nf(files)));
        let more = wide(&format!("지울 파일 예:\n{}", sample.join("\n")));
        let b1 = wide(&format!("지우고 {} 되찾기", sz((bytes - size).max(0))));
        let b2 = wide("나중에");
        let btns = [
            TASKDIALOG_BUTTON {
                nButtonID: 100,
                pszButtonText: PCWSTR(b1.as_ptr()),
            },
            TASKDIALOG_BUTTON {
                nButtonID: 2,
                pszButtonText: PCWSTR(b2.as_ptr()),
            },
        ];
        let mut cfg = TASKDIALOGCONFIG {
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.hwnd,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_POSITION_RELATIVE_TO_WINDOW,
            pszWindowTitle: PCWSTR(title.as_ptr()),
            pszMainInstruction: PCWSTR(inst.as_ptr()),
            pszContent: PCWSTR(content.as_ptr()),
            pszVerificationText: PCWSTR(verify.as_ptr()),
            pszExpandedInformation: PCWSTR(more.as_ptr()),
            cButtons: 2,
            pButtons: btns.as_ptr(),
            nDefaultButton: 2,
            pfCallback: Some(td_lock),
            ..Default::default()
        };
        cfg.Anonymous1.pszMainIcon = TD_WARNING_ICON;
        let (mut b, mut ok) = (0i32, BOOL(0));
        unsafe {
            let _ = TaskDialogIndirect(&cfg, Some(&mut b), None, Some(&mut ok));
        }
        if b == 100 && ok.as_bool() {
            self.log(&format!("원본 지우기 승인: {}개", files));
            if let Some(r) = self.call("delete", json!({"id": arch, "token": token})) {
                let n = r.get("files").and_then(|x| x.as_i64()).unwrap_or(0);
                self.status_text(2, &format!("원본 {}개를 지웠습니다", nf(n)));
            }
        }
    }

    /// 확장 코덱이 필요할 때 묻기. 받기 → true, 빼고 시작(codec_choice 2) 또는 취소 → false
    fn ask_codec(&mut self, n: usize) -> bool {
        let title = wide("SID Backup");
        let inst = wide("확장 코덱이 필요합니다");
        let content = wide(&format!("고른 파일 중 TIFF, TGA {}개는 확장 코덱이 있어야 이미지 방식으로 더 작게 줄일 수 있습니다.\n확장 코덱(약 5MB)은 한 번 받으면 다시 받지 않습니다. 받지 않으면 일반 압축으로 줄입니다.\n\n이미지 방식으로 되돌리면 픽셀은 같지만 파일 안의 부가 정보(색 프로파일 등)는 달라질 수 있습니다.", n));
        let b1 = wide("내려받고 계속\n받은 뒤 바로 모두 압축합니다");
        let b2 = wide("받지 않고 시작\nTIFF, TGA는 일반 압축으로 줄입니다");
        let verify = wide("다음부터 묻지 않고 자동으로 받기");
        let btns = [
            TASKDIALOG_BUTTON {
                nButtonID: 101,
                pszButtonText: PCWSTR(b1.as_ptr()),
            },
            TASKDIALOG_BUTTON {
                nButtonID: 102,
                pszButtonText: PCWSTR(b2.as_ptr()),
            },
        ];
        let mut cfg = TASKDIALOGCONFIG {
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.hwnd,
            dwFlags: TDF_USE_COMMAND_LINKS
                | TDF_ALLOW_DIALOG_CANCELLATION
                | TDF_POSITION_RELATIVE_TO_WINDOW,
            dwCommonButtons: TDCBF_CANCEL_BUTTON,
            pszWindowTitle: PCWSTR(title.as_ptr()),
            pszMainInstruction: PCWSTR(inst.as_ptr()),
            pszContent: PCWSTR(content.as_ptr()),
            pszVerificationText: PCWSTR(verify.as_ptr()),
            cButtons: 2,
            pButtons: btns.as_ptr(),
            ..Default::default()
        };
        cfg.Anonymous1.pszMainIcon = TD_INFORMATION_ICON;
        let (mut b, mut auto) = (0i32, BOOL(0));
        unsafe {
            let _ = TaskDialogIndirect(&cfg, Some(&mut b), None, Some(&mut auto));
        }
        if auto.as_bool() && b == 101 {
            self.call("codecask", json!({"q": "auto"}));
        }
        self.codec_choice = match b {
            101 => 1,
            102 => 2,
            _ => 0,
        };
        b == 101
    }

    /// 확장 코덱 받기 (진행 막대 창). 받았으면 true
    fn download_codec(&mut self) -> bool {
        self.log("확장 코덱 받기 시작");
        if self.call("codecget", json!({})).is_none() {
            return false;
        }
        let title = wide("SID Backup");
        let inst = wide("확장 코덱을 받는 중입니다");
        let content = wide("연결하는 중...");
        let foot = wide("받은 뒤 파일이 손상되지 않았는지 확인합니다.");
        let cfg = TASKDIALOGCONFIG {
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.hwnd,
            dwFlags: TDF_SHOW_PROGRESS_BAR | TDF_CALLBACK_TIMER | TDF_POSITION_RELATIVE_TO_WINDOW,
            dwCommonButtons: TDCBF_CANCEL_BUTTON,
            pszWindowTitle: PCWSTR(title.as_ptr()),
            pszMainInstruction: PCWSTR(inst.as_ptr()),
            pszContent: PCWSTR(content.as_ptr()),
            pszFooter: PCWSTR(foot.as_ptr()),
            pfCallback: Some(td_download),
            ..Default::default()
        };
        let mut b = 0i32;
        unsafe {
            let _ = TaskDialogIndirect(&cfg, Some(&mut b), None, None);
        }
        let c = codec_state();
        self.st.codec = c.clone();
        if c.ext {
            for g in &mut self.groups {
                g.ext_have = true;
            }
            return true;
        }
        if c.busy {
            msg(
                self.hwnd,
                "확장 코덱",
                "확장 코덱은 뒤에서 계속 받습니다. 다 받으면 TIFF, TGA를 고를 수 있습니다.",
            );
        } else if !c.err.is_empty() {
            msg(
                self.hwnd,
                "확장 코덱",
                &format!("확장 코덱을 받지 못했습니다.\n{}", c.err),
            );
        }
        false
    }

    /// 도구 > 확장 코덱: 상태, 받기·지우기, 필요할 때 할 일
    fn codec_settings(&mut self) {
        let c = self.st.codec.clone();
        let title = wide("SID Backup");
        let inst = wide("확장 코덱 (TIFF, TGA)");
        let content = wide(&format!(
            "기본 코덱: 설치됨 (PNG, 무손실 H.264, FFV1, JPEG XL)\n확장 코덱: {}\n\n확장 코덱이 필요할 때 할 일:",
            if c.ext { "설치됨 (TIFF, TGA)" } else if c.busy { "받는 중" } else { "설치 안 됨 (약 12MB)" }
        ));
        let r1 = wide("물어보기");
        let r2 = wide("묻지 않고 자동으로 받기");
        let r3 = wide("받지 않기 (TIFF, TGA는 고를 수 없음)");
        let radios = [
            TASKDIALOG_BUTTON {
                nButtonID: 201,
                pszButtonText: PCWSTR(r1.as_ptr()),
            },
            TASKDIALOG_BUTTON {
                nButtonID: 202,
                pszButtonText: PCWSTR(r2.as_ptr()),
            },
            TASKDIALOG_BUTTON {
                nButtonID: 203,
                pszButtonText: PCWSTR(r3.as_ptr()),
            },
        ];
        let b1 = wide(if c.ext {
            "확장 코덱 지우기"
        } else {
            "지금 내려받기"
        });
        let b2 = wide("닫기");
        let btns = [
            TASKDIALOG_BUTTON {
                nButtonID: 101,
                pszButtonText: PCWSTR(b1.as_ptr()),
            },
            TASKDIALOG_BUTTON {
                nButtonID: 2,
                pszButtonText: PCWSTR(b2.as_ptr()),
            },
        ];
        let foot = wide("받은 코덱은 SID Backup 설정 폴더에만 저장됩니다.");
        let cfg = TASKDIALOGCONFIG {
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.hwnd,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_POSITION_RELATIVE_TO_WINDOW,
            pszWindowTitle: PCWSTR(title.as_ptr()),
            pszMainInstruction: PCWSTR(inst.as_ptr()),
            pszContent: PCWSTR(content.as_ptr()),
            pszFooter: PCWSTR(foot.as_ptr()),
            cRadioButtons: 3,
            pRadioButtons: radios.as_ptr(),
            nDefaultRadioButton: match c.ask.as_str() {
                "auto" => 202,
                "never" => 203,
                _ => 201,
            },
            cButtons: 2,
            pButtons: btns.as_ptr(),
            nDefaultButton: 2,
            ..Default::default()
        };
        let (mut b, mut r) = (0i32, 0i32);
        unsafe {
            let _ = TaskDialogIndirect(&cfg, Some(&mut b), Some(&mut r), None);
        }
        let q = match r {
            202 => "auto",
            203 => "never",
            _ => "ask",
        };
        if q != c.ask && self.call("codecask", json!({"q": q})).is_some() {
            self.st.codec.ask = q.into();
            self.groups_for.clear();
        }
        if b == 101 {
            if c.ext {
                if ask(
                    self.hwnd,
                    "확장 코덱 지우기",
                    "확장 코덱을 지울까요? 이미 압축한 TIFF, TGA를 되돌리려면 다시 받아야 합니다.",
                ) {
                    self.call("codecdel", json!({}));
                }
            } else {
                self.download_codec();
            }
            self.groups_for.clear();
        }
        self.load_groups(false);
        self.refresh_tree();
    }

    /// 이 PC에 압축한 폴더를 PNG 로 되돌린다
    fn restore_in_place(&mut self, part: bool) {
        let Some(a) = self.sel_arch().cloned() else {
            return;
        };
        self.scenes_sig.clear();
        self.load_scenes(Some(a.id.clone()));
        let from = if part {
            self.sel_scenes()
        } else {
            self.scenes.clone()
        };
        let ok: Vec<&Piece> = from.iter().filter(|s| s.back_ok()).collect();
        if ok.is_empty() {
            msg(
                self.hwnd,
                "SID Backup",
                "되돌릴 파일이 없습니다. 이미 모두 PC에 있습니다.",
            );
            return;
        }
        let raw: i64 = ok.iter().map(|s| s.raw).sum();
        let n: i64 = ok.iter().map(|s| s.out).sum();
        let t = format!(
            "{}{}의 파일 {}개({})를 원래 이름과 위치로 되돌립니다.\n지금 이 PC 남은 공간: {}\n\n되돌린 뒤 압축한 파일은 지웁니다. 남겨 두려면 '아니요'를 누르세요.",
            a.name(),
            if part { format!(" 중 고른 {}곳", ok.len()) } else { String::new() },
            nf(n),
            sz(raw),
            sz(self.st.free as i64)
        );
        let r = unsafe {
            MessageBoxW(
                self.hwnd,
                PCWSTR(wide(&t).as_ptr()),
                if part {
                    w!("일부만 되돌리기")
                } else {
                    w!("모두 되돌리기")
                },
                MB_YESNOCANCEL | MB_ICONQUESTION,
            )
        };
        if r == IDCANCEL {
            return;
        }
        let picks: Vec<Value> = ok.iter().map(|s| Value::String(s.key.clone())).collect();
        self.log(&format!("되돌리기: {} 씬 {}개", a.name(), picks.len()));
        if self
            .call(
                "restore",
                json!({"id": a.id, "what": "m", "picks": picks, "drop": r == IDYES}),
            )
            .is_some()
        {
            self.show_page(2);
        }
    }

    fn pick_folder(&self, title: &str) -> Option<String> {
        unsafe {
            let d: IFileOpenDialog =
                CoCreateInstance(&FileOpenDialog, None, CLSCTX_INPROC_SERVER).ok()?;
            let _ = d.SetOptions(FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST);
            let _ = d.SetTitle(PCWSTR(wide(title).as_ptr()));
            d.Show(self.hwnd).ok()?;
            let it = d.GetResult().ok()?;
            let p = it.GetDisplayName(SIGDN_FILESYSPATH).ok()?;
            let s = p.to_string().ok();
            CoTaskMemFree(Some(p.0 as *const c_void));
            s
        }
    }

    fn command(&mut self, id: usize, code: u32) {
        match id {
            ID_LOC if code == CBN_SELCHANGE => {
                self.loc = unsafe { SendMessageW(self.c[&ID_LOC], CB_GETCURSEL, WPARAM(0), LPARAM(0)).0.max(0) as usize };
                self.tree.sel.clear();
                self.load_tree();
                self.refresh_tree();
            }
            ID_WAY_S | ID_WAY_D if code == BN_CLICKED => {
                self.tree.shrink = id == ID_WAY_S;
                self.refresh_tree();
            }
            ID_ADD | M_ADD => {
                if let Some(p) = self.pick_folder("압축할 폴더를 고르세요") {
                    if let Some(v) = self.call("addloc", json!({"path": p})) {
                        let p = v.get("path").and_then(|x| x.as_str()).unwrap_or("").to_string();
                        self.locs.push(Loc { path: p.clone(), name: base(&p), rel: base(&p), ..Default::default() });
                        self.loc = self.locs.len() - 1;
                        self.fill_locs();
                        self.load_tree();
                        self.show_page(0);
                    }
                }
            }
            ID_DROP => {
                if let Some(l) = self.locs.get(self.loc).filter(|l| !l.rel.is_empty()).cloned() {
                    if ask(self.hwnd, "목록에서 빼기", &format!("{}\n\n목록에서만 뺍니다. 폴더와 파일은 그대로 있습니다.", l.path)) && self.call("droploc", json!({"path": l.path})).is_some() {
                        self.locs.remove(self.loc);
                        self.loc = 0;
                        self.fill_locs();
                        self.load_tree();
                        self.refresh_tree();
                    }
                }
            }
            M_ROOT => {
                if let Some(p) = self.pick_folder("기본 작업 폴더를 고르세요") {
                    if self.call("root", json!({"path": p})).is_some() {
                        self.loc = 0;
                        self.tree.sel.clear();
                    }
                }
            }
            M_SCAN => {
                self.call("scan", json!({}));
            }
            ID_START => self.start(),
            _ if (ID_CHIP..ID_CHIP + 3).contains(&id) && code == BN_CLICKED => {
                let f = ["PNG", "TIFF", "TGA"][id - ID_CHIP];
                let all: Vec<String> = self.groups.iter().filter(|g| g.can() && g.fmt.contains(f)).map(|g| g.key.clone()).collect();
                let on = self.groups.iter().filter(|g| g.can() && g.fmt.contains(f)).all(|g| self.group_on(g));
                self.set_groups(&all, !on);
            }
            M_CODEC => self.codec_settings(),
            ID_FMTSET => unsafe {
                let m = CreatePopupMenu().unwrap();
                let f = |k: &str| if self.fmts.contains(k) { MF_CHECKED } else { MF_UNCHECKED };
                let _ = AppendMenuW(m, MF_STRING | f("seq"), M_FSEQ, w!("PNG 시퀀스 미리 체크"));
                let _ = AppendMenuW(m, MF_STRING | f("one"), M_FONE, w!("단일 PNG 미리 체크"));
                let _ = AppendMenuW(m, MF_SEPARATOR, 0, None);
                let _ = AppendMenuW(m, MF_STRING | MF_GRAYED, 0, w!("TIFF, TGA는 목록에서 직접 고릅니다 (확장 코덱)"));
                let mut r = RECT::default();
                let _ = GetWindowRect(self.c[&ID_FMTSET], &mut r);
                let x = TrackPopupMenu(m, TPM_RETURNCMD | TPM_NONOTIFY, r.left, r.bottom, 0, self.hwnd, None);
                let _ = DestroyMenu(m);
                let k = match x.0 as usize {
                    M_FSEQ => "seq",
                    M_FONE => "one",
                    _ => return,
                };
                if !self.fmts.remove(k) {
                    self.fmts.insert(k.to_string());
                }
                let v: Vec<&String> = self.fmts.iter().collect();
                if self.call("fmts", json!({"fmts": v})).is_some() {
                    self.load_groups(true);
                    self.refresh_tree();
                }
            },
            ID_BACK => self.restore_in_place(false),
            ID_PART => self.restore_in_place(true),
            ID_DEL => {
                if let Some(a) = self.sel_arch().map(|a| a.id.clone()) {
                    self.approve_delete(a);
                }
            }
            ID_CONT => {
                if let Some(a) = self.sel_arch().map(|a| a.id.clone()) {
                    if self.call("continue", json!({"id": a})).is_some() {
                        self.show_page(2);
                    }
                }
            }
            ID_OPEN => {
                if let Some(a) = self.sel_arch().map(|a| a.id.clone()) {
                    self.call("open", json!({"id": a, "mode": ""}));
                }
            }
            ID_EXT | M_WEB => {
                self.call("web", json!({}));
            }
            ID_PAUSE | ID_STOP | ID_CLEAR => {
                if let Some(j) = self.cur_job().cloned() {
                    let action = match id {
                        ID_PAUSE if j.paused => "resume",
                        ID_PAUSE => "pause",
                        ID_STOP => "cancel",
                        _ => "clear",
                    };
                    if id == ID_STOP && !ask(self.hwnd, "작업 중지", "작업을 중지할까요? 다 끝난 부분은 남고, 나중에 이어할 수 있습니다.") {
                        return;
                    }
                    self.call("job", json!({"id": j.id, "action": action}));
                    if id == ID_CLEAR {
                        self.job.clear();
                    }
                }
            }
            ID_JDEL => {
                let arch = self.ask_later.take().or_else(|| self.cur_job().map(|j| j.arch.clone()));
                if let Some(a) = arch {
                    self.approve_delete(a);
                }
            }
            ID_DISK => {
                if let Some(j) = self.cur_job().cloned() {
                    let ms: Vec<Mount> = self.st.mounts.iter().filter(|m| m.bad.is_empty() && !m.pc).cloned().collect();
                    if ms.is_empty() {
                        msg(self.hwnd, "SID Backup", "쓸 수 있는 외장 디스크가 없습니다. 디스크를 꽂아 주세요.");
                    } else if let Some(d) = self.pick_mount(&ms) {
                        self.disk_for = j.id.clone();
                        self.call("job", json!({"id": j.id, "action": "disk", "drive": d}));
                    }
                }
            }
            ID_REPORT => {
                if let Some(j) = self.cur_job() {
                    let n = j.report.len();
                    let t: Vec<String> = j.report.iter().take(40).cloned().collect();
                    msg(self.hwnd, "확인할 파일", &format!("{}{}", t.join("\n"), if n > 40 { format!("\n... 외 {}개 (로그 폴더에 모두 있습니다)", n - 40) } else { String::new() }));
                }
            }
            M_LOGS => {
                self.call("openlogs", json!({}));
            }
            M_REPORT => {
                if let Some(v) = self.call("report", json!({})) {
                    msg(self.hwnd, "오류 보고 파일", &format!("바탕 화면에 저장했습니다.\n{}\n\n이 파일을 보내 주시면 원인을 찾을 수 있습니다.", v.get("path").and_then(|x| x.as_str()).unwrap_or("")));
                }
            }
            M_CLOSE => unsafe {
                let _ = DestroyWindow(self.hwnd);
            },
            M_QUIT => {
                if self.st.jobs.iter().any(|j| j.live()) && !ask(self.hwnd, "SID Backup 끝내기", "진행 중인 작업이 있습니다. 끝내면 작업이 멈춥니다. 끝낼까요?") {
                    return;
                }
                let _ = self.api.call("quit", &json!({}));
                unsafe {
                    let _ = DestroyWindow(self.hwnd);
                }
            }
            M_BOOT => {
                let on = !self.st.cfg.boot;
                if self.call("prefs", json!({"prefs": {"boot": on}})).is_some() {
                    self.st.cfg.boot = on;
                }
            }
            M_UPD => {
                self.call("update", json!({"action": "check"}));
                self.status_text(2, "새 버전을 확인하는 중...");
                unsafe {
                    SetTimer(self.hwnd, 1, 4000, None);
                }
            }
            M_ABOUT => msg(self.hwnd, "SID Backup", &format!("SID Backup {}\n고른 폴더를 원본 그대로 압축하고 백업합니다.\n\n로그: 파일 메뉴 > 로그 폴더 열기", self.st.version)),
            _ if (M_TAB0..M_TAB0 + 3).contains(&id) => self.show_page(id - M_TAB0),
            _ => {}
        }
    }

    fn update_result(&self) {
        let u = &self.st.upd;
        let t = match u.state.as_str() {
            "new" => {
                if ask(
                    self.hwnd,
                    "업데이트",
                    "새 버전이 있습니다. 지금 설치할까요?\n진행 중인 작업은 설치 뒤 이어집니다.",
                ) {
                    let _ = self.api.call("update", &json!({"action": "install"}));
                    "새 버전을 받는 중..."
                } else {
                    ""
                }
            }
            "latest" => {
                msg(self.hwnd, "업데이트", "최신 버전입니다.");
                ""
            }
            "checking" => "확인하는 중...",
            _ => {
                if !u.err.is_empty() {
                    msg(self.hwnd, "업데이트", &u.err);
                }
                ""
            }
        };
        self.status_text(2, t);
    }
}

extern "system" fn td_lock(
    h: HWND,
    n: TASKDIALOG_NOTIFICATIONS,
    wp: WPARAM,
    _lp: LPARAM,
    _d: isize,
) -> HRESULT {
    unsafe {
        if n == TDN_CREATED {
            SendMessageW(h, TDM_ENABLE_BUTTON.0 as u32, WPARAM(100), LPARAM(0));
        } else if n == TDN_VERIFICATION_CLICKED {
            SendMessageW(
                h,
                TDM_ENABLE_BUTTON.0 as u32,
                WPARAM(100),
                LPARAM(wp.0 as isize),
            );
        }
    }
    S_OK
}

fn ui_of(h: HWND) -> Option<&'static mut Ui> {
    unsafe {
        let p = GetWindowLongPtrW(h, GWLP_USERDATA) as *mut Ui;
        p.as_mut()
    }
}

extern "system" fn wndproc(hwnd: HWND, msg_: u32, wp: WPARAM, lp: LPARAM) -> LRESULT {
    unsafe {
        let Some(u) = ui_of(hwnd) else {
            return DefWindowProcW(hwnd, msg_, wp, lp);
        };
        match msg_ {
            WM_SIZE => {
                u.layout();
                LRESULT(0)
            }
            WM_GETMINMAXINFO => {
                let mi = &mut *(lp.0 as *mut MINMAXINFO);
                mi.ptMinTrackSize = POINT {
                    x: u.s(760),
                    y: u.s(520),
                };
                LRESULT(0)
            }
            WM_PAINT => {
                // 맨 위 라임색 줄 (SID 색)
                let mut ps = PAINTSTRUCT::default();
                let dc = BeginPaint(hwnd, &mut ps);
                let mut rc = RECT::default();
                let _ = GetClientRect(hwnd, &mut rc);
                rc.bottom = u.s(3);
                let br = CreateSolidBrush(LIME);
                FillRect(dc, &rc, br);
                let _ = DeleteObject(br);
                let _ = EndPaint(hwnd, &ps);
                LRESULT(0)
            }
            WM_CTLCOLORSTATIC | WM_CTLCOLORBTN => {
                // 글자·체크 상자 바탕을 창과 같은 흰색으로
                let dc = HDC(wp.0 as *mut c_void);
                SetBkColor(dc, COLORREF(0xFFFFFF));
                LRESULT(GetStockObject(WHITE_BRUSH).0 as isize)
            }
            WM_STATE => {
                let b = Box::from_raw(lp.0 as *mut Update);
                u.on_state(*b);
                LRESULT(0)
            }
            WM_PLAN => {
                let b = Box::from_raw(lp.0 as *mut (u64, Option<Plan>));
                if b.0 == u.plan_gen {
                    u.plan = b.1;
                    u.plan_busy = false;
                    u.redraw(ID_G0);
                }
                LRESULT(0)
            }
            WM_DEAD => {
                msg(
                    hwnd,
                    "SID Backup",
                    "SID Backup 엔진이 꺼졌습니다. 트레이에서 SID Backup을 다시 켜 주세요.",
                );
                let _ = DestroyWindow(hwnd);
                LRESULT(0)
            }
            WM_ACTIVATE => {
                if (wp.0 & 0xFFFF) != 0 && u.ask_later.is_some() {
                    let _ = PostMessageW(hwnd, WM_COMMAND, WPARAM(ID_JDEL), LPARAM(0));
                }
                LRESULT(0)
            }
            WM_TIMER => {
                let _ = KillTimer(hwnd, wp.0);
                u.update_result();
                LRESULT(0)
            }
            WM_INITMENUPOPUP => {
                let _ = CheckMenuItem(
                    HMENU(wp.0 as *mut c_void),
                    M_BOOT as u32,
                    if u.st.cfg.boot {
                        MF_CHECKED.0
                    } else {
                        MF_UNCHECKED.0
                    },
                );
                LRESULT(0)
            }
            WM_COMMAND => {
                u.command(wp.0 & 0xFFFF, ((wp.0 >> 16) & 0xFFFF) as u32);
                LRESULT(0)
            }
            WM_NOTIFY => {
                let nh = &*(lp.0 as *const NMHDR);
                let id = nh.idFrom;
                match nh.code {
                    TCN_SELCHANGE if id == ID_TAB => {
                        let p = SendMessageW(u.tab, TCM_GETCURSEL, WPARAM(0), LPARAM(0)).0 as usize;
                        u.show_page(p.min(2));
                    }
                    NM_CUSTOMDRAW if id == ID_GRP || id == ID_SCN || id == ID_ARCH => {
                        return u.list_draw(&mut *(lp.0 as *mut NMLVCUSTOMDRAW));
                    }
                    NM_CUSTOMDRAW if id == ID_TREE => {
                        return u.tree_draw(&mut *(lp.0 as *mut NMLVCUSTOMDRAW))
                    }
                    LVN_GETDISPINFOW => u.dispinfo(id, &mut *(lp.0 as *mut NMLVDISPINFOW)),
                    NM_CLICK if id == ID_TREE => {
                        u.tree_click(&*(lp.0 as *const NMITEMACTIVATE), false)
                    }
                    NM_DBLCLK if id == ID_TREE => {
                        u.tree_click(&*(lp.0 as *const NMITEMACTIVATE), true)
                    }
                    NM_CLICK if id == ID_GRP => {
                        let ia = &*(lp.0 as *const NMITEMACTIVATE);
                        let mut ht = LVHITTESTINFO {
                            pt: ia.ptAction,
                            ..Default::default()
                        };
                        SendMessageW(
                            u.c[&ID_GRP],
                            LVM_SUBITEMHITTEST,
                            WPARAM(0),
                            LPARAM(&mut ht as *mut _ as isize),
                        );
                        u.group_click(ia.iItem, ht.flags.0 & LVHT_ONITEMSTATEICON.0 != 0);
                    }
                    LVN_KEYDOWN if id == ID_GRP => {
                        let k = &*(lp.0 as *const NMLVKEYDOWN);
                        if k.wVKey == VK_SPACE.0 {
                            if let Some(i) = u.sel_idx(ID_GRP) {
                                u.group_click(i as i32, true);
                            }
                        }
                    }
                    NM_DBLCLK if id == ID_ARCH => {
                        let _ = PostMessageW(hwnd, WM_COMMAND, WPARAM(ID_OPEN), LPARAM(0));
                    }
                    LVN_KEYDOWN if id == ID_TREE => {
                        let k = &*(lp.0 as *const NMLVKEYDOWN);
                        u.tree_key(k.wVKey);
                    }
                    LVN_ITEMCHANGED if id == ID_ARCH || id == ID_VSCN => u.refresh_arch(),
                    LVN_ITEMCHANGED if id == ID_JOBS => {
                        let lv = &*(lp.0 as *const NMLISTVIEW);
                        if lv.uNewState & LVIS_SELECTED.0 != 0 && lv.iItem >= 0 {
                            if let Some(&k) = u.jobs.get(lv.iItem as usize) {
                                if u.st.jobs[k].id != u.job {
                                    u.job = u.st.jobs[k].id.clone();
                                    u.refresh_job();
                                }
                            }
                        }
                    }
                    _ => {}
                }
                LRESULT(0)
            }
            WM_DPICHANGED => {
                u.dpi = (wp.0 & 0xFFFF) as u32;
                u.fonts();
                for &h in u.c.values() {
                    SendMessageW(h, WM_SETFONT, WPARAM(u.font.0 as usize), LPARAM(1));
                }
                let r = &*(lp.0 as *const RECT);
                let _ = SetWindowPos(
                    hwnd,
                    None,
                    r.left,
                    r.top,
                    r.right - r.left,
                    r.bottom - r.top,
                    SWP_NOZORDER | SWP_NOACTIVATE,
                );
                LRESULT(0)
            }
            WM_DESTROY => {
                PostQuitMessage(0);
                LRESULT(0)
            }
            _ => DefWindowProcW(hwnd, msg_, wp, lp),
        }
    }
}
