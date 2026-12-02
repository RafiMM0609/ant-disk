//go:build windows

package diskwarden

import (
	"math"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	getDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
)

func getDiskUsage(targetPath string) (FilesystemStats, error) {
	vol := filepath.VolumeName(targetPath)
	if vol == "" {
		vol = "C:"
	}
	mount := vol + `\`

	ptr, err := syscall.UTF16PtrFromString(mount)
	if err != nil {
		return FilesystemStats{}, err
	}

	var freeBytesAvailable, totalBytes, totalFreeBytes uint64
	r1, _, callErr := getDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeBytesAvailable)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFreeBytes)),
	)
	if r1 == 0 {
		return FilesystemStats{}, callErr
	}

	used := uint64(0)
	if totalBytes >= totalFreeBytes {
		used = totalBytes - totalFreeBytes
	}

	const gb = 1024.0 * 1024.0 * 1024.0
	usedPct := 0.0
	if totalBytes > 0 {
		usedPct = math.Round((float64(used)/float64(totalBytes))*1000) / 10
	}

	return FilesystemStats{
		Mount:       mount,
		TotalBytes:  int64(totalBytes),
		UsedBytes:   int64(used),
		FreeBytes:   int64(freeBytesAvailable),
		TotalGB:     math.Round((float64(totalBytes)/gb)*100) / 100,
		UsedGB:      math.Round((float64(used)/gb)*100) / 100,
		FreeGB:      math.Round((float64(freeBytesAvailable)/gb)*100) / 100,
		UsedPercent: usedPct,
	}, nil
}
