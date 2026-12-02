package diskwarden

import (
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var artifactNames = map[string]bool{
	"node_modules": true,
	".venv":        true,
	"venv":         true,
	"target":       true,
}

type FilesystemStats struct {
	Mount       string  `json:"mount"`
	TotalBytes  int64   `json:"total_bytes"`
	UsedBytes   int64   `json:"used_bytes"`
	FreeBytes   int64   `json:"free_bytes"`
	TotalGB     float64 `json:"total_gb"`
	UsedGB      float64 `json:"used_gb"`
	FreeGB      float64 `json:"free_gb"`
	UsedPercent float64 `json:"used_percent"`
}

type DirEntryItem struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	SizeBytes int64  `json:"size_bytes"`
}

type DiskOverview struct {
	Filesystem         FilesystemStats `json:"filesystem"`
	HomePath           string          `json:"home_path"`
	DefaultProjectRoot string          `json:"default_project_root"`
	TopEntries         []DirEntryItem  `json:"top_entries"`
}

type CleanTarget struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Path             string   `json:"path"`
	SizeBytes        int64    `json:"size_bytes"`
	Category         string   `json:"category"`
	Safety           string   `json:"safety"` // "safe" | "caution"
	Description      string   `json:"description"`
	Action           string   `json:"action"` // "delete" | "command"
	Command          []string `json:"command,omitempty"`
	LastModifiedDays *int     `json:"last_modified_days,omitempty"`
}

func resolveHome(home string) (string, error) {
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = h
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, nil
	}
	return abs, nil
}

// DefaultProjectRoot picks a sensible workspace folder inside home if present.
func DefaultProjectRoot(home string) string {
	homeDir, err := resolveHome(home)
	if err != nil {
		return home
	}
	candidates := []string{"Koding", "Projects", "projects", "Code", "code", "workspace", "dev"}
	for _, name := range candidates {
		p := filepath.Join(homeDir, name)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
	}
	return homeDir
}

