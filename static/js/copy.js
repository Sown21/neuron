(function () {
    const button = document.querySelector("[data-copy]");
    if (!button) return;
    const target = document.querySelector(button.dataset.copy);
    const label = button.textContent;

    function done(text) {
        button.textContent = text;
        setTimeout(() => { button.textContent = label; }, 1500);
    }

    button.addEventListener("click", () => {
        const text = target.textContent;
        if (navigator.clipboard && window.isSecureContext) {
            navigator.clipboard.writeText(text).then(() => done("copié !"), () => done("échec"));
            return;
        }
        const range = document.createRange();
        range.selectNodeContents(target);
        const selection = window.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
        done(document.execCommand("copy") ? "copié !" : "Ctrl+C");
    });
})();
