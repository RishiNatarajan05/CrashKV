"""Plot 1: workload mix vs throughput.

X axis: workload label (read-heavy, write-heavy, mixed).
Y axis: throughput (ops/sec), grouped bars per distribution
(uniform vs zipfian).

Reads every run under runs/ and groups by the workload label embedded in
the orchestrator's RunResult. The orchestrator-side workload_mix.yaml +
overrides are expected to produce the 6 cells; missing cells are skipped
silently so the script is robust to partial runs.
"""

from __future__ import annotations

import os
import sys
from collections import defaultdict

import matplotlib.pyplot as plt

from _util import iter_run_results, ensure_dir


def main(runs_dir: str = "runs", out: str = "analysis/figures/throughput.png") -> int:
    grouped: dict[tuple[str, str], list[float]] = defaultdict(list)
    for r in iter_run_results(runs_dir):
        mix = r.get("workload", "?")
        dist = r.get("engine", {}).get("engine", "?")
        grouped[(mix, dist)].append(r.get("summary", {}).get("throughput_ops_per_sec", 0.0))
    if not grouped:
        print("no runs found; nothing to plot", file=sys.stderr)
        return 0

    mixes = sorted({m for (m, _) in grouped})
    engines = sorted({e for (_, e) in grouped})
    width = 0.8 / max(1, len(engines))
    fig, ax = plt.subplots(figsize=(7, 4))
    for i, eng in enumerate(engines):
        xs = []
        ys = []
        for j, mix in enumerate(mixes):
            xs.append(j + i * width)
            vals = grouped.get((mix, eng), [0.0])
            ys.append(sum(vals) / len(vals))
        ax.bar(xs, ys, width=width, label=eng)
    ax.set_xticks([j + (len(engines) - 1) * width / 2 for j in range(len(mixes))])
    ax.set_xticklabels(mixes)
    ax.set_ylabel("Throughput (ops/s)")
    ax.set_title("Workload mix vs throughput")
    ax.legend()
    ensure_dir(os.path.dirname(out))
    fig.tight_layout()
    fig.savefig(out, dpi=150)
    print(f"wrote {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
