const nodesRoot = document.getElementById("nodes-list");
const live = document.getElementById("live");

// La liste est remplacée à chaque mise à jour (métriques toutes les 15 s, changements de pods) :
// on mémorise les blocs « à revoir » ouverts pour les rouvrir après le remplacement.
const openReviews = new Set();

nodesRoot.addEventListener("toggle", (event) => {
    const review = event.target;
    if (!review.matches("details.node-review")) return;
    if (review.open) openReviews.add(review.dataset.node);
    else openReviews.delete(review.dataset.node);
}, true);

function restoreReviews() {
    for (const review of nodesRoot.querySelectorAll("details.node-review")) {
        review.open = openReviews.has(review.dataset.node);
    }
}

const events = new EventSource("/nodes/events");
events.onopen = () => live.classList.add("on");
events.onerror = () => live.classList.remove("on");
events.onmessage = (event) => {
    nodesRoot.innerHTML = event.data;
    restoreReviews();
};
