//go:build linux

package main

// overlay_native_linux.go —— 轻量原生框选覆盖层（X11/Xlib + XRender）。
//
// 不走 wgpu/GX 场景树，也不初始化 Rust 后端，因此 F1 框选不再付 ~1.7s 的
// GPU adapter 探测 + 字体 shaping 冷启动，实测降到毫秒级。
// PixPin 式视觉：抓屏快照做背景 → 全屏压暗 → 拖动时选区内实时恢复原亮度、
// 红色边框 + 跟手尺寸标签，任何 X11 环境（含 Xvfb）可用。

/*
#cgo linux LDFLAGS: -lX11 -lXrender
#define _GNU_SOURCE
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/cursorfont.h>
#include <X11/keysym.h>
#include <X11/extensions/Xrender.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <unistd.h>

// 全屏重绘：快照背景 + 半透明压暗（alpha≈50%）。
static void pin_repaint_dim(Display *d, Window win, GC gc, XImage *img,
                            Picture pic, int sw, int sh) {
    XPutImage(d, win, gc, img, 0, 0, 0, 0, sw, sh);
    XRenderColor dim = {0, 0, 0, 0x8000};
    XRenderFillRectangle(d, PictOpOver, pic, &dim, 0, 0, sw, sh);
    XFlush(d);
}

// 选区高亮重绘：亮区恢复原亮度 + 红边框 + 尺寸标签。
static void pin_repaint_region(Display *d, Window win, GC gc, GC gcx,
                               XImage *img, Picture pic,
                               int sw, int sh, int x0, int y0, int x1, int y1) {
    int rx = x0 < x1 ? x0 : x1, ry = y0 < y1 ? y0 : y1;
    int rw = abs(x1 - x0), rh = abs(y1 - y0);
    pin_repaint_dim(d, win, gc, img, pic, sw, sh);
    if (rw > 1 && rh > 1)
        XPutImage(d, win, gc, img, rx, ry, rx, ry, rw, rh);
    XSetForeground(d, gcx, 0xFF3B30UL);
    XSetLineAttributes(d, gcx, 2, LineSolid, CapButt, JoinMiter);
    XDrawRectangle(d, win, gcx, rx, ry, rw, rh);
    // 尺寸标签：黑底白字，跟随右下角，越界时收到屏幕内。
    char label[32];
    snprintf(label, sizeof label, "%dx%d", rw, rh);
    int tw = strlen(label) * 7 + 10;
    int lx = rx + rw - tw - 4; if (lx < 4) lx = rx + 4;
    int ly = ry + rh + 6;      if (ly + 18 > sh) ly = ry - 22;
    if (ly < 4) ly = 4;
    XSetForeground(d, gcx, 0x1C1C1EUL);
    XFillRectangle(d, win, gcx, lx, ly, tw, 18);
    XSetForeground(d, gcx, 0xFFFFFFUL);
    XDrawString(d, win, gcx, lx + 5, ly + 13, label, strlen(label));
    XFlush(d);
}

// 返回 1=完成框选（填充 x/y/w/h），0=Esc 取消，-1=初始化失败（调用方回退 GX 覆盖层）。
static int pin_x11_select(int *rx, int *ry, int *rw, int *rh) {
    Display *d = XOpenDisplay(NULL);
    if (!d) return -1;
    int screen = XDefaultScreen(d);
    Window root = XRootWindow(d, screen);
    int sw = XDisplayWidth(d, screen);
    int sh = XDisplayHeight(d, screen);

    // 临时隐藏其他 Pin 窗口（常驻工具条等）：框选期间不参与画面，
    // 选完再恢复。按 WM_CLASS / 窗口名匹配 "pin"。
    Window victims[64]; int nv = 0;
    {
        Window r, p, *kids = NULL; unsigned nk = 0;
        if (XQueryTree(d, root, &r, &p, &kids, &nk) && kids) {
            for (unsigned i = 0; i < nk && nv < 64; i++) {
                XClassHint ch;
                char *nm = NULL;
                int hit = 0;
                if (XGetClassHint(d, kids[i], &ch)) {
                    if ((ch.res_class && strcasestr(ch.res_class, "pin")) ||
                        (ch.res_name && strcasestr(ch.res_name, "pin"))) hit = 1;
                    XFree(ch.res_name); if (ch.res_class) XFree(ch.res_class);
                }
                if (!hit && XFetchName(d, kids[i], &nm)) {
                    if (nm && strstr(nm, "Pin")) hit = 1;
                    if (nm) XFree(nm);
                }
                if (hit) {
                    XWindowAttributes at;
                    if (XGetWindowAttributes(d, kids[i], &at) && at.map_state == IsViewable) {
                        victims[nv++] = kids[i];
                        XUnmapWindow(d, kids[i]);
                    }
                }
            }
            XFree(kids);
        }
        XFlush(d);
        usleep(60000); // 等 X server 完成 Unmap，避免拍进快照
    }

    // 抓桌面快照做背景（这样压暗后仍能看到内容，选区内可恢复原亮度）。
    XImage *img = XGetImage(d, root, 0, 0, sw, sh, AllPlanes, ZPixmap);
    if (!img) { XCloseDisplay(d); return -1; }

    XSetWindowAttributes wa;
    wa.override_redirect = True;
    wa.background_pixmap = None;
    wa.event_mask = ButtonPressMask | ButtonReleaseMask | PointerMotionMask
                  | KeyPressMask | ExposureMask;
    Window win = XCreateWindow(d, root, 0, 0, sw, sh, 0, CopyFromParent,
        InputOutput, CopyFromParent,
        CWOverrideRedirect | CWBackPixel | CWEventMask, &wa);
    if (!win) { XDestroyImage(img); XCloseDisplay(d); return -1; }

    GC gc = XCreateGC(d, win, 0, NULL);   // 快照/文本
    GC gcx = XCreateGC(d, win, 0, NULL);  // 边框/标签
    XRenderPictFormat *fmt =
        XRenderFindVisualFormat(d, DefaultVisual(d, screen));
    Picture pic = XRenderCreatePicture(d, win, fmt, 0, NULL);

    XMapRaised(d, win);
    XFlush(d);
    Cursor cur = XCreateFontCursor(d, XC_crosshair);
    XDefineCursor(d, win, cur);
    if (XGrabPointer(d, win, True, ButtonPressMask | ButtonReleaseMask | PointerMotionMask,
        GrabModeAsync, GrabModeAsync, root, cur, CurrentTime) != GrabSuccess) {
        XFreeCursor(d, cur); XFreeGC(d, gc); XFreeGC(d, gcx);
        XRenderFreePicture(d, pic); XDestroyImage(img);
        XDestroyWindow(d, win); XCloseDisplay(d);
        return -1;
    }
    XGrabKeyboard(d, win, True, GrabModeAsync, GrabModeAsync, CurrentTime);
    pin_repaint_dim(d, win, gc, img, pic, sw, sh);

    int x0 = 0, y0 = 0, x1 = 0, y1 = 0, dragging = 0;
    int result = 0;
    XEvent ev;
    for (;;) {
        XNextEvent(d, &ev);
        if (ev.type == Expose && ev.xexpose.count == 0) {
            if (dragging)
                pin_repaint_region(d, win, gc, gcx, img, pic, sw, sh, x0, y0, x1, y1);
            else
                pin_repaint_dim(d, win, gc, img, pic, sw, sh);
        } else if (ev.type == ButtonPress && ev.xbutton.button == Button1) {
            dragging = 1;
            x0 = x1 = ev.xbutton.x; y0 = y1 = ev.xbutton.y;
        } else if (ev.type == MotionNotify && dragging) {
            x1 = ev.xmotion.x; y1 = ev.xmotion.y;
            pin_repaint_region(d, win, gc, gcx, img, pic, sw, sh, x0, y0, x1, y1);
        } else if (ev.type == ButtonRelease && ev.xbutton.button == Button1 && dragging) {
            dragging = 0;
            x1 = ev.xbutton.x; y1 = ev.xbutton.y;
            int fw = abs(x1 - x0), fh = abs(y1 - y0);
            if (fw >= 4 && fh >= 4) {
                // 松手后保留最终状态 ~60ms，让用户看到落框效果；
                // 更长会直接拖慢「松手→编辑器弹出」的体感延迟。
                pin_repaint_region(d, win, gc, gcx, img, pic, sw, sh, x0, y0, x1, y1);
                usleep(60000);
                *rx = x0 < x1 ? x0 : x1;
                *ry = y0 < y1 ? y0 : y1;
                *rw = fw; *rh = fh;
                result = 1;
            }
            break;
        } else if (ev.type == KeyPress) {
            KeySym ks = XLookupKeysym(&ev.xkey, 0);
            if (ks == XK_Escape) { result = 0; break; }
        }
    }
    XUngrabKeyboard(d, CurrentTime);
    XUngrabPointer(d, CurrentTime);
    // 恢复框选前隐藏的 Pin 窗口。
    for (int i = 0; i < nv; i++) XMapWindow(d, victims[i]);
    XFlush(d);
    XFreeCursor(d, cur);
    XFreeGC(d, gc); XFreeGC(d, gcx);
    XRenderFreePicture(d, pic);
    XDestroyImage(img);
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
