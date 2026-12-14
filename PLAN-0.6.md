# 0.6.0 작업 계획 (브랜치 native-ui)

확정 시안: 디자인 캔버스 "SID Backup 새 시안" > 기본 화면 시안 페이지 (NMain, NCodec, NDown, NSettings).
선택한 탭 위 색 줄은 넣지 않는다.

## 이미 된 것 (f71b4da)
- Rust 기본 화면 win/ (SIDBackupUI.exe), 엔진 안에 담아 켤 때 꺼냄 (uiexe.go)
- 로그: logs.go (날짜별, 60일), 오류 보고 zip, 화면 → api log
- 작은 ffmpeg 빌드 스크립트 tools/ffmpeg-min.sh, CI ffmpeg 작업 (아직 실제로 돌려 보지 않음)

## 할 것
1. 엔진: 압축 대상 직접 선택
   - api groups {root, rel} → 폴더 안 파일 묶음 [{key, dir, name(0000~0119.png), fmt, n, bytes, codec: base|ext|lossy|work|none}]
   - 묶음 키: 시퀀스는 seqKey, 단일 파일은 rel
   - Options.Pick []string: 있으면 그 묶음만 줄인다 (단일 PNG 도 1장짜리 묶음으로 줄임)
   - 설정 prefs.fmts: 미리 체크할 형식 (기본 png 시퀀스, 단일 png)
2. 엔진: 코덱
   - 기본: 설치 폴더 ffmpeg.exe (작은 것)
   - 확장: %APPDATA%\SIDBackup\codec\ffmpeg.exe (BtbN gpl 전체판 zip 받아 sha256 확인 후 꺼냄)
   - prefs.codecAsk: ask|auto|never, api codecs/codecget/codecdel, 상태에 내려받기 진행률
   - 확장 형식: TIFF, TGA, DPX (ffmpeg 로 raw 디코드 → 같은 압축 → 복원 때 같은 형식으로 다시 씀, 픽셀 확인)
   - EXR 는 다층(렌더 패스)이 사라질 수 있어 이번에는 "아직 지원 안 함"
3. 화면 (win/src/ui.rs)
   - 압축할 폴더 탭: 왼쪽 폴더 나무, 오른쪽 파일 묶음 목록(체크), 형식 칩, 아래 합계와 "원본 지울지 묻기"
   - 확장 코덱 필요: TaskDialog 명령 링크 2개 + "다음부터 자동으로 받기"
   - 받는 중: TaskDialog 진행 막대
   - 설정 창: 일반 / 압축 대상과 코덱 / 외장 디스크 / 업데이트 / 로그
4. 시험, CI(브랜치) 화면 캡처 확인, main 에 합치고 RELEASE.md 로 배포
