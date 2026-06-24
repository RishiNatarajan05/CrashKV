"""Plot 2: crash frequency vs recovery time.

X axis: number of crash points injected during the run.
Y axis: recovery time in seconds (engine restart + recovered-state scan).
"""

from __future__ import annotations

import os
import sys

import matplotlib.pyplot as plt

from _util import iter_run_results, ensure_dir


def main(runs_dir: str = "runs", out: str = "analysis/figures/recovery.png") -> int:
    xs = []
    ys = []
    for r in iter_run_results(runs_dir):
        cp = r.get("crash_points", 0)
        if cp == 0:
            continue
        xs.append(cp)
        ys.append(r.get("summary", {}).get("recovery_sec", 0.0))
    if not xs:
        print("no crash runs found; nothing to plot", file=sys.stderr)
        return 0
    fig, ax = plt.subplots(figsize=(7, 4))
    ax.scatter(xs, ys, alpha=0.7)
    ax.set_xlabel("Crash points injected")
    ax.set_ylabel("Recovery time (s)")
    ax.set_title("Crash frequency vs recovery time")
    ensure_dir(os.path.dirname(out))
    fig.tight_layout()
    fig.savefig(out, dpi=150)
    print(f"wrote {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
