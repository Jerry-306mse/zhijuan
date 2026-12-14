//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type serverConfig struct {
	Upstream, Key, Model, UsageFile string
	PerIP, Total                    int
}
type usageData struct {
	Day     string         `json:"day"`
	Total   int            `json:"total"`
	Clients map[string]int `json:"clients"`
}
type gradingServer struct {
	c     serverConfig
	mu    sync.Mutex
	slots chan struct{}
}

func (s *gradingServer) reserve(client string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var u usageData
	b, e := os.ReadFile(s.c.UsageFile)
	if e == nil {
		if e = json.Unmarshal(b, &u); e != nil {
			return fmt.Errorf("用量记录损坏")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	day := now.UTC().Format("2006-01-02")
	if u.Day != day {
		u = usageData{Day: day, Clients: map[string]int{}}
	}
	if u.Clients == nil {
		u.Clients = map[string]int{}
	}
	if u.Total >= s.c.Total || u.Clients[client] >= s.c.PerIP {
		return errQuota
	}
	u.Total++
	u.Clients[client]++
	b, e = json.Marshal(u)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(s.c.UsageFile), "usage-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(name, s.c.UsageFile)
}

var errQuota = errors.New("今日阅卷次数已用完，请稍后再试或联系服务管理员")

// The Go service listens only on loopback. Trust X-Real-IP only when the
// immediate peer is loopback (the configured reverse proxy); otherwise use
// the TCP peer address. Store a one-way hash rather than the raw IP address.
func clientBucketKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if forwarded := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); forwarded != nil {
			host = forwarded.String()
		}
	}
	if host == "" {
		host = "unknown"
	}
	sum := sha256.Sum256([]byte(host))
	return hex.EncodeToString(sum[:16])
}

func decodePNG(b []byte) (*image.RGBA, error) {
	if len(b) == 0 {
		return nil, nil
	}
	if len(b) > 12<<20 {
		return nil, errors.New("单张图超过12MB")
	}
	c, e := png.DecodeConfig(bytes.NewReader(b))
	if e != nil || c.Width < 1 || c.Height < 1 || c.Width > 6000 || c.Height > 6000 || int64(c.Width)*int64(c.Height) > 12000000 {
		return nil, errors.New("图片格式或尺寸不符合要求")
	}
	im, e := png.Decode(bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	r := image.NewRGBA(im.Bounds())
	draw.Draw(r, r.Bounds(), im, im.Bounds().Min, draw.Src)
	return r, nil
}

func (s *gradingServer) grade(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		http.Error(w, "服务繁忙，请稍后重试", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 24<<20)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var p managedRequest
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "请求格式或大小无效", http.StatusBadRequest)
		return
	}
	if len(p.Student) == 0 || len(p.Standard)+len(p.Rules) > 500000 {
		http.Error(w, "请求参数无效", http.StatusBadRequest)
		return
	}
	if _, e := parseMax(strconv.FormatFloat(p.Max, 'g', -1, 64)); e != nil {
		http.Error(w, "满分无效", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(p.Standard+p.Rules) == "" && len(p.Answer) == 0 && len(p.Rubric) == 0 {
		http.Error(w, "缺少评分依据", http.StatusBadRequest)
		return
	}
	im, e := decodePNG(p.Student)
	if e != nil {
		http.Error(w, "学生图片无效", http.StatusBadRequest)
		return
	}
	ai, e := decodePNG(p.Answer)
	if e != nil {
		http.Error(w, "标准答案图片无效", http.StatusBadRequest)
		return
	}
	ri, e := decodePNG(p.Rubric)
	if e != nil {
		http.Error(w, "评分细则图片无效", http.StatusBadRequest)
		return
	}
	if e = s.reserve(clientBucketKey(r), time.Now()); e != nil {
		if errors.Is(e, errQuota) {
			http.Error(w, e.Error(), http.StatusTooManyRequests)
		} else {
			http.Error(w, "用量记录不可用，未调用模型", http.StatusServiceUnavailable)
		}
		return
	}
	res := safeCloud(r.Context(), im, ai, ri, s.c.Upstream, s.c.Key, s.c.Model, p.Standard, p.Rules, p.Max)
	if res.Err != nil {
		log.Print("upstream grading failed (details suppressed)")
		http.Error(w, "视觉模型评分失败或返回格式无效，请联系管理员检查服务端接口", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(res)
}

func envInt(k string, d int) int {
	v := os.Getenv(k)
	if v == "" {
		return d
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < 1 {
		log.Fatalf("invalid %s", k)
	}
	return n
}

func main() {
	up := os.Getenv("ZJ_UPSTREAM")
	if !strings.HasPrefix(strings.ToLower(up), "https://") {
		log.Fatal("set ZJ_UPSTREAM to an HTTPS vision API endpoint")
	}
	if _, err := chatCompletionsURL(up); err != nil {
		log.Fatal("invalid ZJ_UPSTREAM: ", err)
	}
	key, model := os.Getenv("ZJ_API_KEY"), os.Getenv("ZJ_MODEL")
	if key == "" || model == "" {
		log.Fatal("set ZJ_API_KEY and ZJ_MODEL")
	}
	usage := os.Getenv("ZJ_USAGE_FILE")
	if usage == "" {
		usage = "usage.json"
	}
	s := &gradingServer{c: serverConfig{Upstream: up, Key: key, Model: model, UsageFile: usage, PerIP: envInt("ZJ_PER_IP_DAILY", 50), Total: envInt("ZJ_TOTAL_DAILY", 500)}, slots: make(chan struct{}, envInt("ZJ_CONCURRENCY", 2))}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/grade", s.grade)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	server := &http.Server{Addr: "127.0.0.1:8787", Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 150 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	log.Print("listening on 127.0.0.1:8787; public endpoint has no user authorization; protect it with HTTPS reverse proxy, IP rate limits and daily quotas")
	log.Fatal(server.ListenAndServe())
}