func isWithinHome(target, homeDir string) bool {
	rel, err := filepath.Rel(homeDir, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// GetDirSizeBytes computes the size of a file or directory without following symlinks.
func GetDirSizeBytes(path string) int64 {
	info, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return info.Size()
	}

	var total int64
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if fi, lerr := os.Lstat(p); lerr == nil {
				total += fi.Size()
			}
			return nil
		}
		if !d.IsDir() {
			if fi, ierr := d.Info(); ierr == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// GetDiskOverview returns filesystem stats and optionally top-level home directory breakdown.
func GetDiskOverview(home string, includeEntries bool) (DiskOverview, error) {
	homeDir, err := resolveHome(home)
	if err != nil {
		return DiskOverview{}, err
	}
	fsStats, err := getDiskUsage(homeDir)
	if err != nil {
		return DiskOverview{}, err
	}
	entries := []DirEntryItem{}
	if includeEntries {
		if scanned, err := ScanDirectory(homeDir, homeDir, 25); err == nil {
			entries = scanned
		}
	}
	return DiskOverview{
		Filesystem:         fsStats,
		HomePath:           homeDir,
		DefaultProjectRoot: DefaultProjectRoot(homeDir),
		TopEntries:         entries,
	}, nil
}

// ScanDirectory lists immediate children of targetPath sorted by size descending.
func ScanDirectory(targetPath, home string, limit int) ([]DirEntryItem, error) {
	homeDir, err := resolveHome(home)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.Abs(targetPath)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = real
	}
	if !isWithinHome(resolved, homeDir) {
		return nil, fmt.Errorf("path must be inside %s", homeDir)
	}

	dirEntries, err := os.ReadDir(resolved)
	if err != nil {
		return []DirEntryItem{}, nil
	}

	items := make([]DirEntryItem, len(dirEntries))
	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}

	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup

	for i, entry := range dirEntries {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, de os.DirEntry) {
			defer wg.Done()
			defer func() { <-sem }()

			fullPath := filepath.Join(resolved, de.Name())
			isSym := de.Type()&os.ModeSymlink != 0
			isDir := de.IsDir() && !isSym
			size := GetDirSizeBytes(fullPath)
			items[idx] = DirEntryItem{
				Name:      de.Name(),
				Path:      fullPath,
				IsDir:     isDir,
				SizeBytes: size,
			}
		}(i, entry)
	}
	wg.Wait()

	sort.Slice(items, func(i, j int) bool {
		return items[i].SizeBytes > items[j].SizeBytes
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

type cacheSpec struct {
	id       string
	name     string
	path     string
	category string
	safety   string
	desc     string
	action   string
	command  []string
}

func buildCacheSpecs(homeDir string) []cacheSpec {
	var specs []cacheSpec
	add := func(id, name, p, cat, safety, desc string) {
		specs = append(specs, cacheSpec{
			id: id, name: name, path: p, category: cat, safety: safety, desc: desc, action: "delete",
		})
	}

	switch runtime.GOOS {
	case "windows":
		localApp := os.Getenv("LOCALAPPDATA")
		if localApp == "" {
			localApp = filepath.Join(homeDir, "AppData", "Local")
		}
		roamingApp := os.Getenv("APPDATA")
		if roamingApp == "" {
			roamingApp = filepath.Join(homeDir, "AppData", "Roaming")
		}
		add("cache-uv", "uv Package Cache", filepath.Join(localApp, "uv", "cache"), "Dev Cache", "safe", "Python uv wheel & package cache")
		add("cache-pip", "pip Cache", filepath.Join(localApp, "pip", "Cache"), "Dev Cache", "safe", "Python pip download cache")
		add("cache-go", "Go Build Cache", filepath.Join(localApp, "go-build"), "Dev Cache", "safe", "Go compiler build cache")
		add("cache-npm", "npm Cache", filepath.Join(localApp, "npm-cache"), "Dev Cache", "safe", "Node.js npm download cache")
		add("cache-yarn", "Yarn Cache", filepath.Join(localApp, "Yarn", "Cache"), "Dev Cache", "safe", "Yarn package cache")
		add("cache-bun", "Bun Package Cache", filepath.Join(homeDir, ".bun", "install", "cache"), "Dev Cache", "safe", "Bun package download cache")
		add("cache-cargo", "Cargo Registry Cache", filepath.Join(homeDir, ".cargo", "registry"), "Dev Cache", "safe", "Rust crate download cache (re-fetched on build)")
		add("cache-gradle", "Gradle Caches", filepath.Join(homeDir, ".gradle", "caches"), "Dev Cache", "safe", "Gradle build & dependency cache")
		add("cache-maven", "Maven Repository", filepath.Join(homeDir, ".m2", "repository"), "Dev Cache", "safe", "Maven downloaded artifacts (re-fetched on build)")
		add("cache-vscode", "VS Code CachedData", filepath.Join(roamingApp, "Code", "CachedData"), "Editor Cache", "safe", "VS Code V8 bytecode cache (rebuilt automatically)")
		add("cache-hf", "HuggingFace Cache", filepath.Join(homeDir, ".cache", "huggingface"), "AI / ML Cache", "caution", "Downloaded HuggingFace models & tokenizers")
		add("cache-playwright", "Playwright Browsers", filepath.Join(localApp, "ms-playwright"), "Browser Cache", "safe", "Playwright headless browser binaries")
		add("cache-puppeteer", "Puppeteer Browsers", filepath.Join(homeDir, ".cache", "puppeteer"), "Browser Cache", "safe", "Puppeteer headless browser binaries")
		add("cache-temp", "User Temp Folder", filepath.Join(localApp, "Temp"), "System", "safe", "Windows user temporary files")
	case "darwin":
		caches := filepath.Join(homeDir, "Library", "Caches")
		add("cache-uv", "uv Package Cache", filepath.Join(caches, "uv"), "Dev Cache", "safe", "Python uv wheel & package cache")
		add("cache-pip", "pip Cache", filepath.Join(caches, "pip"), "Dev Cache", "safe", "Python pip download cache")
		add("cache-go", "Go Build Cache", filepath.Join(caches, "go-build"), "Dev Cache", "safe", "Go compiler build cache")
		add("cache-npm", "npm Cache", filepath.Join(homeDir, ".npm"), "Dev Cache", "safe", "Node.js npm download cache")
		add("cache-yarn", "Yarn Cache", filepath.Join(caches, "Yarn"), "Dev Cache", "safe", "Yarn package cache")
		add("cache-bun", "Bun Package Cache", filepath.Join(homeDir, ".bun", "install", "cache"), "Dev Cache", "safe", "Bun package download cache")
		add("cache-cargo", "Cargo Registry Cache", filepath.Join(homeDir, ".cargo", "registry"), "Dev Cache", "safe", "Rust crate download cache (re-fetched on build)")
		add("cache-gradle", "Gradle Caches", filepath.Join(homeDir, ".gradle", "caches"), "Dev Cache", "safe", "Gradle build & dependency cache")
		add("cache-maven", "Maven Repository", filepath.Join(homeDir, ".m2", "repository"), "Dev Cache", "safe", "Maven downloaded artifacts (re-fetched on build)")
		add("cache-xcode", "Xcode DerivedData", filepath.Join(homeDir, "Library", "Developer", "Xcode", "DerivedData"), "Dev Cache", "safe", "Xcode intermediate build files & indexes")
		add("cache-vscode", "VS Code CachedData", filepath.Join(homeDir, "Library", "Application Support", "Code", "CachedData"), "Editor Cache", "safe", "VS Code V8 bytecode cache (rebuilt automatically)")
		add("cache-hf", "HuggingFace Cache", filepath.Join(homeDir, ".cache", "huggingface"), "AI / ML Cache", "caution", "Downloaded HuggingFace models & tokenizers")
		add("cache-playwright", "Playwright Browsers", filepath.Join(caches, "ms-playwright"), "Browser Cache", "safe", "Playwright headless browser binaries")
		add("cache-puppeteer", "Puppeteer Browsers", filepath.Join(homeDir, ".cache", "puppeteer"), "Browser Cache", "safe", "Puppeteer headless browser binaries")
		add("cache-homebrew", "Homebrew Cache", filepath.Join(caches, "Homebrew"), "Dev Cache", "safe", "Homebrew downloaded formula bottles")
		add("trash", "User Trash", filepath.Join(homeDir, ".Trash"), "System", "safe", "Files already moved to Trash")
	default: // linux and other unix
		add("cache-uv", "uv Package Cache", filepath.Join(homeDir, ".cache", "uv"), "Dev Cache", "safe", "Python uv wheel & package cache")
		add("cache-pip", "pip Cache", filepath.Join(homeDir, ".cache", "pip"), "Dev Cache", "safe", "Python pip download cache")
		add("cache-go", "Go Build Cache", filepath.Join(homeDir, ".cache", "go-build"), "Dev Cache", "safe", "Go compiler build cache")
		add("cache-npm", "npm Cache", filepath.Join(homeDir, ".npm"), "Dev Cache", "safe", "Node.js npm download cache")
		add("cache-yarn", "Yarn Cache", filepath.Join(homeDir, ".cache", "yarn"), "Dev Cache", "safe", "Yarn package cache")
		add("cache-bun", "Bun Package Cache", filepath.Join(homeDir, ".bun", "install", "cache"), "Dev Cache", "safe", "Bun package download cache")
		add("cache-cargo", "Cargo Registry Cache", filepath.Join(homeDir, ".cargo", "registry"), "Dev Cache", "safe", "Rust crate download cache (re-fetched on build)")
		add("cache-gradle", "Gradle Caches", filepath.Join(homeDir, ".gradle", "caches"), "Dev Cache", "safe", "Gradle build & dependency cache")
		add("cache-maven", "Maven Repository", filepath.Join(homeDir, ".m2", "repository"), "Dev Cache", "safe", "Maven downloaded artifacts (re-fetched on build)")
		add("cache-vscode", "VS Code CachedData", filepath.Join(homeDir, ".config", "Code", "CachedData"), "Editor Cache", "safe", "VS Code V8 bytecode cache (rebuilt automatically)")
		add("cache-hf", "HuggingFace Cache", filepath.Join(homeDir, ".cache", "huggingface"), "AI / ML Cache", "caution", "Downloaded HuggingFace models & tokenizers")
		add("cache-chromium", "Chromium Cache", filepath.Join(homeDir, ".cache", "chromium"), "Browser Cache", "safe", "Browser cache only (keeps bookmarks/profile)")
		add("cache-playwright", "Playwright Browsers", filepath.Join(homeDir, ".cache", "ms-playwright"), "Browser Cache", "safe", "Playwright headless browser binaries")
		add("cache-playwright-go", "Playwright-Go Browsers", filepath.Join(homeDir, ".cache", "ms-playwright-go"), "Browser Cache", "safe", "Playwright-Go headless browser binaries")
		add("cache-puppeteer", "Puppeteer Browsers", filepath.Join(homeDir, ".cache", "puppeteer"), "Browser Cache", "safe", "Puppeteer headless browser binaries")
		add("trash", "User Trash", filepath.Join(homeDir, ".local", "share", "Trash"), "System", "safe", "Files already moved to Trash")
		add("docker-vms", "Docker Desktop VM Disk", filepath.Join(homeDir, ".docker", "desktop", "vms"), "Containers", "caution", "Docker Desktop VM image (resets all containers/images if deleted)")
	}

	// Docker system prune (command-based)
	dockerDir := filepath.Join(homeDir, ".docker")
	if _, err := os.Stat(dockerDir); err == nil {
		if _, err := exec.LookPath("docker"); err == nil {
			specs = append(specs, cacheSpec{
				id:       "docker-prune",
				name:     "Docker System Prune",
				path:     dockerDir,
				category: "Containers",
				safety:   "caution",
				desc:     "Removes unused containers, networks, dangling images & build cache (docker system prune -f)",
				action:   "command",
				command:  []string{"docker", "system", "prune", "-f"},
			})
		}
	}

	// pnpm store prune (command-based)
	pnpmDir := filepath.Join(homeDir, ".local", "share", "pnpm")
	if runtime.GOOS == "darwin" {
		pnpmDir = filepath.Join(homeDir, "Library", "pnpm")
	} else if runtime.GOOS == "windows" {
		localApp := os.Getenv("LOCALAPPDATA")
		if localApp == "" {
			localApp = filepath.Join(homeDir, "AppData", "Local")
		}
		pnpmDir = filepath.Join(localApp, "pnpm")
	}
	if _, err := os.Stat(pnpmDir); err == nil {
		if _, err := exec.LookPath("pnpm"); err == nil {
			specs = append(specs, cacheSpec{
				id:       "pnpm-prune",
				name:     "pnpm Store Prune",
				path:     pnpmDir,
				category: "Dev Cache",
				safety:   "safe",
				desc:     "Prunes unreferenced packages from pnpm store",
				action:   "command",
				command:  []string{"pnpm", "store", "prune"},
			})
		}
	}

	// Old T3 Code runtime versions (keep newest/active)
	t3VersionsDir := filepath.Join(homeDir, ".t3", "runtime", "versions")
	if entries, err := os.ReadDir(t3VersionsDir); err == nil {
		var dirs []string
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, e.Name())
			}
		}
		sort.Strings(dirs)
		if len(dirs) > 1 {
			latest := dirs[len(dirs)-1]
			for _, oldVer := range dirs[:len(dirs)-1] {
				add(
					"t3-old-"+oldVer,
					fmt.Sprintf("Old T3 Runtime (%s)", oldVer),
					filepath.Join(t3VersionsDir, oldVer),
					"Old Runtimes",
					"safe",
					fmt.Sprintf("Superseded by %s", latest),
				)
			}
		}
	}

	// Old *-old backup folders in $HOME
	if entries, err := os.ReadDir(homeDir); err == nil {
		for _, e := range entries {
			if e.IsDir() && strings.HasSuffix(e.Name(), "-old") {
				add(
					"old-dir-"+e.Name(),
					fmt.Sprintf("Backup Folder (%s)", e.Name()),
					filepath.Join(homeDir, e.Name()),
					"Backups",
					"caution",
					"Directory ending in -old in home folder",
				)
			}
		}
	}

	// Large installer files in ~/Downloads (.AppImage, .dmg, .msi)
	downloads := filepath.Join(homeDir, "Downloads")
	if entries, err := os.ReadDir(downloads); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext == ".appimage" || ext == ".dmg" || ext == ".msi" {
				add(
					"installer-"+e.Name(),
					fmt.Sprintf("Installer (%s)", e.Name()),
					filepath.Join(downloads, e.Name()),
					"Installers",
					"caution",
					fmt.Sprintf("%s file in Downloads", ext),
				)
			}
		}
	}

	return specs
}

