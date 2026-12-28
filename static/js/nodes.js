const nodesRoot = document.getElementById("nodes-list");
const live = document.getElementById("live");

const events = new EventSource("/nodes/events");
events.onopen = () => live.classList.add("on");
events.onerror = () => live.classList.remove("on");
events.onmessage = (event) => {
    nodesRoot.innerHTML = event.data;
};
