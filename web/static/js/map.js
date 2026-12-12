// Low-poly vector map rendered with Three.js. Land is grown around the city
// positions so every city sits on a continent. The map is also the controller:
// drag from one of your cities to send time, click a city to inspect it.
import * as THREE from 'three';

const NEUTRAL = '#3f7a62';
const BG = 0x020806;
const ARC_LIFT = 0.22; // stream arc height as a share of distance

// ---- deterministic noise ----
function hash2(x, y) {
  let h = (x * 374761393 + y * 668265263) | 0;
  h = Math.imul(h ^ (h >>> 13), 1274126177);
  return ((h ^ (h >>> 16)) >>> 0) / 4294967295;
}
function vnoise(x, y) {
  const xi = Math.floor(x), yi = Math.floor(y);
  const xf = x - xi, yf = y - yi;
  const u = xf * xf * (3 - 2 * xf), v = yf * yf * (3 - 2 * yf);
  const a = hash2(xi, yi), b = hash2(xi + 1, yi), c = hash2(xi, yi + 1), d = hash2(xi + 1, yi + 1);
  return a + (b - a) * u + (c - a) * v + (a - b - c + d) * u * v;
}
function fbm(x, y) {
  return vnoise(x, y) * 0.55 + vnoise(x * 2.1, y * 2.1) * 0.3 + vnoise(x * 4.3, y * 4.3) * 0.15;
}

