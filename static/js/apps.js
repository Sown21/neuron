const groupsRoot = document.getElementById("apps-groups");
const search = document.getElementById("apps-search");
const showSystem = document.getElementById("show-system");
const systemAlert = document.getElementById("system-alert");
const systemAlertLabel = document.getElementById("system-alert-label");
const systemLabel = document.getElementById("system-label");
const empty = document.getElementById("apps-empty");
const chips = document.querySelectorAll("[data-filter]");
const live = document.getElementById("live");
const warningsRoot = document.getElementById("apps-warnings");
let warningsOpen = false;

const toolbar = document.getElementById("toolbar");
const toolbarSpacer = document.getElementById("tb-spacer");
const toolbarCount = document.getElementById("tb-count");

const restartButton = document.getElementById("tb-restart");
const scaleButton = document.getElementById("tb-scale");

const view = { filter: "all", closed: new Set(), selected: new Set() };

// Une app est sélectionnable si au moins une action est possible sur son type.
function selectable(row) {
    return !row.querySelector(".sel-app").disabled;
}

function plural(n, one, many) {
    return n + " " + (n > 1 ? many : one);
}

function apply() {
    const query = search.value.trim().toLowerCase();
    const counts = { ok: 0, warn: 0, off: 0, sleep: 0 };
    let systemApps = 0;
    let systemIssues = 0;
    let anyVisible = false;

    for (const group of groupsRoot.querySelectorAll(".ns-group")) {
        const ns = group.dataset.ns;
        const system = group.dataset.system === "true";
        let visible = 0;
        let issues = 0;

        for (const row of group.querySelectorAll(".app-row")) {
            const state = row.dataset.state;
            if (state in counts) counts[state]++;
            if (system) {
                systemApps++;
                if (state === "warn") systemIssues++;
            }
            const inScope = view.filter === "all" ? showSystem.checked || !system : state === view.filter;
            const matches = !query || row.dataset.name.includes(query) || ns.includes(query);
            row.hidden = !(inScope && matches);
            if (row.hidden) view.selected.delete(row.dataset.key);
            row.querySelector(".sel-app").checked = view.selected.has(row.dataset.key);
            row.classList.toggle("selected", view.selected.has(row.dataset.key));
            if (!row.hidden) {
                visible++;
                if (state === "warn") issues++;
            }
        }

        const visibleRows = [...group.querySelectorAll(".app-row:not([hidden])")].filter(selectable);
        const selectedRows = visibleRows.filter((row) => view.selected.has(row.dataset.key)).length;
        const nsBox = group.querySelector(".sel-ns");
        nsBox.checked = visibleRows.length > 0 && selectedRows === visibleRows.length;
        nsBox.indeterminate = selectedRows > 0 && selectedRows < visibleRows.length;
        nsBox.disabled = visibleRows.length === 0;

        const open = !view.closed.has(ns) || query !== "";
        group.hidden = visible === 0;
        group.querySelector(".ns-toggle").setAttribute("aria-expanded", String(open));
        group.querySelector(".ns-apps").hidden = !open;
        group.querySelector(".ns-count").textContent = plural(visible, "app", "apps");
        group.querySelector(".ns-issues").textContent = issues ? issues + " en attente" : "";
        anyVisible = anyVisible || visible > 0;
    }

    applyWarnings(query);

    for (const [state, n] of Object.entries(counts)) {
        document.querySelector(`[data-count="${state}"]`).textContent = n;
    }
    for (const chip of chips) {
        chip.setAttribute("aria-pressed", String(chip.dataset.filter === view.filter));
    }
    systemLabel.textContent = "afficher le système (" + plural(systemApps, "app", "apps") + ")";
    systemAlert.hidden = showSystem.checked || view.filter !== "all" || systemIssues === 0;
    systemAlertLabel.textContent = plural(systemIssues, "app système en attente", "apps système en attente");
    empty.hidden = anyVisible;

    for (const key of [...view.selected]) {
        if (!groupsRoot.querySelector(`.app-row[data-key="${CSS.escape(key)}"]`)) view.selected.delete(key);
    }
    const selectedRows = [...view.selected].map((key) => groupsRoot.querySelector(`.app-row[data-key="${CSS.escape(key)}"]`));
    restartButton.disabled = selectedRows.some((row) => row.dataset.restart !== "true");
    scaleButton.disabled = selectedRows.some((row) => row.dataset.scale !== "true");
    restartButton.title = restartButton.disabled ? "une app sélectionnée ne peut pas être redémarrée" : "";
    scaleButton.title = scaleButton.disabled ? "une app sélectionnée ne peut pas être scalée" : "";
    toolbar.hidden = view.selected.size === 0;
    toolbarSpacer.hidden = toolbar.hidden;
    toolbarCount.textContent = plural(view.selected.size, "app sélectionnée", "apps sélectionnées");
}