// ScanKnownCaches discovers known developer caches, old runtimes, trash, and installers.
func ScanKnownCaches(home string) ([]CleanTarget, error) {
	homeDir, err := resolveHome(home)
	if err != nil {
		return nil, err
	}

	specs := buildCacheSpecs(homeDir)
	const minBytes int64 = 1024 * 1024 // 1 MB

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		targets []CleanTarget
	)
	sem := make(chan struct{}, 8)

	for _, sp := range specs {
		if _, err := os.Stat(sp.path); err != nil {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(spec cacheSpec) {
			defer wg.Done()
			defer func() { <-sem }()

			size := GetDirSizeBytes(spec.path)
			if size < minBytes {
				return
			}
			mu.Lock()
			targets = append(targets, CleanTarget{
				ID:          spec.id,
				Name:        spec.name,
				Path:        spec.path,
				SizeBytes:   size,
				Category:    spec.category,
				Safety:      spec.safety,
				Description: spec.desc,
				Action:      spec.action,
				Command:     spec.command,
			})
			mu.Unlock()
		}(sp)
	}
	wg.Wait()

	sort.Slice(targets, func(i, j int) bool {
		return targets[i].SizeBytes > targets[j].SizeBytes
	})
	if targets == nil {
		targets = []CleanTarget{}
	}
	return targets, nil
}

