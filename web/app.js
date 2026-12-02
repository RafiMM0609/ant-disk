const sessionToken =
  document.querySelector('meta[name="ant-disk-token"]')?.content || "";

const mutatingHeaders = () => ({
  "Content-Type": "application/json",
  ...(sessionToken ? { "X-Ant-Disk-Token": sessionToken } : {}),
});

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
  largeFiles: [],
  explorerEntries: [],
  selected: new Map(), // path -> item
  homePath: "",
  currentDir: "",
  cacheFilterSafety: "all",
  cacheSearch: "",
  artifactFilterAge: "all",
  artifactSearch: "",
  largeMinMB: 100,
  largeSearch: "",
  explorerSearch: "",
  scanningCaches: true,
  scanningArtifacts: true,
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

const setLoading = (containerId, text) => {
  const el = document.getElementById(containerId);
  el.innerHTML = `<div class="loading-state"><span class="spinner"></span> ${text}</div>`;
};

const openInFolder = async (path) => {
  try {
    const res = await fetch("/api/open", {
      method: "POST",
      headers: mutatingHeaders(),
      body: JSON.stringify({ path }),
    });
    if (!res.ok) {
      const data = await res.json().catch(() => ({}));
      showToast(`Cannot open folder: ${data.error || "Unknown error"}`);
    }
  } catch (err) {
    showToast(`Cannot open folder: ${err.message}`);
  }
};

const getAllSafeItems = () => {
  const byPath = new Map();
  for (const item of state.caches) {
    if (item.safety === "safe") byPath.set(item.path, item);
  }
  for (const item of state.artifacts) {
    if (item.safety === "safe") byPath.set(item.path, item);
  }
  return Array.from(byPath.values());
};

const updateSummaryUI = () => {
  const safeItems = getAllSafeItems();
  const safeBytes = safeItems.reduce((acc, i) => acc + (i.size_bytes || 0), 0);

  const cautionItems = state.caches.filter((i) => i.safety !== "safe");
  const cautionBytes = cautionItems.reduce((acc, i) => acc + (i.size_bytes || 0), 0);

  const safeSizeEl = document.getElementById("summary-safe-size");
  const safeCountEl = document.getElementById("summary-safe-count");
  const cleanSafeBtn = document.getElementById("btn-clean-all-safe");

  if (state.scanningCaches && state.scanningArtifacts && safeItems.length === 0) {
    safeSizeEl.textContent = "Scanning...";
    safeCountEl.textContent = "Scanning caches & projects...";
    cleanSafeBtn.disabled = true;
  } else {
    safeSizeEl.textContent = fmtSize(safeBytes);
    const scanningNote = state.scanningCaches || state.scanningArtifacts ? " (scanning...)" : "";
    safeCountEl.textContent = `${safeItems.length} safe item(s)${scanningNote}`;
    cleanSafeBtn.disabled = safeItems.length === 0;
  }

  const cautionSizeEl = document.getElementById("summary-caution-size");
  const cautionCountEl = document.getElementById("summary-caution-count");
  if (state.scanningCaches && cautionItems.length === 0) {
    cautionSizeEl.textContent = "Scanning...";
    cautionCountEl.textContent = "Scanning...";
  } else {
    cautionSizeEl.textContent = fmtSize(cautionBytes);
    cautionCountEl.textContent = `${cautionItems.length} item(s) to review`;
  }
};

const updateSelectionUI = () => {
  let total = 0;
  for (const item of state.selected.values()) {
    total += item.size_bytes || 0;
  }
  document.getElementById("selected-size").textContent = fmtSize(total);
  document.getElementById("btn-clean").disabled = state.selected.size === 0;
  document.getElementById("summary-selected-size").textContent = fmtSize(total);
  document.getElementById("summary-selected-count").textContent =
    `${state.selected.size} item(s) selected`;
};

const makeOpenButton = (path) => {
  const btn = document.createElement("button");
  btn.type = "button";
  btn.className = "btn btn-secondary btn-xs";
  btn.textContent = "Open";
  btn.title = "Open in file manager";
  btn.addEventListener("click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    openInFolder(path);
  });
  return btn;
};