// Les avertissements suivent la recherche et la case « afficher le système », comme les apps.
function applyWarnings(query) {
    const feed = warningsRoot.querySelector(".warn-feed");
    if (!feed) return;
    let visible = 0;
    for (const item of feed.querySelectorAll(".warn-item")) {
        const inScope = showSystem.checked || item.dataset.system !== "true";
        const matches = !query || item.dataset.search.toLowerCase().includes(query);
        item.hidden = !(inScope && matches);
        if (!item.hidden) visible++;
    }
    feed.querySelector(".warn-count").textContent = visible;
    feed.hidden = visible === 0;
    feed.open = warningsOpen;
}

warningsRoot.addEventListener("toggle", (event) => {
    if (event.target.matches(".warn-feed")) warningsOpen = event.target.open;
}, true);

for (const chip of chips) {
    chip.addEventListener("click", () => {
        const filter = chip.dataset.filter;
        view.filter = view.filter === filter ? "all" : filter;
        apply();
    });
}

groupsRoot.addEventListener("click", (event) => {
    const toggle = event.target.closest(".ns-toggle");
    if (!toggle) return;
    const ns = toggle.closest(".ns-group").dataset.ns;
    if (view.closed.has(ns)) view.closed.delete(ns);
    else view.closed.add(ns);
    apply();
});

groupsRoot.addEventListener("change", (event) => {
    if (event.target.matches(".sel-app")) {
        const key = event.target.closest(".app-row").dataset.key;
        if (event.target.checked) view.selected.add(key);
        else view.selected.delete(key);
    } else if (event.target.matches(".sel-ns")) {
        const rows = [...event.target.closest(".ns-group").querySelectorAll(".app-row:not([hidden])")].filter(selectable);
        for (const row of rows) {
            if (event.target.checked) view.selected.add(row.dataset.key);
            else view.selected.delete(row.dataset.key);
        }
    }
    apply();
});

document.getElementById("tb-clear").addEventListener("click", () => {
    view.selected.clear();
    apply();
});

search.addEventListener("input", apply);
showSystem.addEventListener("change", apply);
systemAlert.addEventListener("click", () => {
    showSystem.checked = true;
    apply();
});

// Fiche d'une app : panneau latéral chargé depuis le serveur, rafraîchi à chaque changement.
const drawer = document.getElementById("app-drawer");
const drawerBody = document.getElementById("drawer-body");
let drawerKey = null;
let drawerLoading = null;

async function loadDrawer() {
    const key = drawerKey;
    const response = await fetch("/apps/detail?app=" + encodeURIComponent(key));
    if (key !== drawerKey) return;
    if (response.ok) {
        drawerBody.innerHTML = await response.text();
    } else {
        drawerBody.innerHTML = "";
        const gone = document.createElement("p");
        gone.className = "drawer-empty";
        gone.textContent = "> " + ((await response.text()).trim() || "fiche indisponible") + "_";
        drawerBody.append(gone);
    }
}

function refreshDrawer() {
    if (!drawer.open || drawerLoading) return;
    drawerLoading = loadDrawer().catch(() => {}).finally(() => { drawerLoading = null; });
}