// ScanProjectArtifacts finds node_modules, .venv, venv, and target folders under rootPath.
func ScanProjectArtifacts(rootPath, home string, maxDepth int) ([]CleanTarget, error) {
	homeDir, err := resolveHome(home)
	if err != nil {
		return nil, err
	}
	if rootPath == "" {
		rootPath = DefaultProjectRoot(homeDir)
	}
	resolved, err := filepath.Abs(rootPath)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = real
	}
	if !isWithinHome(resolved, homeDir) {
		return nil, fmt.Errorf("scan root must be inside %s", homeDir)
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return []CleanTarget{}, nil
	}

	var found []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			full := filepath.Join(dir, name)
			if artifactNames[name] {
				found = append(found, full)
				continue
			}
			if strings.HasPrefix(name, ".git") {
				continue
			}
			if depth < maxDepth {
				walk(full, depth+1)
			}
		}
	}
	walk(resolved, 0)

	const minArtifactBytes int64 = 5 * 1024 * 1024 // 5 MB
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		targets []CleanTarget
	)
	sem := make(chan struct{}, 8)

	for _, p := range found {
		wg.Add(1)
		sem <- struct{}{}
		go func(artifactPath string) {
			defer wg.Done()
			defer func() { <-sem }()

			size := GetDirSizeBytes(artifactPath)
			if size < minArtifactBytes {
				return
			}
			rel, _ := filepath.Rel(resolved, artifactPath)
			parentName := filepath.Base(filepath.Dir(rel))
			baseName := filepath.Base(artifactPath)
			displayName := baseName
			if parentName != "" && parentName != "." {
				displayName = parentName + "/" + baseName
			}

			h := fnv.New64a()
			_, _ = h.Write([]byte(artifactPath))

			days := daysSinceModified(filepath.Dir(artifactPath), artifactPath)

			mu.Lock()
			targets = append(targets, CleanTarget{
				ID:               fmt.Sprintf("artifact-%x", h.Sum64()),
				Name:             displayName,
				Path:             artifactPath,
				SizeBytes:        size,
				Category:         "Project Artifacts",
				Safety:           "safe",
				Description:      fmt.Sprintf("Re-installable dependency folder (%s)", baseName),
				Action:           "delete",
				LastModifiedDays: &days,
			})
			mu.Unlock()
		}(p)
	}
	wg.Wait()

	sort.Slice(targets, func(i, j int) bool {
		return targets[i].SizeBytes > targets[j].SizeBytes
	})
	if targets == nil {
		targets = []CleanTarget{}
	}
	return targets, nil
}

