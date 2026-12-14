package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var u = syscall.NewLazyDLL("user32.dll")
var g = syscall.NewLazyDLL("gdi32.dll")
var k = syscall.NewLazyDLL("kernel32.dll")

// Keep Go pointers alive and pinned throughout Win32 calls, including synchronous callbacks.
func call(d *syscall.LazyDLL, n string, a ...any) uintptr {
	proc := d.NewProc(n)
	args := make([]uintptr, len(a))
	var pins runtime.Pinner
	defer pins.Unpin()
	for i, v := range a {
		switch x := v.(type) {
		case uintptr:
			args[i] = x
		case int:
			args[i] = uintptr(x)
		case uint32:
			args[i] = uintptr(x)
		case int32:
			args[i] = uintptr(x)
		default:
			rv := reflect.ValueOf(v)
			if rv.Kind() != reflect.Ptr {
				panic(fmt.Sprintf("unsupported Win32 argument %T", v))
			}
			if !rv.IsNil() {
				pins.Pin(v)
				args[i] = rv.Pointer()
			}
		}
	}
	r, _, _ := proc.Call(args...)
	runtime.KeepAlive(a)
	return r
}
func U(n string, a ...any) uintptr { return call(u, n, a...) }
func G(n string, a ...any) uintptr { return call(g, n, a...) }
func K(n string, a ...any) uintptr { return call(k, n, a...) }
func w(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}
func msg(s string)            { U("MessageBoxW", mainwin, w(s), w("知卷 · 提示"), 0x10) }
func set(h uintptr, s string) { U("SetWindowTextW", h, w(s)) }
func get(h uintptr) string {
	n := U("GetWindowTextLengthW", h)
	b := make([]uint16, n+1)
	U("GetWindowTextW", h, &b[0], n+1)
	return syscall.UTF16ToString(b)
}

type point struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }
type wc struct {
	Size, Style                              uint32
	Proc                                     uintptr
	ClsExtra, WndExtra                       int32
	Instance, Icon, Cursor, Background, Menu uintptr
	Class                                    *uint16
	SmallIcon                                uintptr
}
type message struct {
	H       uintptr
	M       uint32
	W, L    uintptr
	Time    uint32
	P       point
	Private uint32
}
type paint struct {
	DC              uintptr
	Erase           int32
	R               rect
	Restore, Update int32
	Reserved        [32]byte
}
type bih struct {
	Size                   uint32
	Width, Height          int32
	Planes, BitCount       uint16
	Compression, SizeImage uint32
	XP, YP                 int32
	Used, Important        uint32
}
type bitmap struct {
	Type, Width, Height, WidthBytes int32
	Planes, BitsPixel               uint16
	Bits                            uintptr
}

var mainwin, overlay, inst, font, preview, rubricPreview, settingsWin, titleFont, bgBrush, whiteBrush uintptr
var parentWin, resultFont uintptr
var mainScale = 1.0

func sy(y int) uintptr { return uintptr(math.Round(float64(y) * mainScale)) }

var answerImg, rubricImg *image.RGBA
var answerPreview uintptr

var h = map[int]uintptr{}
var img, screen *image.RGBA
var screenBGRA []byte
var finishing bool
var start, end point
var dragging, busy, valid bool
var continuousArming, continuousActive, privacyAccepted bool
var cancelAI context.CancelFunc
var cancelRequested bool
var roiRect image.Rectangle
var candidateHash, lastScoredHash, processingHash, lastAttemptHash string
var candidateCount int
var candidateSince, lastAttempt time.Time
var historyCount int
var apiTestBusy bool
var apiTestCh = make(chan error, 1)

const monitorTimerID = 701
const progressTimerID = 702

var resultCh = make(chan result, 1)

const (
	idCapture        = 101
	idPaste          = 102
	idDemo           = 103
	idRun            = 104
	idCopy           = 105
	idSave           = 106
	idMode           = 110
	idMax            = 111
	idStd            = 112
	idRubric         = 113
	idAns            = 114
	idScore          = 115
	idFeedback       = 116
	idKey            = 117
	idModel          = 118
	idStatus         = 119
	idSettings       = 120
	idRubricPaste    = 121
	idRubricOpen     = 122
	idRubricClear    = 123
	idStudentOpen    = 124
	idSettingsOK     = 125
	idSettingsCancel = 126
	idRemember       = 127
	idAnswerPaste    = 128
	idAnswerOpen     = 129
	idAnswerClear    = 130
	idAutoStart      = 131
	idAutoStop       = 132
	idNext           = 133
	idContinuous     = 134
	idClearQuestion  = 135
	idClearStudent   = 136
	idEndpoint       = 137
	idCancel         = 138
	idTestAPI        = 139
)

func ctrl(cls, s string, x, y, ww, hh int, style uintptr, id int) uintptr {
	parent := mainwin
	if parentWin != 0 {
		parent = parentWin
	} else {
		y = int(sy(y))
		hh = int(sy(hh))
	}
	a := U("CreateWindowExW", 0, w(cls), w(s), 0x50000000|style, uintptr(x), uintptr(y), uintptr(ww), uintptr(hh), parent, uintptr(id), inst, 0)
	if a == 0 {
		panic("无法创建窗口控件: " + cls)
	}
	U("SendMessageW", a, 0x30, font, 1)
	if id > 0 {
		h[id] = a
	}
	return a
}
func label(s string, x, y, ww int) { ctrl("STATIC", s, x, y, ww, 22, 0, 0) }
func edit(s string, x, y, ww, hh, id int, extra uintptr) {
	ctrl("EDIT", s, x, y, ww, hh, 0x00800000|0x10000|extra, id)
}
func button(s string, x, y, ww, id int) { ctrl("BUTTON", s, x, y, ww, 30, 0x10000|0x0b, id) }
func status(s string)                   { set(h[idStatus], s) }
func clear() {
	valid = false
	set(h[idScore], "")
	set(h[idFeedback], "")
	U("EnableWindow", h[idCopy], 0)
}
func configPath() string {
	d, e := os.UserConfigDir()
	if e != nil {
		return ""
	}
	d = filepath.Join(d, "ZhijuanNative")
	os.MkdirAll(d, 0700)
	return filepath.Join(d, "rubric.json")
}

type cfg struct {
	Mode                                 int
	Max, Standard, Rubric, Model, Server string
}