const renderTargets = (containerId, items) => {
  const container = document.getElementById(containerId);
  if (!items.length) {
    container.innerHTML = '<p class="muted">No matching items found.</p>';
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

    if (typeof item.last_modified_days === "number") {
      const age = document.createElement("span");
      const isStale = item.last_modified_days >= 30;
      age.className = `badge ${isStale ? "badge-caution" : "badge-muted"}`;
      age.textContent =
        item.last_modified_days === 0
          ? "Today"
          : `${item.last_modified_days}d ago`;
      title.appendChild(age);
    }

    const pathEl = document.createElement("div");
    pathEl.className = "target-path";
    pathEl.textContent = `${item.path} — ${item.description}`;

    main.appendChild(title);
    main.appendChild(pathEl);

    const right = document.createElement("div");
    right.className = "target-actions";

    const sizeEl = document.createElement("div");
    sizeEl.className = "target-size";
    sizeEl.textContent = fmtSize(item.size_bytes);

    right.appendChild(makeOpenButton(item.path));
    right.appendChild(sizeEl);

    row.appendChild(cb);
    row.appendChild(main);
    row.appendChild(right);
    container.appendChild(row);
  }
};

const renderFilteredCaches = () => {
  const q = state.cacheSearch.trim().toLowerCase();
  const filtered = state.caches.filter((item) => {
    if (state.cacheFilterSafety !== "all" && item.safety !== state.cacheFilterSafety) {
      return false;
    }
    if (!q) return true;
    return (
      item.name.toLowerCase().includes(q) ||
      item.path.toLowerCase().includes(q) ||
      item.category.toLowerCase().includes(q)
    );
  });
  renderTargets("list-caches", filtered);
};

const renderFilteredArtifacts = () => {
  const q = state.artifactSearch.trim().toLowerCase();
  const filtered = state.artifacts.filter((item) => {
    if (
      state.artifactFilterAge === "stale" &&
      (typeof item.last_modified_days !== "number" || item.last_modified_days < 30)
    ) {
      return false;
    }
    if (!q) return true;
    return item.name.toLowerCase().includes(q) || item.path.toLowerCase().includes(q);
  });
  renderTargets("list-artifacts", filtered);
};

const renderFilteredLargeFiles = () => {
  const q = state.largeSearch.trim().toLowerCase();
  const filtered = state.largeFiles.filter((item) => {
    if (!q) return true;
    return (
      item.name.toLowerCase().includes(q) ||
      item.path.toLowerCase().includes(q) ||
      item.category.toLowerCase().includes(q)
    );
  });
  renderTargets("list-large", filtered);
};

