//go:build linux

package main

import "os"

// traySupported 检查 Linux 系统是否安装了 appindicator 运行库。
// 缺失时跳过托盘注册，避免 libappindicator-sys dlopen 失败打 panic 日志。
func traySupported() bool {
	paths := []string{
		"/usr/lib/x86_64-linux-gnu/libayatana-appindicator3.so.1",
		"/usr/lib/x86_64-linux-gnu/libappindicator3.so.1",
		"/usr/lib/aarch64-linux-gnu/libayatana-appindicator3.so.1",
		"/usr/lib/aarch64-linux-gnu/libappindicator3.so.1",
		"/usr/lib/libayatana-appindicator3.so.1",
		"/usr/lib/libappindicator3.so.1",
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}
