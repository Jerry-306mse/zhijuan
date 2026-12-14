package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestV092ReferenceAndResultLayout(t *testing.T) {
	b, err := os.ReadFile("main_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	ui := s[strings.Index(s, "func ui() {"):strings.Index(s, "func toRGBA(")]
	type box struct{ x, y, w, h int }
	find := func(id string) box {
		m := regexp.MustCompile(`edit\("", (\d+), (\d+), (\d+), (\d+), ` + id + `,`).FindStringSubmatch(ui)
		if len(m) != 5 {
			t.Fatalf("missing edit %s", id)
		}
		v := [4]int{}
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
		return box{v[0], v[1], v[2], v[3]}
	}
	a, r := find("idStd"), find("idRubric")
	if a.y != r.y || a.w != r.w || a.h != r.h || a.x+a.w >= r.x || r.x+r.w > 634 {
		t.Fatalf("reference columns not aligned or overlap: %+v %+v", a, r)
	}
	ans, fb := find("idAns"), find("idFeedback")
	if ans.h < 120 || fb.h < 130 || ans.w != 620 || fb.w != 620 || ans.y+ans.h >= fb.y || fb.y+fb.h >= 956 {
		t.Fatalf("result fields too small or overlap: %+v %+v", ans, fb)
	}
	for _, v := range []string{"idAnswerPaste", "idAnswerOpen", "idAnswerClear", "idRubricPaste", "idRubricOpen", "idRubricClear", "idEndpoint", "idSettings", "idAutoStart", "idAutoStop", "idReview", "idCalibration", "idSave", "idMax", "idMode", "idCopy", "idClearQuestion"} {
		if !strings.Contains(ui, v) {
			t.Fatalf("missing %s", v)
		}
	}
	if !strings.Contains(ui, "math.Round(22*mainScale)") || !strings.Contains(ui, "[]int{idAns, idFeedback}") {
		t.Fatal("large result font missing")
	}
	t.Logf("reference=%+v %+v; result=%+v %+v; base font 22px", a, r, ans, fb)
}
