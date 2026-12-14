//! 엔진이 보내는 상태와, 화면에 그릴 폴더 나무. 윈도우가 아니어도 시험할 수 있다.

use serde::Deserialize;
use std::collections::{HashMap, HashSet};

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Scene {
    pub name: String,
    pub files: i64,
    pub raw: i64,
    pub size: i64,
    pub state: String,
    pub how: String,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Job {
    pub id: String,
    #[serde(rename = "type")]
    pub typ: String,
    pub arch: String,
    pub title: String,
    pub state: String,
    pub msg: String,
    pub done: i64,
    pub total: i64,
    pub paused: bool,
    pub auto: bool,
    pub pick: bool,
    pub report: Vec<String>,
    pub disks: Option<Vec<String>>,
    pub cur: String,
    pub end: String,
    pub root: String,
    pub scenes: Option<Vec<Scene>>,
    pub frame: i64,
    pub frames: i64,
    pub check: bool,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Arch {
    pub id: String,
    pub title: String,
    pub mode: String,
    pub created: String,
    pub root: String,
    pub rel: String,
    pub files: i64,
    pub raw: i64,
    pub size: i64,
    pub done: bool,
    pub deleted: i64,
    pub disks: Vec<String>,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Mount {
    pub path: String,
    pub name: String,
    pub free: u64,
    pub total: u64,
    pub label: String,
    pub bad: String,
    pub pc: bool,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Upd {
    pub state: String,
    pub err: String,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Cfg {
    pub boot: bool,
    pub fmts: Option<HashMap<String, bool>>,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct State {
    pub root: String,
    pub free: u64,
    pub mounts: Vec<Mount>,
    pub jobs: Vec<Job>,
    pub archives: Vec<Arch>,
    pub scanning: bool,
    #[serde(rename = "scanErr")]
    pub scan_err: String,
    #[serde(rename = "scanN")]
    pub scan_n: i64,
    pub ffmpeg: bool,
    pub version: String,
    pub upd: Upd,
    pub codec: CodecSt,
    pub cfg: Cfg,
    pub ratio: Ratio,
}

/// 압축한 뒤 / 원래 (엔진이 지난 결과로 잡은 값)
#[derive(Deserialize, Clone, Debug)]
#[serde(default)]
pub struct Ratio {
    pub img: f64,
    pub gen: f64,
}
impl Default for Ratio {
    fn default() -> Self {
        Ratio { img: 0.45, gen: 0.86 }
    }
}

/// 고른 것을 압축하면 (엔진 plan)
#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default, rename_all = "camelCase")]
pub struct Plan {
    pub img_raw: i64,
    pub img_est: i64,
    pub gen_raw: i64,
    pub gen_est: i64,
    pub gen_lo: i64,
    pub gen_hi: i64,
    pub keep: i64,
    pub free: i64,
}
impl Plan {
    pub fn raw(&self) -> i64 {
        self.img_raw + self.gen_raw + self.keep
    }
    pub fn after(&self) -> i64 {
        self.img_est + self.gen_est + self.keep
    }
    pub fn saved(&self) -> i64 {
        self.raw() - self.after()
    }
    /// 되찾을 공간 범위 (적게, 많이)
    pub fn range(&self) -> (i64, i64) {
        let s = self.img_raw - self.img_est;
        (s + self.gen_raw - self.gen_hi, s + self.gen_raw - self.gen_lo)
    }
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Dir {
    pub r: String,
    pub s: i64,
    pub n: i64,
    pub f: i64,
    pub d: i64,
    pub b: i64,
    pub x: i64,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Loc {
    pub path: String,
    pub root: String,
    pub rel: String,
    pub name: String,
    pub bytes: i64,
    pub ok: bool,
    pub files: i64,
    pub pin: bool,
    pub dirs: Vec<Dir>,
}

impl Job {
    pub fn live(&self) -> bool {
        matches!(self.state.as_str(), "queued" | "running" | "waiting")
    }
    /// 진행률 0..=100
    pub fn pct(&self) -> f64 {
        if self.state == "done" {
            return 100.0;
        }
        if let Some(sc) = &self.scenes {
            if self.total > 0 {
                let f = if self.frames > 0 {
                    (self.frame as f64 / self.frames as f64).min(1.0)
                } else {
                    0.0
                };
                let got: f64 = sc
                    .iter()
                    .map(|x| {
                        x.raw as f64
                            * match x.state.as_str() {
                                "done" | "skip" => 1.0,
                                "run" if self.check => 0.5 + f / 2.0,
                                "run" => f / 2.0,
                                _ => 0.0,
                            }
                    })
                    .sum();
                return (got / self.total as f64 * 100.0).min(99.0);
            }
        }
        if self.total > 0 {
            (self.done as f64 / self.total as f64 * 100.0).min(100.0)
        } else {
            0.0
        }
    }
    pub fn verb(&self, in_place: bool) -> &'static str {
        match self.typ.as_str() {
            "shrink" => "용량 줄이기",
            "backup" => "외장 백업",
            "restore" if in_place => "되돌리기",
            "restore" => "복원",
            "copy" => "사본 만들기",
            _ => "작업",
        }
    }
    pub fn state_text(&self) -> String {
        match self.state.as_str() {
            "queued" => "차례 기다림".into(),
            "running" if self.paused => "일시정지".into(),
            "running" if self.auto => "렌더 중이라 잠시 멈춤".into(),
            "running" => "진행 중".into(),
            "waiting" => "기다리는 중".into(),
            "done" if !self.report.is_empty() => {
                format!("끝남, 확인할 파일 {}개", self.report.len())
            }
            "done" => "끝남".into(),
            "canceled" => "중지함".into(),
            _ => "오류".into(),
        }
    }
}

impl Arch {
    /// 지금 이 PC 에서 차지하는 크기
    pub fn on_pc(&self) -> i64 {
        let left = if self.files > 0 { self.raw * (self.files - self.deleted).max(0) / self.files } else { self.raw };
        if self.in_place() {
            self.size + left
        } else {
            left
        }
    }
    /// 이 PC 에서 되찾은 공간 (원본을 지워야 생긴다)
    pub fn freed(&self) -> i64 {
        (self.raw - self.on_pc()).max(0)
    }
    pub fn in_place(&self) -> bool {
        self.mode == "in"
    }
    pub fn name(&self) -> String {
        base(&self.title)
    }
    pub fn state_text(&self, busy: bool) -> String {
        if busy {
            "진행 중".into()
        } else if !self.done {
            if self.in_place() {
                "줄이다 멈춤"
            } else {
                "백업하다 멈춤"
            }
            .into()
        } else if self.deleted == 0 {
            "원본이 PC에 있음 (지우면 공간을 되찾음)".into()
        } else if self.deleted < self.files {
            format!("원본 {}개가 PC에 있음", nf(self.files - self.deleted))
        } else if self.in_place() {
            "압축한 상태".into()
        } else {
            "외장에만 있음".into()
        }
    }
}

pub fn base(s: &str) -> String {
    s.rsplit(['/', '\\']).next().unwrap_or(s).to_string()
}

pub fn sz(n: i64) -> String {
    let n = n.max(0) as f64;
    let u = ["B", "KB", "MB", "GB", "TB"];
    let mut v = n;
    let mut i = 0;
    while v >= 1000.0 && i < u.len() - 1 {
        v /= 1024.0;
        i += 1;
    }
    if i == 0 {
        format!("{}B", n as i64)
    } else if v < 10.0 {
        format!("{:.1}{}", v, u[i])
    } else {
        format!("{:.0}{}", v, u[i])
    }
}

pub fn nf(n: i64) -> String {
    let s = n.abs().to_string();
    let mut out = String::new();
    for (i, c) in s.chars().enumerate() {
        if i > 0 && (s.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    if n < 0 {
        format!("-{out}")
    } else {
        out
    }
}

pub fn mins(m: Option<f64>) -> String {
    match m {
        None => "재는 중".into(),
        Some(m) if m < 1.0 => "1분 안".into(),
        Some(m) if m < 60.0 => format!("약 {}분", m.round() as i64),
        Some(m) => format!(
            "약 {}시간 {}분",
            (m / 60.0).floor() as i64,
            (m % 60.0).round() as i64
        ),
    }
}

// ───────── 폴더 나무 ─────────

pub struct Node {
    pub key: String,
    pub rel: String,
    pub name: String,
    pub s: i64,
    pub f: i64,
    pub n: i64,
    pub d: i64,
    pub x: i64,
    pub parent: Option<usize>,
    pub kids: Vec<usize>,
}

/// 줄이기: 줄일 PNG 가 있는 폴더만, 백업: 백업할 파일이 있는 폴더만 고를 수 있다.
#[derive(Default)]
pub struct Tree {
    pub nodes: Vec<Node>,
    pub top: Vec<usize>,
    pub root: String,
    pub sel: HashSet<String>,
    pub open: HashSet<String>,
    pub shrink: bool,
}

impl Tree {
    pub fn load(&mut self, loc: &Loc) {
        self.nodes.clear();
        self.top.clear();
        self.root = loc.root.clone();
        let mut dirs: Vec<&Dir> = loc.dirs.iter().collect();
        dirs.sort_by(|a, b| a.r.cmp(&b.r));
        let mut at: HashMap<String, usize> = HashMap::new();
        for d in dirs {
            let parent = d.r.rfind('/').and_then(|i| at.get(&d.r[..i]).copied());
            let i = self.nodes.len();
            self.nodes.push(Node {
                key: format!("{}|{}", loc.root, d.r),
                rel: d.r.clone(),
                name: base(&d.r),
                s: d.b,
                f: d.f,
                x: d.x,
                n: d.n,
                d: d.d,
                parent,
                kids: vec![],
            });
            match parent {
                Some(p) => self.nodes[p].kids.push(i),
                None => self.top.push(i),
            }
            at.insert(d.r.clone(), i);
        }
        let key = |t: &Tree, i: usize| t.nodes[i].name.to_lowercase();
        let mut top = std::mem::take(&mut self.top);
        top.sort_by_key(|&i| key(self, i));
        self.top = top;
        for i in 0..self.nodes.len() {
            let mut k = std::mem::take(&mut self.nodes[i].kids);
            k.sort_by_key(|&j| key(self, j));
            self.nodes[i].kids = k;
        }
        let keys: HashSet<String> = self.nodes.iter().map(|n| n.key.clone()).collect();
        self.sel.retain(|k| keys.contains(k));
        // 처음에는 맨 위가 하나뿐이면 펼쳐 둔다
        if self.top.len() == 1 {
            self.open.insert(self.nodes[self.top[0]].key.clone());
        }
    }
    pub fn vis(&self, i: usize) -> bool {
        let n = &self.nodes[i];
        if self.shrink {
            n.s > 0
        } else {
            n.f > 0
        }
    }
    fn vkids(&self, i: usize) -> Vec<usize> {
        self.nodes[i]
            .kids
            .iter()
            .copied()
            .filter(|&k| self.vis(k))
            .collect()
    }
    pub fn cov(&self, i: usize) -> bool {
        self.sel.contains(&self.nodes[i].key) || self.nodes[i].parent.is_some_and(|p| self.cov(p))
    }
    pub fn whole(&self, i: usize) -> bool {
        let k = self.vkids(i);
        self.cov(i) || (!k.is_empty() && k.iter().all(|&x| self.whole(x)))
    }
    pub fn part(&self, i: usize) -> bool {
        self.sel.contains(&self.nodes[i].key) || self.vkids(i).iter().any(|&x| self.part(x))
    }
    fn off(&mut self, i: usize) {
        self.sel.remove(&self.nodes[i].key);
        for k in self.nodes[i].kids.clone() {
            self.off(k);
        }
    }
    /// 체크 상자: 여러 개 고르기
    pub fn tick(&mut self, i: usize) {
        if !self.whole(i) {
            self.off(i);
            self.sel.insert(self.nodes[i].key.clone());
            return;
        }
        self.off(i);
        let (mut c, mut p) = (i, self.nodes[i].parent);
        while let Some(pi) = p {
            if !self.cov(pi) {
                break;
            }
            let own = self.sel.remove(&self.nodes[pi].key);
            for x in self.vkids(pi) {
                if x != c {
                    self.sel.insert(self.nodes[x].key.clone());
                }
            }
            if own {
                break;
            }
            c = pi;
            p = self.nodes[pi].parent;
        }
    }
    /// 이름 누르기: 하나만 고르기
    pub fn only(&mut self, i: usize) {
        self.sel.clear();
        self.sel.insert(self.nodes[i].key.clone());
    }
    pub fn picked(&self) -> Vec<usize> {
        (0..self.nodes.len())
            .filter(|&i| self.sel.contains(&self.nodes[i].key) && self.vis(i))
            .collect()
    }
    /// 펼친 대로 늘어놓은 줄: (노드, 깊이)
    pub fn rows(&self) -> Vec<(usize, usize)> {
        let mut out = vec![];
        fn walk(t: &Tree, i: usize, d: usize, out: &mut Vec<(usize, usize)>) {
            out.push((i, d));
            if t.open.contains(&t.nodes[i].key) {
                for &k in &t.nodes[i].kids {
                    walk(t, k, d + 1, out);
                }
            }
        }
        for &i in &self.top {
            walk(self, i, 0, &mut out);
        }
        out
    }
    pub fn toggle(&mut self, i: usize) {
        let k = self.nodes[i].key.clone();
        if !self.open.remove(&k) {
            self.open.insert(k);
        }
    }
}

/// 남은 시간 재기: 실제로 돌아간 시간만 센다
#[derive(Default)]
pub struct Eta {
    p0: f64,
    act: f64,
    last: Option<std::time::Instant>,
    pub left: Option<f64>,
}

impl Eta {
    pub fn tick(&mut self, p: f64, running: bool) {
        let now = std::time::Instant::now();
        if !running {
            self.last = None;
            return;
        }
        if self.last.is_none() && self.act == 0.0 {
            self.p0 = p;
        }
        if let Some(l) = self.last {
            let dt = now.duration_since(l).as_secs_f64();
            if dt < 6.0 {
                self.act += dt;
            }
        }
        self.last = Some(now);
        self.left = if p - self.p0 > 0.5 && self.act > 6.0 {
            Some((100.0 - p) * self.act / (p - self.p0) / 60.0)
        } else {
            None
        };
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    fn loc() -> Loc {
        let d = |r: &str, s| Dir {
            r: r.into(),
            s,
            n: 1,
            f: s + 1,
            d: 0,
            b: s,
            x: 0,
        };
        Loc {
            root: "C:/w".into(),
            dirs: vec![d("a", 0), d("a/x", 5), d("a/y", 7), d("b", 3)],
            ..Default::default()
        }
    }
    #[test]
    fn tree() {
        let mut t = Tree {
            shrink: true,
            ..Default::default()
        };
        t.load(&loc());
        assert_eq!(t.top.len(), 2);
        let a = t.top[0];
        assert!(!t.vis(a));
        let (x, y) = (t.nodes[a].kids[0], t.nodes[a].kids[1]);
        t.tick(x);
        assert!(t.part(a) && !t.whole(a));
        t.tick(y);
        assert!(t.whole(a));
        t.tick(x); // 하나 풀기
        assert!(!t.whole(a) && t.whole(y));
        t.only(t.top[1]);
        assert_eq!(t.picked().len(), 1);
        t.open.insert(t.nodes[a].key.clone());
        assert_eq!(t.rows().len(), 4);
    }
    #[test]
    fn fmt() {
        assert_eq!(sz(1536), "1.5KB");
        assert_eq!(nf(1234567), "1,234,567");
        assert_eq!(base("work/momos/a"), "a");
    }
    #[test]
    fn job() {
        let j: Job = serde_json::from_str(r#"{"id":"1","type":"shrink","state":"running","total":100,"scenes":[{"name":"a","raw":50,"state":"done"},{"name":"b","raw":50,"state":"run"}],"frame":5,"frames":10}"#).unwrap();
        assert!((j.pct() - 62.5).abs() < 0.01);
    }
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Group {
    pub key: String,
    pub dir: String,
    pub name: String,
    pub fmt: String,
    pub n: i64,
    pub bytes: i64,
    pub codec: String,
    pub on: bool,
    pub done: bool,
    #[serde(skip)]
    pub ext_ok: bool, // 확장 코덱을 쓸 수 있음 (받지 않기로 하지 않음)
    #[serde(skip)]
    pub ext_have: bool,
}

#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct CodecSt {
    pub ext: bool,
    pub busy: bool,
    pub got: i64,
    pub total: i64,
    pub err: String,
    pub ask: String,
}

impl Group {
    /// 고를 수 있는 묶음: 기본 코덱으로 줄일 수 있고 아직 줄이지 않은 것
    pub fn can(&self) -> bool {
        self.codec != "keep" && self.codec != "pinned" && !self.done
    }
    /// 대략 예상 크기 (이미지만, 일반 압축은 끝나야 안다)
    pub fn guess(&self) -> Option<i64> {
        match self.codec.as_str() {
            "base" => Some(self.bytes * 45 / 100),
            "ext" if self.ext_have => Some(self.bytes / 2),
            _ => None,
        }
    }
    pub fn is_ext(&self) -> bool {
        self.codec == "ext"
    }
    pub fn how(&self) -> &'static str {
        match self.codec.as_str() {
            _ if self.done => "이미 압축함",
            "base" => "이미지 압축",
            "ext" if self.ext_have => "이미지 압축 (확장 코덱)",
            "ext" if self.ext_ok => "확장 코덱으로 이미지 압축",
            "ext" => "일반 압축",
            "gen" => "일반 압축",
            "pinned" => "건드리지 않음으로 설정됨",
            _ => "줄지 않아 그대로 둠",
        }
    }
}

/// 압축한 폴더의 씬 하나 (엔진 scenes)
#[derive(Deserialize, Default, Clone, Debug)]
#[serde(default)]
pub struct Piece {
    pub key: String,
    pub name: String,
    pub files: i64,
    pub raw: i64,
    pub size: i64,
    pub out: i64,
    pub lost: bool,
    pub thumb: String,
}

impl Piece {
    pub fn back_ok(&self) -> bool {
        self.out > 0 && !self.lost
    }
    pub fn where_text(&self) -> String {
        if self.lost {
            "압축 파일을 찾을 수 없음".into()
        } else if self.out == 0 {
            "원본도 PC에 있음".into()
        } else if self.out < self.files {
            format!("원본 {}개 지움", nf(self.out))
        } else {
            "압축만 있음".into()
        }
    }
}
