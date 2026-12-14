package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"strings"
)

type calibration struct {
	Answer string  `json:"answer"`
	Score  float64 `json:"score"`
	Notes  string  `json:"notes"`
}

func questionID(m float64, std, rules string, ai, ri *image.RGBA) string {
	b, _ := json.Marshal([]any{m, strings.TrimSpace(std), strings.TrimSpace(rules), imageHash(ai), imageHash(ri)})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func validCalibration(c calibration, m float64) bool {
	return strings.TrimSpace(c.Answer) != "" && strings.TrimSpace(c.Notes) != "" && !math.IsNaN(c.Score) && !math.IsInf(c.Score, 0) && c.Score >= 0 && c.Score <= m && len([]rune(c.Answer)) <= 12000 && len([]rune(c.Notes)) <= 4000
}
func withCalibration(rules string, examples []calibration) string {
	if len(examples) == 0 {
		return rules
	}
	b, _ := json.Marshal(examples)
	return rules + fmt.Sprintf("\n【本题教师复核校准样例（历史学生作答，不是当前学生答案）】%s\n仅参考教师给分尺度和理由；当前评分细则优先，不得照抄样例、套用分数或补写当前学生步骤。", b)
}
