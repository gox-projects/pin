//go:build !linux

package main

// runOverlayNative 非 Linux 平台暂不使用原生覆盖层，回退到 GX 场景树覆盖层。
func runOverlayNative(outPath string) bool { return false }
