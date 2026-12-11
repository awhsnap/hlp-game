// Low-poly vector map rendered with Three.js. Land is grown around the
// node positions so every city sits on a continent.
import * as THREE from 'three';

export const KIND_COLORS = {
  harvest: '#7dffc4', courier: '#4dd2ff', claim: '#ffd84d',
  sabotage: '#ff5a4d', mercy: '#ffffff', contract: '#b48cff',
};
const NEUTRAL = '#3f7a62';
const GHOST = '#3a4440';
const BG = 0x020806;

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
    this.tasks = new Map();
    this.agents = new Map();
    this.players = [];
    this.selectedNode = -1;
    this.hoverTask = null;
    this.onSelect = () => {};

    this.scene.add(new THREE.HemisphereLight(0x9fffd8, 0x001a10, 0.9));
    const sun = new THREE.DirectionalLight(0xffffff, 1.1);
    sun.position.set(-30, 60, 20);
    this.scene.add(sun);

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

  bindControls() {
    let down = null, moved = false;
    const c = this.canvas;
    c.addEventListener('pointerdown', (e) => { down = { x: e.clientX, y: e.clientY }; moved = false; c.setPointerCapture(e.pointerId); });
    c.addEventListener('pointermove', (e) => {
      if (!down) return;
      const dx = e.clientX - down.x, dy = e.clientY - down.y;
      if (Math.abs(dx) + Math.abs(dy) > 4) moved = true;
      if (moved) {
        const k = 0.09 * this.zoom;
        this.target.x = THREE.MathUtils.clamp(this.target.x - dx * k, -50, 50);
        this.target.z = THREE.MathUtils.clamp(this.target.z - dy * k, -26, 26);
        down = { x: e.clientX, y: e.clientY };
        this.placeCamera();
      }
    });
    c.addEventListener('pointerup', (e) => {
      if (down && !moved) this.pick(e.clientX, e.clientY);
      down = null;
    });
    c.addEventListener('wheel', (e) => {
      e.preventDefault();
      this.zoom = THREE.MathUtils.clamp(this.zoom * (e.deltaY > 0 ? 1.1 : 0.9), 0.45, 1.4);
      this.placeCamera();
    }, { passive: false });
  }

  pick(cx, cy) {
    const ray = new THREE.Raycaster();
    ray.setFromCamera(new THREE.Vector2((cx / innerWidth) * 2 - 1, -(cy / innerHeight) * 2 + 1), this.camera);
    const hits = ray.intersectObjects(this.nodes.map((n) => n.hit));
    this.selectedNode = hits.length ? hits[0].object.userData.id : -1;
    this.onSelect(this.selectedNode);
  }

  // ---- static build ----
  setup(init) {
    this.init = init;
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
    // lean the camera toward the player's headquarters
    const hq = init.nodes[init.hq ?? 0];
    if (hq) { this.target.set(hq.x * 0.3, 0, 5 + hq.z * 0.15); this.placeCamera(); }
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

    // ocean graticule
    const g = [];
    for (let x = -66; x <= 66; x += 6) g.push(x, -0.3, -40, x, -0.3, 40);
    for (let z = -36; z <= 36; z += 6) g.push(-70, -0.3, z, 70, -0.3, z);
    const gg = new THREE.BufferGeometry();
    gg.setAttribute('position', new THREE.Float32BufferAttribute(g, 3));
    this.scene.add(new THREE.LineSegments(gg, new THREE.LineBasicMaterial({ color: 0x1f6b4a, transparent: true, opacity: 0.25 })));
  }

  buildZones(zones) {
    this.zoneLabels = [];
    const mat = new THREE.LineDashedMaterial({ color: 0x4dffb8, dashSize: 1, gapSize: 1.2, transparent: true, opacity: 0.35 });
    for (const z of zones) {
      if (z.minX > -60) {
        const geo = new THREE.BufferGeometry().setFromPoints([new THREE.Vector3(z.minX, 4.5, -34), new THREE.Vector3(z.minX, 4.5, 34)]);
        const line = new THREE.Line(geo, mat);
        line.computeLineDistances();
        this.scene.add(line);
      }
      const el = document.createElement('div');
      el.className = 'zlabel';
      el.innerHTML = `${z.name}<b>STAKES ×${z.drain.toFixed(2)}</b>`;
      this.labelsEl.appendChild(el);
      this.zoneLabels.push({ el, pos: new THREE.Vector3((z.minX + z.maxX) / 2, 0, 31) });
    }
  }

  buildNodes(defs) {
    const hitGeo = new THREE.SphereGeometry(3, 8, 6);
    const hitMat = new THREE.MeshBasicMaterial({ visible: false });
    for (const d of defs) {
      const y = Math.max(0, this.heightAt(d.x, d.z));
      const group = new THREE.Group();
      group.position.set(d.x, y, d.z);
      const mat = new THREE.MeshLambertMaterial({ color: NEUTRAL, emissive: NEUTRAL, emissiveIntensity: 0.35, flatShading: true });
      const geo = d.kind === 'bank' ? new THREE.CylinderGeometry(1.1, 1.5, 3.4, 6) : new THREE.ConeGeometry(0.85, 2.4, 5);
      const body = new THREE.Mesh(geo, mat);
      body.position.y = d.kind === 'bank' ? 1.7 : 1.2;
      group.add(body);

      const ringMat = new THREE.MeshBasicMaterial({ color: NEUTRAL, transparent: true, opacity: 0.85, side: THREE.DoubleSide });
      const ring = new THREE.Mesh(new THREE.RingGeometry(2.0, 2.35, 40, 1), ringMat);
      ring.rotation.x = -Math.PI / 2;
      ring.position.y = 0.12;
      group.add(ring);

      const selRing = new THREE.Mesh(new THREE.RingGeometry(2.9, 3.05, 40, 1),
        new THREE.MeshBasicMaterial({ color: 0xffffff, transparent: true, opacity: 0.8, side: THREE.DoubleSide }));
      selRing.rotation.x = -Math.PI / 2;
      selRing.position.y = 0.14;
      selRing.visible = false;
      group.add(selRing);

      const hq = new THREE.Mesh(new THREE.OctahedronGeometry(0.75), new THREE.MeshBasicMaterial({ color: 0xffffff, wireframe: true }));
      hq.position.y = d.kind === 'bank' ? 5 : 4;
      hq.visible = false;
      group.add(hq);

      const hit = new THREE.Mesh(hitGeo, hitMat);
      hit.userData.id = d.id;
      hit.position.y = 1;
      group.add(hit);
      this.scene.add(group);

      const el = document.createElement('div');
      el.className = 'nlabel';
      el.innerHTML = `<span class="n">${d.name}</span><br><span class="r"></span>`;
      this.labelsEl.appendChild(el);
      this.nodes.push({ def: d, group, body, mat, ring, ringMat, selRing, hq, hit, el, r: el.querySelector('.r'), state: null });
    }
  }

  // ---- dynamic state ----
  colorFor(owner) {
    return owner >= 0 && this.players[owner] ? this.players[owner].color : NEUTRAL;
  }

  update(s, fmtShort) {
    if (!this.ready) return;
    this.players = s.players;
    this.you = this.init.you;
    const hqs = new Map(s.players.filter((p) => p.alive).map((p) => [p.hq, p]));

    for (const n of this.nodes) {
      const st = s.nodes[n.def.id];
      n.state = st;
      const c = st.ghost ? GHOST : this.colorFor(st.owner);
      n.mat.color.set(c);
      n.mat.emissive.set(c);
      n.mat.emissiveIntensity = st.ghost ? 0.05 : st.frozen ? 0.1 : 0.45;
      n.ringMat.color.set(c);
      const frac = st.max > 0 ? Math.max(0, Math.min(1, st.reserve / st.max)) : 0;
      n.ring.geometry.setDrawRange(0, Math.ceil(frac * 40) * 6);
      const hq = hqs.get(n.def.id);
      n.hq.visible = !!hq;
      if (hq) n.hq.material.color.set(hq.color);
      n.selRing.visible = n.def.id === this.selectedNode;
      n.el.classList.toggle('ghost', st.ghost);
      n.el.classList.toggle('frozen', st.frozen);
      n.r.textContent = st.ghost ? 'NO SIGNAL' : fmtShort(st.reserve);
    }

    // tasks
    const seen = new Set();
    const perNode = new Map();
    for (const t of s.tasks) {
      seen.add(t.id);
      const slot = perNode.get(t.node) || 0;
      perNode.set(t.node, slot + 1);
      let m = this.tasks.get(t.id);
      if (!m) {
        m = this.makeTaskMarker(t);
        this.tasks.set(t.id, m);
      }
      m.task = t;
      m.slot = slot;
      m.group.visible = t.claimedBy === -1 || t.claimedBy === this.you;
      m.beam.visible = t.claimedBy === -1;
    }
    for (const [id, m] of this.tasks) {
      if (!seen.has(id)) { this.scene.remove(m.group); m.dispose(); this.tasks.delete(id); }
    }

    // agents
    const live = new Set();
    for (const a of s.agents) {
      live.add(a.id);
      let m = this.agents.get(a.id);
      if (!m) {
        m = this.makeAgent(a);
        this.agents.set(a.id, m);
      }
      m.data = a;
      m.goal.set(a.x, 2.6, a.z);
      m.mat.color.set(this.colorFor(a.owner));
      m.lineMat.color.set(this.colorFor(a.owner));
      m.line.visible = a.owner === this.you;
    }
    for (const [id, m] of this.agents) {
      if (!live.has(id)) { this.scene.remove(m.mesh, m.line); this.agents.delete(id); }
    }
  }

  makeTaskMarker(t) {
    const color = new THREE.Color(KIND_COLORS[t.kind] || '#fff');
    const n = this.nodes[t.node];
    const group = new THREE.Group();
    group.position.copy(n.group.position);
    const ringMat = new THREE.MeshBasicMaterial({ color, transparent: true, opacity: 0.9, side: THREE.DoubleSide, depthWrite: false });
    const ring = new THREE.Mesh(new THREE.RingGeometry(1, 1.15, 6), ringMat);
    ring.rotation.x = -Math.PI / 2;
    ring.position.y = 0.2;
    group.add(ring);
    const beamMat = new THREE.MeshBasicMaterial({ color, transparent: true, opacity: 0.35, blending: THREE.AdditiveBlending, depthWrite: false });
    const beam = new THREE.Mesh(new THREE.CylinderGeometry(0.12, 0.12, 9, 5, 1, true), beamMat);
    beam.position.y = 4.5;
    group.add(beam);
    let route = null;
    if (t.target >= 0) {
      const a = n.group.position, b = this.nodes[t.target].group.position;
      const mid = a.clone().lerp(b, 0.5);
      mid.y += a.distanceTo(b) * 0.25;
      const curve = new THREE.QuadraticBezierCurve3(a.clone().setY(a.y + 1), mid, b.clone().setY(b.y + 1));
      const geo = new THREE.BufferGeometry().setFromPoints(curve.getPoints(32));
      route = new THREE.Line(geo, new THREE.LineDashedMaterial({ color, dashSize: 0.8, gapSize: 0.6, transparent: true, opacity: 0.5 }));
      route.computeLineDistances();
      route.position.sub(group.position);
      group.add(route);
    }
    this.scene.add(group);
    return {
      group, ring, ringMat, beam, beamMat, route, task: t, slot: 0,
      dispose() { group.traverse((o) => { o.geometry?.dispose(); o.material?.dispose(); }); },
    };
  }

  makeAgent(a) {
    const mat = new THREE.MeshBasicMaterial({ color: this.colorFor(a.owner) });
    const mesh = new THREE.Mesh(new THREE.TetrahedronGeometry(0.75), mat);
    mesh.position.set(a.x, 2.6, a.z);
    const lineMat = new THREE.LineDashedMaterial({ color: this.colorFor(a.owner), dashSize: 0.6, gapSize: 0.5, transparent: true, opacity: 0.6 });
    const line = new THREE.Line(new THREE.BufferGeometry().setFromPoints([new THREE.Vector3(), new THREE.Vector3()]), lineMat);
    this.scene.add(mesh, line);
    return { mesh, mat, line, lineMat, goal: mesh.position.clone(), data: a };
  }

  setHoverTask(id) { this.hoverTask = id; }

  frame() {
    const now = performance.now();
    const dt = Math.min(0.1, (now - this.last) / 1000);
    this.last = now;
    this.time += dt;
    const t = this.time;
    if (this.ready) {
      for (const n of this.nodes) {
        n.hq.rotation.y += dt * 1.2;
        n.hq.position.y = (n.def.kind === 'bank' ? 5 : 4) + Math.sin(t * 2 + n.def.id) * 0.2;
        if (n.state?.ghost) n.body.visible = Math.random() > 0.08;
      }
      for (const m of this.tasks.values()) {
        const pulse = (t * 0.8 + m.task.id * 0.17) % 1;
        const s = 1.2 + pulse * 1.6 + m.slot * 0.5;
        m.ring.scale.set(s, s, s);
        const hot = m.task.id === this.hoverTask;
        m.ringMat.opacity = (1 - pulse) * (hot ? 1 : 0.8);
        m.beamMat.opacity = hot ? 0.8 : 0.25 + Math.sin(t * 4 + m.task.id) * 0.08;
        if (m.route) m.route.material.opacity = hot ? 0.95 : 0.3;
      }
      for (const m of this.agents.values()) {
        m.mesh.position.lerp(m.goal, Math.min(1, dt * 6));
        m.mesh.rotation.y += dt * 3;
        m.mesh.rotation.x += dt * 1.7;
        if (m.line.visible) {
          const p = m.line.geometry.attributes.position;
          p.setXYZ(0, m.mesh.position.x, 2.6, m.mesh.position.z);
          p.setXYZ(1, m.data.tx, 2.6, m.data.tz);
          p.needsUpdate = true;
          m.line.computeLineDistances();
        }
      }
    }
    this.renderer.render(this.scene, this.camera);
    this.placeLabels();
  }

  placeLabels() {
    if (!this.ready) return;
    const v = new THREE.Vector3();
    const w = innerWidth, h = innerHeight;
    const proj = (pos, el) => {
      v.copy(pos).project(this.camera);
      const off = v.z > 1 || v.x < -1.1 || v.x > 1.1 || v.y < -1.1 || v.y > 1.1;
      el.style.display = off ? 'none' : '';
      if (!off) el.style.left = `${(v.x * 0.5 + 0.5) * w}px`, el.style.top = `${(-v.y * 0.5 + 0.5) * h}px`;
    };
    for (const n of this.nodes) proj(n.group.position, n.el);
    for (const z of this.zoneLabels) proj(z.pos, z.el);
  }
}
