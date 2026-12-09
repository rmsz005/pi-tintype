// Save video: the timelapse made into an MP4 here, in the
// browser, from the photos' previews (WebCodecs' H.264 encoder and a small
// MP4 writer, as tintype's Go one does it), so the Pi only serves pictures.
// The time is drawn on each picture as in the player.
import { $, toast } from "./dom.js";

// About what a saved picture weighs (the encoder's target), for the board.
const BITS_PER_FRAME = 400_000;
export const SAVED_BYTES_PER_FRAME = BITS_PER_FRAME / 8;
const KEY_EVERY_S = 2; // a keyframe every 2 s of video, for seeking
const MAX_WIDTH = 1440; // the largest preview (ocellus's live frame)
// High profile; the levels up to 1440×1088 at 60 a second.
const CODECS = ["avc1.64002a", "avc1.640028", "avc1.4d002a", "avc1.42002a"];

let job = null; // { cancelled } while saving
export const saving = () => !!job;

const pad = (n) => String(n).padStart(2, "0");
const stampName = (t) => { const d = new Date(t * 1000); return `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}`; };

// As the player loads them: from the storage bucket when asked, else (or
// when it doesn't answer) from the Pi.
function loadImage(url) {
  const img = new Image();
  img.decoding = "async";
  img.crossOrigin = "anonymous";
  img.src = url;
  return img.decode().catch(() => {
    if (!url.includes("via=store")) throw new Error(`couldn't load ${url}`);
    img.src = url.replace(/[?&]via=store/, "");
    return img.decode();
  }).then(() => img);
}

async function pickCodec(width, height, fps) {
  for (const codec of CODECS) {
    const config = { codec, width, height, framerate: fps, bitrate: BITS_PER_FRAME * fps, avc: { format: "avc" }, latencyMode: "quality" };
    try {
      if ((await VideoEncoder.isConfigSupported(config)).supported) return config;
    } catch {}
  }
  return null;
}

// frames: [[name, taken], ...]; fps: pictures a second; stamp(g, taken, w, h)
// draws the time.
export async function saveVideo({ frames, fps, stamp, src }) {
  const btn = $("pl-save"), label = btn.innerHTML; // its icon and words
  if (job) { job.cancelled = true; return; } // a second tap cancels
  if (typeof VideoEncoder === "undefined") {
    return toast("This browser can't make videos (it needs WebCodecs: a recent Chrome, Edge, Firefox or Safari).");
  }
  const me = (job = { cancelled: false });
  const done = (text) => { job = null; btn.innerHTML = label; if (text) toast(text); };
  try {
    const url = (i) => src(frames[i][0]);
    const first = await loadImage(url(0));
    // At most MAX_WIDTH (a photo without its preview yet is full size: too
    // big for H.264 at these levels), the first picture's shape.
    const width = Math.min(first.naturalWidth, MAX_WIDTH) & ~1;
    const height = Math.round((width * first.naturalHeight) / first.naturalWidth) & ~1;
    const config = await pickCodec(width, height, fps);
    if (!config) return done("This browser can't encode H.264 video at this size.");
    const canvas = new OffscreenCanvas(width, height), g = canvas.getContext("2d");
    const samples = [];
    let description = null, failed = null;
    const encoder = new VideoEncoder({
      output: (chunk, meta) => {
        const d = meta?.decoderConfig?.description;
        if (d && !description) description = ArrayBuffer.isView(d) ? new Uint8Array(d.buffer.slice(d.byteOffset, d.byteOffset + d.byteLength)) : new Uint8Array(d.slice(0));
        const data = new Uint8Array(chunk.byteLength);
        chunk.copyTo(data);
        samples.push({ data, key: chunk.type === "key" });
      },
      error: (e) => { failed = e; },
    });
    encoder.configure(config);
    // A few pictures load ahead while one is encoded.
    const ahead = new Map();
    const get = (i) => { if (i < frames.length && !ahead.has(i)) ahead.set(i, i === 0 ? Promise.resolve(first) : loadImage(url(i)).catch(() => null)); return ahead.get(i); };
    for (let i = 0; i < frames.length; i++) {
      if (me.cancelled || failed) break;
      for (let k = 1; k <= 4; k++) get(i + k);
      const img = await get(i);
      ahead.delete(i);
      if (img) g.drawImage(img, 0, 0, width, height);
      else { g.fillStyle = "#000"; g.fillRect(0, 0, width, height); }
      stamp(g, frames[i][1], width, height);
      const frame = new VideoFrame(canvas, { timestamp: Math.round((i * 1e6) / fps), duration: Math.round(1e6 / fps) });
      encoder.encode(frame, { keyFrame: i % Math.max(1, Math.round(fps * KEY_EVERY_S)) === 0 });
      frame.close();
      while (encoder.encodeQueueSize > 4) await new Promise((r) => setTimeout(r, 5));
      btn.textContent = `Saving ${Math.floor(((i + 1) / frames.length) * 100)}% · tap to stop`;
    }
    if (me.cancelled) { encoder.close(); return done("Not saved."); }
    await encoder.flush();
    encoder.close();
    if (failed || !description || !samples.length) return done(`Couldn't make the video${failed ? `: ${failed.message}` : ""}.`);
    const blob = mp4(samples, description, width, height, fps);
    const a = Object.assign(document.createElement("a"), {
      href: URL.createObjectURL(blob),
      download: `timelapse-${stampName(frames[0][1])}-${stampName(frames[frames.length - 1][1])}-${fps}fps.mp4`,
    });
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 60_000);
    done(`Saved (${(blob.size / 1e6).toFixed(1)} MB).`);
  } catch (e) {
    done(`Couldn't make the video: ${e.message}`);
  }
}