func mode() int { return int(U("SendMessageW", h[idMode], 0x147, 0, 0)) }
func save() {
	p := configPath()
	if p == "" {
		msg("无法定位配置目录")
		return
	}
	b, _ := json.MarshalIndent(cfg{mode(), get(h[idMax]), get(h[idStd]), get(h[idRubric]), "", get(h[idEndpoint])}, "", "  ")
	if e := os.WriteFile(p, b, 0600); e != nil {
		msg(e.Error())
		return
	}
	for _, item := range []struct {
		name string
		im   *image.RGBA
	}{{"answer.png", answerImg}, {"rubric.png", rubricImg}} {
		path := filepath.Join(filepath.Dir(p), item.name)
		if item.im == nil {
			os.Remove(path)
			continue
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, item.im); err != nil {
			msg(err.Error())
			return
		}
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			msg(err.Error())
			return
		}
	}
	status("参考答案、评分细则及图片已保存")
}
func load() {
	b, e := os.ReadFile(configPath())
	if e == nil {
		var c cfg
		if json.Unmarshal(b, &c) == nil {
			if c.Mode >= 0 && c.Mode <= 2 {
				U("SendMessageW", h[idMode], 0x14e, uintptr(c.Mode), 0)
			}
			if _, err := parseMax(c.Max); err == nil {
				set(h[idMax], c.Max)
			}
			set(h[idStd], c.Standard)
			set(h[idRubric], c.Rubric)
			set(h[idEndpoint], c.Server)
		}
	}
	for _, item := range []struct {
		name    string
		target  **image.RGBA
		preview uintptr
	}{{"answer.png", &answerImg, answerPreview}, {"rubric.png", &rubricImg, rubricPreview}} {
		if f, e := os.Open(filepath.Join(filepath.Dir(configPath()), item.name)); e == nil {
			im, _, err := image.Decode(f)
			f.Close()
			if err == nil {
				*item.target = toRGBA(im)
				U("InvalidateRect", item.preview, 0, 1)
			}
		}
	}
}
func ui() {
	font = G("CreateFontW", uintptr(uint32(-int32(math.Max(11, math.Round(16*mainScale))))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, w("Microsoft YaHei UI"))
	titleFont = G("CreateFontW", uintptr(uint32(-int32(math.Max(14, math.Round(24*mainScale))))), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 5, 0, w("Microsoft YaHei UI"))
	bgBrush = G("CreateSolidBrush", 0x00f5f3ef)
	whiteBrush = G("CreateSolidBrush", 0x00ffffff)
	t := ctrl("STATIC", "知卷  /  连续智能阅卷", 14, 10, 270, 32, 0, 0)
	U("SendMessageW", t, 0x30, titleFont, 1)
	label("服务地址", 286, 14, 72)
	edit("", 358, 10, 174, 30, idEndpoint, 0x80)
	button("连接测试", 540, 10, 94, idSettings)

	label("评分模式", 14, 48, 76)
	ctrl("COMBOBOX", "", 92, 44, 360, 130, 0x10000|0x200000|3, idMode)
	for _, v := range []string{"云端 AI 手写/主观题", "本地单行 A-D 涂卡", "手动文字规则评分"} {
		U("SendMessageW", h[idMode], 0x143, 0, w(v))
	}
	U("SendMessageW", h[idMode], 0x14e, 0, 0)
	label("满分*", 475, 48, 54)
	edit("", 530, 44, 104, 30, idMax, 0x80)
	label("01  学生作答（每份试卷自动更新）", 14, 89, 420)
	button("框选屏幕", 14, 114, 190, idCapture)
	button("粘贴截图", 214, 114, 190, idPaste)
	button("导入图片", 414, 114, 220, idStudentOpen)
	preview = U("CreateWindowExW", 0, w("ZJPreview"), 0, 0x50800000, 14, sy(152), 620, sy(78), mainwin, 0, inst, 0)

	// Equal-width independent reference columns. Both persist until manually cleared.
	label("02  标准答案（评分后保留）", 14, 240, 305)
	label("03  评分细则（评分后保留）", 329, 240, 305)
	edit("", 14, 264, 305, 42, idStd, 0x1004|0x40|0x200000)
	edit("", 329, 264, 305, 42, idRubric, 0x1004|0x40|0x200000)
	button("粘贴图片", 14, 313, 97, idAnswerPaste)
	button("导入图片", 117, 313, 97, idAnswerOpen)
	button("清除图片", 220, 313, 99, idAnswerClear)
	button("粘贴图片", 329, 313, 97, idRubricPaste)
	button("导入图片", 432, 313, 97, idRubricOpen)
	button("清除图片", 535, 313, 99, idRubricClear)
	answerPreview = U("CreateWindowExW", 0, w("ZJPreview"), 0, 0x50800000, 14, sy(350), 305, sy(72), mainwin, 0, inst, 0)
	rubricPreview = U("CreateWindowExW", 0, w("ZJPreview"), 0, 0x50800000, 329, sy(350), 305, sy(72), mainwin, 0, inst, 0)

	label("04  连续阅卷", 14, 433, 200)
	ctrl("BUTTON", "持续框选：监测区域变化后自动评分下一份，不逐份确认", 14, 458, 620, 27, 0x10000|3, idContinuous)
	button("单次识别并评分", 14, 491, 145, idRun)
	button("开始持续阅卷", 169, 491, 180, idAutoStart)
	button("停止持续阅卷", 359, 491, 120, idAutoStop)
	button("立即评分区域", 489, 491, 145, idNext)
	button("取消本次AI请求", 14, 528, 160, idCancel)
	ctrl("STATIC", "就绪 · 设置答案和细则后开始", 185, 531, 449, 25, 0, idStatus)
	U("EnableWindow", h[idCancel], 0)

	label("05  识别结果与复核", 14, 568, 250)
	button("放大查看", 365, 563, 128, idReview)
	button("教师校准", 503, 563, 131, idCalibration)
	label("识别到的学生答案", 14, 602, 250)
	edit("", 14, 624, 620, 124, idAns, 0x1004|0x40|0x200000)
	label("建议分", 14, 760, 60)
	edit("", 78, 756, 150, 30, idScore, 0x80)
	button("复制分数", 244, 756, 145, idCopy)
	button("保存评分依据", 399, 756, 235, idSave)
	label("评分说明 / 扣分原因", 14, 792, 250)
	edit("", 14, 814, 620, 132, idFeedback, 0x1004|0x40|0x200000|0x800)
	// Larger text for the actual reading areas, independent of the compact controls.
	resultFont = G("CreateFontW", uintptr(uint32(-int32(math.Max(14, math.Round(22*mainScale))))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, w("Microsoft YaHei UI"))
	for _, id := range []int{idAns, idFeedback} {
		if resultFont != 0 {
			U("SendMessageW", h[id], 0x30, resultFont, 1)
		}
		U("SendMessageW", h[id], 0xd3, 3, uintptr(6|6<<16)) // EM_SETMARGINS
	}
	button("清除学生作答", 14, 956, 195, idClearStudent)
	button("清空本题全部设置", 219, 956, 195, idClearQuestion)
	button("载入演示", 424, 956, 210, idDemo)
	U("EnableWindow", h[idCopy], 0)
	for _, id := range []int{idMode, idMax, idRun, idStd, idRubric, idScore, idCancel, idEndpoint} {
		if h[id] == 0 {
			panic(fmt.Sprintf("缺少必需控件 %d", id))
		}
	}
	load()
	loadHistoryCount()
}
func toRGBA(im image.Image) *image.RGBA {
	r := im.Bounds()
	o := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			o.Set(x, y, im.At(x+r.Min.X, y+r.Min.Y))
		}
	}
	return o
}
func setAnswerImage(im *image.RGBA) {
	stopContinuous()
	clear()
	answerImg = im
	U("InvalidateRect", answerPreview, 0, 1)
	if im == nil {
		status("标准答案图片已清除")
	} else {
		status(fmt.Sprintf("标准答案图片已载入：%d × %d", im.Bounds().Dx(), im.Bounds().Dy()))
	}
}
func setRubric(im *image.RGBA) {
	stopContinuous()
	clear()
	rubricImg = im
	U("InvalidateRect", rubricPreview, 0, 1)
	if im == nil {
		status("评分细则图片已清除")
	} else {
		status(fmt.Sprintf("评分细则图片已载入：%d × %d", im.Bounds().Dx(), im.Bounds().Dy()))
	}
}
func pixels(dc, bm uintptr, ww, hh int) (*image.RGBA, error) {
	if ww < 1 || hh < 1 || ww > 12000 || hh > 12000 || int64(ww)*int64(hh) > 35000000 {
		return nil, fmt.Errorf("图片尺寸不支持")
	}
	b := make([]byte, ww*hh*4)
	info := bih{Size: 40, Width: int32(ww), Height: -int32(hh), Planes: 1, BitCount: 32}
	if G("GetDIBits", dc, bm, 0, uintptr(hh), &b[0], &info, 0) == 0 {
		return nil, fmt.Errorf("无法读取位图")
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+2], b[i+3] = b[i+2], b[i], 255
	}
	return &image.RGBA{Pix: b, Stride: ww * 4, Rect: image.Rect(0, 0, ww, hh)}, nil
}
func capture() (*image.RGBA, error) {
	ww, hh := int(U("GetSystemMetrics", 0)), int(U("GetSystemMetrics", 1))
	dc := U("GetDC", 0)
	if dc == 0 {
		return nil, fmt.Errorf("无法获取屏幕设备")
	}
	defer U("ReleaseDC", 0, dc)
	mem := G("CreateCompatibleDC", dc)
	if mem == 0 {
		return nil, fmt.Errorf("无法创建截图设备")
	}
	defer G("DeleteDC", mem)
	bm := G("CreateCompatibleBitmap", dc, uintptr(ww), uintptr(hh))
	if bm == 0 {
		return nil, fmt.Errorf("创建截图失败")
	}
	defer G("DeleteObject", bm)
	old := G("SelectObject", mem, bm)
	if old == 0 || old == ^uintptr(0) {
		return nil, fmt.Errorf("无法选择截图位图")
	}
	ok := G("BitBlt", mem, 0, 0, uintptr(ww), uintptr(hh), dc, 0, 0, 0x40cc0020)
	G("SelectObject", mem, old)
	if ok == 0 {
		return nil, fmt.Errorf("屏幕读取失败")
	}
	return pixels(dc, bm, ww, hh)
}
func updateImage(im *image.RGBA) {
	img = im
	clear()
	set(h[idAns], "")
	U("InvalidateRect", preview, 0, 1)
	status(fmt.Sprintf("截图已载入：%d × %d", im.Bounds().Dx(), im.Bounds().Dy()))
}
func paste(target int) {
	if busy {
		return
	}
	stopContinuous()
	if U("OpenClipboard", mainwin) == 0 {
		msg("剪贴板正忙，请重试")
		return
	}
	bm := U("GetClipboardData", 2)
	if bm == 0 {
		U("CloseClipboard")
		msg("剪贴板没有位图，请先使用 Win+Shift+S 截图")
		return
	}
	var b bitmap
	if G("GetObjectW", bm, unsafe.Sizeof(b), &b) == 0 {
		U("CloseClipboard")
		msg("无法读取剪贴板图片")
		return
	}
	dc := U("GetDC", 0)
	im, e := pixels(dc, bm, int(b.Width), int(b.Height))
	U("ReleaseDC", 0, dc)
	U("CloseClipboard")
	if e != nil {
		msg(e.Error())
		return
	}
	switch target {
	case 1:
		setAnswerImage(im)
	case 2:
		setRubric(im)
	default:
		updateImage(im)
	}
}
func draw(dc uintptr, im *image.RGBA, x, y, ww, hh int) {
	if im == nil || ww <= 0 || hh <= 0 {
		return
	}
	drawBGRA(dc, im, makeBGRA(im), x, y, ww, hh)
}
func makeBGRA(im *image.RGBA) []byte {
	b := append([]byte(nil), im.Pix...)
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+2] = b[i+2], b[i]
	}
	return b
}
func drawBGRA(dc uintptr, im *image.RGBA, b []byte, x, y, ww, hh int) {
	if dc == 0 || im == nil || len(b) == 0 || ww <= 0 || hh <= 0 {
		return
	}
	info := bih{Size: 40, Width: int32(im.Bounds().Dx()), Height: -int32(im.Bounds().Dy()), Planes: 1, BitCount: 32}
	G("SetStretchBltMode", dc, 4)
	G("StretchDIBits", dc, uintptr(x), uintptr(y), uintptr(ww), uintptr(hh), 0, 0, uintptr(info.Width), uintptr(-info.Height), &b[0], &info, 0, 0xcc0020)
}

