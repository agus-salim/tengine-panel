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
