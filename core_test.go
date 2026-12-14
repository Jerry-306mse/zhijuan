package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, env string) *image.RGBA {
	t.Helper()
	p := os.Getenv(env)
	if p == "" {
		t.Skip("set " + env + " to original PNG")
	}
	f, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	im, e := png.Decode(f)
	if e != nil {
		t.Fatal(e)
	}
	r := image.NewRGBA(im.Bounds())
	draw.Draw(r, r.Bounds(), im, im.Bounds().Min, draw.Src)
	return r
}
func TestMax(t *testing.T) {
	for _, s := range []string{"", "0", "-1", "NaN", "Inf", "10001", "abc"} {
		if _, e := parseMax(s); e == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	for _, s := range []string{"15", "12", "2.5", "10000"} {
		if _, e := parseMax(s); e != nil {
			t.Fatal(e)
		}
	}
}
func TestOriginalImagesThroughMockAPI(t *testing.T) {
	student := fixture(t, "ZJ_STUDENT")
	ref := fixture(t, "ZJ_RUBRIC")
	for _, tc := range []struct {
		name string
		a, b *image.RGBA
		want int
	}{{"rubric_only", nil, ref, 2}, {"same_reference_in_both_fields", ref, ref, 2}, {"reference_only", ref, nil, 2}, {"separate_three_images", ref, student, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-only" {
					t.Error("bad endpoint or authentication")
					http.Error(w, "bad request", 400)
					return
				}
				var b struct {
					Model    string `json:"model"`
					Messages []struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
					} `json:"messages"`
				}
				if e := json.NewDecoder(r.Body).Decode(&b); e != nil {
					t.Error(e)
					http.Error(w, "bad JSON", 400)
					return
				}
				var parts []struct {
					Type, Text string
					ImageURL   struct{ URL string } `json:"image_url"`
				}
				if e := json.Unmarshal(b.Messages[1].Content, &parts); e != nil {
					t.Error(e)
					return
				}
				if !strings.Contains(parts[0].Text, "满分：15") || !strings.Contains(parts[0].Text, "累计分值") || !strings.Contains(parts[0].Text, "红色分数") {
					t.Error("missing grading rules")
				}
				got := []*image.RGBA{}
				for i, p := range parts {
					if p.Type != "image_url" {
						continue
					}
					if i == 0 || parts[i-1].Type != "text" {
						t.Error("image missing role label")
					}
					raw, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(p.ImageURL.URL, "data:image/png;base64,"))
					if e != nil {
						t.Error(e)
						return
					}
					im, e := png.Decode(bytes.NewReader(raw))
					if e != nil {
						t.Error(e)
						return
					}
					rgb := image.NewRGBA(im.Bounds())
					draw.Draw(rgb, rgb.Bounds(), im, im.Bounds().Min, draw.Src)
					got = append(got, rgb)
				}
				if len(got) != tc.want {
					t.Errorf("expected %d images, got %d", tc.want, len(got))
					return
				}
				if !sameImage(got[0], student) || !sameImage(got[1], ref) {
					t.Error("original PNG pixel data changed")
				}
				if tc.want == 3 && !sameImage(got[2], student) {
					t.Error("third image changed")
				}
				// Deliberately MOCKED scoring response; this is not real vision inference.
				out := `{"answer":"tanA/tanB=-1/3；cosC≥√3/2，C最大π/6；a=2,b=2√3；S=√3","score":15,"feedback":"模拟返回：等价解法，累计7+8=15分","uncertain":false}`
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "```json\n" + out + "\n```"}}}})
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r := safeCloud(ctx, student, tc.a, tc.b, server.URL+"/v1", "test-only", "test-model", "", "", 15)
			if r.Err != nil || r.Score == nil || *r.Score != 15 || r.Uncertain == nil || *r.Uncertain {
				t.Fatalf("bad result: %+v", r)
			}
			t.Logf("original pixels: student %dx%d, reference %dx%d; %d images; mocked score %g/15", student.Bounds().Dx(), student.Bounds().Dy(), ref.Bounds().Dx(), ref.Bounds().Dy(), tc.want, *r.Score)
		})
	}
}
func TestHTTPAndParseFailures(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 10, 10))
	for _, tc := range []struct {
		name string
		code int
		body string
		want string
	}{{"unauthorized", 401, `{"error":"invalid key test-only"}`, "HTTP 401"}, {"rate_limit", 429, `{"error":"rate limited"}`, "HTTP 429"}, {"upstream", 503, `{"error":"unavailable"}`, "HTTP 503"}, {"empty", 200, `{"choices":[]}`, "choices"}, {"invalid_json", 200, `{"choices":[{"message":{"content":"not json"}}]}`, "JSON"}, {"out_of_range", 200, `{"choices":[{"message":{"content":"{\"answer\":\"x\",\"score\":16,\"feedback\":\"x\",\"uncertain\":false}"}}]}`, "JSON"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.code); fmt.Fprint(w, tc.body) }))
			defer s.Close()
			r := safeCloud(context.Background(), im, nil, im, s.URL, "test-only", "mock", "", "", 15)
			if r.Err == nil || !strings.Contains(r.Err.Error(), tc.want) || strings.Contains(r.Err.Error(), "test-only") {
				t.Fatalf("unexpected result %v", r.Err)
			}
		})
	}
}
func TestCancelAndTimeout(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 10, 10))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
		}
	}))
	defer s.Close()
	for _, d := range []time.Duration{0, 40 * time.Millisecond} {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		start := time.Now()
		r := safeCloud(ctx, im, nil, im, s.URL, "test-only", "mock", "", "", 15)
		cancel()
		if r.Err == nil || time.Since(start) > time.Second {
			t.Fatalf("did not recover from cancellation: %v", r.Err)
		}
	}
}
func TestCropOriginal(t *testing.T) {
	im := fixture(t, "ZJ_STUDENT")
	for _, tc := range []image.Rectangle{image.Rect(5, 7, 100, 120), {Min: image.Pt(100, 120), Max: image.Pt(5, 7)}, image.Rect(-10, -5, 50, 50), image.Rect(0, 0, 9999, 9999)} {
		r, rect := cropSelection(im, tc)
		if r == nil || r.Bounds().Dx() != rect.Dx() || r.Bounds().Dy() != rect.Dy() || r.RGBAAt(0, 0) != im.RGBAAt(rect.Min.X, rect.Min.Y) {
			t.Fatal("incorrect crop")
		}
		orig := im.RGBAAt(rect.Min.X, rect.Min.Y)
		r.Pix[0] ^= 255
		if im.RGBAAt(rect.Min.X, rect.Min.Y) != orig {
			t.Fatal("crop aliases original")
		}
	}
	if r, _ := cropSelection(im, image.Rect(1, 1, 2, 2)); r != nil {
		t.Fatal("accepted tiny ROI")
	}
	if r, _ := cropSelection(nil, image.Rect(1, 1, 10, 10)); r != nil {
		t.Fatal("accepted nil image")
	}
}
func TestHashDetectsSmallChange(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 300, 300))
	b := image.NewRGBA(a.Bounds())
	if imageHash(a) != imageHash(b) {
		t.Fatal("unstable hash")
	}
	b.Pix[33333] = 1
	if imageHash(a) == imageHash(b) {
		t.Fatal("missed pixel change")
	}
}

// Regression guard: V0.8.1 called maxScore but never created its input control.
func TestRequiredControlsDeclared(t *testing.T) {
	b, err := os.ReadFile("main_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	start := strings.Index(text, "func ui() {")
	end := strings.Index(text[start:], "func toRGBA(")
	if start < 0 || end < 0 {
		t.Fatal("UI not found")
	}
	ui := text[start : start+end]
	for _, required := range []string{`edit("", 530, 44, 104, 30, idMax, 0x80)`, `ctrl("COMBOBOX", "", 92, 44, 360, 130, 0x10000|0x200000|3, idMode)`, `label("满分*", 475, 48, 54)`, `idRun`, `idCancel`} {
		if !strings.Contains(ui, required) {
			t.Fatalf("missing control declaration %s", required)
		}
	}
}