func previewProc(a uintptr, m uint32, b, c uintptr) uintptr {
	if m == 15 {
		var p paint
		dc := U("BeginPaint", a, &p)
		var r rect
		U("GetClientRect", a, &r)
		U("FillRect", dc, &r, 6)
		im := img
		empty := "学生截图预览 · Ctrl+V"
		if a == answerPreview {
			im = answerImg
			empty = "标准答案图片 · 未载入"
		}
		if a == rubricPreview {
			im = rubricImg
			empty = "评分细则图片 · 未载入"
		}
		if im != nil {
			f := math.Min(float64(r.R)/float64(im.Bounds().Dx()), float64(r.B)/float64(im.Bounds().Dy()))
			ww, hh := int(float64(im.Bounds().Dx())*f), int(float64(im.Bounds().Dy())*f)
			draw(dc, im, (int(r.R)-ww)/2, (int(r.B)-hh)/2, ww, hh)
		} else {
			G("SelectObject", dc, font)
			G("SetTextColor", dc, 0x00776b59)
			G("SetBkMode", dc, 1)
			U("DrawTextW", dc, w(empty), ^uintptr(0), &r, 0x25)
		}
		U("EndPaint", a, &p)
		return 0
	}
	return U("DefWindowProcW", a, uintptr(m), b, c)
}
func selRect() image.Rectangle {
	return image.Rect(int(start.X), int(start.Y), int(end.X), int(end.Y)).Canon()
}
func pos(l uintptr) point { return point{int32(int16(l)), int32(int16(l >> 16))} }
func finish(crop bool) {
	if finishing {
		return
	}
	finishing = true
	defer func() { finishing = false }()
	wasDragging := dragging
	dragging = false
	if wasDragging {
		U("ReleaseCapture")
	}
	var selected *image.RGBA
	var selectedRect image.Rectangle
	if crop {
		selected, selectedRect = cropSelection(screen, selRect())
	}
	if overlay != 0 {
		U("DestroyWindow", overlay)
		overlay = 0
	}
	screen = nil
	screenBGRA = nil
	U("ShowWindow", mainwin, 5)
	U("SetForegroundWindow", mainwin)
	if selected != nil {
		updateImage(selected)
		if continuousArming {
			continuousArming = false
			startContinuous(selectedRect)
		}
	} else if continuousArming {
		continuousArming = false
		U("SendMessageW", h[idContinuous], 0xf1, 0, 0)
		status("已取消持续框选")
	}
}
func overlayProc(a uintptr, m uint32, b, c uintptr) uintptr {
	switch m {
	case 15:
		var p paint
		dc := U("BeginPaint", a, &p)
		if screen != nil {
			drawBGRA(dc, screen, screenBGRA, 0, 0, screen.Bounds().Dx(), screen.Bounds().Dy())
			if dragging {
				r := selRect()
				pen := G("CreatePen", 0, 3, 0x00ff7800)
				old := G("SelectObject", dc, pen)
				brush := G("SelectObject", dc, G("GetStockObject", 5))
				G("Rectangle", dc, uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Max.X), uintptr(r.Max.Y))
				G("SelectObject", dc, old)
				G("SelectObject", dc, brush)
				G("DeleteObject", pen)
			}
		}
		U("EndPaint", a, &p)
		return 0
	case 0x201:
		start = pos(c)
		end = start
		dragging = true
		U("SetCapture", a)
		return 0
	case 0x200:
		if dragging {
			end = pos(c)
			U("InvalidateRect", a, 0, 0)
		}
		return 0
	case 0x202:
		if dragging {
			end = pos(c)
			U("PostMessageW", mainwin, 0x8003, 1, 0)
		}
		return 0
	case 0x100:
		if b == 27 {
			U("PostMessageW", mainwin, 0x8003, 0, 0)
			return 0
		}
	case 0x204, 0x10:
		U("PostMessageW", mainwin, 0x8003, 0, 0)
		return 0
	}
	return U("DefWindowProcW", a, uintptr(m), b, c)
}
func selectScreen() {
	if busy || overlay != 0 {
		return
	}
	U("ShowWindow", mainwin, 0)
	if d := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmFlush"); d.Find() == nil {
		d.Call()
	}
	time.Sleep(150 * time.Millisecond)
	var e error
	screen, e = capture()
	if e != nil {
		finish(false)
		msg(e.Error())
		return
	}
	screenBGRA = makeBGRA(screen)
	overlay = U("CreateWindowExW", 8|0x80, w("ZJOverlay"), w("框选答案，Esc 取消"), uintptr(0x90000000), 0, 0, uintptr(screen.Bounds().Dx()), uintptr(screen.Bounds().Dy()), 0, 0, inst, 0)
	if overlay == 0 {
		finish(false)
		msg("无法打开框选窗口")
		return
	}
	U("SetForegroundWindow", overlay)
	U("SetFocus", overlay)
}

