package diskwarden

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// OpenBrowser opens url in the user's default web browser.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

// OpenInFileManager reveals a file or opens a folder in the native OS file manager.
// Strictly enforces that the path is inside $HOME.
func OpenInFileManager(rawPath, home string) error {
	homeDir, err := resolveHome(home)
	if err != nil {
		return err
	}
	if strings.TrimSpace(rawPath) == "" {
		return fmt.Errorf("empty path")
	}
	target, err := filepath.Abs(rawPath)
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = real
	}
	if !isWithinHome(target, homeDir) {
		return fmt.Errorf("refusing to open path outside %s", homeDir)
	}
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("path not found: %w", err)
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		if info.IsDir() {
			cmd = exec.Command("open", target)
		} else {
			cmd = exec.Command("open", "-R", target)
		}
	case "windows":
		if info.IsDir() {
			cmd = exec.Command("explorer", target)
		} else {
			cmd = exec.Command("explorer", "/select,"+target)
		}
	default:
		dir := target
		if !info.IsDir() {
			dir = filepath.Dir(target)
		}
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}