groupsRoot.addEventListener("click", async (event) => {
    const open = event.target.closest(".app-open");
    if (!open) return;
    drawerKey = open.closest(".app-row").dataset.key;
    drawerBody.replaceChildren();
    drawer.showModal();
    await loadDrawer().catch(() => {});
});
document.getElementById("drawer-close").addEventListener("click", () => drawer.close());
drawer.addEventListener("click", (event) => {
    if (event.target === drawer) drawer.close();
});
drawer.addEventListener("close", () => {
    drawerKey = null;
    stopLogs();
    logs.panel.hidden = true;
});

// Logs d'un pod : flux SSE dédié, coupé dès qu'on ferme la zone ou le panneau.
// Les lignes sont ajoutées comme texte brut (jamais comme HTML) et bornées à MAX_LOG_LINES.
const MAX_LOG_LINES = 1000;
const logs = {
    panel: document.getElementById("logs"),
    title: document.getElementById("logs-title"),
    container: document.getElementById("logs-container"),
    previous: document.getElementById("logs-previous"),
    previousLabel: document.getElementById("logs-previous-label"),
    pause: document.getElementById("logs-pause"),
    output: document.getElementById("logs-output"),
    status: document.getElementById("logs-status"),
    pod: null,
    source: null,
    paused: false,
    pending: [],
};

function stopLogs() {
    if (logs.source) logs.source.close();
    logs.source = null;
}

function appendLogLines(lines) {
    if (logs.paused) {
        logs.pending.push(...lines);
        logs.pending.splice(0, Math.max(0, logs.pending.length - MAX_LOG_LINES));
        logs.status.textContent = "en pause : " + logs.pending.length + " lignes en attente";
        return;
    }
    const output = logs.output;
    const atBottom = output.scrollHeight - output.scrollTop - output.clientHeight < 24;
    const current = output.textContent ? output.textContent.split("\n") : [];
    const all = current.concat(lines);
    output.textContent = all.slice(-MAX_LOG_LINES).join("\n");
    if (atBottom) output.scrollTop = output.scrollHeight;
}

function startLogs() {
    stopLogs();
    logs.output.textContent = "";
    logs.pending = [];
    logs.status.textContent = "connexion…";
    const params = new URLSearchParams({ pod: logs.pod, container: logs.container.value });
    if (logs.previous.checked) params.set("previous", "1");
    const source = new EventSource("/apps/logs?" + params);
    logs.source = source;
    source.addEventListener("open", () => {
        if (logs.source === source) logs.status.textContent = logs.previous.checked ? "logs de l'instance précédente" : "en direct";
    });
    source.addEventListener("logs", (event) => {
        if (logs.source === source) appendLogLines(JSON.parse(event.data));
    });
    source.addEventListener("end", (event) => {
        if (logs.source !== source) return;
        stopLogs();
        logs.status.textContent = "> " + event.data + "_";
    });
    source.addEventListener("error", () => {
        if (logs.source !== source) return;
        stopLogs();
        logs.status.textContent = "> flux interrompu : rouvre les logs pour reprendre_";
    });
}

function openLogs(button) {
    logs.pod = button.dataset.pod;
    logs.title.textContent = "logs · " + logs.pod.split("/")[1];
    logs.container.replaceChildren();
    for (const name of button.dataset.containers.split(",").filter(Boolean)) {
        const option = document.createElement("option");
        option.value = name;
        option.textContent = name;
        logs.container.append(option);
    }
    logs.container.hidden = logs.container.options.length < 2;
    logs.previous.checked = false;
    logs.previousLabel.hidden = Number(button.dataset.restarts) === 0;
    setPaused(false);
    logs.panel.hidden = false;
    startLogs();
    logs.panel.scrollIntoView({ block: "nearest" });
}

function setPaused(paused) {
    logs.paused = paused;
    logs.pause.setAttribute("aria-pressed", String(paused));
    logs.pause.textContent = paused ? "reprendre" : "pause";
    if (!paused && logs.pending.length) {
        const lines = logs.pending;
        logs.pending = [];
        appendLogLines(lines);
        if (logs.source) logs.status.textContent = "en direct";
    }
}

drawerBody.addEventListener("click", (event) => {
    const button = event.target.closest(".drawer-logs-btn");
    if (button) openLogs(button);
});
logs.container.addEventListener("change", startLogs);
logs.previous.addEventListener("change", startLogs);
logs.pause.addEventListener("click", () => setPaused(!logs.paused));
document.getElementById("logs-close").addEventListener("click", () => {
    stopLogs();
    logs.panel.hidden = true;
});