export class GridMap {
  constructor(canvas, labelsEl) {
    this.canvas = canvas;
    this.labelsEl = labelsEl;
    this.renderer = new THREE.WebGLRenderer({ canvas, antialias: true });
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio, 1.5));
    this.renderer.setClearColor(BG);
    this.scene = new THREE.Scene();
    this.scene.fog = new THREE.Fog(BG, 120, 220);
    this.camera = new THREE.PerspectiveCamera(36, 1, 0.5, 500);
    this.target = new THREE.Vector3(0, 0, 5);
    this.zoom = 1;
    this.last = performance.now();
    this.time = 0;
    this.nodes = [];
    this.fleets = new Map();
    this.routes = new Map();
    this.players = [];
    this.you = -1;
    this.selectedNode = -1;
    this.state = null;
    this.ray = new THREE.Raycaster();
    this.ground = new THREE.Plane(new THREE.Vector3(0, 1, 0), 0);

    // callbacks set by main.js
    this.onSelect = () => {};
    this.onSend = () => {};
    this.onRoute = () => {};
    this.dragLabel = () => '';

    this.scene.add(new THREE.HemisphereLight(0x9fffd8, 0x001a10, 0.9));
    const sun = new THREE.DirectionalLight(0xffffff, 1.1);
    sun.position.set(-30, 60, 20);
    this.scene.add(sun);

    this.dragEl = document.createElement('div');
    this.dragEl.className = 'draglabel';
    this.labelsEl.appendChild(this.dragEl);

    this.resize();
    window.addEventListener('resize', () => this.resize());
    this.bindControls();
    this.ready = false;
  }

  resize() {
    const w = window.innerWidth, h = window.innerHeight;
    this.renderer.setSize(w, h, false);
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    this.placeCamera();
  }

  placeCamera() {
    const narrow = Math.max(1, 1.6 / this.camera.aspect);
    const d = 96 * this.zoom * narrow;
    this.camera.position.set(this.target.x, d * 0.86, this.target.z + d * 0.62);
    this.camera.lookAt(this.target);
  }

  // ---- input ----
  setRay(cx, cy) {
    this.ray.setFromCamera(new THREE.Vector2((cx / innerWidth) * 2 - 1, -(cy / innerHeight) * 2 + 1), this.camera);
  }

  nodeAt(cx, cy) {
    this.setRay(cx, cy);
    const hits = this.ray.intersectObjects(this.nodes.map((n) => n.hit));
    return hits.length ? hits[0].object.userData.id : -1;
  }

  groundAt(cx, cy) {
    this.setRay(cx, cy);
    const p = new THREE.Vector3();
    return this.ray.ray.intersectPlane(this.ground, p) ? p : null;
  }

  ownsNode(id) {
    return id >= 0 && this.state && this.state.nodes[id].owner === this.you;
  }

  bindControls() {
    const c = this.canvas;
    let mode = null; // 'pan' | 'send'
    let start = null, moved = false, from = -1;

    c.addEventListener('contextmenu', (e) => e.preventDefault());
    c.addEventListener('pointerdown', (e) => {
      if (e.button !== 0) return;
      c.setPointerCapture(e.pointerId);
      start = { x: e.clientX, y: e.clientY };
      moved = false;
      const id = this.nodeAt(e.clientX, e.clientY);
      if (this.ownsNode(id)) {
        mode = 'send';
        from = id;
      } else {
        mode = 'pan';
      }
    });
    c.addEventListener('pointermove', (e) => {
      if (!mode) {
        c.style.cursor = this.ownsNode(this.nodeAt(e.clientX, e.clientY)) ? 'grab' : this.nodeAt(e.clientX, e.clientY) >= 0 ? 'pointer' : '';
        return;
      }
      const dx = e.clientX - start.x, dy = e.clientY - start.y;
      if (Math.abs(dx) + Math.abs(dy) > 6) moved = true;
      if (mode === 'pan' && moved) {
        const k = 0.09 * this.zoom;
        this.target.x = THREE.MathUtils.clamp(this.target.x - dx * k, -50, 50);
        this.target.z = THREE.MathUtils.clamp(this.target.z - dy * k, -26, 26);
        start = { x: e.clientX, y: e.clientY };
        this.placeCamera();
      }
      if (mode === 'send' && moved) {
        const over = this.nodeAt(e.clientX, e.clientY);
        const route = e.shiftKey;
        let end;
        if (over >= 0 && over !== from) end = this.nodes[over].group.position.clone();
        else end = this.groundAt(e.clientX, e.clientY);
        if (end) this.showPreview(from, end, route, over !== from ? over : -1, e.clientX, e.clientY);
      }
    });
    const finish = (e) => {
      if (!mode) return;
      const over = this.nodeAt(e.clientX, e.clientY);
      if (mode === 'send' && moved && over >= 0 && over !== from) {
        if (e.shiftKey) this.onRoute(from, over);
        else this.onSend(from, over);
      } else if (!moved) {
        this.select(over);
      }
      this.hidePreview();
      mode = null;
      from = -1;
    };
    c.addEventListener('pointerup', finish);
    c.addEventListener('pointercancel', () => { this.hidePreview(); mode = null; });
    c.addEventListener('wheel', (e) => {
      e.preventDefault();
      this.zoom = THREE.MathUtils.clamp(this.zoom * (e.deltaY > 0 ? 1.1 : 0.9), 0.45, 1.4);
      this.placeCamera();
    }, { passive: false });
  }

  select(id) {
    this.selectedNode = id;
    this.onSelect(id);
  }

  // ---- arcs ----
  arcPoint(a, b, t, out = new THREE.Vector3()) {
    out.lerpVectors(a, b, t);
    out.y = THREE.MathUtils.lerp(a.y, b.y, t) + 1.2 + Math.sin(Math.PI * t) * a.distanceTo(b) * ARC_LIFT;
    return out;
  }

  showPreview(from, end, route, over, cx, cy) {
    const a = this.nodes[from].group.position;
    if (!this.preview) {
      const geo = new THREE.BufferGeometry().setFromPoints(new Array(33).fill(0).map(() => new THREE.Vector3()));
      this.preview = new THREE.Line(geo, new THREE.LineDashedMaterial({ color: 0xffffff, dashSize: 0.9, gapSize: 0.5, transparent: true, opacity: 0.9 }));
      this.scene.add(this.preview);
    }
    const pos = this.preview.geometry.attributes.position;
    const p = new THREE.Vector3();
    for (let i = 0; i <= 32; i++) {
      if (route) p.lerpVectors(a, end, i / 32).setY(0.6);
      else this.arcPoint(a, end, i / 32, p);
      pos.setXYZ(i, p.x, p.y, p.z);
    }
    pos.needsUpdate = true;
    this.preview.computeLineDistances();
    this.preview.material.color.set(route ? 0xffd84d : 0xffffff);
    this.preview.visible = true;
    this.dragEl.textContent = this.dragLabel(from, over, route);
    this.dragEl.style.display = this.dragEl.textContent ? 'block' : 'none';
    this.dragEl.style.left = `${cx}px`;
    this.dragEl.style.top = `${cy}px`;
  }

  hidePreview() {
    if (this.preview) this.preview.visible = false;
    this.dragEl.style.display = 'none';
  }

  // ---- static build ----
  setup(init) {
    this.init = init;
    this.you = init.you;
    this.landAt = (x, z) => {
      let s = 0;
      for (const n of init.nodes) {
        const d2 = (x - n.x) ** 2 + (z - n.z) ** 2;
        s += Math.exp(-d2 / (2 * 6 * 6));
      }
      return s + (fbm(x * 0.11 + 11, z * 0.11 - 4) - 0.5) * 0.9;
    };
    this.heightAt = (x, z) => {
      const l = this.landAt(x, z) - 0.55;
      if (l <= 0) return -0.35;
      const h = 0.3 + l * 3.0 + fbm(x * 0.3, z * 0.3) * 0.9;
      return Math.round(h / 0.45) * 0.45;
    };
    this.buildTerrain();
    this.buildZones(init.zones);
    this.buildNodes(init.nodes);
    const hq = init.nodes[init.hq ?? 0];
    if (hq) { this.target.set(hq.x * 0.42, 0, 5 + hq.z * 0.15); this.placeCamera(); }
    this.ready = true;
  }

  buildTerrain() {
    const step = 2, x0 = -70, x1 = 70, z0 = -40, z1 = 40;
    const cols = (x1 - x0) / step, rows = (z1 - z0) / step;
    const V = [];
    for (let j = 0; j <= rows; j++) {
      for (let i = 0; i <= cols; i++) {
        const edge = i === 0 || j === 0 || i === cols || j === rows;
        const jx = edge ? 0 : (hash2(i, j) - 0.5) * step * 0.7;
        const jz = edge ? 0 : (hash2(j + 99, i) - 0.5) * step * 0.7;
        const x = x0 + i * step + jx, z = z0 + j * step + jz;
        V.push([x, this.heightAt(x, z), z]);
      }
    }
    const pos = [], col = [], wire = [];
    const water = new THREE.Color('#020c09'), lo = new THREE.Color('#072619'), hi = new THREE.Color('#1d6a49');
    const tri = (a, b, c) => {
      const h = (a[1] + b[1] + c[1]) / 3;
      pos.push(...a, ...b, ...c);
      let color;
      if (h < 0) color = water;
      else {
        color = lo.clone().lerp(hi, Math.min(1, h / 4.5));
        color.offsetHSL(0, 0, (hash2(Math.round(a[0] * 7), Math.round(c[2] * 7)) - 0.5) * 0.04);
      }
      for (let k = 0; k < 3; k++) col.push(color.r, color.g, color.b);
      if (a[1] >= 0 || b[1] >= 0 || c[1] >= 0) wire.push(...a, ...b, ...b, ...c, ...c, ...a);
    };
    const at = (i, j) => V[j * (cols + 1) + i];
    for (let j = 0; j < rows; j++) {
      for (let i = 0; i < cols; i++) {
        const a = at(i, j), b = at(i + 1, j), c = at(i, j + 1), d = at(i + 1, j + 1);
        if ((i + j) % 2) { tri(a, c, b); tri(b, c, d); } else { tri(a, c, d); tri(a, d, b); }
      }
    }
    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3));
    geo.setAttribute('color', new THREE.Float32BufferAttribute(col, 3));
    geo.computeVertexNormals();
    this.scene.add(new THREE.Mesh(geo, new THREE.MeshLambertMaterial({ vertexColors: true, flatShading: true })));

    const wg = new THREE.BufferGeometry();
    wg.setAttribute('position', new THREE.Float32BufferAttribute(wire.map((v, i) => (i % 3 === 1 ? v + 0.03 : v)), 3));
    this.scene.add(new THREE.LineSegments(wg, new THREE.LineBasicMaterial({ color: 0x7dffc4, transparent: true, opacity: 0.13 })));

    const g = [];
    for (let x = -66; x <= 66; x += 6) g.push(x, -0.3, -40, x, -0.3, 40);
    for (let z = -36; z <= 36; z += 6) g.push(-70, -0.3, z, 70, -0.3, z);
    const gg = new THREE.BufferGeometry();
    gg.setAttribute('position', new THREE.Float32BufferAttribute(g, 3));
    this.scene.add(new THREE.LineSegments(gg, new THREE.LineBasicMaterial({ color: 0x1f6b4a, transparent: true, opacity: 0.25 })));
  }

  buildZones(zones) {
    this.zoneLabels = [];
    const mat = new THREE.LineDashedMaterial({ color: 0x4dffb8, dashSize: 1, gapSize: 1.2, transparent: true, opacity: 0.3 });
    for (const z of zones) {
      if (z.minX > -60) {
        const geo = new THREE.BufferGeometry().setFromPoints([new THREE.Vector3(z.minX, 4.5, -34), new THREE.Vector3(z.minX, 4.5, 34)]);
        const line = new THREE.Line(geo, mat);
        line.computeLineDistances();
        this.scene.add(line);
      }
      const el = document.createElement('div');
      el.className = 'zlabel';
      el.innerHTML = `${z.name}<b>YIELD ×${z.yield.toFixed(2)}</b>`;
      this.labelsEl.appendChild(el);
      this.zoneLabels.push({ el, pos: new THREE.Vector3((z.minX + z.maxX) / 2, 0, 31) });
    }
  }

  buildNodes(defs) {
    const hitGeo = new THREE.SphereGeometry(3.2, 8, 6);
    const hitMat = new THREE.MeshBasicMaterial({ visible: false });
    for (const d of defs) {
      const y = Math.max(0, this.heightAt(d.x, d.z));
      const group = new THREE.Group();
      group.position.set(d.x, y, d.z);
      const mat = new THREE.MeshLambertMaterial({ color: NEUTRAL, emissive: NEUTRAL, emissiveIntensity: 0.35, flatShading: true });
      const bank = d.kind === 'bank';
      const geo = bank ? new THREE.CylinderGeometry(1.1, 1.5, 3.4, 6) : new THREE.ConeGeometry(0.9, 2.4, 5);
      geo.translate(0, bank ? 1.7 : 1.2, 0);
      const body = new THREE.Mesh(geo, mat);
      group.add(body);
      const top = bank ? 3.4 : 2.4;

      const tierMat = new THREE.MeshBasicMaterial({ color: NEUTRAL });
      // mint: stacked halos around the body
      const mint = [0, 1, 2].map((i) => {
        const m = new THREE.Mesh(new THREE.TorusGeometry(1.5 + i * 0.15, 0.08, 4, 18), tierMat);
        m.rotation.x = Math.PI / 2;
        m.position.y = 0.6 + i * 0.75;
        group.add(m);
        return m;
      });
      // bulwark: a wireframe shell that thickens per tier
      const bulwark = [0, 1, 2].map((i) => {
        const m = new THREE.Mesh(new THREE.IcosahedronGeometry(2.4 + i * 0.35, 0),
          new THREE.MeshBasicMaterial({ color: NEUTRAL, wireframe: true, transparent: true, opacity: 0.45 }));
        m.position.y = top * 0.45;
        group.add(m);
        return m;
      });
      // relay: an antenna that grows per tier
      const relay = new THREE.Group();
      const mast = new THREE.Mesh(new THREE.CylinderGeometry(0.06, 0.06, 1, 4), tierMat);
      mast.position.y = 0.5;
      const tip = new THREE.Mesh(new THREE.OctahedronGeometry(0.28), tierMat);
      relay.add(mast, tip);
      relay.position.y = top;
      group.add(relay);

      const ringMat = new THREE.MeshBasicMaterial({ color: NEUTRAL, transparent: true, opacity: 0.85, side: THREE.DoubleSide });
      const ring = new THREE.Mesh(new THREE.RingGeometry(2.0, 2.4, 48, 1), ringMat);
      ring.rotation.x = -Math.PI / 2;
      ring.position.y = 0.12;
      group.add(ring);

      const selRing = new THREE.Mesh(new THREE.RingGeometry(3.0, 3.15, 48, 1),
        new THREE.MeshBasicMaterial({ color: 0xffffff, transparent: true, opacity: 0.8, side: THREE.DoubleSide }));
      selRing.rotation.x = -Math.PI / 2;
      selRing.position.y = 0.14;
      selRing.visible = false;
      group.add(selRing);

      const hq = new THREE.Mesh(new THREE.OctahedronGeometry(0.75), new THREE.MeshBasicMaterial({ color: 0xffffff, wireframe: true }));
      hq.position.y = top + 2.4;
      hq.visible = false;
      group.add(hq);

      const hit = new THREE.Mesh(hitGeo, hitMat);
      hit.userData.id = d.id;
      hit.position.y = 1.2;
      group.add(hit);
      this.scene.add(group);

      const el = document.createElement('div');
      el.className = 'nlabel';
      el.innerHTML = '<span class="t"></span><span class="n"></span>';
      this.labelsEl.appendChild(el);
      this.nodes.push({
        def: d, group, body, mat, tierMat, mint, bulwark, relay, mast, tip, top, ring, ringMat, selRing, hq, hit,
        el, t: el.querySelector('.t'), n: el.querySelector('.n'), scale: 1, state: null,
      });
    }
  }

  // ---- dynamic state ----
  colorFor(owner) {
    return owner >= 0 && this.players[owner] ? this.players[owner].color : NEUTRAL;
  }

  update(s, fmt) {
    if (!this.ready) return;
    this.state = s;
    this.players = s.players;
    const hqs = new Map(s.players.filter((p) => p.alive).map((p) => [p.hq, p]));

    for (const n of this.nodes) {
      const st = s.nodes[n.def.id];
      n.state = st;
      const c = this.colorFor(st.owner);
      n.mat.color.set(c);
      n.mat.emissive.set(c);
      n.mat.emissiveIntensity = st.owner >= 0 ? 0.5 : 0.2;
      n.tierMat.color.set(c);
      n.ringMat.color.set(c);
      n.mint.forEach((m, i) => { m.visible = i < st.mint; });
      n.bulwark.forEach((m, i) => { m.visible = i === st.bulwark - 1; m.material.color.set(c); m.material.opacity = 0.25 + st.bulwark * 0.12; });
      n.relay.visible = st.relay > 0;
      n.mast.scale.y = st.relay * 1.1;
      n.mast.position.y = st.relay * 0.55;
      n.tip.position.y = st.relay * 1.1;
      const frac = st.cap > 0 ? Math.max(0, Math.min(1, st.time / st.cap)) : 0;
      n.ring.geometry.setDrawRange(0, Math.ceil(frac * 48) * 6);
      n.scale = 0.8 + Math.min(1, st.time / 120) * 0.6;
      const hq = hqs.get(n.def.id);
      n.hq.visible = !!hq;
      if (hq) n.hq.material.color.set(hq.color);
      n.selRing.visible = n.def.id === this.selectedNode;
      n.el.style.color = st.owner >= 0 ? c : '';
      n.el.classList.toggle('mine', st.owner === this.you);
      n.t.textContent = fmt(st.time);
      n.n.textContent = n.def.name;
    }

    // routes
    const liveRoutes = new Set();
    for (const r of s.routes) {
      liveRoutes.add(r.id);
      let m = this.routes.get(r.id);
      if (!m) { m = this.makeRoute(r); this.routes.set(r.id, m); }
      m.mat.color.set(this.colorFor(r.owner));
      m.pulseMat.color.set(this.colorFor(r.owner));
    }
    for (const [id, m] of this.routes) {
      if (!liveRoutes.has(id)) { this.scene.remove(m.group); m.dispose(); this.routes.delete(id); }
    }

    // fleets
    const live = new Set();
    for (const f of s.fleets) {
      live.add(f.id);
      let m = this.fleets.get(f.id);
      if (!m || m.from !== f.from || m.to !== f.to) {
        if (m) { this.scene.remove(m.group); m.dispose(); }
        m = this.makeFleet(f);
        this.fleets.set(f.id, m);
      }
      m.data = f;
      if (Math.abs(m.p - f.p) > 0.08) m.p = f.p; // snap if far off, otherwise glide
      m.target = f.p;
      m.mat.color.set(this.colorFor(f.owner));
      m.trailMat.color.set(this.colorFor(f.owner));
      const s2 = 0.45 + Math.sqrt(f.amount) * 0.12;
      m.mesh.scale.setScalar(s2);
      m.label.textContent = fmt(f.amount);
      m.label.style.color = this.colorFor(f.owner);
    }
    for (const [id, m] of this.fleets) {
      if (!live.has(id)) { this.scene.remove(m.group); m.dispose(); this.fleets.delete(id); }
    }
  }

  makeRoute(r) {
    const a = this.nodes[r.a].group.position, b = this.nodes[r.b].group.position;
    const group = new THREE.Group();
    const mat = new THREE.LineBasicMaterial({ color: this.colorFor(r.owner), transparent: true, opacity: 0.55 });
    const pts = [a.clone().setY(Math.max(a.y, 0) + 0.5), b.clone().setY(Math.max(b.y, 0) + 0.5)];
    group.add(new THREE.Line(new THREE.BufferGeometry().setFromPoints(pts), mat));
    const pulseMat = new THREE.MeshBasicMaterial({ color: this.colorFor(r.owner) });
    const pulses = [0, 1, 2].map(() => {
      const m = new THREE.Mesh(new THREE.OctahedronGeometry(0.22), pulseMat);
      group.add(m);
      return m;
    });
    this.scene.add(group);
    return {
      group, mat, pulseMat, pulses, a: pts[0], b: pts[1],
      dispose() { group.traverse((o) => { o.geometry?.dispose(); o.material?.dispose(); }); },
    };
  }

  makeFleet(f) {
    const a = this.nodes[f.from].group.position.clone();
    const b = this.nodes[f.to].group.position.clone();
    const group = new THREE.Group();
    const mat = new THREE.MeshBasicMaterial({ color: this.colorFor(f.owner) });
    const mesh = new THREE.Mesh(new THREE.OctahedronGeometry(1), mat);
    group.add(mesh);
    const trailMat = new THREE.LineBasicMaterial({ color: this.colorFor(f.owner), transparent: true, opacity: 0.7 });
    const trail = new THREE.Line(new THREE.BufferGeometry().setFromPoints(new Array(12).fill(0).map(() => new THREE.Vector3())), trailMat);
    group.add(trail);
    this.scene.add(group);
    const label = document.createElement('div');
    label.className = 'flabel';
    this.labelsEl.appendChild(label);
    return {
      group, mesh, mat, trail, trailMat, label, a, b, from: f.from, to: f.to, p: f.p, target: f.p, data: f,
      dispose() {
        group.traverse((o) => { o.geometry?.dispose(); o.material?.dispose(); });
        label.remove();
      },
    };
  }

  frame() {
    const now = performance.now();
    const dt = Math.min(0.1, (now - this.last) / 1000);
    this.last = now;
    this.time += dt;
    const t = this.time;
    if (this.ready) {
      for (const n of this.nodes) {
        n.hq.rotation.y += dt * 1.2;
        n.hq.position.y = n.top + 2.4 + Math.sin(t * 2 + n.def.id) * 0.2;
        n.body.scale.lerp(new THREE.Vector3(n.scale, n.scale, n.scale), Math.min(1, dt * 4));
        n.mint.forEach((m, i) => { m.rotation.z += dt * (0.6 + i * 0.3) * (i % 2 ? -1 : 1); });
        n.bulwark.forEach((m) => { m.rotation.y += dt * 0.25; });
        n.tip.rotation.y += dt * 3;
      }
      for (const m of this.routes.values()) {
        m.pulses.forEach((p, i) => p.position.lerpVectors(m.a, m.b, (t * 0.25 + i / 3) % 1));
      }
      const p = new THREE.Vector3();
      for (const m of this.fleets.values()) {
        m.p = Math.min(1, m.p + m.data.v * dt);
        if (m.target > m.p) m.p += (m.target - m.p) * Math.min(1, dt * 3);
        this.arcPoint(m.a, m.b, m.p, p);
        m.mesh.position.copy(p);
        m.mesh.rotation.y += dt * 4;
        m.mesh.rotation.x += dt * 2.5;
        const pos = m.trail.geometry.attributes.position;
        for (let i = 0; i < 12; i++) {
          this.arcPoint(m.a, m.b, Math.max(0, m.p - i * 0.012), p);
          pos.setXYZ(i, p.x, p.y, p.z);
        }
        pos.needsUpdate = true;
      }
    }
    this.renderer.render(this.scene, this.camera);
    this.placeLabels();
  }

  // screen position of a world point, or null when off screen
  screen(pos) {
    const v = pos.clone().project(this.camera);
    if (v.z > 1 || v.x < -1.1 || v.x > 1.1 || v.y < -1.1 || v.y > 1.1) return null;
    return { x: (v.x * 0.5 + 0.5) * innerWidth, y: (-v.y * 0.5 + 0.5) * innerHeight };
  }

  nodeScreen(id) {
    const n = this.nodes[id];
    return n ? this.screen(n.group.position) : null;
  }

  placeLabels() {
    if (!this.ready) return;
    const put = (el, s) => {
      el.style.display = s ? '' : 'none';
      if (s) { el.style.left = `${s.x}px`; el.style.top = `${s.y}px`; }
    };
    for (const n of this.nodes) put(n.el, this.screen(n.group.position));
    for (const z of this.zoneLabels) put(z.el, this.screen(z.pos));
    for (const m of this.fleets.values()) put(m.label, this.screen(m.mesh.position));
  }
}
