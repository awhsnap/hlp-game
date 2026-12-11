// Thin client for the Go server: JSON POSTs in, Server-Sent Events out.

export async function api(path, body) {
  const res = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {}),
  });
  let data = {};
  try { data = await res.json(); } catch { /* empty */ }
  if (!res.ok) throw new Error(data.error || `request failed (${res.status})`);
  return data;
}

export class Session {
  constructor(room, token) {
    this.room = room;
    this.token = token;
    this.source = null;
  }

  connect({ onInit, onState, onLost }) {
    const url = `/api/rooms/${this.room}/stream?token=${encodeURIComponent(this.token)}`;
    this.source = new EventSource(url);
    this.source.addEventListener('init', (e) => onInit(JSON.parse(e.data)));
    this.source.addEventListener('state', (e) => onState(JSON.parse(e.data)));
    this.source.onerror = () => {
      if (this.source && this.source.readyState === EventSource.CLOSED) onLost?.();
    };
  }

  send(type, extra = {}) {
    return api(`/api/rooms/${this.room}/command`, { token: this.token, type, ...extra });
  }

  close() {
    this.source?.close();
    this.source = null;
  }
}