func clearStudent() {
	stopContinuous()
	img = nil
	set(h[idAns], "")
	clear()
	U("InvalidateRect", preview, 0, 1)
	status("当前学生作答已清除；标准答案和评分细则保留")
}
func clearQuestion() {
	set(h[idStd], "")
	set(h[idRubric], "")
	answerImg = nil
	rubricImg = nil
	U("InvalidateRect", answerPreview, 0, 1)
	U("InvalidateRect", rubricPreview, 0, 1)
	clearStudent()
	set(h[idMax], "")
	save()
	status("本题已清空并保存；请录入下一题满分及评分依据")
}
func startAutoSelection() {
	if continuousActive || continuousArming || apiTestBusy {
		return
	}
	if mode() != 0 {
		msg("持续自动阅卷请使用云端视觉模式")
		return
	}
	if _, err := maxScore(); err != nil {
		msg(err.Error())
		return
	}
	if strings.TrimSpace(get(h[idStd])+get(h[idRubric])) == "" && answerImg == nil && rubricImg == nil {
		msg("请先录入评分依据")
		return
	}
	if !privacyAccepted {
		if U("MessageBoxW", mainwin, w("持续阅卷会监测所选屏幕区域，并在内容变化稳定后自动把学生答案图片发送至阅卷服务及其视觉模型评分，可能产生费用。请确保所选区域不包含学生姓名、学号等个人信息，或先遮挡。每份试卷不会再逐份弹出确认。是否启动？"), w("持续阅卷隐私提示"), 0x24) != 6 {
			return
		}
		privacyAccepted = true
	}
	U("SendMessageW", h[idContinuous], 0xf1, 1, 0)
	continuousArming = true
	selectScreen()
}
func startContinuous(r image.Rectangle) {
	if r.Empty() {
		continuousArming = false
		return
	}
	roiRect = r
	if !positionAway(r) {
		stopContinuous()
		status("悬浮窗遮挡选区，请移动窗口后重新框选")
		return
	}
	continuousActive = true
	candidateHash = ""
	candidateCount = 0
	lastScoredHash = ""
	lastAttemptHash = ""
	U("SetTimer", mainwin, monitorTimerID, 650, 0)
	status("持续阅卷已启动：正在自动评分当前区域，之后检测到新答卷会自动继续")
	run(true)
}
func stopContinuous() {
	if mainwin != 0 {
		U("KillTimer", mainwin, monitorTimerID)
	}
	continuousActive = false
	continuousArming = false
	candidateHash = ""
	candidateCount = 0
	if h[idContinuous] != 0 {
		U("SendMessageW", h[idContinuous], 0xf1, 0, 0)
	}
	if h[idStatus] != 0 {
		status("持续阅卷已停止")
	}
}
func positionAway(r image.Rectangle) bool {
	var wr rect
	U("GetWindowRect", mainwin, &wr)
	if !r.Overlaps(image.Rect(int(wr.L), int(wr.T), int(wr.R), int(wr.B))) {
		return true
	}
	var work rect
	U("SystemParametersInfoW", 0x30, 0, &work, 0)
	ww, hh := int(wr.R-wr.L), int(wr.B-wr.T)
	for _, p := range []image.Point{{r.Max.X + 8, int(work.T)}, {r.Min.X - ww - 8, int(work.T)}, {int(work.L), r.Max.Y + 8}, {int(work.L), r.Min.Y - hh - 8}} {
		q := image.Rect(p.X, p.Y, p.X+ww, p.Y+hh)
		if q.In(image.Rect(int(work.L), int(work.T), int(work.R), int(work.B))) && !q.Overlaps(r) {
			U("SetWindowPos", mainwin, 0, uintptr(p.X), uintptr(p.Y), 0, 0, 0x15)
			return true
		}
	}
	return false
}
func captureRegion(r image.Rectangle) (*image.RGBA, error) {
	if r.Empty() || r.Dx() < 5 || r.Dy() < 5 {
		return nil, fmt.Errorf("持续监测区域无效")
	}
	dc := U("GetDC", 0)
	if dc == 0 {
		return nil, fmt.Errorf("无法读取屏幕")
	}
	defer U("ReleaseDC", 0, dc)
	mem := G("CreateCompatibleDC", dc)
	if mem == 0 {
		return nil, fmt.Errorf("创建截图设备失败")
	}
	defer G("DeleteDC", mem)
	bm := G("CreateCompatibleBitmap", dc, uintptr(r.Dx()), uintptr(r.Dy()))
	if bm == 0 {
		return nil, fmt.Errorf("创建监测截图失败")
	}
	defer G("DeleteObject", bm)
	old := G("SelectObject", mem, bm)
	if old == 0 || old == ^uintptr(0) {
		return nil, fmt.Errorf("无法选择截图位图")
	}
	ok := G("BitBlt", mem, 0, 0, uintptr(r.Dx()), uintptr(r.Dy()), dc, uintptr(r.Min.X), uintptr(r.Min.Y), 0x00cc0020)
	G("SelectObject", mem, old)
	if ok == 0 {
		return nil, fmt.Errorf("读取框选区域失败")
	}
	return pixels(dc, bm, r.Dx(), r.Dy())
}
func monitorTick() {
	if !continuousActive || busy || roiRect.Empty() || overlay != 0 || settingsWin != 0 || extraWin != 0 {
		return
	}
	var wr rect
	U("GetWindowRect", mainwin, &wr)
	if U("IsIconic", mainwin) == 0 && roiRect.Overlaps(image.Rect(int(wr.L), int(wr.T), int(wr.R), int(wr.B))) {
		status("持续监测暂停：请将悬浮窗移出选区")
		return
	}
	im, e := captureRegion(roiRect)
	if e != nil {
		status("持续监测失败：" + e.Error())
		return
	}
	hash := imageHash(im)
	if hash == lastScoredHash {
		candidateHash = ""
		candidateCount = 0
		return
	}
	now := time.Now()
	if hash != candidateHash {
		candidateHash = hash
		candidateCount = 1
		candidateSince = now
		return
	}
	candidateCount++
	if candidateCount < 3 || now.Sub(candidateSince) < 1200*time.Millisecond {
		return
	}
	if hash == lastAttemptHash && now.Sub(lastAttempt) < 10*time.Second {
		return
	}
	updateImage(im)
	run(true)
}
func historyPath() string { return filepath.Join(filepath.Dir(configPath()), "grades.csv") }
func loadHistoryCount() {
	f, e := os.Open(historyPath())
	if e != nil {
		return
	}
	defer f.Close()
	r := csv.NewReader(f)
	n := 0
	for {
		_, e := r.Read()
		if e != nil {
			break
		}
		n++
	}
	if n > 0 {
		historyCount = n - 1
	}
}
func appendHistory(r result) {
	path := historyPath()
	_, e := os.Stat(path)
	fresh := os.IsNotExist(e)
	f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if fresh {
		_ = w.Write([]string{"时间", "序号", "得分", "满分", "识别答案", "评分说明", "不确定"})
	}
	m, _ := maxScore()
	uncertain := "否"
	if r.Uncertain != nil && *r.Uncertain {
		uncertain = "是"
	}
	_ = w.Write([]string{time.Now().Format("2006-01-02 15:04:05"), strconv.Itoa(historyCount), strconv.FormatFloat(*r.Score, 'f', -1, 64), strconv.FormatFloat(m, 'f', -1, 64), r.Answer, r.Feedback, uncertain})
	w.Flush()
}