const events = new EventSource("/apps/events");
events.onopen = () => live.classList.add("on");
events.onerror = () => live.classList.remove("on");
events.onmessage = (event) => {
    groupsRoot.innerHTML = event.data;
    apply();
    refreshDrawer();
};
events.addEventListener("warnings", (event) => {
    warningsRoot.innerHTML = event.data;
    apply();
});

apply();

const dialog = document.getElementById("action-dialog");
const dlg = {
    box: document.getElementById("dlg-box"),
    title: document.getElementById("dlg-title"),
    desc: document.getElementById("dlg-desc"),
    presets: document.getElementById("dlg-presets"),
    rows: document.getElementById("dlg-rows"),
    warning: document.getElementById("dlg-warning"),
    warningText: document.getElementById("dlg-warning-text"),
    typing: document.getElementById("dlg-typing"),
    word: document.getElementById("dlg-word"),
    input: document.getElementById("dlg-input"),
    error: document.getElementById("dlg-error"),
    confirm: document.getElementById("dlg-confirm"),
};
let action = null;

function squares(container, total, ready, kind) {
    container.replaceChildren();
    for (let i = 0; i < total; i++) {
        const pod = document.createElement("span");
        pod.className = "pod pod-" + (kind || (i < ready ? "ready" : "pending"));
        container.append(pod);
    }
    if (total === 0) {
        const none = document.createElement("span");
        none.className = "no-pods";
        none.textContent = "aucun";
        container.append(none);
    }
}

function openAction(kind) {
    const apps = [];
    for (const key of view.selected) {
        const row = groupsRoot.querySelector(`.app-row[data-key="${CSS.escape(key)}"]`);
        if (!row) continue;
        const group = row.closest(".ns-group");
        apps.push({
            key,
            ns: group.dataset.ns,
            name: row.dataset.name,
            kindLabel: row.querySelector(".kind-tag")?.textContent ?? "",
            system: group.dataset.system === "true",
            desired: Number(row.dataset.desired),
            ready: row.querySelectorAll(".pod-ready").length,
            pods: row.querySelectorAll(".pod").length,
            target: Number(row.dataset.desired),
        });
    }
    if (apps.length === 0) return;
    action = { kind, apps, busy: false };

    dlg.rows.replaceChildren();
    for (const app of apps) {
        const line = document.createElement("div");
        line.className = "dlg-row";

        const label = document.createElement("div");
        label.className = "dlg-app";
        const name = document.createElement("span");
        name.textContent = app.name;
        const ns = document.createElement("small");
        ns.textContent = app.ns + (app.kindLabel ? " · " + app.kindLabel : "") + (app.system ? " · système" : "");
        label.append(name, ns);

        app.preview = document.createElement("span");
        app.preview.className = "pods";
        line.append(label, app.preview);

        if (kind === "scale") {
            const stepper = document.createElement("div");
            stepper.className = "dlg-stepper";
            stepper.setAttribute("role", "group");
            stepper.setAttribute("aria-label", "Nombre de pods pour " + app.name);
            app.minus = stepButton("Un pod de moins", "M5 12 L19 12", () => setTarget(app, app.target - 1));
            app.value = document.createElement("span");
            app.value.className = "dlg-value";
            const plus = stepButton("Un pod de plus", "M5 12 L19 12 M12 5 L12 19", () => setTarget(app, app.target + 1));
            stepper.append(app.minus, app.value, plus);
            line.append(stepper);
        }
        dlg.rows.append(line);
    }

    dlg.presets.hidden = !(kind === "scale" && apps.length > 1);
    dlg.input.value = "";
    dlg.error.hidden = true;
    refreshAction();
    dialog.showModal();
}

function stepButton(label, path, onClick) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "dlg-step";
    button.setAttribute("aria-label", label);
    button.innerHTML = `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="${path}"></path></svg>`;
    button.addEventListener("click", onClick);
    return button;
}

