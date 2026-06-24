"""Print a one-screen summary of the durability sweep and emit
analysis/figures/durability_sweep.png — the figure the README leads with.

Reads runs/durability_sweep/sweep.csv (produced by `crashkv sweep`) and
plots acknowledged-ops-lost per (cell, persistence model).
"""

from __future__ import annotations

import csv
import os
import sys
from collections import defaultdict

import matplotlib.pyplot as plt


def main(csv_path: str = "runs/durability_sweep/sweep.csv",
         out: str = "analysis/figures/durability_sweep.png") -> int:
    if not os.path.exists(csv_path):
        print(f"sweep csv not found: {csv_path}", file=sys.stderr)
        return 0
    rows = list(csv.DictReader(open(csv_path)))
    if not rows:
        print("sweep csv is empty", file=sys.stderr)
        return 0

    def cell_label(r: dict) -> str:
        return f"wal={r['wal']},sync={r['sync']},mwf={r['manual_wal_flush']}"

    # We plot the application-visible loss metric (acked_ops_missing): the
    # number of writes the engine acked but did not survive the crash.
    # lost_acked_ops is the narrower contract-violation count; we print
    # both in the text table but plot the headline number.
    by_cell = defaultdict(dict)
    by_cell_contract = defaultdict(dict)
    for r in rows:
        by_cell[cell_label(r)][r["model"]] = int(r["acked_ops_missing"])
        by_cell_contract[cell_label(r)][r["model"]] = int(r["lost_acked_ops"])

    cells = sorted(by_cell)
    models = sorted({m for c in by_cell.values() for m in c})

    print("\nDurability sweep — acknowledged ops missing after crash\n")
    header = ["cell"] + models
    print("  " + "  ".join(f"{h:>22s}" for h in header))
    for cell in cells:
        row = [cell] + [str(by_cell[cell].get(m, "")) for m in models]
        print("  " + "  ".join(f"{c:>22s}" for c in row))
    print()
    print("Contract violations (durably-acked ops lost) — should be 0:\n")
    print("  " + "  ".join(f"{h:>22s}" for h in header))
    for cell in cells:
        row = [cell] + [str(by_cell_contract[cell].get(m, "")) for m in models]
        print("  " + "  ".join(f"{c:>22s}" for c in row))
    print()

    width = 0.8 / max(1, len(models))
    fig, ax = plt.subplots(figsize=(8, 4.5))
    for i, model in enumerate(models):
        xs = []
        ys = []
        for j, cell in enumerate(cells):
            xs.append(j + i * width)
            ys.append(by_cell[cell].get(model, 0))
        ax.bar(xs, ys, width=width, label=model)
    ax.set_xticks([j + (len(models) - 1) * width / 2 for j in range(len(cells))])
    ax.set_xticklabels(cells, rotation=20, ha="right", fontsize=8)
    ax.set_ylabel("Acknowledged ops missing")
    ax.set_title("Durability config vs acked-ops missing after crash (CrashKV)")
    ax.legend(fontsize=8)
    os.makedirs(os.path.dirname(out), exist_ok=True)
    fig.tight_layout()
    fig.savefig(out, dpi=150)
    print(f"wrote {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
