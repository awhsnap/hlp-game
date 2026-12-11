// Procedural sound: a low drone, a clock tick, and a few alerts.
// Nothing plays until the player has interacted with the page.

export class Sound {
  constructor() {
    this.ctx = null;
    this.muted = false;
    this.drone = null;
  }

  start() {
    if (this.ctx) return;
    const AC = window.AudioContext || window.webkitAudioContext;
    if (!AC) return;
    this.ctx = new AC();
    this.master = this.ctx.createGain();
    this.master.gain.value = this.muted ? 0 : 0.5;
    this.master.connect(this.ctx.destination);

    const lp = this.ctx.createBiquadFilter();
    lp.type = 'lowpass';
    lp.frequency.value = 220;
    const g = this.ctx.createGain();
    g.gain.value = 0.07;
    lp.connect(g).connect(this.master);
    this.drone = [55, 55.4, 82.6].map((f) => {
      const o = this.ctx.createOscillator();
      o.type = 'sawtooth';
      o.frequency.value = f;
      o.connect(lp);
      o.start();
      return o;
    });
    this.droneFilter = lp;
  }

  toggle() {
    this.muted = !this.muted;
    if (this.master) this.master.gain.value = this.muted ? 0 : 0.5;
    return this.muted;
  }

  // tension 0..1 raises the drone's pitch and brightness
  setTension(x) {
    if (!this.ctx) return;
    const now = this.ctx.currentTime;
    this.droneFilter.frequency.setTargetAtTime(200 + x * 900, now, 0.5);
    this.drone.forEach((o, i) => o.frequency.setTargetAtTime([55, 55.4, 82.6][i] * (1 + x * 0.12), now, 0.8));
  }

  blip(freq, dur = 0.06, type = 'square', vol = 0.12) {
    if (!this.ctx || this.muted) return;
    const t = this.ctx.currentTime;
    const o = this.ctx.createOscillator();
    const g = this.ctx.createGain();
    o.type = type;
    o.frequency.value = freq;
    g.gain.setValueAtTime(vol, t);
    g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    o.connect(g).connect(this.master);
    o.start(t);
    o.stop(t + dur + 0.02);
  }

  tick(low) { this.blip(low ? 1400 : 2200, 0.025, 'square', low ? 0.08 : 0.035); }
  good() { this.blip(660, 0.08, 'triangle'); setTimeout(() => this.blip(990, 0.12, 'triangle'), 70); }
  bad() { this.blip(140, 0.25, 'sawtooth', 0.15); }
  dispatch() { this.blip(440, 0.05); setTimeout(() => this.blip(880, 0.05), 50); }
  phase() { [0, 250, 500].forEach((d) => setTimeout(() => this.blip(110, 0.2, 'sawtooth', 0.2), d)); }
}
