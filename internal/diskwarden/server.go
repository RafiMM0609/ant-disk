package diskwarden

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// NewHandler creates the HTTP handler for the DiskWarden API and embedded WebUI.
func NewHandler(webFS fs.FS, home string) http.Handler {
	return NewHandlerWithShutdown(webFS, home, nil)
}

// NewHandlerWithShutdown creates the HTTP handler with an optional shutdown trigger for /api/shutdown.
func NewHandlerWithShutdown(webFS fs.FS, home string, onShutdown func()) http.Handler {
	mux := http.NewServeMux()
	fileServer := http.FileServer(http.FS(webFS))

	mux.HandleFunc("/api/overview", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		includeEntries := r.URL.Query().Get("entries") == "1"
		ov, err := GetDiskOverview(home, includeEntries)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, ov)
	})

	mux.HandleFunc("/api/scan/caches", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		items, err := ScanKnownCaches(home)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})

	mux.HandleFunc("/api/scan/artifacts", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		root := r.URL.Query().Get("root")
		if root == "" {
			root = DefaultProjectRoot(home)
		}
		items, err := ScanProjectArtifacts(root, home, 4)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"root": root, "items": items})
	})

	mux.HandleFunc("/api/scan/dir", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		target := r.URL.Query().Get("path")
		if target == "" {
			h, err := resolveHome(home)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			target = h
		}
		items, err := ScanDirectory(target, home, 40)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": target, "items": items})
	})

	mux.HandleFunc("/api/clean", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		var payload struct {
			Targets []CleanRequestItem `json:"targets"`
			DryRun  *bool              `json:"dryRun"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		dryRun := true
		if payload.DryRun != nil {
			dryRun = *payload.DryRun
		}
		res, err := ExecuteCleanup(payload.Targets, dryRun, home)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("/api/shutdown", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "shutting_down"})
		if onShutdown != nil {
			go func() {
				time.Sleep(150 * time.Millisecond)
				onShutdown()
			}()
		}
	})

	mux.Handle("/", fileServer)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// RunServer starts the local HTTP server, opens the browser if requested, and handles Ctrl+C.
func RunServer(webFS fs.FS, host string, port int, openBrowser bool) error {
	addr := fmt.Sprintf("%s:%d", host, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		// If default port is busy, fall back to an ephemeral localhost port
		ln, err = net.Listen("tcp", fmt.Sprintf("%s:0", host))
		if err != nil {
			return fmt.Errorf("failed to bind server: %w", err)
		}
	}

	actualAddr := ln.Addr().String()
	url := fmt.Sprintf("http://%s", actualAddr)

	quitCh := make(chan struct{}, 1)
	triggerQuit := func() {
		select {
		case quitCh <- struct{}{}:
		default:
		}
	}

	srv := &http.Server{
		Handler:           NewHandlerWithShutdown(webFS, "", triggerQuit),
		ReadHeaderTimeout: 10 * time.Second,
	}

	fmt.Printf("ant-disk server running at %s (Press Ctrl+C to stop)\n", url)
	if openBrowser {
		_ = OpenBrowser(url)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-quitCh:
		fmt.Println("\nShutdown requested from WebUI. Stopping ant-disk server.")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	case <-stop:
		fmt.Println("\nShutting down ant-disk server.")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}
