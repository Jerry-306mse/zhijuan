package main

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCalibrationScope(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 2, 2))
	b := image.NewRGBA(a.Bounds())
	b.Pix[0] = 1
	key := questionID(15, "a", "b", a, nil)
	for _, k := range []string{questionID(14, "a", "b", a, nil), questionID(15, "a2", "b", a, nil), questionID(15, "a", "b2", a, nil), questionID(15, "a", "b", b, nil)} {
		if key == k {
			t.Fatal("different rubric reused")
		}
	}
	if key != questionID(15, "a", "b", a, nil) {
		t.Fatal("unstable question ID")
	}
	ex := calibration{"student transcribed", 9, "teacher notes"}
	if !validCalibration(ex, 15) || validCalibration(calibration{"x", 16, "y"}, 15) || validCalibration(calibration{"x", 9, ""}, 15) {
		t.Fatal("validation")
	}
	if !strings.Contains(withCalibration("rubric", []calibration{ex}), "不是当前学生答案") || withCalibration("rubric", nil) != "rubric" {
		t.Fatal("sample context")
	}
}
func TestNoOutputLimitBothProtocols(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 3, 3))
	for _, suffix := range []string{"/v1", "/v1/responses"} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var b map[string]json.RawMessage
			if json.NewDecoder(r.Body).Decode(&b) != nil {
				t.Error("decode")
			}
			for _, k := range []string{"max_tokens", "max_output_tokens", "max_completion_tokens"} {
				if _, ok := b[k]; ok {
					t.Error("unexpected " + k)
				}
			}
			if !strings.Contains(string(b["messages"])+string(b["input"]), "历史学生作答") {
				t.Error("missing calibration")
			}
			if strings.HasSuffix(r.URL.Path, "/responses") {
				w.Write([]byte(`{"status":"completed","output_text":"{\"answer\":\"test\",\"score\":9,\"feedback\":\"mock\",\"uncertain\":false}"}`))
			} else {
				w.Write(chatResponse(`{"answer":"test","score":9,"feedback":"mock","uncertain":false}`, "stop", ""))
			}
		}))
		r := safeCloud(context.Background(), im, im, nil, s.URL+suffix, "test-only", "mock", "answer", withCalibration("rubric", []calibration{{"old answer", 9, "notes"}}), 15)
		s.Close()
		if r.Err != nil || r.Score == nil || *r.Score != 9 {
			t.Fatalf("%+v", r)
		}
	}
}
func TestLatestUserImagesMock(t *testing.T) {
	if os.Getenv("ZJ_LATEST_STUDENT") == "" || os.Getenv("ZJ_LATEST_RUBRIC") == "" {
		t.Skip("latest fixtures not set")
	}
	student, ref := fixture(t, "ZJ_LATEST_STUDENT"), fixture(t, "ZJ_LATEST_RUBRIC")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		parts := b["messages"].([]any)[1].(map[string]any)["content"].([]any)
		count := 0
		for _, v := range parts {
			if v.(map[string]any)["type"] == "image_url" {
				count++
			}
		}
		if count != 2 {
			t.Error("wrong image count")
		}
		w.Write(chatResponse(`{"answer":"模拟测试，不代表真实识别","score":9,"feedback":"模拟教师9分，仅验证数据流","uncertain":true}`, "stop", ""))
	}))
	defer s.Close()
	r := safeCloud(context.Background(), student, ref, ref, s.URL, "test-only", "mock", "", "", 15)
	if r.Err != nil || r.Score == nil || *r.Score != 9 {
		t.Fatalf("%+v", r)
	}
	t.Logf("latest real image files: %dx%d, %dx%d; mocked 9/15", student.Bounds().Dx(), student.Bounds().Dy(), ref.Bounds().Dx(), ref.Bounds().Dy())
}
func TestNewWindowsControlsDeclared(t *testing.T) {
	b, e := os.ReadFile("main_windows.go")
	if e != nil {
		t.Fatal(e)
	}
	s := string(b)
	for _, q := range []string{`button("连接测试",`, `button("放大查看",`, `button("教师校准",`, `idEndpoint`, `managedGrade(ctx, im, ai, ri, endpoint, std, rules, m)`} {
		if !strings.Contains(s, q) {
			t.Fatal(q)
		}
	}
	for _, q := range []string{"requireLicense", "licenseState", "initEntitlement", "授权码", "订阅已到期"} {
		if strings.Contains(s, q) {
			t.Fatalf("authorization feature still present: %s", q)
		}
	}
	if strings.Contains(s, "idTokens") {
		t.Fatal("obsolete output limit field")
	}
}