func daysSinceModified(paths ...string) int {
	var newest time.Time
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil {
			if info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
	}
	if newest.IsZero() {
		return 0
	}
	days := int(time.Since(newest).Hours() / 24)
	if days < 0 {
		return 0
	}
	return days
}

func classifyLargeFile(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp4", ".mkv", ".mov", ".avi", ".webm":
		return "Video"
	case ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar":
		return "Archive"
	case ".iso", ".img", ".dmg", ".vmdk", ".qcow2", ".vdi":
		return "Disk Image"
	case ".appimage", ".deb", ".rpm", ".msi", ".exe", ".pkg":
		return "Installer"
	case ".gguf", ".safetensors", ".bin", ".pt", ".onnx":
		return "Model / Data"
	default:
		return "Large File"
	}
}

// ScanLargeFiles finds individual files >= minBytes under rootPath (default $HOME).
func ScanLargeFiles(rootPath, home string, minBytes int64, limit int) ([]CleanTarget, error) {
	homeDir, err := resolveHome(home)
	if err != nil {
		return nil, err
	}
	if rootPath == "" {
		rootPath = homeDir
	}
	resolved, err := filepath.Abs(rootPath)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = real
	}
	if !isWithinHome(resolved, homeDir) {
		return nil, fmt.Errorf("scan root must be inside %s", homeDir)
	}
	if minBytes <= 0 {
		minBytes = 100 * 1024 * 1024 // 100 MB
	}
	if limit <= 0 {
		limit = 50
	}

	skipDirs := map[string]bool{
		".git":         true,
		"node_modules": true,
		".venv":        true,
		"venv":         true,
		"target":       true,
		"Trash":        true,
		".Trash":       true,
		".cache":       true,
		".cargo":       true,
	}

	var targets []CleanTarget
	_ = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if p != resolved && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.Size() < minBytes {
			return nil
		}
		h := fnv.New64a()
		_, _ = h.Write([]byte(p))
		days := int(time.Since(info.ModTime()).Hours() / 24)
		if days < 0 {
			days = 0
		}
		ext := filepath.Ext(d.Name())
		targets = append(targets, CleanTarget{
			ID:               fmt.Sprintf("large-%x", h.Sum64()),
			Name:             d.Name(),
			Path:             p,
			SizeBytes:        info.Size(),
			Category:         classifyLargeFile(ext),
			Safety:           "caution",
			Description:      fmt.Sprintf("Large file in %s", filepath.Dir(p)),
			Action:           "delete",
			LastModifiedDays: &days,
		})
		return nil
	})

	sort.Slice(targets, func(i, j int) bool {
		return targets[i].SizeBytes > targets[j].SizeBytes
	})
	if len(targets) > limit {
		targets = targets[:limit]
	}
	if targets == nil {
		targets = []CleanTarget{}
	}
	return targets, nil
}
