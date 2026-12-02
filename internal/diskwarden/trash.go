package diskwarden

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// IsTrashPath returns true if target is the user's system Trash directory itself.
func IsTrashPath(target, homeDir string) bool {
	cleanTarget := filepath.Clean(target)
	switch runtime.GOOS {
	case "darwin":
		return cleanTarget == filepath.Join(homeDir, ".Trash")
	case "linux":
		xdg := os.Getenv("XDG_DATA_HOME")
		if xdg == "" {
			xdg = filepath.Join(homeDir, ".local", "share")
		}
		return cleanTarget == filepath.Join(xdg, "Trash")
	default:
		return false
	}
}

// MoveToTrash moves a file or directory to the OS Trash / Recycle Bin.
func MoveToTrash(target, homeDir string) error {
	switch runtime.GOOS {
	case "windows":
		return moveToTrashWindows(target)
	case "darwin":
		return moveToTrashDarwin(target, homeDir)
	default:
		return moveToTrashFreeDesktop(target, homeDir)
	}
}

func uniqueDestName(dir, base string) string {
	candidate := base
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; ; i++ {
		if _, err := os.Lstat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d%s", stem, i, ext)
	}
}

// moveToTrashFreeDesktop implements the FreeDesktop.org Trash specification.
func moveToTrashFreeDesktop(target, homeDir string) error {
	xdgData := os.Getenv("XDG_DATA_HOME")
	if xdgData == "" {
		xdgData = filepath.Join(homeDir, ".local", "share")
	}
	trashRoot := filepath.Join(xdgData, "Trash")
	filesDir := filepath.Join(trashRoot, "files")
	infoDir := filepath.Join(trashRoot, "info")

	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		return fmt.Errorf("failed to create Trash files dir: %w", err)
	}
	if err := os.MkdirAll(infoDir, 0o700); err != nil {
		return fmt.Errorf("failed to create Trash info dir: %w", err)
	}

	destName := uniqueDestName(filesDir, filepath.Base(target))
	destFile := filepath.Join(filesDir, destName)
	infoFile := filepath.Join(infoDir, destName+".trashinfo")

	// Percent-encode path segments per FreeDesktop Trash spec
	segments := strings.Split(target, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	encodedPath := strings.Join(segments, "/")
	trashInfo := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		encodedPath, time.Now().Format("2006-01-02T15:04:05"))

	if err := os.WriteFile(infoFile, []byte(trashInfo), 0o600); err != nil {
		return fmt.Errorf("failed to write trashinfo: %w", err)
	}

	if err := os.Rename(target, destFile); err != nil {
		_ = os.Remove(infoFile)
		// Fallback to gio trash if available (handles cross-device moves)
		if gioPath, lookErr := exec.LookPath("gio"); lookErr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if out, gioErr := exec.CommandContext(ctx, gioPath, "trash", target).CombinedOutput(); gioErr == nil {
				return nil
			} else {
				return fmt.Errorf("trash move failed (%v): %s", err, strings.TrimSpace(string(out)))
			}
		}
		return fmt.Errorf("could not move to Trash (%w); try Permanent Delete instead", err)
	}
	return nil
}

func moveToTrashDarwin(target, homeDir string) error {
	trashDir := filepath.Join(homeDir, ".Trash")
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		return fmt.Errorf("failed to access ~/.Trash: %w", err)
	}
	destName := uniqueDestName(trashDir, filepath.Base(target))
	destPath := filepath.Join(trashDir, destName)
	if err := os.Rename(target, destPath); err != nil {
		return fmt.Errorf("could not move to Trash (%w); try Permanent Delete instead", err)
	}
	return nil
}

func moveToTrashWindows(target string) error {
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	script := `Add-Type -AssemblyName Microsoft.VisualBasic; `
	if info.IsDir() {
		script += `[Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory($env:ANT_DISK_TRASH_PATH, 'OnlyErrorDialogs', 'SendToRecycleBin')`
	} else {
		script += `[Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($env:ANT_DISK_TRASH_PATH, 'OnlyErrorDialogs', 'SendToRecycleBin')`
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "ANT_DISK_TRASH_PATH="+target)
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return fmt.Errorf("failed to send to Recycle Bin: %v (%s)", runErr, strings.TrimSpace(string(out)))
	}
	return nil
}
