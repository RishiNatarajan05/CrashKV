"""Plot 3: value size vs on-disk size / write amplification.

X axis: configured value size (bytes).
Y axis (left):  on-disk bytes per op.
Y axis (right): bytes-on-disk / bytes-of-user-data (write amplification proxy).
"""

from __future__ import annotations

import os
import sys
from collections import defaultdict

import matplotlib.pyplot as plt

from _util import iter_run_results, ensure_dir


def main(runs_dir: str = "runs", out: str = "analysis/figures/write_amp.png") -> int:
    # The orchestrator embeds the workload config in the manifest, not the
    # result.json. We approximate value-size grouping by reading the
    # sibling manifest.json for each run.
    grouped: dict[int, list[tuple[int, int]]] = defaultdict(list)
    import json
    from glob import glob
    for path in glob(os.path.join(runs_dir, "**", "result.json"), recursive=True):
        with open(path) as f:
            result = json.load(f)
        manifest_path = os.path.join(os.path.dirname(path), "manifest.json")
        if not os.path.exists(manifest_path):
            continue
        with open(manifest_path) as f:
            manifest = json.load(f)
        vsize = manifest.get("workload", {}).get("value_size", 0)
        ops = result.get("summary", {}).get("ops", 0)
        disk = result.get("summary", {}).get("disk_bytes", 0)
        if vsize == 0 or ops == 0:
            continue
        grouped[vsize].append((ops, disk))
    if not grouped:
        print("no runs found with manifest+result; nothing to plot", file=sys.stderr)
        return 0

    sizes = sorted(grouped)
    bytes_per_op = []
    write_amp = []
    for s in sizes:
        rows = grouped[s]
        ops = sum(o for (o, _) in rows)
        disk = sum(d for (_, d) in rows)
        bytes_per_op.append(disk / ops if ops else 0)
        write_amp.append(disk / (ops * s) if (ops and s) else 0)

    fig, ax1 = plt.subplots(figsize=(7, 4))
    ax2 = ax1.twinx()
    ax1.plot(sizes, bytes_per_op, marker="o", label="bytes / op")
    ax2.plot(sizes, write_amp, marker="x", color="tab:red", label="write amp")
    ax1.set_xlabel("Value size (B)")
    ax1.set_ylabel("On-disk bytes per op")
    ax2.set_ylabel("Write amplification")
    ax1.set_title("Value size vs on-disk size / write amplification")
    ensure_dir(os.path.dirname(out))
    fig.tight_layout()
    fig.savefig(out, dpi=150)
    print(f"wrote {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
