package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var extraWin, extraFont uintptr
var extraKind string
var calibrationMap = map[string][]calibration{}
var lastQuestionID, calibrationQuestionID string

const (
	idReview        = 142
	idCalibration   = 143
	idExtraClose    = 201
	idExtraAnswer   = 202
	idExtraFeedback = 203
	idExtraApply    = 205
	idExtraScore    = 207
	idExtraNotes    = 208
	idExtraClear    = 209
)

func localFile(name string) string { return filepath.Join(filepath.Dir(configPath()), name) }
func extraNotice(s string)         { U("MessageBoxW", extraWin, w(s), w("知卷"), 0x40) }
func showExtra(kind string) {
	if busy || extraWin != 0 || settingsWin != 0 {
		return
	}
	if kind == "calibration" {
		m, e := maxScore()
		if e != nil {
			msg(e.Error())
			return
		}
		std, rules := get(h[idStd]), get(h[idRubric])
		if strings.TrimSpace(std+rules) == "" && answerImg == nil && rubricImg == nil {
			msg("请先录入本题评分依据。")
			return
		}
		calibrationQuestionID = questionID(m, std, rules, answerImg, rubricImg)
		stopContinuous()
	}
	extraKind = kind
	var work rect
	U("SystemParametersInfoW", 0x30, 0, &work, 0)
	ww, hh := int(work.R-work.L)-40, int(work.B-work.T)-60
	maxW, maxH := 950, 760
	if kind == "review" {
		maxW, maxH = 1120, 900
	}
	if ww > maxW {
		ww = maxW
	}
	if hh > maxH {
		hh = maxH
	}
	if ww < 460 || hh < 380 {
		msg("屏幕工作区太小，无法打开复核窗口")
		return
	}
	title := "知卷 · 大字复核"
	if kind == "calibration" {
		title = "知卷 · 教师校准样例"
	}
	extraWin = U("CreateWindowExW", 8|1, w("ZJExtra"), w(title), 0x00ca0000, uintptr(work.L+20), uintptr(work.T+20), uintptr(ww), uintptr(hh), mainwin, 0, inst, 0)
	if extraWin == 0 {
		msg("无法创建窗口")
		return
	}
	var rc rect
	U("GetClientRect", extraWin, &rc)
	cw, ch := int(rc.R), int(rc.B)
	parentWin = extraWin
	fontPixels := int32(23)
	if kind == "review" {
		fontPixels = 28
	}
	extraFont = G("CreateFontW", uintptr(uint32(-fontPixels)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, w("Microsoft YaHei UI"))
	makeEdit := func(s string, x, y, width, height, id int, readonly bool) {
		flags := uintptr(0x1004 | 0x40 | 0x200000)
		if readonly {
			flags |= 0x800
		}
		edit(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n"), x, y, width, height, id, flags)
		if extraFont != 0 {
			U("SendMessageW", h[id], 0x30, extraFont, 1)
		}
		U("SendMessageW", h[id], 0xd3, 3, uintptr(8|8<<16))
	}
	switch kind {
	case "review":
		label("识别到的学生答案（可选择复制）    当前建议分："+get(h[idScore])+" / "+get(h[idMax]), 16, 12, cw-32)
		mid := (ch - 110) / 2
		makeEdit(get(h[idAns]), 16, 40, cw-32, mid, idExtraAnswer, true)
		label("评分说明 / 扣分原因（可选择复制）", 16, 48+mid, cw-32)
		makeEdit(get(h[idFeedback]), 16, 76+mid, cw-32, ch-120-mid, idExtraFeedback, true)
		button("关闭", cw-145, ch-38, 125, idExtraClose)
	case "calibration":
		label("录入或校正学生作答，再填写教师确认分和给扣分理由。", 16, 10, cw-32)
		label(fmt.Sprintf("本题已保存 %d 个样例（最多5个）", len(calibrationMap[calibrationQuestionID])), 16, 35, cw-32)
		mid := (ch - 195) / 2
		ans, score := "", ""
		if valid && lastQuestionID == calibrationQuestionID {
			ans = get(h[idAns])
			score = get(h[idScore])
		}
		makeEdit(ans, 16, 62, cw-32, mid, idExtraAnswer, false)
		label("教师确认分：", 16, 70+mid, 110)
		edit(score, 132, 68+mid, 120, 30, idExtraScore, 0x80)
		label("教师给扣分理由（必填，不要填写学生姓名）", 16, 106+mid, cw-32)
		makeEdit("", 16, 132+mid, cw-32, ch-182-mid, idExtraNotes, false)
		bw := (cw - 48) / 3
		button("保存校准样例", 12, ch-42, bw, idExtraApply)
		button("清除本题样例", 24+bw, ch-42, bw, idExtraClear)
		button("关闭", 36+2*bw, ch-42, bw, idExtraClose)
	}
	parentWin = 0
	U("EnableWindow", mainwin, 0)
	U("ShowWindow", extraWin, 5)
	U("SetForegroundWindow", extraWin)
}
func closeExtra() {
	a := extraWin
	extraWin = 0
	U("EnableWindow", mainwin, 1)
	U("DestroyWindow", a)
	if extraFont != 0 {
		G("DeleteObject", extraFont)
		extraFont = 0
	}
	for _, id := range []int{idExtraClose, idExtraAnswer, idExtraFeedback, idExtraApply, idExtraScore, idExtraNotes, idExtraClear} {
		delete(h, id)
	}
	U("SetForegroundWindow", mainwin)
}
func persistCalibrations() error {
	b, e := json.MarshalIndent(calibrationMap, "", "  ")
	if e != nil {
		return e
	}
	return os.WriteFile(localFile("calibration.json"), b, 0600)
}
func extraProc(a uintptr, m uint32, b, c uintptr) uintptr {
	switch m {
	case 0x14:
		var r rect
		U("GetClientRect", a, &r)
		U("FillRect", b, &r, bgBrush)
		return 1
	case 0x138:
		G("SetBkMode", b, 1)
		G("SetTextColor", b, 0x00433824)
		return bgBrush
	case 0x2b:
		return drawButton(c)
	case 0x10:
		closeExtra()
		return 0
	case 0x111:
		switch int(b & 0xffff) {
		case idExtraClose, 2:
			closeExtra()
			return 0
		case idExtraApply:
			if extraKind == "calibration" {
				m, e := maxScore()
				v, ve := strconv.ParseFloat(strings.TrimSpace(get(h[idExtraScore])), 64)
				ex := calibration{get(h[idExtraAnswer]), v, get(h[idExtraNotes])}
				if e != nil || ve != nil || !validCalibration(ex, m) {
					extraNotice("请填写有效的答案、0至满分之间的确认分及教师理由（答案≤12000字，理由≤4000字）。")
					return 0
				}
				old := calibrationMap[calibrationQuestionID]
				xs := append(append([]calibration(nil), old...), ex)
				if len(xs) > 5 {
					xs = xs[len(xs)-5:]
				}
				calibrationMap[calibrationQuestionID] = xs
				if e := persistCalibrations(); e != nil {
					calibrationMap[calibrationQuestionID] = old
					extraNotice(e.Error())
					return 0
				}
				if valid && lastQuestionID == calibrationQuestionID {
					set(h[idScore], strconv.FormatFloat(v, 'f', -1, 64))
				}
				closeExtra()
				status("教师校准样例已保存；仅相同题目评分依据时引用")
				return 0
			}
		case idExtraClear:
			if extraKind == "calibration" {
				if U("MessageBoxW", a, w("清除本题所有校准样例？"), w("确认"), 0x24) != 6 {
					return 0
				}
				old := calibrationMap[calibrationQuestionID]
				delete(calibrationMap, calibrationQuestionID)
				if e := persistCalibrations(); e != nil {
					calibrationMap[calibrationQuestionID] = old
					extraNotice(e.Error())
					return 0
				}
				closeExtra()
				status("本题校准样例已清除")
				return 0
			}
		}
	}
	return U("DefWindowProcW", a, uintptr(m), b, c)
}
