const Junction = (() => {
  const items = new Set();
  let raf = 0;

  function rr(ctx, x, y, w, h, r) {
    ctx.beginPath();
    ctx.moveTo(x + r, y);
    ctx.arcTo(x + w, y, x + w, y + h, r);
    ctx.arcTo(x + w, y + h, x, y + h, r);
    ctx.arcTo(x, y + h, x, y, r);
    ctx.arcTo(x, y, x + w, y, r);
    ctx.closePath();
  }

  function geometry(w, h) {
    const s = Math.min(w, h) * 0.98;
    const A = { w: s * 0.5, h: s * 0.38 }, B = { w: s * 0.36, h: s * 0.27 };
    const gap = Math.max(1, s * 0.018);
    const x0 = (w - (A.w + gap + B.w)) / 2;
    A.x = x0; A.y = h / 2 - A.h / 2 - s * 0.05;
    B.x = x0 + A.w + gap; B.y = h / 2 - B.h / 2 + s * 0.035;
    const top = Math.max(A.y, B.y), bottom = Math.min(A.y + A.h, B.y + B.h);
    return { s, A, B, gap, edgeX: A.x + A.w + gap / 2, top, bottom };
  }

  function cursorAt(g, t) {
    const u = (1 - Math.cos(t)) / 2;
    const x0 = g.A.x + g.A.w * 0.22, x1 = g.B.x + g.B.w - g.s * 0.012;
    const x = x0 + (x1 - x0) * u;
    const mid = (g.top + g.bottom) / 2;
    const y = mid + Math.sin(t * 2.3) * (g.bottom - g.top) * 0.28;
    return [x, y, u];
  }

  function draw(it, time) {
    const { cv, ctx, opts } = it;
    const dpr = window.devicePixelRatio || 1;
    const w = cv.clientWidth, h = cv.clientHeight;
    if (!w || !h) return;
    if (cv.width !== Math.round(w * dpr)) { cv.width = Math.round(w * dpr); cv.height = Math.round(h * dpr); }
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);
    const g = geometry(w, h);
    const t = time * 0.0011 * (opts.speed || 1) + it.phase;
    const lw = (opts.line || 1.2) * Math.max(1, g.s / 60);
    const r = g.s * 0.045;
    const [cx, cy, u] = cursorAt(g, t);
    const near = Math.exp(-Math.pow((cx - g.edgeX) / (g.s * 0.07), 2));
    const wall = Math.pow(Math.max(0, (u - 0.93) / 0.07), 2);

    ctx.lineJoin = "round"; ctx.lineCap = "round";
    ctx.lineWidth = lw;
    ctx.strokeStyle = "rgba(255,255,255,.9)";
    rr(ctx, g.A.x, g.A.y, g.A.w, g.A.h, r); ctx.stroke();
    ctx.strokeStyle = "rgba(255,255,255,.62)";
    rr(ctx, g.B.x, g.B.y, g.B.w, g.B.h, r * 0.8); ctx.stroke();

    ctx.strokeStyle = `rgba(255,255,255,${(0.25 + near * 0.75).toFixed(3)})`;
    ctx.lineWidth = lw * (1.4 + near * 1.6);
    ctx.beginPath(); ctx.moveTo(g.edgeX, g.top + r); ctx.lineTo(g.edgeX, g.bottom - r); ctx.stroke();

    if (wall > 0.001) {
      ctx.strokeStyle = `rgba(255,255,255,${wall.toFixed(3)})`;
      ctx.lineWidth = lw * (1.2 + wall * 1.8);
      const wx = g.B.x + g.B.w;
      ctx.beginPath(); ctx.moveTo(wx, g.B.y + r); ctx.lineTo(wx, g.B.y + g.B.h - r); ctx.stroke();
    }

    ctx.lineWidth = lw * 0.6;
    ctx.strokeStyle = "rgba(255,255,255,.18)";
    const stand = g.s * 0.05;
    ctx.beginPath();
    ctx.moveTo(g.A.x + g.A.w / 2, g.A.y + g.A.h); ctx.lineTo(g.A.x + g.A.w / 2, g.A.y + g.A.h + stand);
    ctx.moveTo(g.A.x + g.A.w / 2 - stand * 1.4, g.A.y + g.A.h + stand); ctx.lineTo(g.A.x + g.A.w / 2 + stand * 1.4, g.A.y + g.A.h + stand);
    ctx.moveTo(g.B.x - stand * 0.4, g.B.y + g.B.h + stand * 0.7); ctx.lineTo(g.B.x + g.B.w + stand * 0.4, g.B.y + g.B.h + stand * 0.7);
    ctx.stroke();

    for (let k = 6; k >= 1; k--) {
      const [tx, ty] = cursorAt(g, t - k * 0.045);
      ctx.fillStyle = `rgba(255,255,255,${(0.05 * (7 - k)).toFixed(3)})`;
      ctx.beginPath(); ctx.arc(tx, ty, g.s * 0.016, 0, Math.PI * 2); ctx.fill();
    }
    const a = g.s * 0.075;
    ctx.fillStyle = "#fff";
    ctx.beginPath();
    ctx.moveTo(cx, cy);
    ctx.lineTo(cx + a * 0.95, cy + a * 0.45);
    ctx.lineTo(cx + a * 0.42, cy + a * 0.58);
    ctx.lineTo(cx + a * 0.2, cy + a * 1.05);
    ctx.closePath();
    ctx.fill();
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
