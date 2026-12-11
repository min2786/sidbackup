#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

//! SID Backup 화면 — 윈도우 기본 컨트롤로 그린다. 일은 엔진(SID Backup.exe)이 한다.

mod model;
mod net;
#[cfg(windows)]
mod ui;

#[cfg(windows)]
fn main() {
    ui::run();
}

#[cfg(not(windows))]
fn main() {
    eprintln!("SID Backup 화면은 윈도우 프로그램입니다.");
}
