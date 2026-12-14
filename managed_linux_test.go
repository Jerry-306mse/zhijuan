//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoAuthManagedEndToEnd(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer server-only-secret" {
			t.Error("server-side provider key was not applied")
		}
		var p map[string]any
		if json.NewDecoder(r.Body).Decode(&p) != nil {
			t.Error("invalid upstream JSON")
		}
		if p["model"] != "admin-model" {
			t.Error("model not controlled by server administrator")
		}
		if _, ok := p["max_tokens"]; ok {
			t.Error("unexpected token cap")
		}
		parts := p["messages"].([]any)[1].(map[string]any)["content"].([]any)
		n := 0
		for _, v := range parts {
			if v.(map[string]any)["type"] == "image_url" {
				n++
			}
		}
		if n != 2 {
			t.Errorf("expected 2 images, got %d", n)
		}
		w.Write(chatResponse(`{"answer":"mock answer","score":9,"feedback":"mock result","uncertain":true}`, "stop", ""))
	}))
	defer up.Close()

	s := &gradingServer{c: serverConfig{Upstream: up.URL, Key: "server-only-secret", Model: "admin-model", UsageFile: filepath.Join(dir, "usage.json"), PerIP: 1, Total: 2}, slots: make(chan struct{}, 1)}
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("desktop client must not send a bearer token")
		}
		s.grade(w, r)
	}))
	defer tls.Close()
	orig := http.DefaultTransport
	http.DefaultTransport = tls.Client().Transport
	defer func() { http.DefaultTransport = orig }()

	im := image.NewRGBA(image.Rect(0, 0, 3, 3))
	ai := image.NewRGBA(im.Bounds())
	ai.Pix[0] = 100
	if os.Getenv("ZJ_LATEST_STUDENT") != "" && os.Getenv("ZJ_LATEST_RUBRIC") != "" {
		im = fixture(t, "ZJ_LATEST_STUDENT")
		ai = fixture(t, "ZJ_LATEST_RUBRIC")
	}
	r := managedGrade(context.Background(), im, ai, ai, tls.URL, "answer", "rubric", 15)
	if r.Err != nil || r.Score == nil || *r.Score != 9 || calls != 1 {
		t.Fatalf("grade: %+v calls=%d", r, calls)
	}

	r = managedGrade(context.Background(), im, ai, ai, tls.URL, "answer", "rubric", 15)
	if r.Err == nil || !strings.Contains(r.Err.Error(), "429") || calls != 1 {
		t.Fatalf("per-IP daily quota: %+v calls=%d", r, calls)
	}

	// The endpoint rejects caller-controlled model/provider fields.
	client := tls.Client()
	bad, _ := http.NewRequest(http.MethodPost, tls.URL+"/v1/grade", bytes.NewBufferString(`{"student":"eA==","standard":"a","rules":"b","max":1,"model":"attacker-model"}`))
	resp, e := client.Do(bad)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || calls != 1 {
		t.Fatal("accepted arbitrary request fields")
	}

	if _, e := managedServerURL("http://example.com"); e == nil {
		t.Fatal("accepted insecure HTTP endpoint")
	}
	if _, e := managedServerURL("https://user:pass@example.com"); e == nil {
		t.Fatal("accepted endpoint with embedded credentials")
	}
	t.Log("HTTPS client -> no-login grading service -> server-only provider key; IP quota and request validation verified; score 9 is simulated")
}
