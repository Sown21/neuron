(function () {
    const canvas = document.querySelector("canvas.net");
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

    let w = 0, h = 0, raf = 0, last = 0;
    let layers = [], edges = [], nodes = [], signals = [];
    let vignette = null;

    // Halo des signaux dessiné une seule fois par couleur : shadowBlur à chaque frame coûte trop cher.
    const GLOW_SPRITE = 96, GLOW_SQUARE = 12, GLOW_SCALE = GLOW_SPRITE / GLOW_SQUARE;
    const glows = {};
    for (const color of ["255,94,196", "0,255,170"]) {
        const sprite = document.createElement("canvas");
        sprite.width = sprite.height = GLOW_SPRITE;
        const g = sprite.getContext("2d");
        g.shadowBlur = 20;
        g.shadowColor = "rgba(" + color + ",0.9)";
        g.fillStyle = "rgba(" + color + ",0.95)";
        const offset = (GLOW_SPRITE - GLOW_SQUARE) / 2;
        g.fillRect(offset, offset, GLOW_SQUARE, GLOW_SQUARE);
        glows[color] = sprite;
    }

    function build() {
        const perLayer = [9, 14, 18, 14, 9];
        const gap = 0.55;
        layers = perLayer.map((count, l) => Array.from({ length: count }, () => ({
            x: (l - 2) * gap + (Math.random() - 0.5) * 0.12,
            y: (Math.random() - 0.5) * 1.5,
            z: (Math.random() - 0.5) * 1.2,
            phase: Math.random() * 6.28,
            out: []
        })));
        edges = [];
        for (let l = 0; l < layers.length - 1; l++) {
            for (const a of layers[l]) {
                const next = layers[l + 1];
                const links = 2 + Math.floor(Math.random() * 2);
                for (let i = 0; i < links; i++) {
                    const e = { a: a, b: next[Math.floor(Math.random() * next.length)] };
                    a.out.push(e);
                    edges.push(e);
                }
            }
        }
        nodes = layers.flat();
        signals = [];
    }

    function resize() {
        // Au-delà de 1,5 la différence ne se voit pas sur un fond, mais le nombre de pixels à dessiner explose.
        const ratio = Math.min(window.devicePixelRatio || 1, 1.5);
        w = canvas.clientWidth;
        h = canvas.clientHeight;
        canvas.width = Math.max(1, Math.round(w * ratio));
        canvas.height = Math.max(1, Math.round(h * ratio));
        ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
        vignette = ctx.createRadialGradient(w / 2, h / 2, Math.min(w, h) * 0.3, w / 2, h / 2, Math.max(w, h) * 0.75);
        vignette.addColorStop(0, "rgba(0,0,0,0)");
        vignette.addColorStop(1, "rgba(0,0,0,0.55)");
        if (reduceMotion.matches) frame(0, true);
    }

    function project(n, t) {
        const angle = 0.3;
        const c = Math.cos(angle), s = Math.sin(angle);
        const x = n.x * c - n.z * s;
        const z = n.x * s + n.z * c;
        const k = 2.6 / (2.6 + z);
        const scale = Math.min(w, h * 1.6) * 0.62;
        return {
            x: w / 2 + x * k * scale,
            y: h * 0.55 + n.y * k * scale * 0.62,
            k: k,
            depth: Math.min(1, Math.max(0.25, (1.6 - z) / 2))
        };
    }

    // dt : temps écoulé en "frames à 60 fps" (1 = 16,7 ms), pour garder la même vitesse quel que soit l'écran.
    function spawnAndMoveSignals(dt) {
        if (signals.length < 34 && Math.random() < 1 - Math.pow(1 - 0.18, dt)) {
            const a = layers[0][Math.floor(Math.random() * layers[0].length)];
            if (a.out.length) {
                signals.push({
                    e: a.out[Math.floor(Math.random() * a.out.length)],
                    u: 0,
                    speed: 0.006 + Math.random() * 0.008,
                    color: Math.random() < 0.7 ? "255,94,196" : "0,255,170"
                });
            }
        }
        const keep = [];
        for (const s of signals) {
            s.u += s.speed * dt;
            if (s.u < 1) {
                keep.push(s);
                continue;
            }
            const out = s.e.b.out;
            if (out.length && Math.random() < 0.85) {
                s.e = out[Math.floor(Math.random() * out.length)];
                s.u -= 1;
                keep.push(s);
            }
        }
        signals = keep;
    }

    function frame(t, still, dt) {
        if (!w) return;
        ctx.clearRect(0, 0, w, h);
        const pos = new Map();
        for (const n of nodes) pos.set(n, project(n, t));

        ctx.lineWidth = 1;
        for (const e of edges) {
            const p = pos.get(e.a), q = pos.get(e.b);
            ctx.strokeStyle = "rgba(176,75,255," + (0.16 * (p.depth + q.depth) / 2).toFixed(3) + ")";
            ctx.beginPath();
            ctx.moveTo(p.x, p.y);
            ctx.lineTo(q.x, q.y);
            ctx.stroke();
        }

        for (const n of nodes) {
            const p = pos.get(n);
            const pulse = 0.6 + 0.4 * Math.sin(t * 0.002 + n.phase);
            const size = Math.max(2, Math.round(4 * p.k));
            ctx.fillStyle = "rgba(216,166,255," + (0.75 * p.depth * pulse).toFixed(3) + ")";
            ctx.fillRect(Math.round(p.x - size / 2), Math.round(p.y - size / 2), size, size);
        }

        if (!still) spawnAndMoveSignals(dt);

        for (const s of signals) {
            const p = pos.get(s.e.a), q = pos.get(s.e.b);
            const x = p.x + (q.x - p.x) * s.u;
            const y = p.y + (q.y - p.y) * s.u;
            const size = Math.max(3, Math.round(5 * (p.k + q.k) / 2));
            const glow = size * GLOW_SCALE;
            ctx.drawImage(glows[s.color], x - glow / 2, y - glow / 2, glow, glow);
            ctx.fillStyle = "rgba(" + s.color + ",0.95)";
            ctx.fillRect(Math.round(x - size / 2), Math.round(y - size / 2), size, size);
        }

        ctx.fillStyle = vignette;
        ctx.fillRect(0, 0, w, h);
    }

    function loop(t) {
        // On plafonne dt pour éviter un bond quand l'onglet revient au premier plan.
        const dt = last ? Math.min((t - last) / 16.67, 3) : 1;
        last = t;
        frame(t, false, dt);
        raf = requestAnimationFrame(loop);
    }

    function start() {
        cancelAnimationFrame(raf);
        last = 0;
        if (reduceMotion.matches) {
            frame(0, true);
        } else {
            raf = requestAnimationFrame(loop);
        }
    }

    build();
    resize();
    window.addEventListener("resize", resize);
    reduceMotion.addEventListener("change", start);
    start();
})();
