// The dashboard's entry point: loads every part of the page and starts it.
// Each module wires up its own part of the page when imported; they talk to
// each other through the events in bus.js.
import { toast } from "./dom.js";
import { setActivitySource } from "./api.js";
import { loadSettings } from "./settings.js";
import { refreshStatus } from "./status.js";
import { liveWanted } from "./live.js";
import { focusOn } from "./focus.js";
import "./timelapse.js";
import { loadPhotos } from "./gallery.js";
import "./dashboards.js";
import "./player.js";
import "./save.js";
import "./schedule.js";
import "./nav.js";
import "./presets.js";
import "./freshness.js";
import "./framing.js";
import "./https.js";
import "./storage.js";
import "./hook.js";
import "./plantings.js";

// Every request tells the server what this dashboard is doing.
setActivitySource(() => [liveWanted && "live", focusOn && "focus"].filter(Boolean).join("+") || "idle");

loadSettings();
loadPhotos().catch((e) => toast(`Could not load photos: ${e.message}`, true));
refreshStatus();
