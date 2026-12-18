//go:build linux

package system

import "syscall"

func readDiskUsage(path string) (totalGB, usedGB, pct float64) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, 0
	}
	total := float64(stat.Blocks) * float64(stat.Bsize)
	free := float64(stat.Bavail) * float64(stat.Bsize)
	used := total - free
	if total == 0 {
		return 0, 0, 0
	}
	const gb = 1024 * 1024 * 1024
	return total / gb, used / gb, (used / total) * 100
}