const loadLargeFiles = async (minMB = state.largeMinMB) => {
  state.largeMinMB = minMB;
  setLoading("list-large", `Scanning files larger than ${minMB} MB...`);
  try {
    const res = await fetch(`/api/scan/large?min_mb=${encodeURIComponent(minMB)}`);
    const data = await res.json();
    state.largeFiles = data.items || [];
    document.getElementById("count-large").textContent = String(state.largeFiles.length);
    renderFilteredLargeFiles();
  } catch (err) {
    document.getElementById("list-large").textContent =
      `Failed to scan large files: ${err.message}`;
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

const renderExplorerEntries = () => {
  const list = document.getElementById("list-explorer");
  const q = state.explorerSearch.trim().toLowerCase();
  const entries = state.explorerEntries.filter((entry) =>
    !q ? true : entry.name.toLowerCase().includes(q)
  );
  if (!entries.length) {
    list.innerHTML = '<p class="muted">No matching entries found.</p>';
    return;
  }

  const totalDirBytes = state.explorerEntries.reduce((acc, e) => acc + (e.size_bytes || 0), 0);
  const maxEntryBytes = Math.max(1, ...state.explorerEntries.map((e) => e.size_bytes || 0));

  list.innerHTML = "";
  const atHomeRoot = state.currentDir === state.homePath;

  for (const entry of entries) {
    const isProtected = atHomeRoot && PROTECTED_TOP_LEVEL.has(entry.name);
    const row = document.createElement("div");
    row.className = "target-row";

    const cb = document.createElement("input");
    cb.type = "checkbox";
    cb.disabled = isProtected;
    cb.checked = state.selected.has(entry.path);
    cb.title = isProtected
      ? "Protected top-level folder (open it to delete subfolders)"
      : "Select for cleanup";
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
      btn.className = "btn btn-secondary btn-xs";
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

    const relWidth = Math.max(1, Math.round(((entry.size_bytes || 0) / maxEntryBytes) * 100));
    const pctOfDir = totalDirBytes > 0 ? ((entry.size_bytes || 0) / totalDirBytes) * 100 : 0;

    const barTrack = document.createElement("div");
    barTrack.className = "explorer-bar-track";
    const barFill = document.createElement("div");
    barFill.className = "explorer-bar-fill";
    barFill.style.width = `${relWidth}%`;
    barTrack.appendChild(barFill);
    main.appendChild(barTrack);

    const right = document.createElement("div");
    right.className = "target-actions";

    const pctEl = document.createElement("span");
    pctEl.className = "explorer-pct";
    pctEl.textContent = `${pctOfDir.toFixed(1)}%`;

    const sizeEl = document.createElement("div");
    sizeEl.className = "target-size";
    sizeEl.textContent = fmtSize(entry.size_bytes);

    right.appendChild(makeOpenButton(entry.path));
    right.appendChild(pctEl);
    right.appendChild(sizeEl);

    row.appendChild(cb);
    row.appendChild(main);
    row.appendChild(right);
    list.appendChild(row);
  }
};

const loadDirectory = async (path) => {
  setLoading("list-explorer", "Scanning directory...");
  const res = await fetch(`/api/scan/dir?path=${encodeURIComponent(path)}`);
  const data = await res.json();
  if (!res.ok) {
    document.getElementById("list-explorer").textContent =
      data.error || "Failed to scan directory";
    return;
  }
  state.currentDir = data.path;
  state.explorerEntries = data.items || [];
  document.getElementById("explorer-path").textContent = data.path;
  renderExplorerEntries();
};

const loadAll = async () => {
  state.selected.clear();
  state.scanningCaches = true;
  state.scanningArtifacts = true;
  updateSelectionUI();
  updateSummaryUI();
  setLoading("list-caches", "Scanning developer caches...");
  setLoading("list-artifacts", "Scanning project artifacts...");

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
      state.scanningCaches = false;
      document.getElementById("count-caches").textContent = String(state.caches.length);
      renderFilteredCaches();
      updateSummaryUI();
    })
    .catch(() => {
      state.scanningCaches = false;
      updateSummaryUI();
    });

  const artifactsTask = fetch(`/api/scan/artifacts?root=${encodeURIComponent(root)}`)
    .then((r) => r.json())
    .then((art) => {
      state.artifacts = art.items || [];
      state.scanningArtifacts = false;
      document.getElementById("count-artifacts").textContent = String(state.artifacts.length);
      renderFilteredArtifacts();
      updateSummaryUI();
    })
    .catch(() => {
      state.scanningArtifacts = false;
      updateSummaryUI();
    });

  const dirTask = loadDirectory(state.currentDir || ov.home_path);
  const largeTask = loadLargeFiles(state.largeMinMB);

  await Promise.allSettled([cachesTask, artifactsTask, dirTask, largeTask]);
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

// Filters & search
for (const pill of document.querySelectorAll(".pill[data-safety]")) {
  pill.addEventListener("click", () => {
    state.cacheFilterSafety = pill.dataset.safety;
    for (const p of document.querySelectorAll(".pill[data-safety]")) {
      p.classList.toggle("active", p === pill);
    }
    renderFilteredCaches();
  });
}

for (const pill of document.querySelectorAll(".pill[data-age]")) {
  pill.addEventListener("click", () => {
    state.artifactFilterAge = pill.dataset.age;
    for (const p of document.querySelectorAll(".pill[data-age]")) {
      p.classList.toggle("active", p === pill);
    }
    renderFilteredArtifacts();
  });
}

for (const pill of document.querySelectorAll(".pill[data-min-mb]")) {
  pill.addEventListener("click", () => {
    const mb = Number(pill.dataset.minMb) || 100;
    for (const p of document.querySelectorAll(".pill[data-min-mb]")) {
      p.classList.toggle("active", p === pill);
    }
    loadLargeFiles(mb);
  });
}

document.getElementById("filter-large-search").addEventListener("input", (e) => {
  state.largeSearch = e.target.value;
  renderFilteredLargeFiles();
});

document.getElementById("filter-caches-search").addEventListener("input", (e) => {
  state.cacheSearch = e.target.value;
  renderFilteredCaches();
});

document.getElementById("filter-artifacts-search").addEventListener("input", (e) => {
  state.artifactSearch = e.target.value;
  renderFilteredArtifacts();
});

document.getElementById("filter-explorer-search").addEventListener("input", (e) => {
  state.explorerSearch = e.target.value;
  renderExplorerEntries();
});

document.getElementById("btn-refresh").addEventListener("click", loadAll);

document.getElementById("btn-quit").addEventListener("click", async () => {
  const btn = document.getElementById("btn-quit");
  btn.disabled = true;
  btn.textContent = "Stopping...";
  try {
    await fetch("/api/shutdown", {
      method: "POST",
      headers: mutatingHeaders(),
    });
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
  for (const item of getAllSafeItems()) {
    state.selected.set(item.path, item);
  }
  renderFilteredCaches();
  renderFilteredArtifacts();
  updateSelectionUI();
});

document.getElementById("btn-scan-artifacts").addEventListener("click", async () => {
  const root = document.getElementById("artifact-root").value.trim();
  state.scanningArtifacts = true;
  setLoading("list-artifacts", "Scanning project artifacts...");
  updateSummaryUI();
  const res = await fetch(`/api/scan/artifacts?root=${encodeURIComponent(root)}`);
  const data = await res.json();
  state.artifacts = data.items || [];
  state.scanningArtifacts = false;
  document.getElementById("count-artifacts").textContent = String(state.artifacts.length);
  renderFilteredArtifacts();
  updateSummaryUI();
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
const trashToggle = document.getElementById("confirm-use-trash");
const confirmSubmitBtn = document.getElementById("btn-confirm-submit");

const updateConfirmCopy = () => {
  const items = Array.from(state.selected.values());
  const total = items.reduce((acc, i) => acc + (i.size_bytes || 0), 0);
  if (trashToggle.checked) {
    document.getElementById("confirm-summary").textContent =
      `This will move ${items.length} selected item(s) (~${fmtSize(total)}) to your system Trash.`;
    confirmSubmitBtn.textContent = "Move to Trash";
  } else {
    document.getElementById("confirm-summary").textContent =
      `This will permanently delete ${items.length} selected item(s), freeing up to ${fmtSize(total)}. This cannot be undone.`;
    confirmSubmitBtn.textContent = "Delete Permanently";
  }
};

trashToggle.addEventListener("change", updateConfirmCopy);

const openConfirmDialog = () => {
  const items = Array.from(state.selected.values());
  if (!items.length) return;
  trashToggle.checked = true;
  updateConfirmCopy();
  const list = document.getElementById("confirm-list");
  list.innerHTML = "";
  for (const item of items) {
    const li = document.createElement("li");
    li.textContent = `${fmtSize(item.size_bytes)} — ${item.path}`;
    list.appendChild(li);
  }
  dialog.showModal();
};

document.getElementById("btn-clean").addEventListener("click", openConfirmDialog);

document.getElementById("btn-clean-all-safe").addEventListener("click", () => {
  state.selected.clear();
  for (const item of getAllSafeItems()) {
    state.selected.set(item.path, item);
  }
  renderFilteredCaches();
  renderFilteredArtifacts();
  updateSelectionUI();
  openConfirmDialog();
});

dialog.addEventListener("close", async () => {
  const choice = dialog.returnValue;
  dialog.returnValue = "";
  if (choice !== "confirm") return;

  const targets = Array.from(state.selected.values());
  const mode = trashToggle.checked ? "trash" : "permanent";
  const res = await fetch("/api/clean", {
    method: "POST",
    headers: mutatingHeaders(),
    body: JSON.stringify({ targets, dryRun: false, mode }),
  });
  const data = await res.json();
  if (!res.ok) {
    showToast(`Cleanup error: ${data.error || "Unknown error"}`);
    return;
  }
  const errors = (data.results || []).filter(
    (r) => r.status === "error" || r.status === "blocked"
  );
  const actionLabel = mode === "trash" ? "Moved to Trash" : "Deleted";
  const suffix = errors.length ? ` (${errors.length} failed)` : "";
  showToast(`${actionLabel}! Freed ${fmtSize(data.total_freed_bytes)}${suffix}.`);
  await loadAll();
});

loadAll();
