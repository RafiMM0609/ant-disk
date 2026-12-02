package diskwarden

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var protectedTopLevel = map[string]bool{
	".ssh":      true,
	".gnupg":    true,
	".config":   true,
	".local":    true,
	".gemini":   true,
	".mozilla":  true,
	"Documents": true,
	"Koding":    true,
	"Downloads": true,
	"Videos":    true,
	"Pictures":  true,
	"Desktop":   true,
	"AppData":   true,
	"Library":   true,
}

type CleanRequestItem struct {
	Path    string   `json:"path"`
	Action  string   `json:"action"`
	Command []string `json:"command,omitempty"`
}

type CleanItemResult struct {
	Path       string `json:"path"`
	Status     string `json:"status"`
	FreedBytes int64  `json:"freed_bytes"`
	Error      string `json:"error,omitempty"`
	Output     string `json:"output,omitempty"`
}

type CleanResponse struct {
	DryRun          bool              `json:"dry_run"`
	Mode            string            `json:"mode"`
	TotalFreedBytes int64             `json:"total_freed_bytes"`
	Results         []CleanItemResult `json:"results"`
	Overview        DiskOverview      `json:"overview"`
}

// ValidateTargetPath ensures a target path is strictly inside $HOME and not a protected root.
func ValidateTargetPath(rawPath, home string) (string, error) {
	homeDir, err := resolveHome(home)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(rawPath) == "" {
		return "", fmt.Errorf("empty target path")
	}
	target, err := filepath.Abs(rawPath)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = real
	}
	if target == homeDir {
		return "", fmt.Errorf("refusing to delete home directory itself")
	}
	if !isWithinHome(target, homeDir) {
		return "", fmt.Errorf("refusing to delete path outside %s: %s", homeDir, target)
	}
	if filepath.Dir(target) == homeDir && protectedTopLevel[filepath.Base(target)] {
		return "", fmt.Errorf("refusing to delete protected directory: %s", target)
	}
	return target, nil
}

func isAllowedCommand(cmd []string) bool {
	if len(cmd) == 3 && cmd[0] == "pnpm" && cmd[1] == "store" && cmd[2] == "prune" {
		return true
	}
	if len(cmd) == 4 && cmd[0] == "docker" && cmd[1] == "system" && cmd[2] == "prune" && cmd[3] == "-f" {
		return true
	}
	return false
}

// ExecuteCleanup deletes files/dirs (permanently or via OS Trash) or runs safe allowlisted prune commands.
// mode may be "trash" or "permanent" (defaults to "permanent" when empty).
func ExecuteCleanup(items []CleanRequestItem, dryRun bool, mode string, home string) (CleanResponse, error) {
	homeDir, err := resolveHome(home)
	if err != nil {
		return CleanResponse{}, err
	}
	if mode != "trash" {
		mode = "permanent"
	}

	results := make([]CleanItemResult, 0, len(items))
	var totalFreed int64

	for _, item := range items {
		action := item.Action
		if action == "" {
			action = "delete"
		}

		target, err := ValidateTargetPath(item.Path, homeDir)
		if err != nil {
			results = append(results, CleanItemResult{
				Path:   item.Path,
				Status: "blocked",
				Error:  err.Error(),
			})
			continue
		}

		info, err := os.Lstat(target)
		if err != nil {
			results = append(results, CleanItemResult{
				Path:   target,
				Status: "skipped",
				Error:  "Not found",
			})
			continue
		}

		beforeSize := GetDirSizeBytes(target)
		if dryRun {
			freed := int64(0)
			if action == "delete" {
				freed = beforeSize
			}
			results = append(results, CleanItemResult{
				Path:       target,
				Status:     "dry_run",
				FreedBytes: freed,
			})
			continue
		}

		if action == "command" && len(item.Command) > 0 {
			if !isAllowedCommand(item.Command) {
				results = append(results, CleanItemResult{
					Path:   target,
					Status: "blocked",
					Error:  "command is not in allowlist",
				})
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			cmd := exec.CommandContext(ctx, item.Command[0], item.Command[1:]...)
			out, runErr := cmd.CombinedOutput()
			cancel()

			afterSize := GetDirSizeBytes(target)
			freed := beforeSize - afterSize
			if freed < 0 {
				freed = 0
			}
			totalFreed += freed
			status := "cleaned"
			if runErr != nil {
				status = "error"
			}
			results = append(results, CleanItemResult{
				Path:       target,
				Status:     status,
				FreedBytes: freed,
				Output:     strings.TrimSpace(string(out)),
			})
			continue
		}

		var rmErr error
		status := "cleaned"
		if mode == "trash" && !IsTrashPath(target, homeDir) {
			rmErr = MoveToTrash(target, homeDir)
			status = "trashed"
		} else if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			rmErr = os.RemoveAll(target)
		} else {
			rmErr = os.Remove(target)
		}
		if rmErr != nil {
			results = append(results, CleanItemResult{
				Path:   target,
				Status: "error",
				Error:  rmErr.Error(),
			})
			continue
		}
		totalFreed += beforeSize
		results = append(results, CleanItemResult{
			Path:       target,
			Status:     status,
			FreedBytes: beforeSize,
		})
	}

	overview, _ := GetDiskOverview(homeDir, false)
	return CleanResponse{
		DryRun:          dryRun,
		Mode:            mode,
		TotalFreedBytes: totalFreed,
		Results:         results,
		Overview:        overview,
	}, nil
}