func norm(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(s, "−", "-")), ""))
}
func maxScore() (float64, error) {
	if h[idMax] == 0 {
		return 0, fmt.Errorf("内部错误：满分控件未创建")
	}
	return parseMax(get(h[idMax]))
}
func local(m float64) (result, error) {
	a := get(h[idAns])
	std := get(h[idStd])
	rules := strings.TrimSpace(get(h[idRubric]))
	s := 0.
	f := []string{}
	unc := false
	if mode() == 1 {
		if img == nil {
			return result{}, fmt.Errorf("请截取一行等距 A-D 涂卡区域（仅涂卡，不含题号）")
		}
		std = strings.ToUpper(strings.TrimSpace(std))
		if len(std) != 1 || !strings.Contains("ABCD", std) {
			return result{}, fmt.Errorf("请输入单个标准选项 A-D")
		}
		ww, hh := img.Bounds().Dx(), img.Bounds().Dy()
		if ww < 40 || hh < 10 {
			return result{}, fmt.Errorf("选区太小")
		}
		vals := make([]float64, 4)
		for i := 0; i < 4; i++ {
			x0, x1 := (i*ww)/4+ww/16, ((i+1)*ww)/4-ww/16
			y0, y1 := hh/4, hh-hh/4
			n, d := 0, 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
					if int(c.R)+int(c.G)+int(c.B) < 390 {
						d++
					}
					n++
				}
			}
			vals[i] = float64(d) / float64(n)
		}
		a = ""
		for i, v := range vals {
			if v >= 0.20 {
				a += string("ABCD"[i])
			}
		}
		unc = len(a) != 1
		if !unc && a == std {
			s = m
		}
		if unc {
			f = append(f, "空白、多涂或选区不清晰，必须人工核对")
		}
		f = append(f, fmt.Sprintf("各选项黑像素比例：%.0f%% / %.0f%% / %.0f%% / %.0f%%", 100*vals[0], 100*vals[1], 100*vals[2], 100*vals[3]))
	} else if rules == "" {
		if strings.TrimSpace(std) == "" {
			return result{}, fmt.Errorf("请填写标准答案")
		}
		if norm(a) != "" {
			for _, v := range strings.Split(std, "|") {
				if norm(a) == norm(v) {
					s = m
					break
				}
			}
		}
		f = append(f, "按文字完全匹配评分，等价答案可用 | 分隔；需人工复核。")
	} else {
		total := 0.
		for _, line := range strings.Split(rules, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			p := strings.SplitN(line, "|", 2)
			if len(p) != 2 {
				return result{}, fmt.Errorf("采分点格式：分值|关键词")
			}
			v, e := strconv.ParseFloat(strings.TrimSpace(p[0]), 64)
			kw := norm(p[1])
			if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || kw == "" {
				return result{}, fmt.Errorf("采分点格式或分值无效")
			}
			total += v
			if strings.Contains(norm(a), kw) {
				s += v
				f = append(f, fmt.Sprintf("+%g：%s", v, strings.TrimSpace(p[1])))
			} else {
				f = append(f, fmt.Sprintf("0/%g：%s", v, strings.TrimSpace(p[1])))
			}
		}
		if math.Abs(total-m) > 1e-6 {
			return result{}, fmt.Errorf("采分点分值之和必须等于满分")
		}
		f = append(f, "关键词匹配不是语义判断，请教师复核。")
	}
	return result{a, &s, strings.Join(f, "\r\n"), &unc, nil}, nil
}
func windowsLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}
func apply(r result) {
	U("KillTimer", mainwin, progressTimerID)
	busy = false
	cancelAI = nil
	U("EnableWindow", h[idCancel], 0)
	for _, id := range []int{idCapture, idPaste, idDemo, idRun, idMode, idMax, idStd, idRubric, idAns, idEndpoint, idSettings, idRubricPaste, idRubricOpen, idRubricClear, idStudentOpen, idAnswerPaste, idAnswerOpen, idAnswerClear, idSave, idAutoStart, idNext, idClearQuestion, idClearStudent, idCancel, idReview, idCalibration} {
		U("EnableWindow", h[id], 1)
	}
	U("EnableWindow", h[idAutoStop], 1)
	U("EnableWindow", h[idCancel], 0)
	if cancelRequested {
		cancelRequested = false
		status("本次 AI 请求已取消；评分依据和图片均已保留")
		return
	}
	if r.Err != nil {
		wasAuto := continuousActive
		stopContinuous()
		set(h[idFeedback], r.Err.Error())
		status("评分失败，已停止自动重试；请查看下方原因")
		if !wasAuto {
			msg(r.Err.Error())
		}
		return
	}
	set(h[idAns], windowsLines(r.Answer))
	set(h[idScore], strconv.FormatFloat(*r.Score, 'f', -1, 64))
	set(h[idFeedback], windowsLines(r.Feedback))
	valid = true
	U("EnableWindow", h[idCopy], 1)
	lastScoredHash = processingHash
	candidateHash = ""
	candidateCount = 0
	historyCount++
	appendHistory(r)
	if continuousActive {
		if current, e := captureRegion(roiRect); e == nil && imageHash(current) != processingHash {
			updateImage(current)
			status("上一份已保存；画面已变化，等待下一份稳定后自动评分")
			return
		}
		if *r.Uncertain {
			status(fmt.Sprintf("持续阅卷中 · 已完成 %d 份 · 当前结果不确定，建议复核", historyCount))
		} else {
			status(fmt.Sprintf("持续阅卷中 · 已完成 %d 份 · 等待下一份试卷", historyCount))
		}
	} else if *r.Uncertain {
		status("识别不确定：建议人工复核")
	} else {
		status("建议分已生成，请教师复核")
	}
}
func run(auto bool) {
	if busy || apiTestBusy {
		return
	}
	m, e := maxScore()
	if e != nil {
		if !auto {
			msg(e.Error())
		} else {
			stopContinuous()
			status(e.Error())
		}
		return
	}
	lastQuestionID = questionID(m, get(h[idStd]), get(h[idRubric]), answerImg, rubricImg)
	if mode() != 0 {
		if rubricImg != nil || answerImg != nil {
			if !auto {
				msg("本地规则模式不识别参考答案/评分细则图片，请切换云端视觉模型评分")
			}
			return
		}
		clear()
		r, e := local(m)
		if e != nil {
			if !auto {
				msg(e.Error())
			}
			status(e.Error())
			return
		}
		processingHash = imageHash(img)
		apply(r)
		return
	}
	endpoint := strings.TrimSpace(get(h[idEndpoint]))
	std, rules := get(h[idStd]), get(h[idRubric])
	if img == nil || endpoint == "" || (strings.TrimSpace(std+rules) == "" && answerImg == nil && rubricImg == nil) {
		if !auto {
			msg("请填写阅卷服务 HTTPS 地址，并提供学生作答、标准答案或评分细则")
		} else {
			stopContinuous()
			status("持续阅卷已暂停：缺少必要评分设置")
		}
		return
	}
	if !privacyAccepted {
		if U("MessageBoxW", mainwin, w("学生答案、标准答案和评分细则图片将发送至阅卷服务及其视觉模型服务商进行评分，可能产生费用。请先遮挡学生姓名、学号等个人信息，并确认已取得必要授权。是否继续？"), w("云端评分提示"), 0x24) != 6 {
			return
		}
		privacyAccepted = true
	}
	clear()
	busy = true
	processingHash = imageHash(img)
	lastAttemptHash = processingHash
	lastAttempt = time.Now()
	for _, id := range []int{idCapture, idPaste, idDemo, idRun, idMode, idMax, idStd, idRubric, idAns, idEndpoint, idSettings, idRubricPaste, idRubricOpen, idRubricClear, idStudentOpen, idAnswerPaste, idAnswerOpen, idAnswerClear, idSave, idAutoStart, idNext, idClearQuestion, idClearStudent, idCancel, idReview, idCalibration} {
		U("EnableWindow", h[id], 0)
	}
	U("EnableWindow", h[idAutoStop], 1)
	U("EnableWindow", h[idCancel], 1)
	status("正在联网评分（0 / 120 秒）…")
	U("SetTimer", mainwin, progressTimerID, 1000, 0)
	im, ai, ri := img, answerImg, rubricImg
	rules = withCalibration(rules, calibrationMap[lastQuestionID])
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	cancelAI = cancel
	cancelRequested = false
	go func() {
		r := managedGrade(ctx, im, ai, ri, endpoint, std, rules, m)
		cancel()
		resultCh <- r
		U("PostMessageW", mainwin, 0x8001, 0, 0)
	}()
}
func copyScore() {
	if !valid {
		return
	}
	m, e := maxScore()
	v, ee := strconv.ParseFloat(strings.TrimSpace(get(h[idScore])), 64)
	if e != nil || ee != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > m {
		msg("确认分必须在 0 到满分之间")
		return
	}
	if U("OpenClipboard", mainwin) == 0 {
		msg("剪贴板正忙")
		return
	}
	defer U("CloseClipboard")
	s, _ := syscall.UTF16FromString(strconv.FormatFloat(v, 'f', -1, 64))
	p := K("GlobalAlloc", 2, uintptr(len(s)*2))
	if p == 0 {
		msg("复制失败")
		return
	}
	q := K("GlobalLock", p)
	if q == 0 {
		K("GlobalFree", p)
		return
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(q)), len(s)), s)
	K("GlobalUnlock", p)
	U("EmptyClipboard")
	if U("SetClipboardData", 13, p) == 0 {
		K("GlobalFree", p)
		msg("复制失败")
		return
	}
	status("确认分已复制，可粘贴至阅卷系统")
}
func demo() {
	if busy {
		return
	}
	stopContinuous()
	img = nil
	answerImg = nil
	rubricImg = nil
	U("InvalidateRect", rubricPreview, 0, 1)
	U("InvalidateRect", answerPreview, 0, 1)
	U("InvalidateRect", preview, 0, 1)
	U("SendMessageW", h[idMode], 0x14e, 0, 0)
	set(h[idMax], "12")
	set(h[idStd], "f'(x)=2x-4；驻点 x=2；函数先减后增；最小值 f(2)=-1")
	set(h[idRubric], "3|求导正确\r\n3|驻点 x=2\r\n2|单调性分析\r\n4|最小值 -1")
	set(h[idAns], "")
	clear()
	status("演示标准已载入；导入学生答案后点击识别并评分")
}
func mainProc(a uintptr, m uint32, b, c uintptr) uintptr {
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
	case 0x111:
		id := int(b & 0xffff)
		notify := b >> 16 & 0xffff
		if notify == 0 {
			switch id {
			case idCapture:
				stopContinuous()
				selectScreen()
			case idPaste:
				paste(0)
			case idAnswerPaste:
				paste(1)
			case idRubricPaste:
				paste(2)
			case idRubricClear:
				setRubric(nil)
			case idAnswerClear:
				setAnswerImage(nil)
			case idRubricOpen:
				openImage(2)
			case idAnswerOpen:
				openImage(1)
			case idStudentOpen:
				openImage(0)
			case idSettings:
				showSettings()
			case idReview:
				showExtra("review")
			case idCalibration:
				showExtra("calibration")
			case idDemo:
				demo()
			case idRun:
				run(false)
			case idCopy:
				copyScore()
			case idSave:
				save()
			case idAutoStart:
				startAutoSelection()
			case idAutoStop:
				stopContinuous()
				if cancelAI != nil {
					cancelRequested = true
					cancelAI()
				}
			case idCancel:
				if cancelAI != nil {
					cancelRequested = true
					stopContinuous()
					status("正在取消本次请求…")
					cancelAI()
				}
			case idNext:
				if continuousActive {
					im, e := captureRegion(roiRect)
					if e != nil {
						msg(e.Error())
					} else {
						updateImage(im)
						run(true)
					}
				} else {
					msg("请先点击‘开始持续阅卷’并框选一次屏幕区域")
				}
			case idClearStudent:
				clearStudent()
			case idClearQuestion:
				clearQuestion()
			}
		}
		if id == idContinuous && notify == 0 {
			checked := U("SendMessageW", h[idContinuous], 0xf0, 0, 0) == 1
			if !checked && continuousActive {
				stopContinuous()
			}
		}
		if continuousActive && !busy && ((notify == 0x300 && (id == idMax || id == idStd || id == idRubric)) || (id == idMode && notify == 1)) {
			stopContinuous()
		}
		if valid && ((notify == 0x300 && (id == idMax || id == idStd || id == idRubric || id == idAns)) || (id == idMode && notify == 1)) {
			clear()
		}
		return 0
	case 0x8004:
		stopContinuous()
		status("窗口操作异常，已记录 Zhijuan-crash.txt")
		return 0
	case 0x8003:
		if overlay != 0 {
			finish(b == 1)
		}
		return 0
	case 0x8001:
		apply(<-resultCh)
		return 0
	case 0x8002:
		err := <-apiTestCh
		apiTestBusy = false
		U("EnableWindow", h[idSettings], 1)
		if err != nil {
			msg(err.Error())
		} else {
			msg("阅卷服务及空白图评分检测成功")
		}
		if err != nil {
			status("连接测试失败：" + err.Error())
		} else {
			status("测试图片评分成功（尚未验证实际阅卷）")
		}
		return 0
	case 0x113:
		if b == progressTimerID {
			if busy && !cancelRequested {
				status(fmt.Sprintf("正在联网评分（%d / 120 秒）…", int(time.Since(lastAttempt).Seconds())))
			}
			return 0
		}
		if b == monitorTimerID {
			monitorTick()
			return 0
		}
	case 0x10:
		stopContinuous()
		if cancelAI != nil {
			cancelAI()
		}
		U("DestroyWindow", a)
		return 0
	case 2:
		if resultFont != 0 {
			G("DeleteObject", resultFont)
			resultFont = 0
		}
		U("PostQuitMessage", 0)
		return 0
	}
	return U("DefWindowProcW", a, uintptr(m), b, c)
}
func guardCallback(f func(uintptr, uint32, uintptr, uintptr) uintptr) func(uintptr, uint32, uintptr, uintptr) uintptr {
	return func(a uintptr, m uint32, b, c uintptr) (ret uintptr) {
		defer func() {
			if e := recover(); e != nil {
				logCrash(e)
				if overlay != 0 {
					U("PostMessageW", mainwin, 0x8003, 0, 0)
				}
				U("PostMessageW", mainwin, 0x8004, 0, 0)
			}
		}()
		return f(a, m, b, c)
	}
}
func logCrash(e any) {
	if d, err := os.UserConfigDir(); err == nil {
		os.WriteFile(filepath.Join(d, "Zhijuan-crash.txt"), []byte(fmt.Sprint(e)+"\n"+string(debug.Stack())), 0600)
	}
}
func register(name string, proc uintptr, cursor int) {
	c := wc{Size: uint32(unsafe.Sizeof(wc{})), Proc: proc, Instance: inst, Cursor: U("LoadCursorW", 0, uintptr(cursor)), Background: 16, Class: w(name)}
	if U("RegisterClassExW", &c) == 0 {
		panic("窗口类注册失败：" + name)
	}
}
func main() {
	runtime.LockOSThread()
	defer func() {
		if e := recover(); e != nil {
			logCrash(e)
			msg(fmt.Sprint(e))
			if d, e2 := os.UserConfigDir(); e2 == nil {
				os.WriteFile(filepath.Join(d, "Zhijuan-startup-error.txt"), []byte(fmt.Sprint(e)), 0600)
			}
		}
	}()
	if p := u.NewProc("SetProcessDPIAware"); p.Find() == nil {
		p.Call()
	}
	inst = K("GetModuleHandleW", 0)
	register("ZJMain", syscall.NewCallback(guardCallback(mainProc)), 32512)
	register("ZJPreview", syscall.NewCallback(guardCallback(previewProc)), 32512)
	register("ZJOverlay", syscall.NewCallback(guardCallback(overlayProc)), 32515)

	register("ZJExtra", syscall.NewCallback(guardCallback(extraProc)), 32512)
	var work rect
	U("SystemParametersInfoW", 0x30, 0, &work, 0)
	wh := int(work.B - work.T)
	if wh > 0 && wh < 1042 {
		mainScale = math.Max(.48, float64(wh-55)/992)
	}
	mainwin = U("CreateWindowExW", 8, w("ZJMain"), w("知卷 · 免授权阅卷 V0.9.3"), 0x00ca0000, 80, 8, 670, sy(992)+45, 0, 0, inst, 0)
	if mainwin == 0 {
		panic("主窗口创建失败")
	}
	ui()
	U("ShowWindow", mainwin, 5)
	U("UpdateWindow", mainwin)
	var m message
	for {
		r := int32(U("GetMessageW", &m, 0, 0, 0))
		if r <= 0 {
			if r < 0 {
				panic("消息循环失败")
			}
			break
		}
		if settingsWin == 0 && extraWin == 0 && overlay == 0 && m.M == 0x100 && m.W == 86 && U("GetKeyState", 17)&0x8000 != 0 && U("IsClipboardFormatAvailable", 2) != 0 {
			focus := U("GetFocus")
			if focus == h[idRubric] || focus == h[idRubricPaste] {
				paste(2)
			} else if focus == h[idStd] || focus == h[idAnswerPaste] {
				paste(1)
			} else {
				paste(0)
			}
			continue
		}
		active := mainwin
		if overlay != 0 {
			active = overlay
		}
		if settingsWin != 0 {
			active = settingsWin
		}
		if extraWin != 0 {
			active = extraWin
		}
		if overlay != 0 || U("IsDialogMessageW", active, &m) == 0 {
			U("TranslateMessage", &m)
			U("DispatchMessageW", &m)
		}
	}
}

