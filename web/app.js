const PROTECTED_TOP_LEVEL = new Set([
  ".ssh",
  ".gnupg",
  ".config",
  ".local",
  ".gemini",
  ".mozilla",
  "Documents",
  "Koding",
  "Downloads",
  "Videos",
  "Pictures",
  "Desktop",
  "AppData",
  "Library",
]);

const state = {
  caches: [],
  artifacts: [],
  selected: new Map(), // path -> item
  homePath: "",
  currentDir: "",
};

const fmtSize = (bytes) => {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return `${val.toFixed(1)} ${units[idx]}`;
};

const showToast = (msg) => {
  const el = document.getElementById("toast");
  el.textContent = msg;
  el.hidden = false;
  clearTimeout(showToast._timer);
  showToast._timer = setTimeout(() => {
    el.hidden = true;
  }, 4200);
};

const updateSelectionUI = () => {
  let total = 0;
  for (const item of state.selected.values()) {
    total += item.size_bytes || 0;
  }
  document.getElementById("selected-size").textContent = fmtSize(total);
  document.getElementById("btn-clean").disabled = state.selected.size === 0;
};

const renderTargets = (containerId, items) => {
  const container = document.getElementById(containerId);
  if (!items.length) {
    container.innerHTML = '<p class="muted">No items found.</p>';
    return;
  }
  container.innerHTML = "";
  for (const item of items) {
    const row = document.createElement("label");
    row.className = "target-row";

    const cb = document.createElement("input");
    cb.type = "checkbox";
    cb.checked = state.selected.has(item.path);
    cb.addEventListener("change", () => {
      if (cb.checked) state.selected.set(item.path, item);
      else state.selected.delete(item.path);
      updateSelectionUI();
    });

    const main = document.createElement("div");
    main.className = "target-main";

    const title = document.createElement("div");
    title.className = "target-title";
    title.textContent = item.name;

    const badge = document.createElement("span");
    badge.className = `badge ${item.safety === "safe" ? "badge-safe" : "badge-caution"}`;
    badge.textContent = item.safety;
    title.appendChild(badge);

    const cat = document.createElement("span");
    cat.className = "badge badge-muted";
    cat.textContent = item.category;
    title.appendChild(cat);

    const pathEl = document.createElement("div");
    pathEl.className = "target-path";
    pathEl.textContent = `${item.path} — ${item.description}`;

    main.appendChild(title);
    main.appendChild(pathEl);

    const sizeEl = document.createElement("div");
    sizeEl.className = "target-size";
    sizeEl.textContent = fmtSize(item.size_bytes);

    row.appendChild(cb);
    row.appendChild(main);
    row.appendChild(sizeEl);
    container.appendChild(row);
  }
};

const renderOverview = (data) => {
  const fs = data.filesystem;
  state.homePath = data.home_path;
  const heading = document.getElementById("overview-heading");
  if (heading && fs.mount) {
    heading.textContent = `Filesystem (${fs.mount})`;
  }
  const artifactInput = document.getElementById("artifact-root");
  if (artifactInput && !artifactInput.value.trim()) {
    artifactInput.value = data.default_project_root || data.home_path || "";
  }
  document.getElementById("fs-summary").textContent =
    `${fs.used_gb} GB / ${fs.total_gb} GB (${fs.used_percent}% used · ${fs.free_gb} GB free)`;
  const fill = document.getElementById("fs-fill");
  fill.style.width = `${fs.used_percent}%`;
  fill.classList.toggle("high", fs.used_percent >= 85);
  document.getElementById("fs-progress").setAttribute("aria-valuenow", String(fs.used_percent));
};

const loadDirectory = async (path) => {
  const list = document.getElementById("list-explorer");
  list.textContent = "Scanning...";
  const res = await fetch(`/api/scan/dir?path=${encodeURIComponent(path)}`);
  const data = await res.json();
  if (!res.ok) {
    list.textContent = data.error || "Failed to scan directory";
    return;
  }
  state.currentDir = data.path;
  document.getElementById("explorer-path").textContent = data.path;
  list.innerHTML = "";
  const atHomeRoot = state.currentDir === state.homePath;
  for (const entry of data.items) {
    const isProtected = atHomeRoot && PROTECTED_TOP_LEVEL.has(entry.name);
    const row = document.createElement("div");
    row.className = "target-row";

    const cb = document.createElement("input");
    cb.type = "checkbox";
    cb.disabled = isProtected;
    cb.checked = state.selected.has(entry.path);
    cb.title = isProtected ? "Protected top-level folder (open it to delete subfolders)" : "Select for cleanup";
    cb.addEventListener("change", () => {
      if (cb.checked) {
        state.selected.set(entry.path, {
          name: entry.name,
          path: entry.path,
          size_bytes: entry.size_bytes,
          action: "delete",
        });
      } else {
        state.selected.delete(entry.path);
      }
      updateSelectionUI();
    });

    const main = document.createElement("div");
    main.className = "target-main";
    const nameEl = document.createElement("div");
    nameEl.className = "target-title";
    if (entry.is_dir) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn btn-secondary";
      btn.textContent = `📁 ${entry.name}`;
      btn.addEventListener("click", () => loadDirectory(entry.path));
      nameEl.appendChild(btn);
    } else {
      nameEl.textContent = `📄 ${entry.name}`;
    }
    if (isProtected) {
      const badge = document.createElement("span");
      badge.className = "badge badge-muted";
      badge.textContent = "protected";
      nameEl.appendChild(badge);
    }
    main.appendChild(nameEl);

    const sizeEl = document.createElement("div");
    sizeEl.className = "target-size";
    sizeEl.textContent = fmtSize(entry.size_bytes);

    row.appendChild(cb);
    row.appendChild(main);
    row.appendChild(sizeEl);
    list.appendChild(row);
  }
};

