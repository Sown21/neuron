(function () {
    const button = document.getElementById("add-row");
    const rows = document.getElementById("rows");
    if (!button || !rows) return;

    function updateRemoveButtons() {
        const removeButtons = rows.querySelectorAll(".remove-row");
        removeButtons.forEach((b) => { b.disabled = removeButtons.length === 1; });
    }

    button.addEventListener("click", () => {
        const row = rows.firstElementChild.cloneNode(true);
        row.querySelectorAll("input").forEach((input) => { input.value = ""; });
        rows.appendChild(row);
        row.querySelector("input").focus();
        updateRemoveButtons();
    });

    rows.addEventListener("click", (event) => {
        const remove = event.target.closest(".remove-row");
        if (!remove || rows.children.length === 1) return;
        remove.closest(".grid").remove();
        updateRemoveButtons();
    });

    updateRemoveButtons();
})();
