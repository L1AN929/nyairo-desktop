package main

// 原生窗口外观：深色/浅色 DWM 边框、系统菜单主题与窗口底色画刷，消除启动与缩放白闪。

import (
	"log"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dwmapi              = windows.NewLazySystemDLL("dwmapi.dll")
	user32              = windows.NewLazySystemDLL("user32.dll")
	gdi32               = windows.NewLazySystemDLL("gdi32.dll")
	procDwmSetAttr      = dwmapi.NewProc("DwmSetWindowAttribute")
	procCreateSolidBr   = gdi32.NewProc("CreateSolidBrush")
	procSetClassLongPtr = user32.NewProc("SetClassLongPtrW")

	brushOnce  sync.Once
	darkBrush  uintptr
	lightBrush uintptr
)

// 颜色是 COLORREF：0x00BBGGRR。同步暖石墨/纸白表面：
// 深色 #1a1a1e → 0x001E1A1A，细边框 #2f2f35 → 0x00352F2F，字色 #ededf1 → 0x00F1EDED
// 浅色 #f5f5f7 → 0x00F7F5F5，细边框 #dfdfe5 → 0x00E5DFDF，字色 #1c1c21 → 0x00211C1C
const (
	colorDarkCaption         = 0x001E1A1A
	colorDarkBorder          = 0x00352F2F
	colorDarkText            = 0x00F1EDED
	colorLightCaption        = 0x00F7F5F5
	colorLightBorder         = 0x00E5DFDF
	colorLightText           = 0x00211C1C
	colorDarkBedtimeCaption  = 0x00151A21 // #211a15
	colorDarkBedtimeBorder   = 0x002C435C // #5c432c 深胡桃木熄灯边框
	colorLightBedtimeCaption = 0x00DCE5ED // #ede5dc
	colorLightBedtimeBorder  = 0x004F6B8C // #8c6b4f 浅色温润胡桃木边框

	gclpHbrBackground = ^uintptr(9) // -10 (GCLP_HBRBACKGROUND)
)

var (
	themeStateMu     sync.Mutex
	curThemeLight    bool
	curBedtimeBorder bool
)

const (
	dwmUseDarkMode    = 20 // Win10 2004+
	dwmUseDarkModeOld = 19 // 更早的 Win10
	dwmBorderColor    = 34
	dwmCaptionColor   = 35 // Win11
	dwmTextColor      = 36
)

func ensureThemeBrushes() {
	brushOnce.Do(func() {
		darkBrush, _, _ = procCreateSolidBr.Call(colorDarkCaption)
		lightBrush, _, _ = procCreateSolidBr.Call(colorLightCaption)
	})
}

// applyDarkTitleBar 在窗口创建后调用（默认深色）。
func applyDarkTitleBar(hwnd unsafe.Pointer) {
	applyWindowTheme(hwnd, false)
}

func effectiveDwmColorsLocked() (capCol, borderCol, textCol int32, useDarkMode int32, useLightBrush bool) {
	if curThemeLight {
		useDarkMode = 0
		useLightBrush = true
		textCol = int32(colorLightText)
		if curBedtimeBorder {
			capCol = int32(colorLightBedtimeCaption)
			borderCol = int32(colorLightBedtimeBorder)
		} else {
			capCol = int32(colorLightCaption)
			borderCol = int32(colorLightBorder)
		}
		return
	}
	useDarkMode = 1
	useLightBrush = false
	textCol = int32(colorDarkText)
	if curBedtimeBorder {
		capCol = int32(colorDarkBedtimeCaption)
		borderCol = int32(colorDarkBedtimeBorder)
	} else {
		capCol = int32(colorDarkCaption)
		borderCol = int32(colorDarkBorder)
	}
	return
}

func applyEffectiveDwmColorsLocked(hwnd unsafe.Pointer) (capCol, borderCol int32) {
	capCol, borderCol, textCol, on, useLightBrush := effectiveDwmColorsLocked()
	if hwnd == nil {
		return capCol, borderCol
	}
	h := uintptr(hwnd)
	ensureThemeBrushes()

	brush := darkBrush
	if useLightBrush {
		brush = lightBrush
	}
	if brush != 0 {
		procSetClassLongPtr.Call(h, gclpHbrBackground, brush)
	}

	if r, _, _ := procDwmSetAttr.Call(h, dwmUseDarkMode,
		uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on)); r != 0 {
		procDwmSetAttr.Call(h, dwmUseDarkModeOld,
			uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on))
	}

	procDwmSetAttr.Call(h, dwmCaptionColor,
		uintptr(unsafe.Pointer(&capCol)), unsafe.Sizeof(capCol))
	procDwmSetAttr.Call(h, dwmBorderColor,
		uintptr(unsafe.Pointer(&borderCol)), unsafe.Sizeof(borderCol))
	procDwmSetAttr.Call(h, dwmTextColor,
		uintptr(unsafe.Pointer(&textCol)), unsafe.Sizeof(textCol))
	return capCol, borderCol
}

// applyWindowTheme 同步原生窗口边框、类背景画刷与系统菜单的深浅色。
func applyWindowTheme(hwnd unsafe.Pointer, light bool) {
	themeStateMu.Lock()
	curThemeLight = light
	bedtime := curBedtimeBorder
	applyEffectiveDwmColorsLocked(hwnd)
	themeStateMu.Unlock()

	if hwnd != nil {
		log.Printf("appearance: window theme applied (light=%v bedtime=%v)", light, bedtime)
	}
}

// setWindowBedtimeTint 切换或恢复深胡桃木熄灯 1px DWM 边框着色（hwnd 为 nil 时仅更新线程安全状态）。
func setWindowBedtimeTint(hwnd unsafe.Pointer, active bool) (capCol, borderCol int32) {
	themeStateMu.Lock()
	curBedtimeBorder = active
	light := curThemeLight
	capCol, borderCol = applyEffectiveDwmColorsLocked(hwnd)
	themeStateMu.Unlock()

	if hwnd != nil {
		log.Printf("appearance: bedtime border tint updated (active=%v light=%v)", active, light)
	}
	return capCol, borderCol
}

func getWindowThemeState() (light bool, bedtime bool, capCol int32, borderCol int32) {
	themeStateMu.Lock()
	defer themeStateMu.Unlock()
	capCol, borderCol, _, _, _ = effectiveDwmColorsLocked()
	return curThemeLight, curBedtimeBorder, capCol, borderCol
}
