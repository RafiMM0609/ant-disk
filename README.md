# ant-disk

Local storage scanner & safe developer cache cleaner with **CLI**, **local HTTP backend server**, and **embedded WebUI** — compiled into a single zero-dependency binary for Linux, Windows, and macOS.

## Quick Start (Single Binary)

Download or build the binary for your OS, then **double-click** it (or run `ant-disk` in terminal). It starts a local server on `http://127.0.0.1:3847` and automatically opens the WebUI in your browser.

```bash
# Start local backend server + auto-open WebUI (default)
./dist/ant-disk-linux-amd64

# Start server without opening browser automatically
./dist/ant-disk-linux-amd64 serve --no-browser --port 3847

# Scan from terminal
./dist/ant-disk-linux-amd64 scan

# Dry-run safe cache cleanup from terminal
./dist/ant-disk-linux-amd64 clean

# Execute safe cache cleanup from terminal
./dist/ant-disk-linux-amd64 clean --yes
```

## Build Cross-Platform Binaries

Requires Go 1.22+ (zero external dependencies):

```bash
chmod +x build.sh
./build.sh
```

Outputs in `dist/`:
- `ant-disk-linux-amd64`
- `ant-disk-windows-amd64.exe`
- `ant-disk-macos-arm64`
- `ant-disk-macos-amd64`