// ---- The MP4: ftyp, mdat (the samples), moov (where they are) ----

class Writer {
  constructor() { this.parts = []; this.len = 0; }
  bytes(b) { this.parts.push(b); this.len += b.length; }
  u8(v) { this.bytes(Uint8Array.of(v)); }
  u16(v) { this.bytes(Uint8Array.of(v >> 8, v & 255)); }
  u32(v) { const b = new Uint8Array(4); new DataView(b.buffer).setUint32(0, v); this.bytes(b); }
  u64(v) { const b = new Uint8Array(8); new DataView(b.buffer).setBigUint64(0, BigInt(v)); this.bytes(b); }
  str(s) { this.bytes(new TextEncoder().encode(s)); }
  zeros(n) { this.bytes(new Uint8Array(n)); }
  box(type, body) {
    const inner = new Writer();
    body(inner);
    this.u32(8 + inner.len);
    this.str(type);
    for (const p of inner.parts) this.bytes(p);
  }
  full(type, version, flags, body) { this.box(type, (w) => { w.u32((version << 24) | flags); body(w); }); }
  out() { const b = new Uint8Array(this.len); let o = 0; for (const p of this.parts) { b.set(p, o); o += p.length; } return b; }
}

const UNITY = [0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000];

function mp4(samples, avcC, width, height, fps) {
  const delta = 1000, timescale = fps * delta, n = samples.length, ms = Math.round((n * 1000) / fps);
  const head = new Writer();
  head.box("ftyp", (w) => { w.str("isom"); w.u32(0x200); w.str("isomiso2avc1mp41"); });
  const mdatSize = 16 + samples.reduce((s, x) => s + x.data.length, 0);
  head.u32(1); // 64-bit size follows
  head.str("mdat");
  head.u64(mdatSize);
  let off = head.len;
  const offsets = samples.map((s) => { const o = off; off += s.data.length; return o; });
  const moov = new Writer();
  moov.box("moov", (w) => {
    w.full("mvhd", 0, 0, (w) => { w.u32(0); w.u32(0); w.u32(1000); w.u32(ms); w.u32(0x10000); w.u16(0x100); w.zeros(10); UNITY.forEach((m) => w.u32(m)); w.zeros(24); w.u32(2); });
    w.box("trak", (w) => {
      w.full("tkhd", 0, 3, (w) => { w.u32(0); w.u32(0); w.u32(1); w.u32(0); w.u32(ms); w.zeros(8); w.u16(0); w.u16(0); w.u16(0); w.u16(0); UNITY.forEach((m) => w.u32(m)); w.u32(width << 16); w.u32(height << 16); });
      w.box("mdia", (w) => {
        w.full("mdhd", 0, 0, (w) => { w.u32(0); w.u32(0); w.u32(timescale); w.u32(n * delta); w.u16(0x55c4); w.u16(0); });
        w.full("hdlr", 0, 0, (w) => { w.u32(0); w.str("vide"); w.zeros(12); w.str("VideoHandler\0"); });
        w.box("minf", (w) => {
          w.full("vmhd", 0, 1, (w) => w.zeros(8));
          w.box("dinf", (w) => w.full("dref", 0, 0, (w) => { w.u32(1); w.full("url ", 0, 1, () => {}); }));
          w.box("stbl", (w) => {
            w.full("stsd", 0, 0, (w) => {
              w.u32(1);
              w.box("avc1", (w) => {
                w.zeros(6); w.u16(1); w.zeros(16); w.u16(width); w.u16(height);
                w.u32(0x480000); w.u32(0x480000); w.u32(0); w.u16(1); w.zeros(32); w.u16(0x18); w.u16(0xffff);
                w.box("avcC", (w) => w.bytes(avcC));
              });
            });
            w.full("stts", 0, 0, (w) => { w.u32(1); w.u32(n); w.u32(delta); });
            const keys = samples.map((s, i) => (s.key ? i + 1 : 0)).filter(Boolean);
            w.full("stss", 0, 0, (w) => { w.u32(keys.length); keys.forEach((k) => w.u32(k)); });
            w.full("stsc", 0, 0, (w) => { w.u32(1); w.u32(1); w.u32(1); w.u32(1); });
            w.full("stsz", 0, 0, (w) => { w.u32(0); w.u32(n); samples.forEach((s) => w.u32(s.data.length)); });
            w.full("co64", 0, 0, (w) => { w.u32(n); offsets.forEach((o) => w.u64(o)); });
          });
        });
      });
    });
  });
  return new Blob([head.out(), ...samples.map((s) => s.data), moov.out()], { type: "video/mp4" });
}