func showSettings() {
	if busy || apiTestBusy {
		return
	}
	stopContinuous()
	endpoint := strings.TrimSpace(get(h[idEndpoint]))
	if _, err := managedServerURL(endpoint); err != nil {
		msg(err.Error())
		return
	}
	apiTestBusy = true
	U("EnableWindow", h[idSettings], 0)
	status("正在检测阅卷服务（空白测试图，计入用量）…")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		apiTestCh <- managedTest(ctx, endpoint)
		U("PostMessageW", mainwin, 0x8002, 0, 0)
	}()
}

type drawItem struct {
	CtlType, CtlID, ItemID, Action, State uint32
	H, DC                                 uintptr
	R                                     rect
	Data                                  uintptr
}

func drawButton(c uintptr) uintptr {
	if c == 0 {
		return 0
	}
	d := (*drawItem)(unsafe.Pointer(c))
	if d.CtlType != 4 {
		return 0
	}
	r := d.R
	fill, fg := uintptr(0x00e6e9e9), uintptr(0x004b3824)
	if d.CtlID == idRun || d.CtlID == idSettingsOK {
		fill = 0x00a97818
		fg = 0xffffff
	}
	if d.State&4 != 0 {
		fill = 0x00e0e0e0
		fg = 0x00909090
	} else if d.State&1 != 0 {
		fill = 0x00c5d5db
		fg = 0x004b3824
	}
	br := G("CreateSolidBrush", fill)
	U("FillRect", d.DC, &r, bgBrush)
	old := G("SelectObject", d.DC, br)
	pen := G("SelectObject", d.DC, G("GetStockObject", 8))
	G("RoundRect", d.DC, uintptr(r.L), uintptr(r.T), uintptr(r.R), uintptr(r.B), 8, 8)
	G("SelectObject", d.DC, pen)
	G("SelectObject", d.DC, old)
	G("DeleteObject", br)
	G("SetBkMode", d.DC, 1)
	G("SetTextColor", d.DC, fg)
	G("SelectObject", d.DC, font)
	U("DrawTextW", d.DC, w(get(d.H)), ^uintptr(0), &r, 0x25)
	if d.State&0x10 != 0 {
		r.L += 3
		r.T += 3
		r.R -= 3
		r.B -= 3
		U("DrawFocusRect", d.DC, &r)
	}
	return 1
}