const loadAll = async () => {
  state.selected.clear();
  updateSelectionUI();

  // Render disk overview immediately (<50ms) without waiting for heavy folder scans
  const ovRes = await fetch("/api/overview");
  const ov = await ovRes.json();
  renderOverview(ov);

  const root =
    document.getElementById("artifact-root").value.trim() ||
    ov.default_project_root ||
    ov.home_path;

  const cachesTask = fetch("/api/scan/caches")
    .then((r) => r.json())
    .then((caches) => {
      state.caches = caches.items || [];
      document.getElementById("count-caches").textContent = String(state.caches.length);
      renderTargets("list-caches", state.caches);
    });

  const artifactsTask = fetch(`/api/scan/artifacts?root=${encodeURIComponent(root)}`)
    .then((r) => r.json())
    .then((art) => {
      state.artifacts = art.items || [];
      document.getElementById("count-artifacts").textContent = String(state.artifacts.length);
      renderTargets("list-artifacts", state.artifacts);
    });

  const dirTask = loadDirectory(state.currentDir || ov.home_path);

  await Promise.allSettled([cachesTask, artifactsTask, dirTask]);
};

// Tabs
for (const tab of document.querySelectorAll(".tab")) {
  tab.addEventListener("click", () => {
    for (const t of document.querySelectorAll(".tab")) {
      const active = t === tab;
      t.classList.toggle("active", active);
      t.setAttribute("aria-selected", String(active));
    }
    for (const p of document.querySelectorAll(".panel")) {
      p.hidden = p.id !== `panel-${tab.dataset.tab}`;
    }
  });
}

document.getElementById("btn-refresh").addEventListener("click", loadAll);

document.getElementById("btn-quit").addEventListener("click", async () => {
  const btn = document.getElementById("btn-quit");
  btn.disabled = true;
  btn.textContent = "Stopping...";
  try {
    await fetch("/api/shutdown", { method: "POST" });
  } catch (_) {
    // Server may close connection immediately
  }
  for (const el of document.querySelectorAll("button, input")) {
    el.disabled = true;
  }
  document.getElementById("fs-summary").textContent =
    "Server stopped. You can safely close this tab.";
  showToast("ant-disk server stopped. You can close this tab.");
  window.close();
});

document.getElementById("btn-select-safe").addEventListener("click", () => {
  for (const item of state.caches) {
    if (item.safety === "safe") state.selected.set(item.path, item);
  }
  renderTargets("list-caches", state.caches);
  updateSelectionUI();
});

document.getElementById("btn-scan-artifacts").addEventListener("click", async () => {
  const root = document.getElementById("artifact-root").value.trim();
  const res = await fetch(`/api/scan/artifacts?root=${encodeURIComponent(root)}`);
  const data = await res.json();
  state.artifacts = data.items || [];
  document.getElementById("count-artifacts").textContent = String(state.artifacts.length);
  renderTargets("list-artifacts", state.artifacts);
});

document.getElementById("btn-dir-up").addEventListener("click", () => {
  if (!state.currentDir || state.currentDir === state.homePath) return;
  const sep = state.currentDir.includes("\\") ? "\\" : "/";
  const parts = state.currentDir.split(sep);
  parts.pop();
  const parent = parts.join(sep) || state.homePath;
  loadDirectory(parent.startsWith(state.homePath) ? parent : state.homePath);
});

// Native <dialog> confirmation flow
const dialog = document.getElementById("confirm-dialog");
document.getElementById("btn-clean").addEventListener("click", () => {
  const items = Array.from(state.selected.values());
  const total = items.reduce((acc, i) => acc + (i.size_bytes || 0), 0);
  document.getElementById("confirm-summary").textContent =
    `This will permanently clean ${items.length} selected item(s), freeing up to ${fmtSize(total)}.`;
  const list = document.getElementById("confirm-list");
  list.innerHTML = "";
  for (const item of items) {
    const li = document.createElement("li");
    li.textContent = `${fmtSize(item.size_bytes)} — ${item.path}`;
    list.appendChild(li);
  }
  dialog.showModal();
});

dialog.addEventListener("close", async () => {
  const choice = dialog.returnValue;
  dialog.returnValue = "";
  if (choice !== "confirm") return;

  const targets = Array.from(state.selected.values());
  const res = await fetch("/api/clean", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ targets, dryRun: false }),
  });
  const data = await res.json();
  if (!res.ok) {
    showToast(`Cleanup error: ${data.error || "Unknown error"}`);
    return;
  }
  showToast(`Cleaned! Freed ${fmtSize(data.total_freed_bytes)}.`);
  await loadAll();
});

loadAll();
