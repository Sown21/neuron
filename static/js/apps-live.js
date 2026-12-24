const rows = document.getElementById("apps-rows");
const live = document.getElementById("live");

if (rows) {
    const events = new EventSource("/apps/events");
    events.onopen = () => live.classList.add("on");
    events.onerror = () => live.classList.remove("on");
    events.onmessage = (event) => {
        rows.innerHTML = event.data;
    };
}