type openFileName struct {
	Size                                   uint32
	Owner, Instance                        uintptr
	Filter                                 *uint16
	CustomFilter                           uintptr
	MaxCustom, FilterIndex                 uint32
	File                                   *uint16
	MaxFile                                uint32
	FileTitle                              uintptr
	MaxFileTitle                           uint32
	InitialDir                             uintptr
	Title                                  *uint16
	Flags                                  uint32
	FileOffset, FileExtension              uint16
	DefExt, Data, Hook, Template, Reserved uintptr
	Reserved2, FlagsEx                     uint32
}

func openImage(target int) {
	if busy {
		return
	}
	stopContinuous()
	filter, _ := syscall.UTF16FromString("图片文件")
	filter = append(filter, []uint16{'*', '.', 'p', 'n', 'g', ';', '*', '.', 'j', 'p', 'g', ';', '*', '.', 'j', 'p', 'e', 'g', 0, 0}...)
	buf := make([]uint16, 32768)
	o := openFileName{Owner: mainwin, Filter: &filter[0], File: &buf[0], MaxFile: uint32(len(buf)), Title: w("选择图片"), Flags: 0x1000 | 0x800 | 0x80000}
	o.Size = uint32(unsafe.Sizeof(o))
	var pins runtime.Pinner
	pins.Pin(o.Filter)
	pins.Pin(o.File)
	pins.Pin(o.Title)
	defer pins.Unpin()
	if call(syscall.NewLazyDLL("comdlg32.dll"), "GetOpenFileNameW", &o) == 0 {
		return
	}
	runtime.KeepAlive(filter)
	runtime.KeepAlive(buf)
	f, e := os.Open(syscall.UTF16ToString(buf))
	if e != nil {
		msg(e.Error())
		return
	}
	defer f.Close()
	cfg, _, e := image.DecodeConfig(f)
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 12000 || cfg.Height > 12000 || int64(cfg.Width)*int64(cfg.Height) > 35000000 {
		msg("不支持的图片格式或尺寸，请使用 PNG/JPG")
		return
	}
	f.Seek(0, 0)
	im, _, e := image.Decode(f)
	if e != nil {
		msg(e.Error())
		return
	}
	switch target {
	case 1:
		setAnswerImage(toRGBA(im))
	case 2:
		setRubric(toRGBA(im))
	default:
		updateImage(toRGBA(im))
	}
}
