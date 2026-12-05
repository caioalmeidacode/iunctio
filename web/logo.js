const Twins = (() => {
  const items = new Set();
  let raf = 0;
  const TILT = -24 * Math.PI / 180, R = 27;
  const orbits = [[66, 26, 0.62, 5.2], [86, 40, 0.38, 4.4]];

  function at([rx, ry], deg) {
    const a = deg * Math.PI / 180, x = rx * Math.cos(a), y = ry * Math.sin(a);
    return [128 + x * Math.cos(TILT) - y * Math.sin(TILT), 128 + x * Math.sin(TILT) + y * Math.cos(TILT), Math.sin(a)];
  }

  function ring(ctx, front, line) {
    for (const o of orbits) {
      for (let i = 0; i < 120; i++) {
        const a = at(o, i * 3), b = at(o, i * 3 + 3);
        if ((a[2] > 0) !== front) continue;
        const depth = (a[2] + 1) / 2;
        ctx.strokeStyle = `rgba(255,255,255,${(o[2] * (0.45 + 0.55 * depth)).toFixed(3)})`;
        ctx.lineWidth = o[3] * (0.75 + 0.35 * depth) * line;
        ctx.beginPath(); ctx.moveTo(a[0], a[1]); ctx.lineTo(b[0], b[1]); ctx.stroke();
      }
    }
  }

  function star(ctx, x, y, depth, spin, k) {
    const r = R * (0.9 + 0.18 * depth);
    ctx.beginPath(); ctx.arc(x, y, r + 8, 0, Math.PI * 2); ctx.fillStyle = "rgba(255,255,255,.08)"; ctx.fill();
    ctx.beginPath(); ctx.arc(x, y, r, 0, Math.PI * 2); ctx.fillStyle = "#fff"; ctx.fill();
    ctx.save();
    ctx.beginPath(); ctx.arc(x, y, r - 0.5, 0, Math.PI * 2); ctx.clip();
    ctx.strokeStyle = "rgba(0,0,0,.32)"; ctx.lineWidth = 2.4;
    const rot = TILT + k * 0.6;
    ctx.beginPath(); ctx.ellipse(x, y, Math.max(0.5, Math.abs(Math.cos(spin)) * (r - 1)), r - 1, rot, 0, Math.PI * 2); ctx.stroke();
    ctx.beginPath(); ctx.ellipse(x, y, r - 1, r * 0.34, rot, 0, Math.PI * 2); ctx.stroke();
    ctx.restore();
  }

  function draw(it, time) {
    const { cv, ctx, opts } = it;
    const dpr = window.devicePixelRatio || 1;
    const w = cv.clientWidth, h = cv.clientHeight;
    if (!w || !h) return;
    if (cv.width !== Math.round(w * dpr)) { cv.width = Math.round(w * dpr); cv.height = Math.round(h * dpr); }
    const s = Math.min(w, h) / 256 * (opts.scale || 1.2);
    ctx.setTransform(dpr * s, 0, 0, dpr * s, dpr * (w / 2 - 128 * s), dpr * (h / 2 - 128 * s));
    ctx.clearRect(0, 0, 256, 256);
    ctx.lineCap = "round";
    const t = time * 0.001 * (opts.speed || 1) + it.phase;
    const deg = 200 + t * 40;
    const pair = [at(orbits[0], deg), at(orbits[0], deg + 180)].map((p, k) => [...p, k]).sort((a, b) => a[2] - b[2]);
    const line = opts.line || 1;
    ring(ctx, false, line);
    for (const [x, y, d, k] of pair) star(ctx, x, y, (d + 1) / 2, t * 1.8 + k, k);
    ring(ctx, true, line);
  }

  function loop(time) {
    raf = 0;
    for (const it of items) {
      if (!it.cv.isConnected) { items.delete(it); continue; }
      draw(it, matchMedia("(prefers-reduced-motion: reduce)").matches ? 1400 : time);
    }
    if (items.size && !document.hidden) raf = requestAnimationFrame(loop);
  }

  document.addEventListener("visibilitychange", () => { if (!document.hidden && !raf && items.size) raf = requestAnimationFrame(loop); });

  return {
    attach(cv, opts = {}) {
      const it = { cv, ctx: cv.getContext("2d"), opts, phase: Math.random() * 6 };
      items.add(it);
      if (!raf) raf = requestAnimationFrame(loop);
      return () => items.delete(it);
    },
  };
})();
