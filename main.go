package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ant-disk/internal/diskwarden"
)

//go:embed web/*
var embeddedWeb embed.FS

const version = "0.3.0"

func fmtSize(numBytes int64) string {
	val := float64(numBytes)
	units := []string{"B", "KB", "MB", "GB", "TB"}
	for i, unit := range units {
		if val < 1024.0 || i == len(units)-1 {
			return fmt.Sprintf("%.1f %s", val, unit)
		}
		val /= 1024.0
	}
	return fmt.Sprintf("%d B", numBytes)
}

func expandHome(p string) string {
	if p == "" || !strings.HasPrefix(p, "~") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}

func cmdServe(args []string) int {
	fsFlags := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fsFlags.String("host", "127.0.0.1", "Bind host")
	port := fsFlags.Int("port", 3847, "Bind port")
	noBrowser := fsFlags.Bool("no-browser", false, "Do not open browser automatically")
	_ = fsFlags.Parse(args)

	webSub, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load embedded web assets: %v\n", err)
		return 1
	}

	if err := diskwarden.RunServer(webSub, *host, *port, !*noBrowser); err != nil {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		return 1
	}
	return 0
}

func cmdScan(args []string) int {
	fsFlags := flag.NewFlagSet("scan", flag.ExitOnError)
	rootFlag := fsFlags.String("root", diskwarden.DefaultProjectRoot(""), "Workspace root for artifact scan")
	_ = fsFlags.Parse(args)

	ov, err := diskwarden.GetDiskOverview("", true)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to read disk overview: %v\n", err)
		return 1
	}

	fsStats := ov.Filesystem
	fmt.Printf("Disk %s: %.2f GB / %.2f GB (%.1f%% used, %.2f GB free)\n\n",
		fsStats.Mount, fsStats.UsedGB, fsStats.TotalGB, fsStats.UsedPercent, fsStats.FreeGB)

	fmt.Println("Top entries in $HOME:")
	limit := 12
	if len(ov.TopEntries) < limit {
		limit = len(ov.TopEntries)
	}
	for _, item := range ov.TopEntries[:limit] {
		fmt.Printf("  %9s  %s\n", fmtSize(item.SizeBytes), item.Path)
	}

	caches, err := diskwarden.ScanKnownCaches("")
	if err == nil {
		fmt.Printf("\nCleanable caches & runtimes (%d found):\n", len(caches))
		for _, item := range caches {
			fmt.Printf("  [%-7s] %9s  %s (%s)\n", item.Safety, fmtSize(item.SizeBytes), item.Name, item.Path)
		}
	}

	root := expandHome(*rootFlag)
	if info, err := os.Stat(root); err == nil && info.IsDir() {
		artifacts, err := diskwarden.ScanProjectArtifacts(root, "", 4)
		if err == nil {
			fmt.Printf("\nProject artifacts under %s (%d found):\n", root, len(artifacts))
			artLimit := 15
			if len(artifacts) < artLimit {
				artLimit = len(artifacts)
			}
			for _, item := range artifacts[:artLimit] {
				fmt.Printf("  %9s  %s\n", fmtSize(item.SizeBytes), item.Path)
			}
		}
	}
	return 0
}

func cmdClean(args []string) int {
	fsFlags := flag.NewFlagSet("clean", flag.ExitOnError)
	yes := fsFlags.Bool("yes", false, "Execute deletion instead of dry-run")
	yesShort := fsFlags.Bool("y", false, "Execute deletion instead of dry-run")
	useTrash := fsFlags.Bool("trash", false, "Move targets to OS Trash instead of permanent delete")
	includeArtifacts := fsFlags.Bool("include-artifacts", false, "Also clean project node_modules/.venv/target")
	rootFlag := fsFlags.String("root", diskwarden.DefaultProjectRoot(""), "Workspace root for artifact scan")
	_ = fsFlags.Parse(args)

	caches, err := diskwarden.ScanKnownCaches("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Scan failed: %v\n", err)
		return 1
	}

	var selected []diskwarden.CleanTarget
	for _, c := range caches {
		if c.Safety == "safe" {
			selected = append(selected, c)
		}
	}

	if *includeArtifacts {
		root := expandHome(*rootFlag)
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			if arts, err := diskwarden.ScanProjectArtifacts(root, "", 4); err == nil {
				selected = append(selected, arts...)
			}
		}
	}

	if len(selected) == 0 {
		fmt.Println("No safe cleanable targets found.")
		return 0
	}

	dryRun := !(*yes || *yesShort)
	var total int64
	reqItems := make([]diskwarden.CleanRequestItem, 0, len(selected))
	for _, item := range selected {
		total += item.SizeBytes
		reqItems = append(reqItems, diskwarden.CleanRequestItem{
			Path:    item.Path,
			Action:  item.Action,
			Command: item.Command,
		})
	}

	prefix := ""
	if dryRun {
		prefix = "[DRY-RUN] "
	}
	fmt.Printf("%sTargets: %d (~%s)\n", prefix, len(selected), fmtSize(total))
	for _, item := range selected {
		fmt.Printf("  - %9s  %s\n", fmtSize(item.SizeBytes), item.Path)
	}

	if dryRun {
		fmt.Println("\nRe-run with --yes to actually delete these safe targets.")
		return 0
	}

	mode := "permanent"
	if *useTrash {
		mode = "trash"
	}
	res, err := diskwarden.ExecuteCleanup(reqItems, false, mode, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cleanup failed: %v\n", err)
		return 1
	}
	fmt.Printf("\nFreed: %s\n", fmtSize(res.TotalFreedBytes))
	return 0
}

func printHelp() {
	fmt.Printf(`ant-disk v%s — Local storage scanner & safe developer cache cleaner.

Usage:
  ant-disk [command] [flags]

Commands:
  serve    Start local backend server and open WebUI (default when double-clicked)
  scan     Scan disk usage, caches, and project artifacts in terminal
  clean    Clean safe developer caches (dry-run by default; pass --yes to execute)
  version  Print version information
`, version)
}

func main() {
	if len(os.Args) < 2 {
		os.Exit(cmdServe(nil))
	}

	switch os.Args[1] {
	case "serve":
		os.Exit(cmdServe(os.Args[2:]))
	case "scan":
		os.Exit(cmdScan(os.Args[2:]))
	case "clean":
		os.Exit(cmdClean(os.Args[2:]))
	case "version", "--version", "-v":
		fmt.Printf("ant-disk v%s\n", version)
		os.Exit(0)
	case "help", "--help", "-h":
		printHelp()
		os.Exit(0)
	default:
		// Allow flags directly on default serve command (e.g. ant-disk --no-browser)
		if strings.HasPrefix(os.Args[1], "-") {
			os.Exit(cmdServe(os.Args[1:]))
		}
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", os.Args[1])
		printHelp()
		os.Exit(1)
	}
}
