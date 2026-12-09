// Formatting of times, dates and sizes for display.

export const pad = (n) => String(n).padStart(2, "0");
// ---- Days and plantings ----
// A day starts when the owner says (Settings › Days, e.g. when the lights come
// on), and is named after the date it starts on. With "Everything" following
// it, the gallery's days, the day chips and the ticks split there too;
// a planting's Day N always does. The Day number of a photo comes from the server
// (plantingDay in the photo and frame lists); this only names and places days.
let dayStartMin = 0, groupByIt = true, plantings = [];
export function setDays(days, list) {
  const [h, m] = String(days?.start || "00:00").split(":").map(Number);
  dayStartMin = (h * 60 + m) || 0;
  groupByIt = (days?.scope || "all") !== "age";
  plantings = list || [];
  sig = JSON.stringify([dayStartMin, plantings]);
}
// Changes whenever the days or plantings do: what the server numbered its photos by.
let sig = "";
export const daysSig = () => sig;
const dateOf = (t, shiftMin) => { const d = new Date((t - shiftMin * 60) * 1000); return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`; };
export const dayKey = (t) => dateOf(t, groupByIt ? dayStartMin : 0);
const ymd = (k) => { const [y, m, d] = k.split("-").map(Number); return [y, m - 1, d]; };
export const runningPlanting = () => plantings.find((g) => !g.end) || null;
export const allPlantings = () => plantings;
export const dayStart = () => dayStartMin;
// When the day named k (YYYY-MM-DD) starts, unix s.
export const dayStartsAt = (k) => { const [y, m, d] = ymd(k); return new Date(y, m, d, Math.floor(dayStartMin / 60), dayStartMin % 60).getTime() / 1000; };
// The day of the planting day ("2026-10-06") for "today is Day n".
export const plantingDayKey = (t) => dateOf(t, dayStartMin);
export const addDays = (k, n) => { const [y, m, d] = ymd(k); const x = new Date(Date.UTC(y, m, d + n)); return x.toISOString().slice(0, 10); };
export const timeStr = (t) => { const d = new Date(t * 1000); return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`; };
export const hhmm = (t) => { const d = new Date(t * 1000); return `${pad(d.getHours())}:${pad(d.getMinutes())}`; };

export function dayLabel(key) {
  const today = dayKey(Date.now() / 1000), yest = dayKey(Date.now() / 1000 - 86400);
  if (key === today) return "Today";
  if (key === yest) return "Yesterday";
  const [y, m, d] = key.split("-").map(Number);
  return new Date(y, m - 1, d).toLocaleDateString(undefined,
    { weekday: "short", day: "numeric", month: "short", year: y === new Date().getFullYear() ? undefined : "numeric" });
}

export const fmtBytes = (b) => (b > 1e6 ? `${(b / 1e6).toFixed(1)} MB` : `${Math.round(b / 1e3)} kB`);
export const gb = (b) => `${(b / 1e9).toFixed(1)} GB`;
export const fmtShutter = (us) => (us >= 1e6 ? `${(us / 1e6).toFixed(1)} s` : `1/${Math.round(1e6 / us)} s`);
// "in 6 min", "in 1 h 20 min", "now": the time left until t (unix seconds).
export function timeLeft(t) {
  const m = Math.round((t - Date.now() / 1000) / 60);
  if (m < 1) return "now";
  return m < 60 ? `in ${m} min` : `in ${Math.floor(m / 60)} h${m % 60 ? ` ${m % 60} min` : ""}`;
}
