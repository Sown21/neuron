const groupsRoot = document.getElementById("apps-groups");
const search = document.getElementById("apps-search");
const showSystem = document.getElementById("show-system");
const systemAlert = document.getElementById("system-alert");
const systemAlertLabel = document.getElementById("system-alert-label");
const systemLabel = document.getElementById("system-label");
const empty = document.getElementById("apps-empty");
const chips = document.querySelectorAll("[data-filter]");
const live = document.getElementById("live");

const view = { filter: "all", closed: new Set() };

function plural(n, one, many) {
    return n + " " + (n > 1 ? many : one);
}

function apply() {
    const query = search.value.trim().toLowerCase();
    const counts = { ok: 0, warn: 0, off: 0 };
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
            if (!row.hidden) {
                visible++;
                if (state === "warn") issues++;
            }
        }

        const open = !view.closed.has(ns) || query !== "";
        group.hidden = visible === 0;
        group.querySelector(".ns-toggle").setAttribute("aria-expanded", String(open));
        group.querySelector(".ns-apps").hidden = !open;
        group.querySelector(".ns-count").textContent = plural(visible, "app", "apps");
        group.querySelector(".ns-issues").textContent = issues ? issues + " en attente" : "";
        anyVisible = anyVisible || visible > 0;
    }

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
}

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

search.addEventListener("input", apply);
showSystem.addEventListener("change", apply);
systemAlert.addEventListener("click", () => {
    showSystem.checked = true;
    apply();
});

const events = new EventSource("/apps/events");
events.onopen = () => live.classList.add("on");
events.onerror = () => live.classList.remove("on");
events.onmessage = (event) => {
    groupsRoot.innerHTML = event.data;
    apply();
};

apply();
