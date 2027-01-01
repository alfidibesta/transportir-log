(() => {
  const state = {
    user: null,
    companyName: "",
    gateName: "Pos Gerbang Utama",
    currentPage: "dashboard",
    currentMasterTab: "transporters",
    transporters: [],
    drivers: [],
    vehicles: [],
    quickInsideItems: [],
    insideItems: [],
    logItems: [],
    blocklistItems: [],
    masterUsers: [],
    auditItems: [],
    blockMatches: [],
    pendingCheckInPayload: null,
    pendingDuplicateRetry: null,
    pager: {
      inside: { page: 1, size: 10 },
      logs: { page: 1, size: 25 },
      blocklist: { page: 1, size: 10 },
      transporters: { page: 1, size: 10 },
      drivers: { page: 1, size: 10 },
      vehicles: { page: 1, size: 10 },
      users: { page: 1, size: 10 },
      audit: { page: 1, size: 25 },
    },
  };

  function paginateSlice(items, key) {
    const p = state.pager[key];
    const total = items.length;
    const totalPages = Math.max(1, Math.ceil(total / p.size));
    if (p.page > totalPages) p.page = totalPages;
    if (p.page < 1) p.page = 1;
    const start = (p.page - 1) * p.size;
    return { rows: items.slice(start, start + p.size), total, totalPages, page: p.page, size: p.size, start };
  }

  function renderPager(pagerElId, key, info, onChange) {
    const el = $(pagerElId);
    if (!el) return;
    if (info.total === 0) {
      el.innerHTML = "";
      return;
    }
    const from = info.start + 1;
    const to = Math.min(info.start + info.size, info.total);
    el.innerHTML = `
      <span class="pager-info">Menampilkan ${from}&ndash;${to} dari ${info.total} data</span>
      <div class="pager-controls">
        <label style="display:inline-flex;align-items:center;gap:6px;">
          <span>Baris:</span>
          <select class="pager-size">
            ${[10, 25, 50, 100].map((s) => `<option value="${s}" ${info.size === s ? "selected" : ""}>${s}</option>`).join("")}
          </select>
        </label>
        <button type="button" class="btn btn-outline btn-sm pager-prev" ${info.page <= 1 ? "disabled" : ""}>&laquo; Sebelumnya</button>
        <span class="pager-page">Hal ${info.page} / ${info.totalPages}</span>
        <button type="button" class="btn btn-outline btn-sm pager-next" ${info.page >= info.totalPages ? "disabled" : ""}>Berikutnya &raquo;</button>
      </div>
    `;
    el.querySelector(".pager-size")?.addEventListener("change", (e) => {
      state.pager[key].size = Number(e.target.value) || 10;
      state.pager[key].page = 1;
      onChange();
    });
    el.querySelector(".pager-prev")?.addEventListener("click", () => {
      if (state.pager[key].page > 1) {
        state.pager[key].page--;
        onChange();
      }
    });
    el.querySelector(".pager-next")?.addEventListener("click", () => {
      if (state.pager[key].page < info.totalPages) {
        state.pager[key].page++;
        onChange();
      }
    });
  }

  const $ = (id) => document.getElementById(id);

  function esc(v) {
    return String(v ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function toast(msg, type = "info") {
    const el = document.createElement("div");
    el.className = `toast toast-${type}`;
    el.textContent = msg;
    $("toast-container").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, {
      credentials: "same-origin",
      headers: opts.body instanceof FormData ? undefined : { "Content-Type": "application/json", ...(opts.headers || {}) },
      ...opts,
    });
    if (res.status === 401 && url !== "/api/login" && url !== "/api/me") {
      showLogin();
      throw new Error("Sesi berakhir, silakan login kembali.");
    }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      const err = new Error(data.error || `Gagal (${res.status})`);
      err.status = res.status;
      err.data = data;
      if (res.status === 403 && data.code === "PASSWORD_CHANGE_REQUIRED") {
        if (state.user) state.user.must_change_password = true;
        openPasswordModal(true);
      }
      throw err;
    }
    return data;
  }

  function statusBadge(st) {
    const map = {
      INSIDE: ["DI DALAM", "badge-blue"],
      COMPLETED: ["SELESAI", "badge-green"],
      DENIED_BLOCKED: ["DITOLAK", "badge-red"],
      OVERRIDE_ADMIN: ["OVERRIDE", "badge-purple"],
      ACTIVE: ["AKTIF", "badge-red"],
      LIFTED: ["DICABUT", "badge-gray"],
      EXPIRED: ["KEDALUWARSA", "badge-amber"],
      CRITICAL: ["KRITIS", "badge-red"],
      HIGH: ["TINGGI", "badge-amber"],
      MEDIUM: ["SEDANG", "badge-blue"],
      LOW: ["RENDAH", "badge-gray"],
    };
    const [label, cls] = map[st] || [st, "badge-gray"];
    return `<span class="badge ${cls}">${esc(label)}</span>`;
  }

  function formatDuration(checkInStr) {
    if (!checkInStr) return "-";
    const d = new Date(checkInStr.replace(" ", "T"));
    if (isNaN(d.getTime())) return "-";
    const mins = Math.max(0, Math.floor((Date.now() - d.getTime()) / 60000));
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    return h > 0 ? `${h}j ${m}m` : `${m}m`;
  }

  function formatBytes(b) {
    if (!b) return "0 B";
    if (b < 1024) return `${b} B`;
    if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`;
    return `${(b / (1024 * 1024)).toFixed(2)} MB`;
  }

  function startClock() {
    const update = () => {
      const now = new Date();
      $("topbar-clock").textContent = now.toLocaleString("id-ID", {
        day: "2-digit", month: "short", year: "numeric",
        hour: "2-digit", minute: "2-digit", second: "2-digit",
      });
    };
    update();
    setInterval(update, 1000);
  }

  function showLogin() {
    state.user = null;
    $("modal-password").classList.add("hidden");
    $("login-view").classList.remove("hidden");
    $("app-shell").classList.add("hidden");
  }

  function openPasswordModal(forced = false) {
    $("password-form").reset();
    $("password-error").classList.add("hidden");
    $("password-modal-title").textContent = forced ? "Wajib Ganti Password" : "Ganti Password";
    $("password-modal-note").classList.toggle("hidden", !forced);
    $("btn-close-password-modal").classList.toggle("hidden", forced);
    $("btn-cancel-password").classList.toggle("hidden", forced);
    $("btn-password-logout").classList.toggle("hidden", !forced);
    $("modal-password").classList.remove("hidden");
    setTimeout(() => $("pw-current").focus(), 30);
  }

  function closePasswordModal() {
    $("modal-password").classList.add("hidden");
  }

  function showApp() {
    $("login-view").classList.add("hidden");
    $("app-shell").classList.remove("hidden");
    $("user-fullname").textContent = state.user.full_name;
    $("user-role").textContent = state.user.role === "ADMIN" ? "Administrator" : "Operator Pos";
    $("sidebar-company").textContent = state.companyName || "PT Operasional Logistik";
    $("topbar-gate").textContent = state.gateName || "Pos Gerbang Utama";
    $("ci-gate").value = state.gateName || "Pos Gerbang Utama";

    const isAdmin = state.user.role === "ADMIN";
    document.querySelectorAll(".admin-only").forEach((el) => {
      el.classList.toggle("hidden", !isAdmin);
    });
  }

  const pageMeta = {
    dashboard: ["Dashboard", "Ringkasan operasional pos gerbang hari ini"],
    checkin: ["Check-In / Keluar", "Pencatatan cepat masuk & keluar transportir dengan deteksi blocklist"],
    inside: ["Sedang di Dalam", "Daftar armada/transportir yang belum melakukan check-out"],
    logs: ["Riwayat Log", "Pencarian, filter, dan ekspor seluruh log keluar-masuk & insiden"],
    blocklist: ["Blocklist Orang Masuk", "Daftar hitam supir, personil, atau kendaraan yang dilarang masuk"],
    master: ["Master Data", "Kelola transportir, supir, kendaraan, dan akun pengguna"],
    settings: ["Backup & Pengaturan", "Konfigurasi pos gerbang, jadwal auto-backup, dan restore database"],
    audit: ["Audit Trail", "Catatan lengkap seluruh perubahan data sensitif dan override admin"],
    tutorial: ["Tutorial & Panduan", "Panduan lengkap penggunaan harian, blocklist, import CSV, pagination, dan backup"],
  };

  async function goPage(page) {
    state.currentPage = page;
    document.querySelectorAll(".nav-item").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.page === page);
    });
    document.querySelectorAll(".page").forEach((sec) => {
      sec.classList.toggle("active", sec.id === `page-${page}`);
    });
    const [title, sub] = pageMeta[page] || ["", ""];
    $("page-title").textContent = title;
    $("page-subtitle").textContent = sub;

    try {
      if (page === "dashboard") await loadDashboard();
      else if (page === "checkin") { await loadMasterCaches(); await loadQuickInside(); }
      else if (page === "inside") await loadInside();
      else if (page === "logs") await loadLogs();
      else if (page === "blocklist") await loadBlocklist();
      else if (page === "master") await loadMasterTab("transporters");
      else if (page === "settings") await loadSettingsAndBackup();
      else if (page === "audit") await loadAudit();
    } catch (e) {
      toast(e.message, "error");
    }
  }

  // --- DASHBOARD ---
  async function loadDashboard() {
    const data = await api("/api/dashboard");
    const st = data.stats;
    $("kpi-entered").textContent = st.entered_today;
    $("kpi-completed").textContent = st.completed_today;
    $("kpi-inside").textContent = st.inside_now;
    $("kpi-denied").textContent = st.denied_today;
    $("kpi-blocklist").textContent = st.active_blocklist;
    $("kpi-override").textContent = st.override_today;
    $("nav-inside-badge").textContent = st.inside_now;
    $("nav-block-badge").textContent = st.active_blocklist;

    // Sidebar backup indicator
    const bk = data.backup;
    $("sidebar-backup-status").innerHTML = bk.enabled
      ? `<span class="dot dot-green"></span><span class="backup-text">Auto-Backup: tiap ${bk.interval_minutes}m</span>`
      : `<span class="dot dot-gray"></span><span class="backup-text">Auto-Backup Nonaktif</span>`;

    $("dashboard-backup").innerHTML = `
      <p><strong>Status:</strong> ${bk.enabled ? '<span class="badge badge-green">AKTIF</span>' : '<span class="badge badge-gray">NONAKTIF</span>'}</p>
      <p><strong>Interval:</strong> Setiap ${bk.interval_minutes} menit (serta otomatis saat aplikasi dibuka)</p>
      <p><strong>Backup Terakhir:</strong> ${esc(bk.last_backup_at || "Belum ada")}</p>
      <p><strong>File Terakhir:</strong> <code>${esc(bk.last_backup_file || "-")}</code></p>
    `;

    // Overstay
    if (data.overstay_list && data.overstay_list.length > 0) {
      $("overstay-panel").classList.remove("hidden");
      $("overstay-hours-label").textContent = data.overstay_hours;
      $("overstay-list").innerHTML = renderInsideTable(data.overstay_list, true);
      bindCheckoutButtons($("overstay-list"));
    } else {
      $("overstay-panel").classList.add("hidden");
    }

    // Recent
    const recent = data.recent_logs || [];
    if (recent.length === 0) {
      $("dashboard-recent").innerHTML = `<div class="empty-state">Belum ada aktivitas log hari ini.</div>`;
    } else {
      $("dashboard-recent").innerHTML = `
        <table>
          <thead><tr><th>Waktu</th><th>No. Polisi / Supir</th><th>Transportir</th><th>Status</th></tr></thead>
          <tbody>
            ${recent.map((r) => `
              <tr>
                <td>${esc(r.check_in_at)}</td>
                <td><strong>${esc(r.plate_number)}</strong><br/><span class="muted">${esc(r.driver_name)}</span></td>
                <td>${esc(r.transporter_name)}</td>
                <td>${statusBadge(r.status)}</td>
              </tr>
            `).join("")}
          </tbody>
        </table>
      `;
    }
  }

  // --- CHECK-IN & BLOCKLIST CHECK ---
  async function loadMasterCaches() {
    const [tr, dr, vh] = await Promise.all([
      api("/api/transporters"),
      api("/api/drivers"),
      api("/api/vehicles"),
    ]);
    state.transporters = tr.items || [];
    state.drivers = dr.items || [];
    state.vehicles = vh.items || [];

    $("transporter-datalist").innerHTML = state.transporters.map((t) => `<option value="${esc(t.name)}"></option>`).join("");
    $("driver-datalist").innerHTML = state.drivers.map((d) => `<option value="${esc(d.full_name)}">${esc(d.id_number)}</option>`).join("");
    $("vehicle-datalist").innerHTML = state.vehicles.map((v) => `<option value="${esc(v.plate_number)}">${esc(v.transporter_name)}</option>`).join("");
  }

  let checkTimer = null;
  function scheduleLiveBlockCheck() {
    clearTimeout(checkTimer);
    checkTimer = setTimeout(async () => {
      const full_name = $("ci-driver").value.trim();
      const id_number = $("ci-idnum").value.trim();
      const plate_number = $("ci-plate").value.trim();
      if (!id_number && !plate_number && full_name.length < 3) {
        $("live-block-banner").classList.add("hidden");
        state.blockMatches = [];
        return;
      }
      try {
        const res = await api("/api/blocklist/check", {
          method: "POST",
          body: JSON.stringify({ full_name, id_number, plate_number }),
        });
        state.blockMatches = res.matches || [];
        if (res.blocked) {
          $("live-block-banner").classList.remove("hidden");
          $("live-block-banner").innerHTML = `<strong>PERINGATAN BLOCKLIST!</strong> Ditemukan ${res.matches.length} kecocokan aktif (${res.matches.map((m) => esc(m.full_name)).join(", ")}).`;
        } else {
          $("live-block-banner").classList.add("hidden");
        }
      } catch (_) {}
    }, 300);
  }

  function readCheckInForm() {
    return {
      transporter_name: $("ci-transporter").value.trim(),
      plate_number: $("ci-plate").value.trim().toUpperCase(),
      vehicle_type: $("ci-vtype").value,
      driver_id_type: $("ci-idtype").value,
      driver_id_number: $("ci-idnum").value.trim(),
      driver_name: $("ci-driver").value.trim(),
      driver_phone: $("ci-phone").value.trim(),
      helper_name: $("ci-helper").value.trim(),
      do_number: $("ci-do").value.trim(),
      cargo_type: $("ci-cargo").value.trim(),
      purpose: $("ci-purpose").value.trim(),
      gate_name: $("ci-gate").value.trim() || state.gateName,
      notes: $("ci-notes").value.trim(),
    };
  }

  function resetCheckInForm() {
    $("checkin-form").reset();
    $("ci-gate").value = state.gateName;
    $("live-block-banner").classList.add("hidden");
    state.blockMatches = [];
    state.pendingCheckInPayload = null;
  }

  function openBlockAlertModal(matches, payload) {
    state.pendingCheckInPayload = payload;
    state.blockMatches = matches;
    $("override-section").classList.add("hidden");
    $("btn-confirm-override").classList.add("hidden");
    $("ov-user").value = state.user?.role === "ADMIN" ? state.user.username : "admin";
    $("ov-pass").value = "";
    $("ov-reason").value = "";

    const matchLabel = (mt) => {
      if (mt.includes("EXACT_ID") && mt.includes("EXACT_PLATE")) return "Cocok Persis: NIK/ID & No. Polisi";
      if (mt.includes("EXACT_ID")) return "Cocok Persis: NIK / No. Identitas";
      if (mt.includes("EXACT_PLATE")) return "Cocok Persis: No. Polisi Kendaraan";
      return "Kemiripan Nama Supir";
    };

    $("block-alert-details").innerHTML = matches.map((m) => `
      <div class="block-match-card">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px;">
          <strong>${esc(m.full_name)}</strong>
          <div>${statusBadge(m.severity)} <span class="badge badge-gray">${esc(m.block_type === "PERMANENT" ? "PERMANEN" : "SEMENTARA")}</span></div>
        </div>
        <div class="muted" style="color:#7f1d1d;margin-bottom:4px;"><strong>${esc(matchLabel(m.match_type || ""))}</strong></div>
        <div style="font-size:13px;">
          <div><strong>ID (${esc(m.id_type)}):</strong> ${esc(m.id_number || "-")} &bull; <strong>No. Pol:</strong> ${esc(m.plate_number || "-")}</div>
          <div><strong>Transportir:</strong> ${esc(m.transporter_name || "-")}</div>
          <div><strong>Kategori:</strong> ${esc(m.category)}</div>
          <div><strong>Alasan:</strong> ${esc(m.reason)}</div>
          <div><strong>Berlaku:</strong> ${esc(m.start_date)} ${m.end_date ? `s/d ${esc(m.end_date)}` : "(Permanen)"}</div>
          ${m.evidence_note ? `<div><strong>Catatan Bukti:</strong> ${esc(m.evidence_note)}</div>` : ""}
        </div>
      </div>
    `).join("");

    $("modal-block-alert").classList.remove("hidden");
  }

  function closeBlockAlertModal() {
    $("modal-block-alert").classList.add("hidden");
  }

  function showDuplicateModal(duplicates, retry) {
    state.pendingDuplicateRetry = retry;
    $("duplicate-details").innerHTML = duplicates.map((d) => `
      <div class="block-match-card" style="margin-bottom:8px;">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:4px;">
          <strong>${esc(d.driver_name)}</strong>
          ${statusBadge(d.status)}
        </div>
        <div style="font-size:13px;">
          <div><strong>No. Polisi:</strong> ${esc(d.plate_number)} &bull; <strong>NIK:</strong> ${esc(d.driver_id_number)}</div>
          <div><strong>Transportir:</strong> ${esc(d.transporter_name)}</div>
          <div><strong>Kode Log:</strong> ${esc(d.log_code)} &bull; <strong>Masuk:</strong> ${esc(d.check_in_at)} (${formatDuration(d.check_in_at)})</div>
        </div>
      </div>
    `).join("");
    $("modal-duplicate").classList.remove("hidden");
  }

  function closeDuplicateModal() {
    $("modal-duplicate").classList.add("hidden");
    state.pendingDuplicateRetry = null;
  }

  async function finishCheckInSuccess(res, successMsg) {
    toast(successMsg ? `${successMsg} (${res.log_code})` : `Check-In berhasil (${res.log_code})`, "success");
    state.pendingDuplicateRetry = null;
    closeDuplicateModal();
    closeBlockAlertModal();
    resetCheckInForm();
    await loadMasterCaches();
    await loadQuickInside();
    await loadDashboard();
  }

  async function sendCheckIn(baseBody, confirmDuplicate = false, successMsg = "") {
    try {
      const res = await api("/api/logs/checkin", {
        method: "POST",
        body: JSON.stringify({ ...baseBody, confirm_duplicate: confirmDuplicate }),
      });
      await finishCheckInSuccess(res, successMsg);
    } catch (err) {
      if (err.status === 409 && err.data?.duplicate) {
        showDuplicateModal(err.data.duplicates || [], () => sendCheckIn(baseBody, true, successMsg));
      } else {
        toast(err.message, "error");
      }
    }
  }

  function renderQuickInside() {
    const q = ($("quick-inside-q")?.value || "").trim().toLowerCase();
    const items = (state.quickInsideItems || []).filter((r) => {
      if (!q) return true;
      return (
        (r.plate_number || "").toLowerCase().includes(q) ||
        (r.driver_name || "").toLowerCase().includes(q) ||
        (r.transporter_name || "").toLowerCase().includes(q) ||
        (r.log_code || "").toLowerCase().includes(q)
      );
    });
    if (items.length === 0) {
      $("quick-inside-list").innerHTML = `<div class="empty-state">${q ? "Tidak ada kendaraan cocok dengan pencarian." : "Tidak ada kendaraan di dalam area saat ini."}</div>`;
      return;
    }
    $("quick-inside-list").innerHTML = items.map((r) => `
      <div class="quick-item">
        <div>
          <strong>${esc(r.plate_number)}</strong> ${r.status === "OVERRIDE_ADMIN" ? statusBadge("OVERRIDE_ADMIN") : ""}
          <div class="quick-meta">${esc(r.driver_name)} &bull; ${esc(r.transporter_name)}</div>
          <div class="quick-meta">Masuk: ${esc(r.check_in_at)} (${formatDuration(r.check_in_at)})</div>
        </div>
        <button class="btn btn-success btn-sm btn-checkout" data-id="${r.id}">Check-Out</button>
      </div>
    `).join("");
    bindCheckoutButtons($("quick-inside-list"));
  }

  async function loadQuickInside() {
    const data = await api("/api/logs?status=ACTIVE_INSIDE&limit=50");
    state.quickInsideItems = data.items || [];
    $("nav-inside-badge").textContent = state.quickInsideItems.length;
    renderQuickInside();
  }

  function renderInsideTable(items, compact = false) {
    if (!items || items.length === 0) {
      return `<div class="empty-state">Tidak ada transportir di dalam area.</div>`;
    }
    return `
      <table>
        <thead>
          <tr>
            <th>Kode</th>
            <th>No. Polisi</th>
            <th>Supir / NIK</th>
            <th>Transportir</th>
            ${compact ? "" : "<th>No. DO / Muatan</th>"}
            <th>Waktu Masuk</th>
            <th>Durasi</th>
            <th>Status</th>
            <th>Aksi</th>
          </tr>
        </thead>
        <tbody>
          ${items.map((r) => `
            <tr>
              <td><code>${esc(r.log_code)}</code></td>
              <td><strong>${esc(r.plate_number)}</strong></td>
              <td>${esc(r.driver_name)}<br/><span class="muted">${esc(r.driver_id_number)}</span></td>
              <td>${esc(r.transporter_name)}</td>
              ${compact ? "" : `<td>${esc(r.do_number || "-")}<br/><span class="muted">${esc(r.cargo_type || "")}</span></td>`}
              <td>${esc(r.check_in_at)}</td>
              <td><strong>${formatDuration(r.check_in_at)}</strong></td>
              <td>${statusBadge(r.status)}</td>
              <td><button class="btn btn-success btn-sm btn-checkout" data-id="${r.id}">Check-Out</button></td>
            </tr>
          `).join("")}
        </tbody>
      </table>
    `;
  }

  function bindCheckoutButtons(container) {
    container.querySelectorAll(".btn-checkout").forEach((btn) => {
      btn.addEventListener("click", () => openCheckoutModal(btn.dataset.id));
    });
  }

  function openCheckoutModal(id) {
    openModal("Check-Out Kendaraan", `
      <form id="form-checkout" class="form-stack">
        <div class="field">
          <label for="co-notes">Keterangan Check-Out *</label>
          <textarea id="co-notes" rows="3" placeholder="Contoh: Keluar dengan segel utuh" required></textarea>
        </div>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-success">Simpan Check-Out</button>
        </div>
      </form>
    `);
    $("form-checkout").addEventListener("submit", async (e) => {
      e.preventDefault();
      const notes = $("co-notes").value.trim();
      if (!notes) {
        toast("Keterangan check-out wajib diisi.", "error");
        return;
      }
      try {
        await api(`/api/logs/${id}/checkout`, { method: "POST", body: JSON.stringify({ notes }) });
        closeModal();
        toast("Check-Out berhasil dicatat.", "success");
        await loadDashboard();
        if (state.currentPage === "checkin") await loadQuickInside();
        if (state.currentPage === "inside") await loadInside();
      } catch (err) {
        toast(err.message, "error");
      }
    });
  }

  function openEditNotesModal(item) {
    openModal(`Edit Catatan ${item.log_code}`, `
      <form id="form-notes" class="form-stack">
        <div class="field">
          <label for="en-notes">Catatan</label>
          <textarea id="en-notes" rows="4" placeholder="Catatan tambahan pemeriksaan">${esc(item.notes || "")}</textarea>
        </div>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-primary">Simpan Catatan</button>
        </div>
      </form>
    `);
    $("form-notes").addEventListener("submit", async (e) => {
      e.preventDefault();
      try {
        await api(`/api/logs/${item.id}/notes`, {
          method: "PUT",
          body: JSON.stringify({ notes: $("en-notes").value.trim() }),
        });
        closeModal();
        toast("Catatan berhasil diperbarui.", "success");
        await loadLogs();
      } catch (err) {
        toast(err.message, "error");
      }
    });
  }

  function renderInsidePage() {
    const info = paginateSlice(state.insideItems || [], "inside");
    $("inside-table").innerHTML = renderInsideTable(info.rows, false);
    bindCheckoutButtons($("inside-table"));
    renderPager("inside-pager", "inside", info, renderInsidePage);
  }

  async function loadInside() {
    const q = ($("inside-q")?.value || "").trim();
    const params = new URLSearchParams({ status: "ACTIVE_INSIDE", limit: "500" });
    if (q) params.set("q", q);
    const data = await api(`/api/logs?${params.toString()}`);
    state.insideItems = data.items || [];
    state.pager.inside.page = 1;
    renderInsidePage();
    if (!q) {
      $("nav-inside-badge").textContent = state.insideItems.length;
    }
  }

  // --- LOGS ---
  function renderLogsPage() {
    const items = state.logItems || [];
    if (items.length === 0) {
      $("logs-table").innerHTML = `<div class="empty-state">Tidak ada data log sesuai filter.</div>`;
      $("logs-pager").innerHTML = "";
      return;
    }
    const info = paginateSlice(items, "logs");
    $("logs-table").innerHTML = `
      <table>
        <thead>
          <tr>
            <th>Kode</th>
            <th>Status</th>
            <th>Masuk / Keluar</th>
            <th>No. Polisi / Transportir</th>
            <th>Supir / NIK</th>
            <th>DO / Muatan</th>
            <th>Petugas / Catatan</th>
            <th>Aksi</th>
          </tr>
        </thead>
        <tbody>
          ${info.rows.map((r) => `
            <tr>
              <td><code>${esc(r.log_code)}</code></td>
              <td>${statusBadge(r.status)}</td>
              <td>
                <div>${esc(r.check_in_at)}</div>
                <div class="muted">${r.check_out_at ? "Keluar: " + esc(r.check_out_at) : "Belum keluar"}</div>
              </td>
              <td><strong>${esc(r.plate_number)}</strong><br/><span class="muted">${esc(r.transporter_name)}</span></td>
              <td>${esc(r.driver_name)}<br/><span class="muted">${esc(r.driver_id_number)}</span></td>
              <td>${esc(r.do_number || "-")}<br/><span class="muted">${esc(r.cargo_type || "")}</span></td>
              <td>
                <div class="muted">In: ${esc(r.operator_in_name || "-")} ${r.operator_out_name ? "| Out: " + esc(r.operator_out_name) : ""}</div>
                ${r.override_reason ? `<div class="text-purple" style="font-size:12px;"><strong>Override (${esc(r.override_by_name)}):</strong> ${esc(r.override_reason)}</div>` : ""}
                ${r.notes ? `<div style="font-size:12px;">${esc(r.notes)}</div>` : ""}
              </td>
              <td><button class="btn btn-outline btn-sm btn-edit-notes" data-id="${r.id}">Edit Catatan</button></td>
            </tr>
          `).join("")}
        </tbody>
      </table>
    `;
    $("logs-table").querySelectorAll(".btn-edit-notes").forEach((btn) => {
      btn.addEventListener("click", () => {
        const item = items.find((x) => String(x.id) === btn.dataset.id);
        if (item) openEditNotesModal(item);
      });
    });
    renderPager("logs-pager", "logs", info, renderLogsPage);
  }

  async function loadLogs() {
    const params = new URLSearchParams({
      q: $("logs-q").value.trim(),
      status: $("logs-status").value,
      from: $("logs-from").value,
      to: $("logs-to").value,
      limit: "1000",
    });
    const data = await api(`/api/logs?${params.toString()}`);
    state.logItems = data.items || [];
    state.pager.logs.page = 1;
    renderLogsPage();
  }

  // --- BLOCKLIST ---
  function renderBlocklistPage() {
    const items = state.blocklistItems || [];
    if (items.length === 0) {
      $("blocklist-table").innerHTML = `<div class="empty-state">Tidak ada data blocklist sesuai filter.</div>`;
      $("blocklist-pager").innerHTML = "";
      return;
    }
    const info = paginateSlice(items, "blocklist");
    const isAdmin = state.user.role === "ADMIN";
    $("blocklist-table").innerHTML = `
      <table>
        <thead>
          <tr>
            <th>Nama &amp; Identitas</th>
            <th>No. Pol / Transportir</th>
            <th>Kategori &amp; Alasan</th>
            <th>Risiko</th>
            <th>Masa Berlaku</th>
            <th>Status</th>
            ${isAdmin ? "<th>Aksi</th>" : ""}
          </tr>
        </thead>
        <tbody>
          ${info.rows.map((b) => `
            <tr>
              <td><strong>${esc(b.full_name)}</strong><br/><span class="muted">${esc(b.id_type)}: ${esc(b.id_number || "-")}</span></td>
              <td><strong>${esc(b.plate_number || "-")}</strong><br/><span class="muted">${esc(b.transporter_name || "-")}</span></td>
              <td>
                <strong>${esc(b.category)}</strong><br/>
                <span>${esc(b.reason)}</span>
                ${b.lifted_reason ? `<div class="muted" style="color:#0f7b0f;">Dicabut (${esc(b.lifted_by_name)}): ${esc(b.lifted_reason)}</div>` : ""}
              </td>
              <td>${statusBadge(b.severity)}</td>
              <td>${esc(b.block_type === "PERMANENT" ? "Permanen" : "Sementara")}<br/><span class="muted">${esc(b.start_date)}${b.end_date ? " s/d " + esc(b.end_date) : ""}</span></td>
              <td>${statusBadge(b.status)}</td>
              ${isAdmin ? `
                <td>
                  <div style="display:flex;gap:6px;flex-wrap:wrap;">
                    <button class="btn btn-outline btn-sm btn-edit-bl" data-id="${b.id}">Edit</button>
                    ${b.status === "ACTIVE" ? `<button class="btn btn-success btn-sm btn-lift-bl" data-id="${b.id}" data-name="${esc(b.full_name)}">Cabut Blokir</button>` : ""}
                  </div>
                </td>
              ` : ""}
            </tr>
          `).join("")}
        </tbody>
      </table>
    `;

    if (isAdmin) {
      $("blocklist-table").querySelectorAll(".btn-edit-bl").forEach((btn) => {
        btn.addEventListener("click", () => {
          const item = items.find((x) => String(x.id) === btn.dataset.id);
          if (item) openBlocklistForm(item);
        });
      });
      $("blocklist-table").querySelectorAll(".btn-lift-bl").forEach((btn) => {
        btn.addEventListener("click", () => openLiftModal(btn.dataset.id, btn.dataset.name));
      });
    }
    renderPager("blocklist-pager", "blocklist", info, renderBlocklistPage);
  }

  async function loadBlocklist() {
    const params = new URLSearchParams({
      q: $("bl-q").value.trim(),
      status: $("bl-status").value,
      severity: $("bl-severity").value,
    });
    const data = await api(`/api/blocklist?${params.toString()}`);
    state.blocklistItems = data.items || [];
    const activeCount = state.blocklistItems.filter((i) => i.status === "ACTIVE").length;
    if ($("bl-status").value === "ACTIVE") $("nav-block-badge").textContent = activeCount;
    state.pager.blocklist.page = 1;
    renderBlocklistPage();
  }

  function openModal(title, html) {
    $("modal-form-title").textContent = title;
    $("modal-form-body").innerHTML = html;
    $("modal-form").classList.remove("hidden");
  }

  function closeModal() {
    $("modal-form").classList.add("hidden");
  }

  function openBlocklistForm(item = null) {
    const today = new Date().toISOString().slice(0, 10);
    openModal(item ? "Edit Data Blocklist" : "Tambah Blocklist Baru", `
      <form id="form-bl" class="form-grid">
        <div class="field col-2">
          <label>Nama Lengkap *</label>
          <input name="full_name" value="${esc(item?.full_name || "")}" required />
        </div>
        <div class="field">
          <label>Tipe Identitas</label>
          <select name="id_type">
            ${["KTP", "SIM", "Paspor", "Lainnya"].map((t) => `<option ${item?.id_type === t ? "selected" : ""}>${t}</option>`).join("")}
          </select>
        </div>
        <div class="field">
          <label>Nomor Identitas (NIK/SIM)</label>
          <input name="id_number" value="${esc(item?.id_number || "")}" placeholder="Sangat disarankan diisi" />
        </div>
        <div class="field">
          <label>No. Polisi Terkait (Opsional)</label>
          <input name="plate_number" class="uppercase" value="${esc(item?.plate_number || "")}" />
        </div>
        <div class="field">
          <label>Transportir Terkait (Opsional)</label>
          <input name="transporter_name" value="${esc(item?.transporter_name || "")}" />
        </div>
        <div class="field">
          <label>Kategori Pelanggaran *</label>
          <select name="category">
            ${["Pelanggaran K3", "Kekerasan/Ancaman", "Pencurian", "Dokumen Palsu", "Dilarang Manajemen", "Lainnya"]
              .map((c) => `<option ${item?.category === c ? "selected" : ""}>${c}</option>`).join("")}
          </select>
        </div>
        <div class="field">
          <label>Tingkat Risiko</label>
          <select name="severity">
            <option value="CRITICAL" ${item?.severity === "CRITICAL" ? "selected" : ""}>Kritis (CRITICAL)</option>
            <option value="HIGH" ${!item || item?.severity === "HIGH" ? "selected" : ""}>Tinggi (HIGH)</option>
            <option value="MEDIUM" ${item?.severity === "MEDIUM" ? "selected" : ""}>Sedang (MEDIUM)</option>
            <option value="LOW" ${item?.severity === "LOW" ? "selected" : ""}>Rendah (LOW)</option>
          </select>
        </div>
        <div class="field">
          <label>Jenis Blokir</label>
          <select name="block_type" id="bl-form-type">
            <option value="PERMANENT" ${!item || item?.block_type === "PERMANENT" ? "selected" : ""}>Permanen</option>
            <option value="TEMPORARY" ${item?.block_type === "TEMPORARY" ? "selected" : ""}>Sementara</option>
          </select>
        </div>
        <div class="field">
          <label>Tanggal Mulai</label>
          <input type="date" name="start_date" value="${esc(item?.start_date || today)}" required />
        </div>
        <div class="field col-2" id="bl-end-date-wrap">
          <label>Tanggal Berakhir (Wajib jika Sementara)</label>
          <input type="date" name="end_date" value="${esc(item?.end_date || "")}" />
        </div>
        <div class="field col-2">
          <label>Alasan Blokir *</label>
          <textarea name="reason" rows="3" required>${esc(item?.reason || "")}</textarea>
        </div>
        <div class="field col-2">
          <label>Catatan Bukti / No. Berita Acara</label>
          <input name="evidence_note" value="${esc(item?.evidence_note || "")}" />
        </div>
        <div class="form-actions col-2">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-danger">${item ? "Simpan Perubahan" : "Simpan ke Blocklist"}</button>
        </div>
      </form>
    `);

    const syncEnd = () => {
      const isTemp = $("bl-form-type").value === "TEMPORARY";
      $("bl-end-date-wrap").classList.toggle("hidden", !isTemp);
    };
    $("bl-form-type").addEventListener("change", syncEnd);
    syncEnd();

    $("form-bl").addEventListener("submit", async (e) => {
      e.preventDefault();
      const fd = new FormData(e.target);
      const body = Object.fromEntries(fd.entries());
      if (body.block_type === "PERMANENT") body.end_date = "";
      try {
        await api(item ? `/api/blocklist/${item.id}` : "/api/blocklist", {
          method: item ? "PUT" : "POST",
          body: JSON.stringify(body),
        });
        toast(item ? "Data blocklist diperbarui." : "Berhasil ditambahkan ke blocklist.", "success");
        closeModal();
        await loadBlocklist();
        await loadDashboard();
      } catch (err) {
        toast(err.message, "error");
      }
    });
  }

  function openLiftModal(id, name) {
    openModal(`Cabut Blokir (Unblock): ${name}`, `
      <form id="form-lift" class="form-stack">
        <p class="muted">Pencabutan blokir tidak menghapus riwayat data, melainkan mengubah status menjadi <strong>DICABUT</strong> dengan jejak audit.</p>
        <div class="field">
          <label>Alasan Pencabutan Blokir *</label>
          <textarea name="reason" rows="3" placeholder="Contoh: Masa sanksi selesai dan sudah dilakukan pembinaan." required></textarea>
        </div>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-success">Konfirmasi Cabut Blokir</button>
        </div>
      </form>
    `);
    $("form-lift").addEventListener("submit", async (e) => {
      e.preventDefault();
      const reason = new FormData(e.target).get("reason");
      try {
        await api(`/api/blocklist/${id}/lift`, { method: "POST", body: JSON.stringify({ reason }) });
        toast("Blokir berhasil dicabut.", "success");
        closeModal();
        await loadBlocklist();
        await loadDashboard();
      } catch (err) {
        toast(err.message, "error");
      }
    });
  }

  // --- MASTER DATA ---
  function transporterOptions(selectedId) {
    const selected = selectedId == null ? "" : String(selectedId);
    return `<option value="">- Tanpa transportir -</option>` + (state.transporters || []).map((t) =>
      `<option value="${t.id}" ${String(t.id) === selected ? "selected" : ""}>${esc(t.name)}</option>`
    ).join("");
  }

  function openTransporterEditModal(t) {
    openModal(`Edit Transportir ${t.code || ""}`, `
      <form id="form-tr-edit" class="form-stack">
        <div class="field"><label>Kode</label><input name="code" class="uppercase" value="${esc(t.code || "")}" /></div>
        <div class="field"><label>Nama Perusahaan *</label><input name="name" required value="${esc(t.name || "")}" /></div>
        <div class="field"><label>Contact Person</label><input name="contact_person" value="${esc(t.contact_person || "")}" /></div>
        <div class="field"><label>No. Telepon</label><input name="phone" value="${esc(t.phone || "")}" /></div>
        <div class="field"><label>Alamat</label><textarea name="address" rows="2">${esc(t.address || "")}</textarea></div>
        <label style="display:flex;align-items:center;gap:8px;"><input type="checkbox" name="is_active" ${t.is_active ? "checked" : ""} /> Transportir Aktif</label>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-primary">Simpan Perubahan</button>
        </div>
      </form>
    `);
    $("form-tr-edit").addEventListener("submit", async (e) => {
      e.preventDefault();
      const fd = new FormData(e.target);
      try {
        await api(`/api/transporters/${t.id}`, {
          method: "PUT",
          body: JSON.stringify({
            code: fd.get("code"),
            name: fd.get("name"),
            contact_person: fd.get("contact_person"),
            phone: fd.get("phone"),
            address: fd.get("address"),
            is_active: fd.get("is_active") === "on",
          }),
        });
        toast("Data transportir berhasil diperbarui.", "success");
        closeModal();
        loadMasterTab("transporters");
      } catch (err) { toast(err.message, "error"); }
    });
  }

  function openDriverEditModal(d) {
    openModal("Edit Data Supir", `
      <form id="form-dr-edit" class="form-stack">
        <div class="field"><label>Nama Lengkap *</label><input name="full_name" required value="${esc(d.full_name || "")}" /></div>
        <div class="field"><label>Tipe Identitas</label><select name="id_type">${["KTP", "SIM", "Paspor", "Lainnya"].map((x) => `<option value="${x}" ${d.id_type === x ? "selected" : ""}>${x}</option>`).join("")}</select></div>
        <div class="field"><label>No. KTP / SIM (NIK) *</label><input name="id_number" required value="${esc(d.id_number || "")}" /></div>
        <div class="field"><label>No. HP</label><input name="phone" value="${esc(d.phone || "")}" /></div>
        <div class="field"><label>Transportir</label><select name="transporter_id">${transporterOptions(d.transporter_id)}</select></div>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-primary">Simpan Perubahan</button>
        </div>
      </form>
    `);
    $("form-dr-edit").addEventListener("submit", async (e) => {
      e.preventDefault();
      const fd = new FormData(e.target);
      try {
        await api(`/api/drivers/${d.id}`, {
          method: "PUT",
          body: JSON.stringify({
            full_name: fd.get("full_name"),
            id_type: fd.get("id_type"),
            id_number: fd.get("id_number"),
            phone: fd.get("phone"),
            transporter_id: Number(fd.get("transporter_id") || 0),
          }),
        });
        toast("Data supir berhasil diperbarui.", "success");
        closeModal();
        loadMasterTab("drivers");
      } catch (err) { toast(err.message, "error"); }
    });
  }

  function openVehicleEditModal(v) {
    const types = ["Truk", "Wingbox", "CDD Box", "CDE", "Trailer 40ft", "Pickup", "Lainnya"];
    openModal("Edit Data Kendaraan", `
      <form id="form-vh-edit" class="form-stack">
        <div class="field"><label>No. Polisi *</label><input name="plate_number" class="uppercase" required value="${esc(v.plate_number || "")}" /></div>
        <div class="field"><label>Jenis Kendaraan</label><select name="vehicle_type">${types.map((x) => `<option value="${x}" ${v.vehicle_type === x ? "selected" : ""}>${x}</option>`).join("")}${v.vehicle_type && !types.includes(v.vehicle_type) ? `<option value="${esc(v.vehicle_type)}" selected>${esc(v.vehicle_type)}</option>` : ""}</select></div>
        <div class="field"><label>Transportir</label><select name="transporter_id">${transporterOptions(v.transporter_id)}</select></div>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-primary">Simpan Perubahan</button>
        </div>
      </form>
    `);
    $("form-vh-edit").addEventListener("submit", async (e) => {
      e.preventDefault();
      const fd = new FormData(e.target);
      try {
        await api(`/api/vehicles/${v.id}`, {
          method: "PUT",
          body: JSON.stringify({
            plate_number: fd.get("plate_number"),
            vehicle_type: fd.get("vehicle_type"),
            transporter_id: Number(fd.get("transporter_id") || 0),
          }),
        });
        toast("Data kendaraan berhasil diperbarui.", "success");
        closeModal();
        loadMasterTab("vehicles");
      } catch (err) { toast(err.message, "error"); }
    });
  }

  function renderMasterTab(tab) {
    const q = ($("master-q")?.value || "").trim().toLowerCase();
    const isAdmin = state.user.role === "ADMIN";

    if (tab === "transporters") {
      const items = (state.transporters || []).filter((t) => {
        if (!q) return true;
        return (
          (t.code || "").toLowerCase().includes(q) ||
          (t.name || "").toLowerCase().includes(q) ||
          (t.contact_person || "").toLowerCase().includes(q) ||
          (t.phone || "").toLowerCase().includes(q) ||
          (t.address || "").toLowerCase().includes(q)
        );
      });
      const info = paginateSlice(items, "transporters");
      $("transporters-table").innerHTML = items.length ? `
        <table>
          <thead><tr><th>Kode</th><th>Nama Perusahaan</th><th>Kontak / HP</th><th>Alamat</th>${isAdmin ? "<th>Aksi</th>" : ""}</tr></thead>
          <tbody>
            ${info.rows.map((t) => `
              <tr>
                <td><code>${esc(t.code)}</code></td>
                <td><strong>${esc(t.name)}</strong></td>
                <td>${esc(t.contact_person || "-")}<br/><span class="muted">${esc(t.phone || "")}</span></td>
                <td>${esc(t.address || "-")}</td>
                ${isAdmin ? `<td><div style="display:flex;gap:6px;"><button class="btn btn-outline btn-sm btn-edit-tr" data-id="${t.id}">Edit</button><button class="btn btn-danger btn-sm btn-del-tr" data-id="${t.id}" data-name="${esc(t.name)}">Hapus</button></div></td>` : ""}
              </tr>
            `).join("")}
          </tbody>
        </table>
      ` : `<div class="empty-state">${q ? "Tidak ada transportir cocok dengan pencarian." : "Belum ada data transportir."}</div>`;
      renderPager("transporters-pager", "transporters", info, () => renderMasterTab("transporters"));

      if (isAdmin) {
        $("transporters-table").querySelectorAll(".btn-edit-tr").forEach((btn) => {
          btn.addEventListener("click", () => {
            const t = (state.transporters || []).find((x) => String(x.id) === btn.dataset.id);
            if (t) openTransporterEditModal(t);
          });
        });
        $("transporters-table").querySelectorAll(".btn-del-tr").forEach((btn) => {
          btn.addEventListener("click", async () => {
            if (!confirm(`Hapus transportir "${btn.dataset.name}"?`)) return;
            await api(`/api/transporters/${btn.dataset.id}`, { method: "DELETE" });
            toast("Transportir dihapus.", "success");
            loadMasterTab("transporters");
          });
        });
      }
    } else if (tab === "drivers") {
      const items = (state.drivers || []).filter((d) => {
        if (!q) return true;
        return (
          (d.full_name || "").toLowerCase().includes(q) ||
          (d.id_number || "").toLowerCase().includes(q) ||
          (d.phone || "").toLowerCase().includes(q) ||
          (d.transporter_name || "").toLowerCase().includes(q)
        );
      });
      const info = paginateSlice(items, "drivers");
      $("drivers-table").innerHTML = items.length ? `
        <table>
          <thead><tr><th>Nama Lengkap</th><th>Tipe &amp; No. ID</th><th>No. HP</th><th>Transportir</th>${isAdmin ? "<th>Aksi</th>" : ""}</tr></thead>
          <tbody>${info.rows.map((d) => `<tr><td><strong>${esc(d.full_name)}</strong></td><td>${esc(d.id_type)}: ${esc(d.id_number)}</td><td>${esc(d.phone || "-")}</td><td>${esc(d.transporter_name || "-")}</td>${isAdmin ? `<td><button class="btn btn-outline btn-sm btn-edit-dr" data-id="${d.id}">Edit</button></td>` : ""}</tr>`).join("")}</tbody>
        </table>
      ` : `<div class="empty-state">${q ? "Tidak ada supir cocok dengan pencarian." : "Belum ada data supir."}</div>`;
      renderPager("drivers-pager", "drivers", info, () => renderMasterTab("drivers"));
      if (isAdmin) {
        $("drivers-table").querySelectorAll(".btn-edit-dr").forEach((btn) => {
          btn.addEventListener("click", () => {
            const d = (state.drivers || []).find((x) => String(x.id) === btn.dataset.id);
            if (d) openDriverEditModal(d);
          });
        });
      }
    } else if (tab === "vehicles") {
      const items = (state.vehicles || []).filter((v) => {
        if (!q) return true;
        return (
          (v.plate_number || "").toLowerCase().includes(q) ||
          (v.vehicle_type || "").toLowerCase().includes(q) ||
          (v.transporter_name || "").toLowerCase().includes(q)
        );
      });
      const info = paginateSlice(items, "vehicles");
      $("vehicles-table").innerHTML = items.length ? `
        <table>
          <thead><tr><th>No. Polisi</th><th>Jenis Armada</th><th>Transportir</th>${isAdmin ? "<th>Aksi</th>" : ""}</tr></thead>
          <tbody>${info.rows.map((v) => `<tr><td><strong>${esc(v.plate_number)}</strong></td><td>${esc(v.vehicle_type)}</td><td>${esc(v.transporter_name || "-")}</td>${isAdmin ? `<td><button class="btn btn-outline btn-sm btn-edit-vh" data-id="${v.id}">Edit</button></td>` : ""}</tr>`).join("")}</tbody>
        </table>
      ` : `<div class="empty-state">${q ? "Tidak ada kendaraan cocok dengan pencarian." : "Belum ada data kendaraan."}</div>`;
      renderPager("vehicles-pager", "vehicles", info, () => renderMasterTab("vehicles"));
      if (isAdmin) {
        $("vehicles-table").querySelectorAll(".btn-edit-vh").forEach((btn) => {
          btn.addEventListener("click", () => {
            const v = (state.vehicles || []).find((x) => String(x.id) === btn.dataset.id);
            if (v) openVehicleEditModal(v);
          });
        });
      }
    } else if (tab === "users") {
      const items = (state.masterUsers || []).filter((u) => {
        if (!q) return true;
        return (
          (u.username || "").toLowerCase().includes(q) ||
          (u.full_name || "").toLowerCase().includes(q) ||
          (u.role || "").toLowerCase().includes(q)
        );
      });
      const info = paginateSlice(items, "users");
      $("users-table").innerHTML = items.length ? `
        <table>
          <thead><tr><th>Username</th><th>Nama Lengkap</th><th>Role</th><th>Status</th><th>Dibuat</th><th>Aksi</th></tr></thead>
          <tbody>${info.rows.map((u) => {
            const isSelf = state.user && u.id === state.user.user_id;
            const badge = !u.is_active
              ? '<span class="badge badge-gray">NONAKTIF</span>'
              : (u.must_change_password ? '<span class="badge badge-amber">WAJIB GANTI PASSWORD</span>' : '<span class="badge badge-green">AKTIF</span>');
            return `<tr>
              <td><code>${esc(u.username)}</code></td>
              <td>${esc(u.full_name)}</td>
              <td>${esc(u.role)}</td>
              <td>${badge}</td>
              <td>${esc(u.created_at)}</td>
              <td>${isSelf ? '<span class="muted">Akun Anda</span>' : `
                <div style="display:flex;gap:6px;">
                  <button class="btn btn-outline btn-sm btn-toggle-user" data-id="${u.id}" data-active="${u.is_active}" data-name="${esc(u.username)}">${u.is_active ? "Nonaktifkan" : "Aktifkan"}</button>
                  <button class="btn btn-danger btn-sm btn-del-user" data-id="${u.id}" data-name="${esc(u.username)}">Hapus</button>
                </div>`}</td>
            </tr>`;
          }).join("")}</tbody>
        </table>
      ` : `<div class="empty-state">Tidak ada akun pengguna cocok dengan pencarian.</div>`;
      renderPager("users-pager", "users", info, () => renderMasterTab("users"));

      $("users-table").querySelectorAll(".btn-toggle-user").forEach((btn) => {
        btn.addEventListener("click", async () => {
          const nextActive = !(btn.dataset.active === "true");
          if (!confirm(`${nextActive ? "Aktifkan" : "Nonaktifkan"} akun "${btn.dataset.name}"?`)) return;
          const u = (state.masterUsers || []).find((x) => String(x.id) === btn.dataset.id);
          if (!u) return;
          try {
            await api(`/api/users/${u.id}`, {
              method: "PUT",
              body: JSON.stringify({ full_name: u.full_name, role: u.role, is_active: nextActive }),
            });
            toast(`Akun ${u.username} ${nextActive ? "diaktifkan" : "dinonaktifkan"}.`, "success");
            loadMasterTab("users");
          } catch (err) { toast(err.message, "error"); }
        });
      });
      $("users-table").querySelectorAll(".btn-del-user").forEach((btn) => {
        btn.addEventListener("click", async () => {
          if (!confirm(`Hapus akun "${btn.dataset.name}"? Riwayat log tetap tersimpan, tetapi akun ini tidak dapat dipakai lagi.`)) return;
          try {
            await api(`/api/users/${btn.dataset.id}`, { method: "DELETE" });
            toast("Akun pengguna dihapus.", "success");
            loadMasterTab("users");
          } catch (err) { toast(err.message, "error"); }
        });
      });
    }
  }

  async function loadMasterTab(tab) {
    state.currentMasterTab = tab;
    state.pager[tab].page = 1;
    document.querySelectorAll(".tab-btn").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
    document.querySelectorAll(".tab-pane").forEach((p) => p.classList.toggle("hidden", p.id !== `tab-${tab}`));

    if (tab === "transporters") {
      const data = await api("/api/transporters");
      state.transporters = data.items || [];
    } else if (tab === "drivers") {
      const [data, tr] = await Promise.all([api("/api/drivers"), api("/api/transporters")]);
      state.drivers = data.items || [];
      state.transporters = tr.items || [];
    } else if (tab === "vehicles") {
      const [data, tr] = await Promise.all([api("/api/vehicles"), api("/api/transporters")]);
      state.vehicles = data.items || [];
      state.transporters = tr.items || [];
    } else if (tab === "users") {
      const data = await api("/api/users");
      state.masterUsers = data.items || [];
    }
    renderMasterTab(tab);
  }

  // --- SETTINGS & BACKUP ---
  async function loadSettingsAndBackup() {
    const [setRes, bk] = await Promise.all([api("/api/settings"), api("/api/backup/status")]);
    const st = setRes.settings || {};
    $("set-company").value = st.company_name || "";
    $("set-gate").value = st.gate_name || "Pos Gerbang Utama";
    $("set-overstay").value = st.overstay_hours || "6";
    $("set-backup-enabled").checked = (st.auto_backup_enabled || "true") === "true";
    $("set-backup-interval").value = st.backup_interval_minutes || "60";
    $("set-backup-retention").value = st.backup_retention_count || "30";
    $("set-backup-dir").value = st.backup_dir || bk.backup_dir || "";

    $("backup-meta").innerHTML = `
      Folder backup aktif: <code>${esc(bk.backup_dir)}</code><br/>
      Backup terakhir: <strong>${esc(bk.last_backup_at || "Belum ada")}</strong>
    `;

    const files = bk.files || [];
    $("backup-files-table").innerHTML = files.length ? `
      <table>
        <thead><tr><th>Nama File</th><th>Ukuran</th><th>Waktu</th><th>Aksi</th></tr></thead>
        <tbody>
          ${files.map((f) => `
            <tr>
              <td><code style="font-size:12px;">${esc(f.name)}</code></td>
              <td>${formatBytes(f.size_bytes)}</td>
              <td>${new Date(f.mod_time).toLocaleString("id-ID")}</td>
              <td>
                <div style="display:flex;gap:6px;">
                  <a class="btn btn-outline btn-sm" href="/api/backup/download/${encodeURIComponent(f.name)}">Unduh</a>
                  <button class="btn btn-warning btn-sm btn-restore" data-name="${esc(f.name)}">Restore</button>
                </div>
              </td>
            </tr>
          `).join("")}
        </tbody>
      </table>
    ` : `<div class="empty-state">Belum ada file backup.</div>`;

    $("backup-files-table").querySelectorAll(".btn-restore").forEach((btn) => {
      btn.addEventListener("click", async () => {
        if (!confirm(`Yakin ingin restore database dari "${btn.dataset.name}"?\nSistem akan membuat backup pengaman otomatis terlebih dahulu.`)) return;
        try {
          await api("/api/backup/restore", { method: "POST", body: JSON.stringify({ name: btn.dataset.name }) });
          toast("Database berhasil direstore!", "success");
          await loadSettingsAndBackup();
          await loadDashboard();
        } catch (e) {
          toast(e.message, "error");
        }
      });
    });
  }

  // --- AUDIT ---
  function renderAudit() {
    const q = ($("audit-q")?.value || "").trim().toLowerCase();
    const items = (state.auditItems || []).filter((a) => {
      if (!q) return true;
      return (
        (a.username || "").toLowerCase().includes(q) ||
        (a.action || "").toLowerCase().includes(q) ||
        (a.entity_type || "").toLowerCase().includes(q) ||
        String(a.entity_id || "").includes(q) ||
        (a.note || "").toLowerCase().includes(q)
      );
    });
    $("audit-table").innerHTML = items.length ? `
      <table>
        <thead><tr><th>Waktu</th><th>User</th><th>Aksi</th><th>Entitas</th><th>Keterangan</th></tr></thead>
        <tbody>${items.map((a) => `<tr><td>${esc(a.created_at)}</td><td><strong>${esc(a.username)}</strong></td><td><code>${esc(a.action)}</code></td><td>${esc(a.entity_type)} ${a.entity_id ? "#" + a.entity_id : ""}</td><td>${esc(a.note)}</td></tr>`).join("")}</tbody>
      </table>
    ` : `<div class="empty-state">${q ? "Tidak ada log audit cocok dengan pencarian." : "Belum ada log audit."}</div>`;
  }

  async function loadAudit() {
    const data = await api("/api/audit");
    state.auditItems = data.items || [];
    renderAudit();
  }

  // --- EVENT BINDINGS ---
  $("login-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    $("login-error").classList.add("hidden");
    try {
      const data = await api("/api/login", {
        method: "POST",
        body: JSON.stringify({
          username: $("login-username").value.trim(),
          password: $("login-password").value,
        }),
      });
      state.user = data.user;
      const me = await api("/api/me");
      state.companyName = me.company_name;
      state.gateName = me.gate_name;
      if (data.user.must_change_password || me.user?.must_change_password) {
        openPasswordModal(true);
        return;
      }
      showApp();
      await goPage("dashboard");
    } catch (err) {
      $("login-error").textContent = err.message;
      $("login-error").classList.remove("hidden");
    }
  });

  $("btn-logout").addEventListener("click", async () => {
    await api("/api/logout", { method: "POST" }).catch(() => {});
    showLogin();
  });

  $("btn-open-password")?.addEventListener("click", () => openPasswordModal(false));
  $("btn-change-password-users")?.addEventListener("click", () => openPasswordModal(false));
  $("btn-close-password-modal")?.addEventListener("click", closePasswordModal);
  $("btn-cancel-password")?.addEventListener("click", closePasswordModal);
  $("btn-password-logout")?.addEventListener("click", async () => {
    await api("/api/logout", { method: "POST" }).catch(() => {});
    showLogin();
  });

  $("password-form")?.addEventListener("submit", async (e) => {
    e.preventDefault();
    const errEl = $("password-error");
    errEl.classList.add("hidden");
    const showErr = (msg) => { errEl.textContent = msg; errEl.classList.remove("hidden"); };
    const cur = $("pw-current").value;
    const nw = $("pw-new").value;
    const cf = $("pw-confirm").value;
    if (nw.length < 8) return showErr("Password baru minimal 8 karakter.");
    if (nw !== cf) return showErr("Ulangi password baru tidak sama.");
    try {
      await api("/api/me/password", {
        method: "POST",
        body: JSON.stringify({ current_password: cur, new_password: nw }),
      });
      if (state.user) state.user.must_change_password = false;
      closePasswordModal();
      toast("Password berhasil diganti.", "success");
      if ($("app-shell").classList.contains("hidden")) {
        showApp();
        await goPage("dashboard");
      }
    } catch (err) {
      showErr(err.message);
    }
  });

  document.querySelectorAll(".nav-item").forEach((btn) => {
    btn.addEventListener("click", () => goPage(btn.dataset.page));
  });

  document.querySelectorAll("[data-goto]").forEach((btn) => {
    btn.addEventListener("click", () => goPage(btn.dataset.goto));
  });

  // Autocomplete fill on driver select
  $("ci-driver").addEventListener("change", () => {
    const val = $("ci-driver").value.trim().toLowerCase();
    const d = state.drivers.find((x) => x.full_name.toLowerCase() === val);
    if (d) {
      $("ci-idtype").value = d.id_type || "KTP";
      $("ci-idnum").value = d.id_number || "";
      if (d.phone) $("ci-phone").value = d.phone;
      if (d.transporter_name && !$("ci-transporter").value) $("ci-transporter").value = d.transporter_name;
    }
    scheduleLiveBlockCheck();
  });
  ["ci-idnum", "ci-plate", "ci-driver"].forEach((id) => {
    $(id).addEventListener("input", scheduleLiveBlockCheck);
  });

  $("btn-reset-checkin").addEventListener("click", resetCheckInForm);

  $("btn-check-block-manual").addEventListener("click", async () => {
    const p = readCheckInForm();
    const res = await api("/api/blocklist/check", {
      method: "POST",
      body: JSON.stringify({ full_name: p.driver_name, id_number: p.driver_id_number, plate_number: p.plate_number }),
    });
    if (res.blocked) openBlockAlertModal(res.matches, p);
    else toast("Aman! Tidak ditemukan pada daftar Blocklist aktif.", "success");
  });

  $("checkin-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const payload = readCheckInForm();
    try {
      const check = await api("/api/blocklist/check", {
        method: "POST",
        body: JSON.stringify({ full_name: payload.driver_name, id_number: payload.driver_id_number, plate_number: payload.plate_number }),
      });
      if (check.blocked) {
        openBlockAlertModal(check.matches, payload);
        return;
      }
      await sendCheckIn({ ...payload, action: "ALLOW" });
    } catch (err) {
      if (err.status === 409 && err.data?.matches) {
        openBlockAlertModal(err.data.matches, payload);
      } else {
        toast(err.message, "error");
      }
    }
  });

  $("btn-cancel-duplicate").addEventListener("click", closeDuplicateModal);
  $("btn-confirm-duplicate").addEventListener("click", () => {
    const retry = state.pendingDuplicateRetry;
    closeDuplicateModal();
    if (retry) retry();
  });

  $("btn-cancel-block-modal").addEventListener("click", closeBlockAlertModal);
  $("btn-toggle-override").addEventListener("click", () => {
    $("override-section").classList.toggle("hidden");
    $("btn-confirm-override").classList.toggle("hidden");
  });

  $("btn-deny-entry").addEventListener("click", async () => {
    const p = state.pendingCheckInPayload;
    if (!p) return;
    try {
      const res = await api("/api/logs/checkin", {
        method: "POST",
        body: JSON.stringify({
          ...p,
          action: "DENY",
          matched_blocklist_id: state.blockMatches[0]?.id || 0,
        }),
      });
      toast(`Percobaan masuk DITOLAK & dicatat (${res.log_code})`, "error");
      closeBlockAlertModal();
      resetCheckInForm();
      await loadDashboard();
    } catch (err) {
      toast(err.message, "error");
    }
  });

  $("btn-confirm-override").addEventListener("click", async () => {
    const p = state.pendingCheckInPayload;
    if (!p) return;
    const baseBody = {
      ...p,
      action: "OVERRIDE",
      matched_blocklist_id: state.blockMatches[0]?.id || 0,
      override_username: $("ov-user").value.trim(),
      override_password: $("ov-pass").value,
      override_reason: $("ov-reason").value.trim(),
    };
    await sendCheckIn(baseBody, false, "Override Admin disetujui & tercatat");
  });

  $("btn-refresh-inside").addEventListener("click", () => loadInside());
  $("btn-filter-logs").addEventListener("click", () => loadLogs());
  $("btn-export-logs").addEventListener("click", () => {
    const params = new URLSearchParams({
      q: $("logs-q").value.trim(),
      status: $("logs-status").value,
      from: $("logs-from").value,
      to: $("logs-to").value,
    });
    window.location.href = `/api/logs/export/csv?${params.toString()}`;
  });

  $("btn-filter-bl").addEventListener("click", () => loadBlocklist());
  $("btn-export-bl").addEventListener("click", () => { window.location.href = "/api/blocklist/export/csv"; });
  $("btn-add-bl").addEventListener("click", () => openBlocklistForm(null));
  $("btn-close-modal-form").addEventListener("click", closeModal);

  document.querySelectorAll(".tab-btn").forEach((b) => {
    b.addEventListener("click", () => loadMasterTab(b.dataset.tab));
  });

  $("btn-add-transporter").addEventListener("click", () => {
    openModal("Tambah Perusahaan Transportir", `
      <form id="form-tr" class="form-stack">
        <div class="field"><label>Kode (Opsional)</label><input name="code" class="uppercase" placeholder="TRP-004" /></div>
        <div class="field"><label>Nama Perusahaan *</label><input name="name" required /></div>
        <div class="field"><label>Contact Person</label><input name="contact_person" /></div>
        <div class="field"><label>No. Telepon</label><input name="phone" /></div>
        <div class="field"><label>Alamat</label><textarea name="address" rows="2"></textarea></div>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-primary">Simpan</button>
        </div>
      </form>
    `);
    $("form-tr").addEventListener("submit", async (e) => {
      e.preventDefault();
      try {
        await api("/api/transporters", { method: "POST", body: JSON.stringify(Object.fromEntries(new FormData(e.target).entries())) });
        toast("Transportir berhasil ditambahkan.", "success");
        closeModal();
        loadMasterTab("transporters");
      } catch (err) { toast(err.message, "error"); }
    });
  });

  $("btn-add-user").addEventListener("click", () => {
    openModal("Tambah Akun Pengguna", `
      <form id="form-usr" class="form-stack">
        <div class="field"><label>Username *</label><input name="username" required /></div>
        <div class="field"><label>Nama Lengkap *</label><input name="full_name" required /></div>
        <div class="field"><label>Password (min. 8 karakter) *</label><input type="password" name="password" minlength="8" required /></div>
        <div class="field"><label>Role</label><select name="role"><option value="OPERATOR">Operator Pos</option><option value="ADMIN">Administrator</option></select></div>
        <div class="form-actions">
          <button type="button" class="btn btn-outline" onclick="document.getElementById('btn-close-modal-form').click()">Batal</button>
          <button type="submit" class="btn btn-primary">Buat Akun</button>
        </div>
      </form>
    `);
    $("form-usr").addEventListener("submit", async (e) => {
      e.preventDefault();
      try {
        await api("/api/users", { method: "POST", body: JSON.stringify(Object.fromEntries(new FormData(e.target).entries())) });
        toast("Akun pengguna berhasil dibuat.", "success");
        closeModal();
        loadMasterTab("users");
      } catch (err) { toast(err.message, "error"); }
    });
  });

  $("settings-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
      await api("/api/settings", {
        method: "PUT",
        body: JSON.stringify({
          company_name: $("set-company").value.trim(),
          gate_name: $("set-gate").value.trim(),
          overstay_hours: $("set-overstay").value,
          auto_backup_enabled: $("set-backup-enabled").checked ? "true" : "false",
          backup_interval_minutes: $("set-backup-interval").value,
          backup_retention_count: $("set-backup-retention").value,
          backup_dir: $("set-backup-dir").value.trim(),
        }),
      });
      state.companyName = $("set-company").value.trim();
      state.gateName = $("set-gate").value.trim();
      showApp();
      toast("Pengaturan & jadwal auto-backup disimpan.", "success");
      await loadSettingsAndBackup();
    } catch (err) {
      toast(err.message, "error");
    }
  });

  $("btn-run-backup").addEventListener("click", async () => {
    try {
      const res = await api("/api/backup/run", { method: "POST" });
      toast(`Backup selesai: ${res.backup.name}`, "success");
      await loadSettingsAndBackup();
    } catch (err) {
      toast(err.message, "error");
    }
  });

  $("restore-file-input").addEventListener("change", async (e) => {
    const file = e.target.files?.[0];
    if (!file) return;
    if (!confirm(`Restore database dari file "${file.name}"? Sistem akan membuat backup pengaman otomatis terlebih dahulu.`)) {
      e.target.value = "";
      return;
    }
    const fd = new FormData();
    fd.append("file", file);
    try {
      await api("/api/backup/restore", { method: "POST", body: fd });
      toast("Database berhasil direstore dari file!", "success");
      await loadSettingsAndBackup();
    } catch (err) {
      toast(err.message, "error");
    } finally {
      e.target.value = "";
    }
  });

  $("btn-refresh-audit").addEventListener("click", () => loadAudit());

  // Sidebar minimize/expand with persistence
  const applySidebarState = () => {
    const collapsed = localStorage.getItem("transportir_sidebar_collapsed") === "true";
    $("sidebar")?.classList.toggle("collapsed", collapsed);
  };
  applySidebarState();
  $("btn-toggle-sidebar")?.addEventListener("click", () => {
    const sb = $("sidebar");
    if (!sb) return;
    const isCollapsed = sb.classList.toggle("collapsed");
    localStorage.setItem("transportir_sidebar_collapsed", String(isCollapsed));
  });

  // Global search in topbar (Enter jumps to Riwayat Log with query)
  $("global-search-input")?.addEventListener("keydown", async (e) => {
    if (e.key !== "Enter") return;
    e.preventDefault();
    const q = e.target.value.trim();
    $("logs-q").value = q;
    await goPage("logs");
  });

  // Page-level search bindings
  $("quick-inside-q")?.addEventListener("input", renderQuickInside);

  let insideTimer = null;
  $("btn-search-inside")?.addEventListener("click", () => loadInside());
  $("inside-q")?.addEventListener("input", () => {
    clearTimeout(insideTimer);
    insideTimer = setTimeout(() => loadInside(), 220);
  });
  $("inside-q")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); loadInside(); }
  });

  $("logs-q")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); loadLogs(); }
  });
  $("bl-q")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); loadBlocklist(); }
  });

  $("master-q")?.addEventListener("input", () => {
    state.pager[state.currentMasterTab].page = 1;
    renderMasterTab(state.currentMasterTab);
  });
  $("audit-q")?.addEventListener("input", () => {
    state.pager.audit.page = 1;
    renderAudit();
  });

  // CSV Template & Import helpers
  async function handleCSVImport(inputEl, endpoint, label, onSuccess) {
    const file = inputEl.files?.[0];
    if (!file) return;
    const fd = new FormData();
    fd.append("file", file);
    try {
      const res = await api(endpoint, { method: "POST", body: fd });
      const msg = `Import ${label}: ${res.imported} berhasil, ${res.skipped} dilewati.`;
      toast(msg, res.skipped > 0 ? "info" : "success");
      if (res.errors && res.errors.length > 0) {
        openModal(`Hasil Import ${label}`, `
          <p class="mb-12"><strong>${esc(msg)}</strong></p>
          <p class="muted mb-12">Detail baris yang dilewati:</p>
          <ul style="padding-left:18px;display:flex;flex-direction:column;gap:4px;font-size:13px;">
            ${res.errors.map((err) => `<li>${esc(err)}</li>`).join("")}
          </ul>
          <div class="form-actions" style="margin-top:16px;">
            <button type="button" class="btn btn-primary" onclick="document.getElementById('btn-close-modal-form').click()">Tutup</button>
          </div>
        `);
      }
      await onSuccess();
    } catch (err) {
      toast(err.message, "error");
    } finally {
      inputEl.value = "";
    }
  }

  $("btn-template-bl")?.addEventListener("click", () => { window.location.href = "/api/blocklist/template/csv"; });
  $("import-bl-input")?.addEventListener("change", (e) => {
    handleCSVImport(e.target, "/api/blocklist/import/csv", "Blocklist", async () => {
      await loadBlocklist();
      await loadDashboard();
    });
  });

  $("btn-template-tr")?.addEventListener("click", () => { window.location.href = "/api/transporters/template/csv"; });
  $("import-tr-input")?.addEventListener("change", (e) => {
    handleCSVImport(e.target, "/api/transporters/import/csv", "Transportir", async () => {
      await loadMasterTab("transporters");
    });
  });

  // INIT
  startClock();
  api("/api/me")
    .then((me) => {
      state.user = me.user;
      state.companyName = me.company_name;
      state.gateName = me.gate_name;
      if (me.user?.must_change_password) {
        openPasswordModal(true);
        return;
      }
      showApp();
      return goPage("dashboard");
    })
    .catch(() => showLogin());
})();
