//go:build !windows

package diskwarden

import (
	"math"
	"syscall"
)

func getDiskUsage(targetPath string) (FilesystemStats, error) {
	mount := "/"
	var stat syscall.Statfs_t
	if err := syscall.Statfs(mount, &stat); err != nil {
		if err2 := syscall.Statfs(targetPath, &stat); err2 != nil {
			return FilesystemStats{}, err
		}
		mount = targetPath
	}

	bsize := uint64(stat.Bsize)
	total := stat.Blocks * bsize
	free := stat.Bavail * bsize
	used := uint64(0)
	if total >= stat.Bfree*bsize {
		used = total - (stat.Bfree * bsize)
	}

	const gb = 1024.0 * 1024.0 * 1024.0
	usedPct := 0.0
	if total > 0 {
		usedPct = math.Round((float64(used)/float64(total))*1000) / 10
	}

	return FilesystemStats{
		Mount:       mount,
		TotalBytes:  int64(total),
		UsedBytes:   int64(used),
		FreeBytes:   int64(free),
		TotalGB:     math.Round((float64(total)/gb)*100) / 100,
		UsedGB:      math.Round((float64(used)/gb)*100) / 100,
		FreeGB:      math.Round((float64(free)/gb)*100) / 100,
		UsedPercent: usedPct,
	}, nil
}
