function getCSRFToken() {
  const match = document.cookie.match(/(?:^|;\s*)tengine_panel_csrf=([^;]+)/);
  return match ? decodeURIComponent(match[1]) : '';
}

async function apiPost(url, data) {
  const body = data instanceof FormData ? data : JSON.stringify(data || {});
  const headers = { 'X-CSRF-Token': getCSRFToken() };
  if (!(data instanceof FormData)) {
    headers['Content-Type'] = 'application/json';
  }
  const resp = await fetch(url, { method: 'POST', headers, body });
  const text = await resp.text();
  let json = null;
  try { json = JSON.parse(text); } catch (_) {}
  if (!resp.ok) {
    throw new Error((json && json.error) || text || 'Request failed');
  }
  return json || { ok: true, message: text };
}

function showToast(msg, isError) {
  const el = document.createElement('div');
  el.className = 'alert ' + (isError ? 'alert-error' : 'alert-success');
  el.style.position = 'fixed';
  el.style.bottom = '1rem';
  el.style.right = '1rem';
  el.style.zIndex = '9999';
  el.style.maxWidth = '26rem';
  el.textContent = msg;
  document.body.appendChild(el);
  setTimeout(() => el.remove(), 4500);
}

async function controlService(service, action) {
  try {
    const res = await apiPost('/api/service', { service, action });
    showToast(res.message || `Service ${service} ${action} berhasil`);
    setTimeout(() => location.reload(), 700);
  } catch (e) {
    showToast(e.message, true);
  }
}

function toggleSidebar(forceState) {
  const sb = document.getElementById('appSidebar') || document.querySelector('.sidebar');
  const bd = document.getElementById('sidebarBackdrop');
  if (!sb) return;
  const open = typeof forceState === 'boolean' ? forceState : !sb.classList.contains('open');
  sb.classList.toggle('open', open);
  if (bd) bd.classList.toggle('open', open);
}

function updateThemeIcon(theme) {
  const btn = document.getElementById('themeToggleBtn');
  if (!btn) return;
  const icon = theme === 'light' ? 'moon' : 'sun';
  btn.innerHTML = `<i data-lucide="${icon}" data-size="15"></i>`;
  if (typeof renderLucideIcons === 'function') renderLucideIcons();
}

function toggleTheme() {
  const cur = document.documentElement.getAttribute('data-theme') || 'light';
  const next = cur === 'dark' ? 'light' : 'dark';
  document.documentElement.setAttribute('data-theme', next);
  localStorage.setItem('tengine_panel_theme', next);
  updateThemeIcon(next);
}

document.addEventListener('DOMContentLoaded', () => {
  const cur = document.documentElement.getAttribute('data-theme') || 'light';
  updateThemeIcon(cur);
  if (document.getElementById('navCpu')) {
    setInterval(refreshNavStats, 5000);
  }
});

async function refreshNavStats() {
  try {
    const resp = await fetch('/api/stats');
    if (!resp.ok) return;
    const st = await resp.json();
    const cpu = document.getElementById('navCpu');
    const ram = document.getElementById('navRam');
    const disk = document.getElementById('navDisk');
    if (cpu) cpu.textContent = Number(st.cpu_percent || 0).toFixed(1) + '%';
    if (ram) ram.textContent = `${st.mem_used_mb} / ${st.mem_total_mb} MB`;
    if (disk) disk.textContent = `${Number(st.disk_used_gb || 0).toFixed(1)} / ${Number(st.disk_total_gb || 0).toFixed(1)} GB`;
  } catch (_) {}
}

let _pendingConfirmForm = null;
function confirmForm(form, title, message) {
  confirmAction(title, message, 'Ya, Lanjutkan', 'btn-danger', () => form.submit());
  return false;
}

function confirmAction(title, message, btnText, btnClass, onConfirm) {
  const modal = document.getElementById('globalConfirmModal');
  if (!modal) return;
  document.getElementById('gcTitle').textContent = title || 'Konfirmasi';
  document.getElementById('gcMessage').textContent = message || 'Apakah Anda yakin ingin melanjutkan?';
  const btn = document.getElementById('gcSubmitBtn');
  btn.textContent = btnText || 'Ya, Lanjutkan';
  btn.className = 'btn ' + (btnClass || 'btn-danger');
  btn.onclick = () => {
    closeGlobalConfirm();
    if (onConfirm) onConfirm();
  };
  modal.style.display = 'flex';
}

function closeGlobalConfirm() {
  const modal = document.getElementById('globalConfirmModal');
  if (modal) modal.style.display = 'none';
  _pendingConfirmForm = null;
}
