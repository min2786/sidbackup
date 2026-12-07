package main

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// 여러 프로젝트를 한 번에 백업하면 모두 작업으로 들어가야 한다.
func TestBackupMany(t *testing.T) {
	a, root, drv := setup(t)
	fill(t, root)
	for _, f := range []string{"나/프로젝트/a.txt", "다/프로젝트/b.txt"} {
		put(t, root+"/"+f, []byte("x"), 1)
	}
	a.token = "t"
	o := `"Opt":{"scope":"w","seq":"m","alp":"m","dep":"m","one":"x","form":"z","unit":"s","place":"d","split":"a","splitGB":25,"eff":"f","end":"a"}`
	r := httptest.NewRequest("POST", "/api/backup", strings.NewReader(`{"drive":`+strconv.Quote(drv[0])+`,"items":[{"Rel":"거래처 A/001_제품_260101",`+o+`},{"Rel":"나/프로젝트",`+o+`},{"Rel":"다/프로젝트",`+o+`}]}`))
	r.Header.Set("X-Sid-Token", "t")
	w := httptest.NewRecorder()
	a.handler("").ServeHTTP(w, r)
	if w.Code != 200 || len(a.jobs) != 3 {
		t.Fatal(w.Code, w.Body, len(a.jobs))
	}
	for _, j := range a.jobs {
		wait(t, a, j, "done")
	}
}
