package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type managedRequest struct {
	Student  []byte  `json:"student"`
	Answer   []byte  `json:"answer,omitempty"`
	Rubric   []byte  `json:"rubric,omitempty"`
	Standard string  `json:"standard"`
	Rules    string  `json:"rules"`
	Max      float64 `json:"max"`
}

// managedServerURL accepts only a public HTTPS endpoint without credentials,
// query strings, or fragments. The service intentionally has no user login.
func managedServerURL(s string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(s), "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", fmt.Errorf("阅卷服务地址必须是有效的 HTTPS 地址")
	}
	return u.String(), nil
}

func pngBytes(im *image.RGBA) ([]byte, error) {
	if im == nil {
		return nil, nil
	}
	var b bytes.Buffer
	e := png.Encode(&b, im)
	return b.Bytes(), e
}

func managedGrade(ctx context.Context, im, ai, ri *image.RGBA, endpoint, std, rules string, m float64) result {
	if im == nil {
		return result{Err: fmt.Errorf("缺少学生作答图片")}
	}
	base, e := managedServerURL(endpoint)
	if e != nil {
		return result{Err: e}
	}
	p := managedRequest{Standard: std, Rules: rules, Max: m}
	if p.Student, e = pngBytes(im); e != nil {
		return result{Err: e}
	}
	if p.Answer, e = pngBytes(ai); e != nil {
		return result{Err: e}
	}
	if !sameImage(ai, ri) {
		if p.Rubric, e = pngBytes(ri); e != nil {
			return result{Err: e}
		}
	} else {
		p.Rubric = p.Answer
	}
	b, e := json.Marshal(p)
	if e != nil {
		return result{Err: e}
	}
	if len(b) > 24<<20 {
		return result{Err: fmt.Errorf("图片总大小超过24MB，请裁剪后重试")}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/grade", bytes.NewReader(b))
	if e != nil {
		return result{Err: e}
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := client.Do(req)
	if e != nil {
		return result{Err: fmt.Errorf("阅卷服务连接失败：%w", e)}
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if e != nil {
		return result{Err: e}
	}
	if resp.StatusCode != 200 {
		return result{Err: fmt.Errorf("阅卷服务 HTTP %d：%s", resp.StatusCode, snippet(strings.TrimSpace(string(raw)), "", 600))}
	}
	r, e := parseGradeText(string(raw), m)
	if e != nil {
		return result{Err: e}
	}
	return r
}

func managedTest(ctx context.Context, endpoint string) error {
	im := image.NewRGBA(image.Rect(0, 0, 128, 128))
	imagedraw.Draw(im, im.Bounds(), &image.Uniform{C: color.White}, image.Point{}, imagedraw.Src)
	r := managedGrade(ctx, im, nil, nil, endpoint, "空白测试图", "空白给0分；满分1分。", 1)
	if r.Err != nil {
		return r.Err
	}
	if r.Score == nil || *r.Score != 0 {
		return fmt.Errorf("空白图测试应返回0分，请检查管理员配置的视觉模型")
	}
	return nil
}
