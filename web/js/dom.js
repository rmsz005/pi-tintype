// Small DOM helpers shared by every part of the page.

export const $ = (id) => document.getElementById(id);

// A short notice at the bottom of the screen. With an action ({label, run}),
// it carries a button (e.g. Undo) and stays up longer.
let toastTimer = null;
export function toast(msg, err = false, action = null) {
  const t = $("toast");
  t.textContent = msg;
  t.className = "toast show" + (err ? " err" : "") + (action ? " actionable" : "");
  if (action) {
    const b = document.createElement("button");
    b.textContent = action.label;
    b.onclick = () => { t.className = "toast"; action.run(); };
    t.appendChild(b);
  }
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.className = "toast"), action ? 8000 : err ? 5000 : 2200);
}

// The value of a CSS custom property, e.g. cssVar("--accent").
export const cssVar = (name) => getComputedStyle(document.body).getPropertyValue(name);
