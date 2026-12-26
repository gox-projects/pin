//go:build linux

package main

// overlay_native_linux.go —— 轻量原生框选覆盖层（X11/Xlib）。
//
// 不走 wgpu/GX 场景树，也不初始化 Rust 后端，因此 F1 框选不再付 ~1.7s 的
// GPU adapter 探测 + 字体 shaping 冷启动，实测降到毫秒级。
// 全屏 override_redirect 透明窗口 + XOR 矩形绘制，任何 X11 环境（含 Xvfb）可用。

/*
#cgo linux LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/cursorfont.h>
#include <X11/keysym.h>
#include <stdlib.h>

// 返回 1=完成框选（填充 x/y/w/h），0=Esc 取消，-1=初始化失败（调用方回退 GX 覆盖层）。
static int pin_x11_select(int *rx, int *ry, int *rw, int *rh) {
    Display *d = XOpenDisplay(NULL);
    if (!d) return -1;
    int screen = XDefaultScreen(d);
    Window root = XRootWindow(d, screen);
    int sw = XDisplayWidth(d, screen);
    int sh = XDisplayHeight(d, screen);

    XSetWindowAttributes wa;
    wa.override_redirect = True;
    wa.background_pixmap = ParentRelative;
    wa.event_mask = ButtonPressMask | ButtonReleaseMask | PointerMotionMask | KeyPressMask | ExposureMask;
    Window win = XCreateWindow(d, root, 0, 0, sw, sh, 0, CopyFromParent,
        InputOutput, CopyFromParent, CWOverrideRedirect | CWBackPixmap | CWEventMask, &wa);
    if (!win) { XCloseDisplay(d); return -1; }

    GC gc = XCreateGC(d, win, 0, NULL);
    XSetFunction(d, gc, GXxor);
    XSetForeground(d, gc, 0x00ccff00UL);
    XSetLineAttributes(d, gc, 2, LineSolid, CapButt, JoinMiter);

    XMapRaised(d, win);
    XFlush(d);
    Cursor cur = XCreateFontCursor(d, XC_crosshair);
    XDefineCursor(d, win, cur);
    if (XGrabPointer(d, win, True, ButtonPressMask | ButtonReleaseMask | PointerMotionMask,
        GrabModeAsync, GrabModeAsync, root, cur, CurrentTime) != GrabSuccess) {
        XFreeCursor(d, cur); XFreeGC(d, gc); XDestroyWindow(d, win); XCloseDisplay(d);
        return -1;
    }
    XGrabKeyboard(d, win, True, GrabModeAsync, GrabModeAsync, CurrentTime);

    int x0 = 0, y0 = 0, x1 = 0, y1 = 0, dragging = 0, drawn = 0;
    int result = 0;
    XEvent ev;
    for (;;) {
        XNextEvent(d, &ev);
        if (ev.type == ButtonPress && ev.xbutton.button == Button1) {
            dragging = 1; drawn = 0;
            x0 = x1 = ev.xbutton.x; y0 = y1 = ev.xbutton.y;
        } else if (ev.type == MotionNotify && dragging) {
            if (drawn) XDrawRectangle(d, win, gc, x0 < x1 ? x0 : x1, y0 < y1 ? y0 : y1,
                abs(x1 - x0), abs(y1 - y0));
            x1 = ev.xmotion.x; y1 = ev.xmotion.y;
            XDrawRectangle(d, win, gc, x0 < x1 ? x0 : x1, y0 < y1 ? y0 : y1,
                abs(x1 - x0), abs(y1 - y0));
            drawn = 1;
            XFlush(d);
        } else if (ev.type == ButtonRelease && ev.xbutton.button == Button1 && dragging) {
            dragging = 0;
            if (drawn) XDrawRectangle(d, win, gc, x0 < x1 ? x0 : x1, y0 < y1 ? y0 : y1,
                abs(x1 - x0), abs(y1 - y0));
            x1 = ev.xbutton.x; y1 = ev.xbutton.y;
            *rx = x0 < x1 ? x0 : x1;
            *ry = y0 < y1 ? y0 : y1;
            *rw = abs(x1 - x0);
            *rh = abs(y1 - y0);
            result = 1;
            break;
        } else if (ev.type == KeyPress) {
            KeySym ks = XLookupKeysym(&ev.xkey, 0);
            if (ks == XK_Escape) { result = 0; break; }
        }
    }
    XUngrabKeyboard(d, CurrentTime);
    XUngrabPointer(d, CurrentTime);
    XFreeCursor(d, cur);
    XFreeGC(d, gc);
    XDestroyWindow(d, win);
    XCloseDisplay(d);
    return result;
}
*/
import "C"

import (
	"encoding/json"
	"os"
)

// runOverlayNative 用原生 X11 完成框选；返回 true 表示已处理（含取消），
// 返回 false 表示环境不可用，调用方回退到 GX 覆盖层。
func runOverlayNative(outPath string) bool {
	var x, y, w, h C.int
	rc := C.pin_x11_select(&x, &y, &w, &h)
	if rc < 0 {
		return false
	}
	if rc == 1 && w >= 4 && h >= 4 {
		b, _ := json.Marshal(regionResult{X: int(x), Y: int(y), W: int(w), H: int(h)})
		_ = os.WriteFile(outPath, b, 0o644)
	}
	return true
}
