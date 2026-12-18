//go:build !linux

package system

func readDiskUsage(path string) (totalGB, usedGB, pct float64) {
	return 0, 0, 0
}
