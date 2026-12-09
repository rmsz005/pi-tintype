// The time stamp drawn exactly as ocellus burns it into live video and the
// timelapse frames (ocellus src/stamp.cpp): the same 5x7 font with a
// one-pixel black outline, the same share of the picture (stampScale) and
// the same margin to the corner. Used on photos (the viewer, downloads and
// copies), so the stamp looks the same everywhere.


const W = 5, H = 7;
// One row per number, bit 4 = leftmost column (as in ocellus).
const GLYPHS = {
  0: [0x0e, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0e], 1: [0x04, 0x0c, 0x04, 0x04, 0x04, 0x04, 0x0e],
  2: [0x0e, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1f], 3: [0x1f, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0e],
  4: [0x02, 0x06, 0x0a, 0x12, 0x1f, 0x02, 0x02], 5: [0x1f, 0x10, 0x1e, 0x01, 0x01, 0x11, 0x0e],
  6: [0x06, 0x08, 0x10, 0x1e, 0x11, 0x11, 0x0e], 7: [0x1f, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08],
  8: [0x0e, 0x11, 0x11, 0x0e, 0x11, 0x11, 0x0e], 9: [0x0e, 0x11, 0x11, 0x0f, 0x01, 0x02, 0x0c],
  "-": [0, 0, 0, 0x1f, 0, 0, 0], ":": [0, 0x04, 0x04, 0, 0x04, 0x04, 0],
  D: [0x1c, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1c], a: [0, 0, 0x0e, 0x01, 0x0f, 0x11, 0x0f], y: [0, 0, 0x11, 0x11, 0x0f, 0x01, 0x0e],
};

// ocellus stampScale: height/150, rounded, at least 2.
export const stampScale = (height) => Math.max(2, Math.floor((height + 75) / 150));

// The stamp at 1 pixel a cell: 0 nothing, 1 outline, 2 text.
export function stampMask(text) {
  const w = text.length * (W + 1) + 1, h = H + 2, px = new Uint8Array(w * h);
  const each = (fn) => {
    for (let i = 0; i < text.length; i++) {
      const g = GLYPHS[text[i]];
      if (!g) continue; // other characters (space) are blank
      for (let gy = 0; gy < H; gy++) for (let gx = 0; gx < W; gx++) if ((g[gy] >> (W - 1 - gx)) & 1) fn(i * (W + 1) + gx + 1, gy + 1);
    }
  };
  each((cx, cy) => { for (let dy = -1; dy <= 1; dy++) for (let dx = -1; dx <= 1; dx++) px[(cy + dy) * w + cx + dx] ||= 1; });
  each((cx, cy) => { px[cy * w + cx] = 2; });
  return { w, h, px };
}

// Draws the stamp into a 2D context, `scale` pixels a cell, its top left at (x, y).
export function drawStamp(ctx, text, scale, x, y) {
  const m = stampMask(text);
  for (const [v, colour] of [[1, "#000"], [2, "#fff"]]) {
    ctx.fillStyle = colour;
    for (let cy = 0; cy < m.h; cy++) for (let cx = 0; cx < m.w; cx++) if (m.px[cy * m.w + cx] === v) ctx.fillRect(x + cx * scale, y + cy * scale, scale, scale);
  }
}

// Burns the stamp into a picture of width x height, bottom left, as ocellus does.
export function burnStamp(ctx, text, width, height) {
  const s = stampScale(height), m = stampMask(text);
  drawStamp(ctx, text, s, 3 * s, height - m.h * s - 3 * s);
}

// A canvas of the stamp at 1 pixel a cell (to show scaled up, pixelated).
export function stampCanvas(text) {
  const m = stampMask(text), c = Object.assign(document.createElement("canvas"), { width: m.w, height: m.h });
  drawStamp(c.getContext("2d"), text, 1, 0, 0);
  return c;
}

// The stamp's text for a photo taken at p.taken (unix s): its date and time,
// and a planting's Day N, as on live. p.day is the server's (0 or none: no planting).
const pad2 = (n) => String(n).padStart(2, "0");
export function stampText(p) {
  const d = new Date(p.taken * 1000);
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}${p.day ? `  Day ${p.day}` : ""}`;
}
