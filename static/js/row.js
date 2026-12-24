(function () {
    const button = document.getElementById("add-row");
    const rows = document.getElementById("rows");
    if (!button || !rows) return;

    button.addEventListener("click", () => {
        const row = rows.firstElementChild.cloneNode(true);
        row.querySelectorAll("input").forEach((input) => { input.value = ""; });
        rows.appendChild(row);
        row.querySelector("input").focus();
    });
})();