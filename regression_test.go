package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func chatResponse(content any, finish string, reasoning string) []byte {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": finish, "message": map[string]any{"content": content, "reasoning_content": reasoning}}}, "usage": map[string]any{"completion_tokens": 4000}})
	return b
}
func TestResponseRegression(t *testing.T) {
	good := `{"answer":"正确等价解法","score":15,"feedback":"采分点齐全","uncertain":false}`
	for _, tc := range []struct {
		name      string
		raw       []byte
		wantErr   string
		uncertain bool
	}{
		{"empty_content_length", chatResponse("", "length", "only reasoning"), "截断", false},
		{"null_content_length", chatResponse(nil, "length", good), "截断", false},
		{"reasoning_only_not_a_grade", chatResponse(nil, "stop", good), "没有返回最终评分文本", false},
		{"empty_content_stop", chatResponse("", "stop", ""), "没有返回最终评分文本", false},
		{"string_score", chatResponse(strings.Replace(good, `"score":15`, `"score":"15"`, 1), "stop", ""), "", false},
		{"fenced_with_prose", chatResponse("以下是结果：\n```json\n"+good+"\n```\n结束。", "stop", ""), "", false},
		{"content_parts", chatResponse([]any{map[string]any{"type": "text", "text": good}}, "stop", ""), "", false},
		{"content_object", chatResponse(map[string]any{"answer": "x", "score": 15, "feedback": "正确", "uncertain": false}, "stop", ""), "", false},
		{"missing_uncertain", chatResponse(`{"answer":"x","score":15,"feedback":"正确"}`, "stop", ""), "", true},
		{"missing_answer", chatResponse(`{"score":15,"feedback":"正确","uncertain":false}`, "stop", ""), "", true},
		{"multiple_scores", chatResponse(good+good, "stop", ""), "多个评分对象", false},
		{"no_fabrication_from_prose", chatResponse("应该得15分。", "stop", ""), "JSON", false},
		{"out_of_range", chatResponse(strings.Replace(good, `"score":15`, `"score":"16"`, 1), "stop", ""), "JSON", false},
		{"null_score", chatResponse(strings.Replace(good, `"score":15`, `"score":null`, 1), "stop", ""), "人工复核", false},
		{"filter", chatResponse(good, "content_filter", ""), "未完成", false},
		{"responses_incomplete", []byte(`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`), "截断", false},
		{"responses_final_text", []byte(fmt.Sprintf(`{"status":"completed","output":[{"type":"reasoning","content":[{"type":"reasoning_text","text":"ignore"}]},{"type":"message","content":[{"type":"output_text","text":%q}]}]}`, good)), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, e := decodeGradeResponse(tc.raw, 15, "secret")
			if tc.wantErr != "" {
				if e == nil || !strings.Contains(e.Error(), tc.wantErr) {
					t.Fatalf("expected %s: %v", tc.wantErr, e)
				}
				if r.Score != nil {
					t.Fatal("invalid response yielded a score")
				}
				if strings.Contains(tc.name, "length") && !strings.Contains(e.Error(), "completion_tokens") {
					t.Fatal("missing usage")
				}
				return
			}
			if e != nil || r.Score == nil || *r.Score != 15 || r.Uncertain == nil || *r.Uncertain != tc.uncertain {
				t.Fatalf("result=%+v error=%v", r, e)
			}
		})
	}
}
func TestResponsesOriginalImages(t *testing.T) {
	student := fixture(t, "ZJ_STUDENT")
	ref := fixture(t, "ZJ_RUBRIC")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		if e := json.NewDecoder(r.Body).Decode(&b); e != nil {
			t.Error(e)
			return
		}
		if r.URL.Path != "/v1/responses" || b["max_output_tokens"] != nil {
			t.Error("wrong endpoint or token limit")
		}
		if b["messages"] != nil || b["max_tokens"] != nil {
			t.Error("mixed protocols")
		}
		parts := b["input"].([]any)[0].(map[string]any)["content"].([]any)
		n := 0
		for _, x := range parts {
			p := x.(map[string]any)
			if p["type"] == "input_image" {
				n++
				if !strings.HasPrefix(p["image_url"].(string), "data:image/png;base64,") {
					t.Error("missing image")
				}
			}
		}
		if n != 2 {
			t.Errorf("got %d images", n)
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": `{"answer":"mock","score":15,"feedback":"mock","uncertain":false}`}}}}})
	}))
	defer s.Close()
	r := safeCloud(context.Background(), student, ref, ref, s.URL+"/v1/responses", "test-only", "mock", "", "", 15)
	if r.Err != nil || r.Score == nil || *r.Score != 15 {
		t.Fatalf("%+v", r)
	}
}
func TestVisionTestActuallyParsesGrade(t *testing.T) {
	for _, tc := range []struct {
		content string
		success bool
	}{{"图片输入正常", false}, {`{"answer":"","score":0,"feedback":"空白","uncertain":false}`, true}, {`{"answer":"","score":1,"feedback":"错误","uncertain":false}`, false}} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(chatResponse(tc.content, "stop", "")) }))
		e := testVisionEndpoint(s.URL, "test-only", "mock")
		s.Close()
		if (e == nil) != tc.success {
			t.Fatalf("test result %v", e)
		}
	}
}
func TestRedactsKey(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 2, 2))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(chatResponse("broken secret-key", "stop", "")) }))
	defer s.Close()
	r := safeCloud(context.Background(), im, nil, nil, s.URL, "secret-key", "mock", "", "", 15)
	if r.Err == nil || strings.Contains(r.Err.Error(), "secret-key") {
		t.Fatal(r.Err)
	}
}