function setTarget(app, n) {
    app.target = Math.max(0, Math.min(MAX_REPLICAS, n));
    refreshAction();
}

const MAX_REPLICAS = 20;

function refreshAction() {
    const { kind, apps } = action;
    const isScale = kind === "scale";
    const changed = apps.filter((app) => app.target !== app.desired);
    const stops = apps.filter((app) => app.desired > 0 && app.target === 0);
    const danger = isScale && stops.length > 0;
    const system = apps.filter((app) => app.system);
    const needsTyping = system.length > 0 || danger;
    const word = apps.length > 1 ? "confirmer" : apps[0].name;

    for (const app of apps) {
        if (isScale) {
            squares(app.preview, app.target, Math.min(app.ready, app.target));
            app.value.textContent = app.desired + " → " + app.target;
            app.value.dataset.change = app.target === app.desired ? "none" : app.target === 0 ? "stop" : "change";
            app.minus.disabled = app.target === 0;
        } else {
            squares(app.preview, app.pods, 0, "term");
        }
    }

    const pods = apps.reduce((n, app) => n + app.pods, 0);
    if (isScale) {
        dlg.title.textContent = danger ? "ARRÊTER ?" : "SCALE";
        dlg.desc.textContent = danger
            ? plural(stops.length, "app sera arrêtée", "apps seront arrêtées") + " : plus aucun pod, elles ne répondront plus jusqu'à ce que tu les relances."
            : "Choisis le nombre de pods voulu pour chaque app. Les nouveaux pods apparaissent en attente, puis prêts une fois démarrés.";
        dlg.confirm.textContent = changed.length === 0 ? "aucun changement" : "appliquer (" + changed.length + ")";
    } else {
        dlg.title.textContent = "REDÉMARRER ?";
        dlg.desc.textContent = "Kubernetes recrée les pods un par un (rollout restart) : " + plural(pods, "pod", "pods") + " sur " + plural(apps.length, "app", "apps") + ". Une app à un seul pod est indisponible quelques secondes.";
        dlg.confirm.textContent = "redémarrer (" + apps.length + ")";
    }

    dlg.warning.hidden = system.length === 0;
    dlg.warningText.textContent = system.length === 1
        ? system[0].name + " est une app système : une erreur ici peut couper d'autres apps, voire tout le cluster."
        : plural(system.length, "app système", "apps système") + " dans la sélection : une erreur ici peut couper d'autres apps, voire tout le cluster.";
    dlg.typing.hidden = !needsTyping;
    dlg.word.textContent = word;

    dlg.box.classList.toggle("danger", danger);
    dlg.confirm.disabled = action.busy || (isScale && changed.length === 0) || (needsTyping && dlg.input.value.trim() !== word);
}

async function submitAction() {
    const { kind, apps } = action;
    const body = new URLSearchParams();
    for (const app of apps) {
        if (kind === "scale" && app.target === app.desired) continue;
        body.append("app", app.key);
        if (kind === "scale") body.append("replicas", String(app.target));
    }

    action.busy = true;
    dlg.error.hidden = true;
    refreshAction();
    dlg.confirm.textContent = "en cours…";
    try {
        const response = await fetch("/apps/" + kind, { method: "POST", body });
        if (!response.ok) {
            throw new Error((await response.text()).trim() || "erreur " + response.status);
        }
        dialog.close();
        view.selected.clear();
        apply();
    } catch (err) {
        dlg.error.textContent = err.message;
        dlg.error.hidden = false;
        action.busy = false;
        refreshAction();
    }
}

restartButton.addEventListener("click", () => openAction("restart"));
scaleButton.addEventListener("click", () => openAction("scale"));
document.getElementById("dlg-cancel").addEventListener("click", () => dialog.close());
dlg.confirm.addEventListener("click", submitAction);
dlg.input.addEventListener("input", refreshAction);
dlg.presets.addEventListener("click", (event) => {
    const button = event.target.closest("[data-preset]");
    if (!button) return;
    for (const app of action.apps) app.target = Number(button.dataset.preset);
    refreshAction();
});
dialog.addEventListener("click", (event) => {
    if (event.target === dialog) dialog.close();
});
